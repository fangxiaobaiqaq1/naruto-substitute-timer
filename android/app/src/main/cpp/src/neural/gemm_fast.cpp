// nt/neural 高性能预打包 GEMM 与融合深度卷积（仅本文件允许 arm64 乘加融合 FMLA）。
//
// 相比每次调用重新打包权重 A 的通用 GEMM：
//  1. 权重 A 在模型加载时一次性预打包成 MR 行面板（arm64: 8x12 NEON；x86_64: AVX 6x16 或 SSE 4x8）；
//  2. 列块缓冲 bpack 复用 Workspace 内存，推理热路径零堆分配；
//  3. bias + ReLU / ReLU6 直接融合进写回寄存器，消除单独激活遍历的 DRAM 读写。
#include "nt/neural.h"

#include <algorithm>
#include <cstring>

#if defined(__aarch64__)
#include <arm_neon.h>
#elif defined(__x86_64__)
#include <immintrin.h>
#endif

#if defined(__clang__) && defined(__aarch64__)
#pragma clang fp contract(fast)
#endif

#if defined(__x86_64__)
#define NT_NEURAL_AVX 1
#define NT_NEURAL_TARGET_AVX __attribute__((target("avx")))
#endif

namespace nt::neural {

namespace {

#define NT_NINLINE inline __attribute__((always_inline))

typedef float v4 __attribute__((vector_size(16)));
typedef float v4u __attribute__((vector_size(16), aligned(4)));

struct Vec4 {
    using V = v4;
    static constexpr int W = 4;
    static NT_NINLINE void load(V& v, const float* p) { v = *reinterpret_cast<const v4u*>(p); }
    static NT_NINLINE void store(float* p, const V& v) { *reinterpret_cast<v4u*>(p) = v; }
    static NT_NINLINE void splat(V& v, float x) { v = V{x, x, x, x}; }
    static NT_NINLINE void clampAct(V& v, int32_t act) {
        if (act == kActNone) return;
#if defined(__aarch64__)
        float32x4_t r = v;
        r = vmaxq_f32(r, vdupq_n_f32(0.0f));
        if (act == kActRelu6) r = vminq_f32(r, vdupq_n_f32(6.0f));
        v = r;
#elif defined(__x86_64__)
        __m128 r = _mm_max_ps(reinterpret_cast<__m128>(v), _mm_setzero_ps());
        if (act == kActRelu6) r = _mm_min_ps(r, _mm_set1_ps(6.0f));
        v = reinterpret_cast<V>(r);
#else
        for (int i = 0; i < 4; ++i) {
            float x = v[i];
            if (x < 0.0f) x = 0.0f;
            if (act == kActRelu6 && x > 6.0f) x = 6.0f;
            v[i] = x;
        }
#endif
    }
};

#if defined(NT_NEURAL_AVX)
typedef float v8 __attribute__((vector_size(32)));
typedef float v8u __attribute__((vector_size(32), aligned(4)));

struct Vec8 {
    using V = v8;
    static constexpr int W = 8;
    static NT_NINLINE void load(V& v, const float* p) { v = *reinterpret_cast<const v8u*>(p); }
    static NT_NINLINE void store(float* p, const V& v) { *reinterpret_cast<v8u*>(p) = v; }
    static NT_NINLINE void splat(V& v, float x) { v = V{x, x, x, x, x, x, x, x}; }
    static NT_NINLINE void clampAct(V& v, int32_t act) {
        if (act == kActNone) return;
        V z{0.0f, 0.0f, 0.0f, 0.0f, 0.0f, 0.0f, 0.0f, 0.0f};
        v = v > z ? v : z;
        if (act == kActRelu6) {
            V s{6.0f, 6.0f, 6.0f, 6.0f, 6.0f, 6.0f, 6.0f, 6.0f};
            v = v < s ? v : s;
        }
    }
};

bool haveAVX() {
    static const bool avx = __builtin_cpu_supports("avx");
    return avx;
}
#endif

NT_NINLINE float applyAct(float v, int32_t act) {
    if (act == kActRelu) return v > 0.0f ? v : 0.0f;
    if (act == kActRelu6) return v <= 0.0f ? 0.0f : (v >= 6.0f ? 6.0f : v);
    return v;
}

template <int MR>
void packAImpl(int M, int K, const float* A, int lda, std::vector<float>& apack) {
    const int mPanels = (M + MR - 1) / MR;
    apack.resize(static_cast<size_t>(mPanels) * MR * K);
    for (int p = 0; p < mPanels; ++p) {
        float* dst = apack.data() + static_cast<size_t>(p) * K * MR;
        for (int r = 0; r < MR; ++r) {
            const int row = p * MR + r;
            if (row < M) {
                const float* src = A + static_cast<size_t>(row) * lda;
                for (int k = 0; k < K; ++k) dst[k * MR + r] = src[k];
            } else {
                for (int k = 0; k < K; ++k) dst[k * MR + r] = 0.0f;
            }
        }
    }
}

template <class S, int MR, int NV>
NT_NINLINE void microDirect(int K, const float* a, const float* b, float* C, int ldc, int rows, int cols,
                            const float* rowBias, int32_t act) {
    using V = typename S::V;
    constexpr int NR = NV * S::W;
    V acc[MR][NV];
    for (int r = 0; r < MR; ++r) {
        V init;
        S::splat(init, (rowBias != nullptr && r < rows) ? rowBias[r] : 0.0f);
        for (int j = 0; j < NV; ++j) acc[r][j] = init;
    }
    int k = 0;
    for (; k + 1 < K; k += 2) {
        V bv0[NV], bv1[NV];
        const float* b0 = b + k * NR;
        const float* b1 = b0 + NR;
        for (int j = 0; j < NV; ++j) {
            S::load(bv0[j], b0 + S::W * j);
            S::load(bv1[j], b1 + S::W * j);
        }
        const float* a0 = a + k * MR;
        const float* a1 = a0 + MR;
        for (int r = 0; r < MR; ++r) {
            V av0, av1;
            S::splat(av0, a0[r]);
            S::splat(av1, a1[r]);
            for (int j = 0; j < NV; ++j) {
                acc[r][j] += av0 * bv0[j];
                acc[r][j] += av1 * bv1[j];
            }
        }
    }
    if (k < K) {
        V bv[NV];
        for (int j = 0; j < NV; ++j) S::load(bv[j], b + k * NR + S::W * j);
        const float* ak = a + k * MR;
        for (int r = 0; r < MR; ++r) {
            V av;
            S::splat(av, ak[r]);
            for (int j = 0; j < NV; ++j) acc[r][j] += av * bv[j];
        }
    }
    if (cols == NR) {
        for (int r = 0; r < rows; ++r) {
            float* c = C + static_cast<size_t>(r) * ldc;
            for (int j = 0; j < NV; ++j) {
                S::clampAct(acc[r][j], act);
                S::store(c + S::W * j, acc[r][j]);
            }
        }
    } else {
        alignas(32) float tmp[NR];
        for (int r = 0; r < rows; ++r) {
            for (int j = 0; j < NV; ++j) {
                S::clampAct(acc[r][j], act);
                S::store(tmp + S::W * j, acc[r][j]);
            }
            std::memcpy(C + static_cast<size_t>(r) * ldc, tmp, sizeof(float) * static_cast<size_t>(cols));
        }
    }
}

template <class S, int MR, int NV>
NT_NINLINE void gemmPrepackedImpl(int M, int N, int K, const float* apack, const float* B, int ldb, float* C, int ldc,
                                  const float* rowBias, int32_t act, std::vector<float>& bpack) {
    constexpr int NR = NV * S::W;
    constexpr int NB = NR * 8;
    const int mPanels = (M + MR - 1) / MR;
    const size_t needB = static_cast<size_t>(K) * NB;
    if (bpack.size() < needB) bpack.resize(needB);

    for (int j0 = 0; j0 < N; j0 += NB) {
        const int nb = std::min(NB, N - j0);
        const int nPanels = (nb + NR - 1) / NR;
        for (int q = 0; q < nPanels; ++q) {
            float* dst = bpack.data() + static_cast<size_t>(q) * K * NR;
            const int c0 = j0 + q * NR;
            const int cols = std::min(NR, N - c0);
            for (int k = 0; k < K; ++k) {
                const float* src = B + static_cast<size_t>(k) * ldb + c0;
                float* d = dst + k * NR;
                if (cols == NR) {
                    std::memcpy(d, src, sizeof(float) * NR);
                } else {
                    for (int c = 0; c < cols; ++c) d[c] = src[c];
                    for (int c = cols; c < NR; ++c) d[c] = 0.0f;
                }
            }
        }
        for (int p = 0; p < mPanels; ++p) {
            const float* ap = apack + static_cast<size_t>(p) * K * MR;
            const int row0 = p * MR;
            const int rows = std::min(MR, M - row0);
            const float* biasPtr = rowBias != nullptr ? (rowBias + row0) : nullptr;
            for (int q = 0; q < nPanels; ++q) {
                const int c0 = j0 + q * NR;
                const int cols = std::min(NR, N - c0);
                microDirect<S, MR, NV>(K, ap, bpack.data() + static_cast<size_t>(q) * K * NR,
                                       C + static_cast<size_t>(row0) * ldc + c0, ldc, rows, cols, biasPtr, act);
            }
        }
    }
}

#if defined(NT_NEURAL_AVX)
NT_NEURAL_TARGET_AVX void gemmPrepackedAVX(int M, int N, int K, const float* apack, const float* B, int ldb, float* C,
                                           int ldc, const float* rowBias, int32_t act, std::vector<float>& bpack) {
    gemmPrepackedImpl<Vec8, 6, 2>(M, N, K, apack, B, ldb, C, ldc, rowBias, act, bpack);
}
#endif

}  // namespace

int GemmPackMR() {
#if defined(__aarch64__)
    return 8;
#elif defined(NT_NEURAL_AVX)
    return haveAVX() ? 6 : 4;
#else
    return 4;
#endif
}

void PackMatrixA(int M, int K, const float* A, int lda, std::vector<float>& apack) {
#if defined(__aarch64__)
    packAImpl<8>(M, K, A, lda, apack);
#elif defined(NT_NEURAL_AVX)
    if (haveAVX()) packAImpl<6>(M, K, A, lda, apack);
    else packAImpl<4>(M, K, A, lda, apack);
#else
    packAImpl<4>(M, K, A, lda, apack);
#endif
}

void GemmPrepacked(int M, int N, int K, const float* apack, const float* B, int ldb, float* C, int ldc,
                   const float* rowBias, int32_t act, std::vector<float>& bpackScratch) {
    if (M <= 0 || N <= 0) return;
    if (K <= 0) {
        for (int m = 0; m < M; ++m) {
            const float v = applyAct(rowBias != nullptr ? rowBias[m] : 0.0f, act);
            float* c = C + static_cast<size_t>(m) * ldc;
            for (int n = 0; n < N; ++n) c[n] = v;
        }
        return;
    }
#if defined(__aarch64__)
    gemmPrepackedImpl<Vec4, 8, 3>(M, N, K, apack, B, ldb, C, ldc, rowBias, act, bpackScratch);
#elif defined(NT_NEURAL_AVX)
    if (haveAVX()) gemmPrepackedAVX(M, N, K, apack, B, ldb, C, ldc, rowBias, act, bpackScratch);
    else gemmPrepackedImpl<Vec4, 4, 2>(M, N, K, apack, B, ldb, C, ldc, rowBias, act, bpackScratch);
#else
    gemmPrepackedImpl<Vec4, 4, 2>(M, N, K, apack, B, ldb, C, ldc, rowBias, act, bpackScratch);
#endif
}

void DepthwiseConvFused(const float* x, const float* w, const float* bias, float* y, int C, int H, int W, int kh,
                        int kw, int sy, int sx, int pt, int pl, int OH, int OW, int32_t act) {
    // 常见 3x3 pad=1 特化快速路径（消除内层边界判断）。
    if (kh == 3 && kw == 3 && pt == 1 && pl == 1 && OH >= 2 && OW >= 2) {
        for (int c = 0; c < C; ++c) {
            const float* xc = x + static_cast<size_t>(c) * H * W;
            const float* wc = w + static_cast<size_t>(c) * 9;
            float* yc = y + static_cast<size_t>(c) * OH * OW;
            const float b = bias != nullptr ? bias[c] : 0.0f;
            const float w0 = wc[0], w1 = wc[1], w2 = wc[2];
            const float w3 = wc[3], w4 = wc[4], w5 = wc[5];
            const float w6 = wc[6], w7 = wc[7], w8 = wc[8];

            for (int oy = 0; oy < OH; ++oy) {
                const int iy = oy * sy - 1;
                float* __restrict yrow = yc + static_cast<size_t>(oy) * OW;
                if (iy >= 0 && iy + 2 < H) {
                    const float* r0 = xc + static_cast<size_t>(iy) * W;
                    const float* r1 = r0 + W;
                    const float* r2 = r1 + W;
                    // 左边界 ox = 0
                    {
                        float s = b;
                        int ix = -1;
                        if (ix + 1 < W) s += w1 * r0[0] + w4 * r1[0] + w7 * r2[0];
                        if (ix + 2 < W) s += w2 * r0[1] + w5 * r1[1] + w8 * r2[1];
                        yrow[0] = applyAct(s, act);
                    }
                    // 内部列（完全无分支，Clang 自动 NEON 向量化）
                    const int oxEnd = std::min(OW, (W - 1) / sx);
                    if (sx == 1) {
                        for (int ox = 1; ox < oxEnd; ++ox) {
                            const int ix = ox - 1;
                            float s = b + w0 * r0[ix] + w1 * r0[ix + 1] + w2 * r0[ix + 2] + w3 * r1[ix] +
                                      w4 * r1[ix + 1] + w5 * r1[ix + 2] + w6 * r2[ix] + w7 * r2[ix + 1] +
                                      w8 * r2[ix + 2];
                            yrow[ox] = applyAct(s, act);
                        }
                    } else {
                        for (int ox = 1; ox < oxEnd; ++ox) {
                            const int ix = ox * sx - 1;
                            float s = b + w0 * r0[ix] + w1 * r0[ix + 1] + w2 * r0[ix + 2] + w3 * r1[ix] +
                                      w4 * r1[ix + 1] + w5 * r1[ix + 2] + w6 * r2[ix] + w7 * r2[ix + 1] +
                                      w8 * r2[ix + 2];
                            yrow[ox] = applyAct(s, act);
                        }
                    }
                    // 右边界
                    for (int ox = std::max(1, oxEnd); ox < OW; ++ox) {
                        const int ix = ox * sx - 1;
                        float s = b;
                        if (ix >= 0 && ix < W) s += w0 * r0[ix] + w3 * r1[ix] + w6 * r2[ix];
                        if (ix + 1 >= 0 && ix + 1 < W) s += w1 * r0[ix + 1] + w4 * r1[ix + 1] + w7 * r2[ix + 1];
                        if (ix + 2 >= 0 && ix + 2 < W) s += w2 * r0[ix + 2] + w5 * r1[ix + 2] + w8 * r2[ix + 2];
                        yrow[ox] = applyAct(s, act);
                    }
                } else {
                    for (int ox = 0; ox < OW; ++ox) {
                        float s = b;
                        for (int ky = 0; ky < 3; ++ky) {
                            const int py = iy + ky;
                            if (py < 0 || py >= H) continue;
                            const float* xr = xc + static_cast<size_t>(py) * W;
                            const float* wr = wc + ky * 3;
                            const int ix = ox * sx - 1;
                            if (ix >= 0 && ix < W) s += wr[0] * xr[ix];
                            if (ix + 1 >= 0 && ix + 1 < W) s += wr[1] * xr[ix + 1];
                            if (ix + 2 >= 0 && ix + 2 < W) s += wr[2] * xr[ix + 2];
                        }
                        yrow[ox] = applyAct(s, act);
                    }
                }
            }
        }
        return;
    }

    // 通用深度卷积路径（支持 5x5 及任意核尺寸）。
    for (int c = 0; c < C; ++c) {
        const float* xc = x + static_cast<size_t>(c) * H * W;
        const float* wc = w + static_cast<size_t>(c) * kh * kw;
        float* yc = y + static_cast<size_t>(c) * OH * OW;
        const float b = bias != nullptr ? bias[c] : 0.0f;
        for (int oy = 0; oy < OH; ++oy) {
            const int iy0 = oy * sy - pt;
            float* __restrict yrow = yc + static_cast<size_t>(oy) * OW;
            for (int ox = 0; ox < OW; ++ox) {
                const int ix0 = ox * sx - pl;
                float s = b;
                for (int ky = 0; ky < kh; ++ky) {
                    const int py = iy0 + ky;
                    if (py < 0 || py >= H) continue;
                    const float* xr = xc + static_cast<size_t>(py) * W;
                    const float* wr = wc + ky * kw;
                    for (int kx = 0; kx < kw; ++kx) {
                        const int px = ix0 + kx;
                        if (px >= 0 && px < W) s += wr[kx] * xr[px];
                    }
                }
                yrow[ox] = applyAct(s, act);
            }
        }
    }
}

}  // namespace nt::neural
