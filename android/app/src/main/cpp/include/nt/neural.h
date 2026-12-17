// nt/neural.h — Android 原生 C++ 轻量化 AI 推理引擎（M0 场景门控 + M1 192x64 豆数 + M3 校准头像）。
//
// 零第三方运行时依赖：直接加载 APK assets/neural/*.ntm（FP16 权重静态折叠格式），
// 加载时预打包 GEMM 权重面板（ARM64 NEON 8x12 FMLA / x86_64 AVX 6x16），推理热路径零堆分配，
// 左右两侧 M1/M3 通过 nt::ParallelInvoke 并行执行，默认开启且支持实时切换回纯代码模式并释放内存。
#pragma once

#include <atomic>
#include <cstdint>
#include <functional>
#include <memory>
#include <mutex>
#include <string>
#include <vector>

#include "nt/engine.h"
#include "nt/image.h"
#include "nt/result.h"
#include "nt/time.h"

namespace nt::neural {

constexpr int kSceneWidth = 160;
constexpr int kSceneHeight = 96;
constexpr int kBeadWidth = 192;
constexpr int kBeadHeight = 64;
constexpr int kAvatarSize = 64;

enum ActType : int32_t {
    kActNone = 0,
    kActRelu = 1,
    kActRelu6 = 2,
};

// 高性能预打包矩阵乘与融合深度卷积（实现在 src/neural/gemm_fast.cpp；仅该文件允许 arm64 FMLA）。
int GemmPackMR();
void PackMatrixA(int M, int K, const float* A, int lda, std::vector<float>& apack);
void GemmPrepacked(int M, int N, int K, const float* apack, const float* B, int ldb, float* C, int ldc,
                   const float* rowBias, int32_t act, std::vector<float>& bpackScratch);
void DepthwiseConvFused(const float* x, const float* w, const float* bias, float* y, int C, int H, int W, int kh,
                        int kw, int sy, int sx, int pt, int pl, int OH, int OW, int32_t act);

struct TensorBuf {
    int c = 0, h = 0, w = 0;
    std::vector<float> data;
    void resize(int nc, int nh, int nw) {
        c = nc;
        h = nh;
        w = nw;
        data.resize(static_cast<size_t>(nc) * static_cast<size_t>(nh) * static_cast<size_t>(nw));
    }
};

// 每个推理线程独享一个 Workspace，跨帧复用全部中间张量与 im2col/bpack 缓冲，零每帧堆分配。
struct Workspace {
    std::vector<TensorBuf> slots;
    std::vector<float> col;
    std::vector<float> bpack;
};

struct NetImpl;

class Net {
public:
    Net();
    ~Net();
    Net(const Net&) = delete;
    Net& operator=(const Net&) = delete;

    // 从内存解析 NTM1 文件，解码 FP16 权重并预打包所有标准 Conv/Gemm 权重。
    bool Load(const uint8_t* data, size_t size, std::string* err);
    bool Loaded() const { return impl_ != nullptr; }
    int InC() const;
    int InH() const;
    int InW() const;
    int NumOutputs() const;

    // input 长度为 InC*InH*InW（NCHW float32 [0,1]）；输出直接留在 ws.slots[OutputSlot(k)]。
    bool Run(const float* input, Workspace& ws, std::string* err) const;
    const TensorBuf& Output(const Workspace& ws, int outIdx) const;

private:
    std::unique_ptr<NetImpl> impl_;
};

struct ScenePrediction {
    int classId = 0;
    float prob = 0.0f;
    float fightProb = 0.0f;
    bool isFight = false;
};

struct BeadPrediction {
    int slots[6] = {2, 2, 2, 2, 2, 2};  // 0=dark, 1=lit, 2=absent, 3=unknown
    float slotProbs[6] = {};
    int energyOffset = 0;  // 0, 9, or 13
    int litCount = -1;
    int activeSlots = 0;
    bool safe = false;
    float minSlotProb = 0.0f;
};

struct AvatarEntry {
    int cls = 0;
    std::string id;
    std::string name;
};

struct AvatarMatch {
    bool matched = false;
    AvatarEntry entry;
    float top1Score = 0.0f;
    float top2Score = 0.0f;
    float margin = 0.0f;
};

class AvatarGallery {
public:
    bool Load(const uint8_t* metaJson, size_t metaSize, const uint8_t* binFp16, size_t binSize, std::string* err);
    bool Loaded() const { return !entries_.empty() && dim_ > 0; }
    int Dim() const { return dim_; }
    size_t Count() const { return entries_.size(); }
    AvatarMatch Match(const float* emb, int embLen, float minScore, float minMargin) const;

private:
    int dim_ = 128;
    std::vector<AvatarEntry> entries_;
    std::vector<float> vecs_;  // count * dim, L2-normalized
};

// 固定点双线性裁剪（直接从零拷贝 nt::RGBA 写到 NCHW float32 [0,1]，可选水平翻转）。
void CropRGBAToNCHW(const RGBA& img, const Rect& rect, int outW, int outH, bool flipH, float* dst);

ScenePrediction DecodeSceneLogits(const float* logits, int n);
BeadPrediction DecodeBeadLogits(const float* slotLogits, const float* offsetLogits, float minSlotProb);

// 资产加载回调：给定相对路径（如 "m1_beads.ntm"），把字节读入 out。
using AssetLoaderFn = std::function<bool(const char* name, std::vector<uint8_t>& out, std::string* err)>;

void SetAssetLoader(AssetLoaderFn loader);
bool HasAssetLoader();

struct AIStatus {
    bool enabled = true;
    bool loaded = false;
    bool hasM0 = false;
    bool hasM1 = false;
    bool hasM3 = false;
    double m0Ms = 0.0;
    double m1Ms = 0.0;
    double m3Ms = 0.0;
    uint64_t modalGated = 0;
    std::string lastError;
};

// 生产级 AI 引擎装饰器（包在 Gated / hudtext 之外；与 Go internal/neural/engine.go 语义对齐）。
class Engine final : public engine::Engine {
public:
    Engine(std::shared_ptr<engine::Engine> inner, bool aiEnabled);
    ~Engine() override;

    engine::Result AnalyzeAt(const RGBA* img, TimeNs at) override;
    bool NeedsAnalysis(TimeNs at) override;

    void SetEnabled(bool on);
    bool Enabled() const;
    void SetActiveCallback(std::function<void(bool)> cb);
    void ReleaseModels();
    bool ReloadModels();
    AIStatus Status() const;

private:
    bool ensureLoadedLocked();
    void resetFightCacheLocked();
    void notifyActive(bool active);

    std::shared_ptr<engine::Engine> inner_;
    std::atomic<bool> enabled_{true};
    std::atomic<bool> dirty_{false};
    std::function<void(bool)> activeCallback_;
    std::atomic<bool> lastNotifiedActive_{false};

    mutable std::mutex statusMu_;
    AIStatus status_;

    // 单分析线程独占（jni.cpp g_analysisMu 保证）
    bool loadAttempted_ = false;
    bool modelsLoaded_ = false;
    Net m0_;
    Net m1_;
    Net m3_;
    AvatarGallery gallery_;

    Workspace wsM0_;
    Workspace wsM1L_;
    Workspace wsM1R_;
    Workspace wsM3L_;
    Workspace wsM3R_;
    std::vector<float> bufM0_;
    std::vector<float> bufM1L_;
    std::vector<float> bufM1R_;
    std::vector<float> bufM3L_;
    std::vector<float> bufM3R_;

    std::string lastProfile_;
    TimeNs lastM0At_ = 0;
    bool lastModalGated_ = false;
    TimeNs lastM3At_ = 0;
    std::string cachedLeftNinja_;
    std::string cachedRightNinja_;
};

}  // namespace nt::neural
