// nt/neural NTM1 模型加载与零分配执行器（实现 nt::neural::Net）。
#include "nt/neural.h"

#include <algorithm>
#include <cmath>
#include <cstring>

namespace nt::neural {

namespace {

enum OpCode : uint32_t {
    kOpConv2d = 1,
    kOpGemm = 2,
    kOpAdd = 3,
    kOpGlobalAvgPool = 4,
    kOpReduceMeanW = 5,
    kOpSoftmax1d = 6,
    kOpAttnSumH = 7,
    kOpConcatC = 8,
    kOpMatMulLast = 9,
    kOpRepeatW = 10,
    kOpTransposeWC = 11,
    kOpL2Norm = 12,
};

// 精确 IEEE 754 binary16 -> float32 解码（模型加载时一次性解码，支持规格化、非规格化与零）。
float fp16ToFp32(uint16_t h) {
    const uint32_t sign = static_cast<uint32_t>(h & 0x8000u) << 16;
    const uint32_t exp = (h >> 10) & 0x1Fu;
    const uint32_t mant = h & 0x03FFu;
    uint32_t bits = 0;
    if (exp == 0) {
        if (mant == 0) {
            bits = sign;
        } else {
            uint32_t m = mant;
            int e = -14;
            while ((m & 0x0400u) == 0) {
                m <<= 1;
                --e;
            }
            m &= 0x03FFu;
            bits = sign | (static_cast<uint32_t>(e + 127) << 23) | (m << 13);
        }
    } else if (exp == 31) {
        bits = sign | 0x7F800000u | (mant << 13);
    } else {
        bits = sign | ((exp + 112u) << 23) | (mant << 13);
    }
    float out = 0.0f;
    std::memcpy(&out, &bits, sizeof(float));
    return out;
}

struct Reader {
    const uint8_t* p = nullptr;
    const uint8_t* end = nullptr;
    bool ok = true;

    bool need(size_t n) {
        if (!ok || static_cast<size_t>(end - p) < n) {
            ok = false;
            return false;
        }
        return true;
    }
    uint32_t u32() {
        uint32_t v = 0;
        if (!need(4)) return 0;
        std::memcpy(&v, p, 4);
        p += 4;
        return v;
    }
    int32_t i32() { return static_cast<int32_t>(u32()); }
    const uint8_t* bytes(size_t n) {
        if (!need(n)) return nullptr;
        const uint8_t* r = p;
        p += n;
        return r;
    }
};

struct Weight {
    uint32_t ndim = 0;
    uint32_t dims[4] = {1, 1, 1, 1};
    std::vector<float> data;
};

struct Op {
    uint32_t code = 0;
    int32_t in0 = -1, in1 = -1, out0 = -1;
    int32_t w0 = -1, w1 = -1;
    int32_t p[10] = {};
    std::vector<float> packedW;  // CONV2D(group==1) / GEMM 预打包矩阵 A
};

void im2col(const float* x, int C, int H, int W, int kh, int kw, int sy, int sx, int pt, int pl, int OH, int OW,
            std::vector<float>& col) {
    const int N = OH * OW;
    const int K = C * kh * kw;
    col.resize(static_cast<size_t>(K) * static_cast<size_t>(N));
    float* __restrict dst = col.data();
    for (int c = 0; c < C; ++c) {
        const float* xc = x + static_cast<size_t>(c) * H * W;
        for (int ky = 0; ky < kh; ++ky) {
            for (int kx = 0; kx < kw; ++kx) {
                for (int oy = 0; oy < OH; ++oy) {
                    const int iy = oy * sy - pt + ky;
                    if (iy < 0 || iy >= H) {
                        std::memset(dst, 0, sizeof(float) * static_cast<size_t>(OW));
                        dst += OW;
                        continue;
                    }
                    const float* xrow = xc + static_cast<size_t>(iy) * W;
                    if (sx == 1) {
                        const int ix0 = -pl + kx;
                        int ox = 0;
                        while (ox < OW && ix0 + ox < 0) {
                            *dst++ = 0.0f;
                            ++ox;
                        }
                        const int oxEnd = std::min(OW, W - ix0);
                        if (oxEnd > ox) {
                            std::memcpy(dst, xrow + ix0 + ox, sizeof(float) * static_cast<size_t>(oxEnd - ox));
                            dst += (oxEnd - ox);
                            ox = oxEnd;
                        }
                        while (ox < OW) {
                            *dst++ = 0.0f;
                            ++ox;
                        }
                    } else {
                        for (int ox = 0; ox < OW; ++ox) {
                            const int ix = ox * sx - pl + kx;
                            *dst++ = (ix >= 0 && ix < W) ? xrow[ix] : 0.0f;
                        }
                    }
                }
            }
        }
    }
}

}  // namespace

struct NetImpl {
    uint32_t numTensors = 0;
    uint32_t numOutputs = 0;
    uint32_t outputSlots[4] = {};
    uint32_t inC = 0, inH = 0, inW = 0;
    std::vector<Weight> weights;
    std::vector<Op> ops;
};

Net::Net() = default;
Net::~Net() = default;

int Net::InC() const { return impl_ ? static_cast<int>(impl_->inC) : 0; }
int Net::InH() const { return impl_ ? static_cast<int>(impl_->inH) : 0; }
int Net::InW() const { return impl_ ? static_cast<int>(impl_->inW) : 0; }
int Net::NumOutputs() const { return impl_ ? static_cast<int>(impl_->numOutputs) : 0; }

bool Net::Load(const uint8_t* data, size_t size, std::string* err) {
    auto fail = [&](const std::string& msg) {
        if (err) *err = msg;
        impl_.reset();
        return false;
    };
    if (data == nullptr || size < 48) return fail("ntm file too small");
    if (std::memcmp(data, "NTM1", 4) != 0) return fail("bad NTM1 magic");

    Reader r{data + 4, data + size, true};
    auto impl = std::make_unique<NetImpl>();
    impl->numTensors = r.u32();
    impl->numOutputs = r.u32();
    for (int k = 0; k < 4; ++k) impl->outputSlots[k] = r.u32();
    impl->inC = r.u32();
    impl->inH = r.u32();
    impl->inW = r.u32();
    const uint32_t numWeights = r.u32();
    const uint32_t numOps = r.u32();
    if (!r.ok || impl->numTensors == 0 || impl->numOutputs == 0 || impl->numOutputs > 4) {
        return fail("invalid NTM1 header");
    }

    impl->weights.resize(numWeights);
    for (uint32_t i = 0; i < numWeights; ++i) {
        Weight& w = impl->weights[i];
        const uint32_t dtype = r.u32();
        w.ndim = r.u32();
        for (int k = 0; k < 4; ++k) w.dims[k] = r.u32();
        const uint32_t byteSize = r.u32();
        const uint8_t* raw = r.bytes(byteSize);
        if (!r.ok || raw == nullptr) return fail("truncated NTM1 weight");
        if (dtype == 0) {
            if (byteSize % 4 != 0) return fail("bad fp32 weight size");
            const size_t n = byteSize / 4;
            w.data.resize(n);
            std::memcpy(w.data.data(), raw, byteSize);
        } else if (dtype == 1) {
            if (byteSize % 2 != 0) return fail("bad fp16 weight size");
            const size_t n = byteSize / 2;
            w.data.resize(n);
            for (size_t j = 0; j < n; ++j) {
                uint16_t h16 = 0;
                std::memcpy(&h16, raw + j * 2, 2);
                w.data[j] = fp16ToFp32(h16);
            }
        } else {
            return fail("unsupported NTM1 weight dtype");
        }
    }

    std::vector<int> weightRefs(numWeights, 0);
    impl->ops.resize(numOps);
    for (uint32_t i = 0; i < numOps; ++i) {
        Op& op = impl->ops[i];
        op.code = r.u32();
        op.in0 = r.i32();
        op.in1 = r.i32();
        op.out0 = r.i32();
        op.w0 = r.i32();
        op.w1 = r.i32();
        for (int k = 0; k < 10; ++k) op.p[k] = r.i32();
        if (!r.ok) return fail("truncated NTM1 op");
        if (op.w0 >= 0 && static_cast<size_t>(op.w0) < numWeights) weightRefs[static_cast<size_t>(op.w0)]++;
        if (op.w1 >= 0 && static_cast<size_t>(op.w1) < numWeights) weightRefs[static_cast<size_t>(op.w1)]++;
    }
    // 加载期预打包所有标准 Conv2d(group==1) 的权重矩阵 A（之后零重打包开销），
    // 并立即释放未共享的原始 FP32 权重副本以节省移动端一半内存！
    for (Op& op : impl->ops) {
        if (op.code == kOpConv2d && op.w0 >= 0 && static_cast<size_t>(op.w0) < impl->weights.size()) {
            const int group = op.p[8];
            if (group == 1) {
                Weight& wt = impl->weights[static_cast<size_t>(op.w0)];
                const int oc = static_cast<int>(wt.dims[0]);
                const int K = static_cast<int>(wt.dims[1] * wt.dims[2] * wt.dims[3]);
                PackMatrixA(oc, K, wt.data.data(), K, op.packedW);
                if (weightRefs[static_cast<size_t>(op.w0)] == 1) {
                    std::vector<float>().swap(wt.data);
                }
            }
        }
    }

    impl_ = std::move(impl);
    return true;
}

bool Net::Run(const float* input, Workspace& ws, std::string* err) const {
    auto fail = [&](const std::string& msg) {
        if (err) *err = msg;
        return false;
    };
    if (!impl_ || input == nullptr) return fail("neural net not loaded");
    const NetImpl& m = *impl_;

    if (ws.slots.size() < m.numTensors) ws.slots.resize(m.numTensors);
    ws.slots[0].resize(static_cast<int>(m.inC), static_cast<int>(m.inH), static_cast<int>(m.inW));
    std::memcpy(ws.slots[0].data.data(), input, ws.slots[0].data.size() * sizeof(float));

    for (const Op& op : m.ops) {
        const TensorBuf& x = ws.slots[static_cast<size_t>(op.in0)];
        TensorBuf& y = ws.slots[static_cast<size_t>(op.out0)];
        switch (op.code) {
            case kOpConv2d: {
                const Weight& wt = m.weights[static_cast<size_t>(op.w0)];
                const float* bias = op.w1 >= 0 ? m.weights[static_cast<size_t>(op.w1)].data.data() : nullptr;
                const int kh = op.p[0], kw = op.p[1];
                const int sy = op.p[2], sx = op.p[3];
                const int pt = op.p[4], pl = op.p[5], pb = op.p[6], pr = op.p[7];
                const int group = op.p[8], act = op.p[9];
                const int OC = static_cast<int>(wt.dims[0]);
                const int OH = (x.h + pt + pb - kh) / sy + 1;
                const int OW = (x.w + pl + pr - kw) / sx + 1;
                y.resize(OC, OH, OW);

                if (group == x.c && group == OC && group > 1) {
                    DepthwiseConvFused(x.data.data(), wt.data.data(), bias, y.data.data(), x.c, x.h, x.w, kh, kw, sy,
                                       sx, pt, pl, OH, OW, act);
                } else if (group == 1 && kh == 1 && kw == 1 && sy == 1 && sx == 1 && pt == 0 && pl == 0 && pb == 0 &&
                           pr == 0) {
                    // 1x1 点卷积零 im2col 极速路径
                    const int HW = x.h * x.w;
                    GemmPrepacked(OC, HW, x.c, op.packedW.data(), x.data.data(), HW, y.data.data(), HW, bias, act,
                                  ws.bpack);
                } else if (group == 1) {
                    const int K = x.c * kh * kw;
                    const int HW = OH * OW;
                    im2col(x.data.data(), x.c, x.h, x.w, kh, kw, sy, sx, pt, pl, OH, OW, ws.col);
                    GemmPrepacked(OC, HW, K, op.packedW.data(), ws.col.data(), HW, y.data.data(), HW, bias, act,
                                  ws.bpack);
                } else {
                    return fail("unsupported grouped conv");
                }
                break;
            }
            case kOpGemm: {
                const float* bias = op.w1 >= 0 ? m.weights[static_cast<size_t>(op.w1)].data.data() : nullptr;
                const int oc = op.p[0], ic = op.p[1], act = op.p[2];
                y.resize(oc, 1, 1);
                // 向量-矩阵乘（N = 1）：直接走轻量行点积避免打包 B 面板开销。
                const Weight& wt = m.weights[static_cast<size_t>(op.w0)];
                const float* __restrict xd = x.data.data();
                float* __restrict yd = y.data.data();
                for (int o = 0; o < oc; ++o) {
                    const float* __restrict wr = wt.data.data() + static_cast<size_t>(o) * ic;
                    float s = bias != nullptr ? bias[o] : 0.0f;
                    for (int k = 0; k < ic; ++k) s += wr[k] * xd[k];
                    if (act == kActRelu) s = s > 0.0f ? s : 0.0f;
                    else if (act == kActRelu6) s = s <= 0.0f ? 0.0f : (s >= 6.0f ? 6.0f : s);
                    yd[o] = s;
                }
                break;
            }
            case kOpAdd: {
                const TensorBuf& b = ws.slots[static_cast<size_t>(op.in1)];
                y.resize(x.c, x.h, x.w);
                const size_t n = x.data.size();
                const float* __restrict xa = x.data.data();
                const float* __restrict xb = b.data.data();
                float* __restrict yd = y.data.data();
                for (size_t i = 0; i < n; ++i) yd[i] = xa[i] + xb[i];
                break;
            }
            case kOpGlobalAvgPool: {
                y.resize(x.c, 1, 1);
                const int hw = x.h * x.w;
                const float inv = hw > 0 ? 1.0f / static_cast<float>(hw) : 0.0f;
                for (int c = 0; c < x.c; ++c) {
                    const float* __restrict xc = x.data.data() + static_cast<size_t>(c) * hw;
                    float s = 0.0f;
                    for (int i = 0; i < hw; ++i) s += xc[i];
                    y.data[static_cast<size_t>(c)] = s * inv;
                }
                break;
            }
            case kOpReduceMeanW: {
                // x: [C, 1, W] (after Squeeze H=1) -> y: [C, 1, 1]
                const int W = x.w;
                const float inv = W > 0 ? 1.0f / static_cast<float>(W) : 0.0f;
                y.resize(x.c, 1, 1);
                for (int c = 0; c < x.c; ++c) {
                    const float* __restrict xc = x.data.data() + static_cast<size_t>(c) * W;
                    float s = 0.0f;
                    for (int w = 0; w < W; ++w) s += xc[w];
                    y.data[static_cast<size_t>(c)] = s * inv;
                }
                break;
            }
            case kOpSoftmax1d: {
                const size_t n = x.data.size();
                y.resize(x.c, x.h, x.w);
                float mx = x.data[0];
                for (size_t i = 1; i < n; ++i) mx = std::max(mx, x.data[i]);
                float sum = 0.0f;
                for (size_t i = 0; i < n; ++i) {
                    const float e = std::exp(x.data[i] - mx);
                    y.data[i] = e;
                    sum += e;
                }
                const float inv = sum > 0.0f ? 1.0f / sum : 0.0f;
                for (size_t i = 0; i < n; ++i) y.data[i] *= inv;
                break;
            }
            case kOpAttnSumH: {
                // x: [C, H, W], attn: [H] -> y: [C, 1, W]
                const TensorBuf& attn = ws.slots[static_cast<size_t>(op.in1)];
                const int C = x.c, H = x.h, W = x.w;
                y.resize(C, 1, W);
                for (int c = 0; c < C; ++c) {
                    float* __restrict yc = y.data.data() + static_cast<size_t>(c) * W;
                    const float a0 = attn.data[0];
                    const float* __restrict x0 = x.data.data() + (static_cast<size_t>(c) * H) * W;
                    for (int w = 0; w < W; ++w) yc[w] = x0[w] * a0;
                    for (int h = 1; h < H; ++h) {
                        const float ah = attn.data[static_cast<size_t>(h)];
                        const float* __restrict xh = x.data.data() + (static_cast<size_t>(c) * H + h) * W;
                        for (int w = 0; w < W; ++w) yc[w] += xh[w] * ah;
                    }
                }
                break;
            }
            case kOpConcatC: {
                const TensorBuf& b = ws.slots[static_cast<size_t>(op.in1)];
                y.resize(x.c + b.c, x.h, x.w);
                std::memcpy(y.data.data(), x.data.data(), x.data.size() * sizeof(float));
                std::memcpy(y.data.data() + x.data.size(), b.data.data(), b.data.size() * sizeof(float));
                break;
            }
            case kOpMatMulLast: {
                // x: [C, 1, K], W: [K, N] -> y: [C, 1, N]
                const Weight& wt = m.weights[static_cast<size_t>(op.w0)];
                const int K = op.p[0], N = op.p[1];
                const int C = x.c;
                y.resize(C, 1, N);
                for (int c = 0; c < C; ++c) {
                    const float* __restrict xc = x.data.data() + static_cast<size_t>(c) * K;
                    float* __restrict yc = y.data.data() + static_cast<size_t>(c) * N;
                    for (int n = 0; n < N; ++n) {
                        float s = 0.0f;
                        for (int k = 0; k < K; ++k) s += xc[k] * wt.data[static_cast<size_t>(k) * N + n];
                        yc[n] = s;
                    }
                }
                break;
            }
            case kOpRepeatW: {
                // x: [C, 1, 1] -> y: [C, 1, W]
                const int W = op.p[0];
                y.resize(x.c, 1, W);
                for (int c = 0; c < x.c; ++c) {
                    const float v = x.data[static_cast<size_t>(c)];
                    float* yc = y.data.data() + static_cast<size_t>(c) * W;
                    for (int w = 0; w < W; ++w) yc[w] = v;
                }
                break;
            }
            case kOpTransposeWC: {
                // x: [C, 1, W] -> y: [W, 1, C]
                const int C = x.c, W = x.w;
                y.resize(W, 1, C);
                for (int w = 0; w < W; ++w) {
                    for (int c = 0; c < C; ++c) {
                        y.data[static_cast<size_t>(w) * C + c] = x.data[static_cast<size_t>(c) * W + w];
                    }
                }
                break;
            }
            case kOpL2Norm: {
                const size_t n = x.data.size();
                y.resize(x.c, x.h, x.w);
                double sq = 0.0;
                for (size_t i = 0; i < n; ++i) sq += static_cast<double>(x.data[i]) * x.data[i];
                const float norm = static_cast<float>(std::max(std::sqrt(sq), 1e-12));
                const float inv = 1.0f / norm;
                for (size_t i = 0; i < n; ++i) y.data[i] = x.data[i] * inv;
                break;
            }
            default:
                return fail("unknown NTM1 op");
        }
    }
    return true;
}

const TensorBuf& Net::Output(const Workspace& ws, int outIdx) const {
    return ws.slots[static_cast<size_t>(impl_->outputSlots[outIdx])];
}

}  // namespace nt::neural
