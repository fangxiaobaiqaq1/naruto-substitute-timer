// nt/neural 生产级 Android AI 引擎实现（与 Go internal/neural/{engine,roi,decode,gallery}.go 逐项对齐）。
#include "nt/neural.h"

#include <algorithm>
#include <array>
#include <cmath>
#include <cstring>

#include "nt/detect.h"
#include "nt/json.h"
#include "nt/parallel.h"

namespace nt::neural {

namespace {

constexpr float kDefaultM0MinFightProb = 0.55f;
constexpr float kDefaultM1MinProb = 0.72f;
constexpr float kDefaultM3MinScore = 0.76f;
constexpr float kDefaultM3MinMargin = 0.12f;

constexpr DurationNs kM0IntervalNs = 120LL * 1000000LL;        // 120ms 稳态场景巡检
constexpr DurationNs kM3InitialIntervalNs = 750LL * 1000000LL; // 未确认头像时 750ms 刷新
constexpr DurationNs kM3SettledIntervalNs = 2000LL * 1000000LL; // 双侧确认后 2s 复核

std::mutex& loaderMu() {
    static auto* m = new std::mutex;
    return *m;
}

AssetLoaderFn& globalLoader() {
    static auto* fn = new AssetLoaderFn;
    return *fn;
}

float fp16ToFp32Local(uint16_t h) {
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

Rect clampRect(const Rect& r, const Rect& bounds) {
    Rect out = r.Intersect(bounds);
    if (out.Dx() < 2 || out.Dy() < 2) return Rect{};
    return out;
}

Rect padRectAsym(const Rect& r, const Rect& bounds, double padL, double padT, double padR, double padB) {
    if (r.Empty()) return Rect{};
    const double rw = static_cast<double>(r.Dx());
    const double rh = static_cast<double>(r.Dy());
    return clampRect(
        MakeRect(r.Min.X - static_cast<int>(std::round(rw * padL)),
                 r.Min.Y - static_cast<int>(std::round(rh * padT)),
                 r.Max.X + static_cast<int>(std::round(rw * padR)),
                 r.Max.Y + static_cast<int>(std::round(rh * padB))),
        bounds);
}

Rect normRectToPxPaddedAsym(const config::NormalizedRect& nr, const Rect& bounds, double padL, double padT,
                            double padR, double padB) {
    if (nr.Width <= 0 || nr.Height <= 0) return Rect{};
    const double w = static_cast<double>(bounds.Dx());
    const double h = static_cast<double>(bounds.Dy());
    Rect raw = MakeRect(bounds.Min.X + static_cast<int>(std::round(nr.X * w)),
                        bounds.Min.Y + static_cast<int>(std::round(nr.Y * h)),
                        bounds.Min.X + static_cast<int>(std::round((nr.X + nr.Width) * w)),
                        bounds.Min.Y + static_cast<int>(std::round((nr.Y + nr.Height) * h)));
    return padRectAsym(raw, bounds, padL, padT, padR, padB);
}

struct FrameROIs {
    Rect leftBead;
    Rect rightBead;
    Rect leftAvatar;
    Rect rightAvatar;
};

FrameROIs resolveFrameROIs(const RGBA& img, const std::array<engine::SideGeometry, 2>& geom) {
    const Rect b = img.Bounds();
    const int w = b.Dx(), h = b.Dy();
    FrameROIs out;
    if (w <= 0 || h <= 0) return out;

    out.leftBead = normRectToPxPaddedAsym(geom[0].BeadBox, b, 0.15, 0.25, 0.65, 1.05);
    out.rightBead = normRectToPxPaddedAsym(geom[1].BeadBox, b, 0.65, 0.25, 0.15, 1.05);

    out.leftAvatar = normRectToPxPaddedAsym(geom[0].AvatarBox, b, 0.05, 0.05, 0.05, 0.05);
    if (out.leftAvatar.Empty()) out.leftAvatar = padRectAsym(geom[0].AvatarROI, b, 0.05, 0.05, 0.05, 0.05);
    out.rightAvatar = normRectToPxPaddedAsym(geom[1].AvatarBox, b, 0.05, 0.05, 0.05, 0.05);
    if (out.rightAvatar.Empty()) out.rightAvatar = padRectAsym(geom[1].AvatarROI, b, 0.05, 0.05, 0.05, 0.05);

    if (out.leftBead.Empty() || out.rightBead.Empty() || out.leftAvatar.Empty() || out.rightAvatar.Empty()) {
        detect::ContentArea ca = detect::ComputeContentArea(w, h, detect::ModeAuto);
        ca.X += b.Min.X;
        ca.Y += b.Min.Y;
        if (out.leftBead.Empty()) {
            Point p0 = ca.MapHUDPixel(128, 82, false, detect::HUDReferenceWidth, detect::HUDReferenceHeight);
            Point p1 = ca.MapHUDPixel(308, 140, false, detect::HUDReferenceWidth, detect::HUDReferenceHeight);
            out.leftBead = clampRect(MakeRect(p0.X, p0.Y, p1.X, p1.Y), b);
        }
        if (out.rightBead.Empty()) {
            Point p0 = ca.MapHUDPixel(1292, 82, true, detect::HUDReferenceWidth, detect::HUDReferenceHeight);
            Point p1 = ca.MapHUDPixel(1472, 140, true, detect::HUDReferenceWidth, detect::HUDReferenceHeight);
            out.rightBead = clampRect(MakeRect(p0.X, p0.Y, p1.X, p1.Y), b);
        }
        if (out.leftAvatar.Empty()) {
            Point p0 = ca.MapHUDPixel(44, 24, false, detect::HUDReferenceWidth, detect::HUDReferenceHeight);
            Point p1 = ca.MapHUDPixel(132, 112, false, detect::HUDReferenceWidth, detect::HUDReferenceHeight);
            out.leftAvatar = clampRect(MakeRect(p0.X, p0.Y, p1.X, p1.Y), b);
        }
        if (out.rightAvatar.Empty()) {
            Point p0 = ca.MapHUDPixel(1468, 24, true, detect::HUDReferenceWidth, detect::HUDReferenceHeight);
            Point p1 = ca.MapHUDPixel(1556, 112, true, detect::HUDReferenceWidth, detect::HUDReferenceHeight);
            out.rightAvatar = clampRect(MakeRect(p0.X, p0.Y, p1.X, p1.Y), b);
        }
    }
    return out;
}

constexpr double kSlotXNorm[6] = {29.0 / 192.0, 56.0 / 192.0, 83.0 / 192.0,
                                  109.0 / 192.0, 136.0 / 192.0, 163.0 / 192.0};

double offsetYNorm(int offsetPx) {
    if (offsetPx == 9) return 36.0 / 64.0;
    if (offsetPx == 13) return 40.0 / 64.0;
    return 21.0 / 64.0;
}

int fallbackSlots(int n) { return n == 6 ? 6 : 4; }

std::pair<int, std::vector<engine::BeadInfo>> beadPredToInfos(const BeadPrediction& pred, const Rect& rect, bool left,
                                                              int fallback) {
    const char prefix = left ? 'L' : 'R';
    const bool valid = pred.safe && (pred.activeSlots == 4 || pred.activeSlots == 6);
    const int slots = valid ? pred.activeSlots : fallbackSlots(fallback);
    const double rw = static_cast<double>(rect.Dx());
    const double rh = static_cast<double>(rect.Dy());
    const int y = rect.Min.Y + static_cast<int>(std::round(offsetYNorm(pred.energyOffset) * rh));
    const bool allGold = valid && slots == 4 && pred.litCount == 4;

    std::vector<engine::BeadInfo> out;
    out.reserve(static_cast<size_t>(slots));
    for (int k = 0; k < slots; ++k) {
        const int x = left ? (rect.Min.X + static_cast<int>(std::round(kSlotXNorm[k] * rw)))
                           : (rect.Max.X - static_cast<int>(std::round(kSlotXNorm[k] * rw)));
        engine::BeadInfo b;
        b.X = x;
        b.Y = y;
        b.Label = std::string(1, prefix) + std::to_string(k + 1);
        b.Conf = static_cast<double>(pred.slotProbs[k]);
        if (!valid) {
            b.Unknown = true;
        } else if (pred.slots[k] == 1) {
            b.Lit = true;
            b.Gold = allGold;
        } else if (pred.slots[k] == 0) {
            b.Lit = false;
        } else {
            b.Unknown = true;
        }
        out.push_back(std::move(b));
    }
    return {slots, std::move(out)};
}

std::pair<int, float> argmaxSoftmax(const float* logits, int n) {
    if (n <= 0) return {0, 0.0f};
    int best = 0;
    float mx = logits[0];
    for (int i = 1; i < n; ++i) {
        if (logits[i] > mx) {
            mx = logits[i];
            best = i;
        }
    }
    double sum = 0.0;
    for (int i = 0; i < n; ++i) sum += std::exp(static_cast<double>(logits[i] - mx));
    return {best, sum > 0.0 ? static_cast<float>(1.0 / sum) : 0.0f};
}

}  // namespace

void SetAssetLoader(AssetLoaderFn loader) {
    std::lock_guard<std::mutex> lock(loaderMu());
    globalLoader() = std::move(loader);
}

bool HasAssetLoader() {
    std::lock_guard<std::mutex> lock(loaderMu());
    return static_cast<bool>(globalLoader());
}

void CropRGBAToNCHW(const RGBA& img, const Rect& rect, int outW, int outH, bool flipH, float* dst) {
    const int plane = outW * outH;
    if (plane <= 0 || img.Pix == nullptr) return;
    const Rect b = img.Bounds();
    const Rect r = rect.Intersect(b);
    if (r.Empty()) {
        std::memset(dst, 0, sizeof(float) * static_cast<size_t>(3 * plane));
        return;
    }
    const int srcW = r.Dx(), srcH = r.Dy();
    const int minX = r.Min.X - b.Min.X;
    const int minY = r.Min.Y - b.Min.Y;
    const int maxX = minX + srcW - 1;
    const int maxY = minY + srcH - 1;
    const int stride = img.Stride;
    const uint8_t* pix = img.Pix;

    int x0Arr[256], x1Arr[256], wxArr[256];
    std::vector<int> x0Vec, x1Vec, wxVec;
    int* x0p = x0Arr;
    int* x1p = x1Arr;
    int* wxp = wxArr;
    if (outW > 256) {
        x0Vec.resize(outW);
        x1Vec.resize(outW);
        wxVec.resize(outW);
        x0p = x0Vec.data();
        x1p = x1Vec.data();
        wxp = wxVec.data();
    }

    const double scaleX = static_cast<double>(srcW) / static_cast<double>(outW);
    const double scaleY = static_cast<double>(srcH) / static_cast<double>(outH);
    for (int dx = 0; dx < outW; ++dx) {
        const int ox = flipH ? (outW - 1 - dx) : dx;
        double fx = (static_cast<double>(ox) + 0.5) * scaleX - 0.5;
        if (fx < 0.0) fx = 0.0;
        else if (fx > static_cast<double>(srcW - 1)) fx = static_cast<double>(srcW - 1);
        const int ix = static_cast<int>(fx);
        const int wx = static_cast<int>((fx - static_cast<double>(ix)) * 256.0);
        const int ix0 = minX + ix;
        const int ix1 = std::min(ix0 + 1, maxX);
        x0p[dx] = ix0 * 4;
        x1p[dx] = ix1 * 4;
        wxp[dx] = wx;
    }

    float* __restrict rPlane = dst;
    float* __restrict gPlane = dst + plane;
    float* __restrict bPlane = dst + 2 * plane;
    constexpr float kInv = 1.0f / (65536.0f * 255.0f);

    int idx = 0;
    for (int dy = 0; dy < outH; ++dy) {
        double fy = (static_cast<double>(dy) + 0.5) * scaleY - 0.5;
        if (fy < 0.0) fy = 0.0;
        else if (fy > static_cast<double>(srcH - 1)) fy = static_cast<double>(srcH - 1);
        const int iy = static_cast<int>(fy);
        const int wy = static_cast<int>((fy - static_cast<double>(iy)) * 256.0);
        const int iwy = 256 - wy;
        const int iy0 = minY + iy;
        const int iy1 = std::min(iy0 + 1, maxY);
        const uint8_t* row0 = pix + static_cast<ptrdiff_t>(iy0) * stride;
        const uint8_t* row1 = pix + static_cast<ptrdiff_t>(iy1) * stride;

        for (int dx = 0; dx < outW; ++dx) {
            const int o0 = x0p[dx], o1 = x1p[dx];
            const int wx = wxp[dx], iwx = 256 - wx;
            const int w00 = iwx * iwy;
            const int w10 = wx * iwy;
            const int w01 = iwx * wy;
            const int w11 = wx * wy;
            const uint8_t* p00 = row0 + o0;
            const uint8_t* p10 = row0 + o1;
            const uint8_t* p01 = row1 + o0;
            const uint8_t* p11 = row1 + o1;
            rPlane[idx] = static_cast<float>(w00 * p00[0] + w10 * p10[0] + w01 * p01[0] + w11 * p11[0]) * kInv;
            gPlane[idx] = static_cast<float>(w00 * p00[1] + w10 * p10[1] + w01 * p01[1] + w11 * p11[1]) * kInv;
            bPlane[idx] = static_cast<float>(w00 * p00[2] + w10 * p10[2] + w01 * p01[2] + w11 * p11[2]) * kInv;
            ++idx;
        }
    }
}

ScenePrediction DecodeSceneLogits(const float* logits, int n) {
    ScenePrediction p;
    if (logits == nullptr || n <= 0) return p;
    float mx = logits[0];
    int best = 0;
    for (int i = 1; i < n; ++i) {
        if (logits[i] > mx) {
            mx = logits[i];
            best = i;
        }
    }
    double sum = 0.0;
    double probs[16] = {};
    const int lim = std::min(n, 16);
    for (int i = 0; i < lim; ++i) {
        probs[i] = std::exp(static_cast<double>(logits[i] - mx));
        sum += probs[i];
    }
    if (sum > 0.0) {
        for (int i = 0; i < lim; ++i) probs[i] /= sum;
    }
    p.classId = best;
    p.prob = best < lim ? static_cast<float>(probs[best]) : 0.0f;
    // Class 0 = fight_duel, Class 1 = fight_training
    p.fightProb = static_cast<float>((lim > 0 ? probs[0] : 0.0) + (lim > 1 ? probs[1] : 0.0));
    p.isFight = (best == 0 || best == 1);
    return p;
}

BeadPrediction DecodeBeadLogits(const float* slotLogits, const float* offsetLogits, float minSlotProb) {
    BeadPrediction pred;
    if (minSlotProb <= 0.0f) minSlotProb = kDefaultM1MinProb;
    if (offsetLogits != nullptr) {
        const auto [offCls, _] = argmaxSoftmax(offsetLogits, 3);
        pred.energyOffset = (offCls == 1) ? 9 : (offCls == 2 ? 13 : 0);
    }
    float minProb = 1.0f;
    int active = 0, lit = 0;
    bool hasUnknown = false;
    for (int s = 0; s < 6; ++s) {
        const auto [cls, prob] = argmaxSoftmax(slotLogits + s * 4, 4);
        pred.slots[s] = cls;
        pred.slotProbs[s] = prob;
        if (prob < minProb) minProb = prob;
        if (cls == 3) hasUnknown = true;
        else if (cls != 2) {
            ++active;
            if (cls == 1) ++lit;
        }
    }
    pred.minSlotProb = minProb;
    pred.activeSlots = active;
    if (hasUnknown || minProb < minSlotProb || (active != 4 && active != 6)) {
        pred.safe = false;
        pred.litCount = -1;
    } else {
        pred.safe = true;
        pred.litCount = lit;
    }
    return pred;
}

bool AvatarGallery::Load(const uint8_t* metaJson, size_t metaSize, const uint8_t* binFp16, size_t binSize,
                         std::string* err) {
    auto fail = [&](const std::string& msg) {
        if (err) *err = msg;
        entries_.clear();
        vecs_.clear();
        return false;
    };
    if (metaJson == nullptr || metaSize == 0 || binFp16 == nullptr || binSize == 0) {
        return fail("empty gallery inputs");
    }
    nt::json j = nt::json::parse(metaJson, metaJson + metaSize, nullptr, false);
    if (j.is_discarded() || !j.is_object()) return fail("invalid gallery json");
    dim_ = JsonInt(j, "dim", 128);
    if (dim_ <= 0 || dim_ > 256 || !j.contains("classes") || !j["classes"].is_array()) {
        return fail("bad gallery metadata");
    }
    const auto& arr = j["classes"];
    entries_.clear();
    entries_.reserve(arr.size());
    for (const auto& item : arr) {
        AvatarEntry e;
        e.cls = JsonInt(item, "cls", static_cast<int>(entries_.size()));
        e.id = JsonString(item, "id", "");
        e.name = JsonString(item, "name", "");
        entries_.push_back(std::move(e));
    }
    const size_t needElems = entries_.size() * static_cast<size_t>(dim_);
    if (binSize == needElems * 2) {
        vecs_.resize(needElems);
        for (size_t i = 0; i < needElems; ++i) {
            uint16_t h16 = 0;
            std::memcpy(&h16, binFp16 + i * 2, 2);
            vecs_[i] = fp16ToFp32Local(h16);
        }
    } else if (binSize == needElems * 4) {
        vecs_.resize(needElems);
        std::memcpy(vecs_.data(), binFp16, binSize);
    } else {
        return fail("gallery binary size mismatch");
    }
    // L2 normalize each gallery row once
    for (size_t i = 0; i < entries_.size(); ++i) {
        float* row = vecs_.data() + i * static_cast<size_t>(dim_);
        double sq = 0.0;
        for (int k = 0; k < dim_; ++k) sq += static_cast<double>(row[k]) * row[k];
        if (sq > 1e-12) {
            const float inv = static_cast<float>(1.0 / std::sqrt(sq));
            for (int k = 0; k < dim_; ++k) row[k] *= inv;
        }
    }
    return true;
}

AvatarMatch AvatarGallery::Match(const float* emb, int embLen, float minScore, float minMargin) const {
    AvatarMatch out;
    if (emb == nullptr || embLen != dim_ || entries_.empty()) return out;
    float normEmb[256];
    double sq = 0.0;
    for (int k = 0; k < dim_; ++k) sq += static_cast<double>(emb[k]) * emb[k];
    if (sq < 1e-12) return out;
    const float inv = static_cast<float>(1.0 / std::sqrt(sq));
    for (int k = 0; k < dim_; ++k) normEmb[k] = emb[k] * inv;

    int bestIdx = -1;
    float top1 = -2.0f, top2 = -2.0f;
    for (size_t i = 0; i < entries_.size(); ++i) {
        const float* row = vecs_.data() + i * static_cast<size_t>(dim_);
        float dot = 0.0f;
        for (int k = 0; k < dim_; ++k) dot += normEmb[k] * row[k];
        if (dot > top1) {
            top2 = top1;
            top1 = dot;
            bestIdx = static_cast<int>(i);
        } else if (dot > top2) {
            top2 = dot;
        }
    }
    if (bestIdx < 0) return out;
    out.entry = entries_[static_cast<size_t>(bestIdx)];
    out.top1Score = top1;
    out.top2Score = top2;
    out.margin = top1 - top2;
    out.matched = (top1 >= minScore && out.margin >= minMargin);
    return out;
}

Engine::Engine(std::shared_ptr<engine::Engine> inner, bool aiEnabled)
    : inner_(std::move(inner)), enabled_(aiEnabled) {
    status_.enabled = aiEnabled;
}

Engine::~Engine() = default;

void Engine::SetActiveCallback(std::function<void(bool)> cb) {
    activeCallback_ = std::move(cb);
    if (activeCallback_) {
        const bool active = enabled_.load(std::memory_order_acquire) && modelsLoaded_;
        lastNotifiedActive_.store(active, std::memory_order_relaxed);
        activeCallback_(active);
    }
}

void Engine::notifyActive(bool active) {
    if (lastNotifiedActive_.exchange(active, std::memory_order_acq_rel) != active && activeCallback_) {
        activeCallback_(active);
    }
}

void Engine::SetEnabled(bool on) {
    const bool prev = enabled_.exchange(on, std::memory_order_acq_rel);
    if (prev != on) {
        dirty_.store(true, std::memory_order_release);
        if (!on) notifyActive(false);
        std::lock_guard<std::mutex> lock(statusMu_);
        status_.enabled = on;
        if (!on) status_.lastError.clear();
    }
}

bool Engine::Enabled() const { return enabled_.load(std::memory_order_acquire); }

void Engine::ReleaseModels() {
    notifyActive(false);
    m0_.Load(nullptr, 0, nullptr);
    m1_.Load(nullptr, 0, nullptr);
    m3_.Load(nullptr, 0, nullptr);
    gallery_ = AvatarGallery{};
    wsM0_ = Workspace{};
    wsM1L_ = Workspace{};
    wsM1R_ = Workspace{};
    wsM3L_ = Workspace{};
    wsM3R_ = Workspace{};
    bufM0_.clear();
    bufM0_.shrink_to_fit();
    bufM1L_.clear();
    bufM1L_.shrink_to_fit();
    bufM1R_.clear();
    bufM1R_.shrink_to_fit();
    bufM3L_.clear();
    bufM3L_.shrink_to_fit();
    bufM3R_.clear();
    bufM3R_.shrink_to_fit();
    loadAttempted_ = false;
    modelsLoaded_ = false;
    resetFightCacheLocked();
    std::lock_guard<std::mutex> lock(statusMu_);
    status_.loaded = false;
    status_.hasM0 = false;
    status_.hasM1 = false;
    status_.hasM3 = false;
}

bool Engine::ReloadModels() {
    ReleaseModels();
    dirty_.store(true, std::memory_order_release);
    if (!enabled_.load(std::memory_order_acquire)) {
        return true;
    }
    const bool ok = ensureLoadedLocked() && m0_.Loaded() && m1_.Loaded() && m3_.Loaded() && gallery_.Loaded();
    if (!ok) {
        ReleaseModels();
    } else {
        notifyActive(true);
    }
    return ok;
}

AIStatus Engine::Status() const {
    std::lock_guard<std::mutex> lock(statusMu_);
    return status_;
}

bool Engine::NeedsAnalysis(TimeNs at) {
    if (dirty_.load(std::memory_order_acquire)) return true;
    return inner_ != nullptr && inner_->NeedsAnalysis(at);
}

void Engine::resetFightCacheLocked() {
    lastM0At_ = 0;
    lastModalGated_ = false;
    lastM3At_ = 0;
    cachedLeftNinja_.clear();
    cachedRightNinja_.clear();
}

bool Engine::ensureLoadedLocked() {
    if (modelsLoaded_) return true;
    if (loadAttempted_) return false;
    loadAttempted_ = true;

    AssetLoaderFn loader;
    {
        std::lock_guard<std::mutex> lock(loaderMu());
        loader = globalLoader();
    }
    if (!loader) {
        std::lock_guard<std::mutex> lock(statusMu_);
        status_.lastError = "AI asset loader not registered";
        return false;
    }

    std::vector<uint8_t> bytes, binBytes;
    std::string err, errs;
    if (loader("m0_scene.ntm", bytes, &err)) {
        if (!m0_.Load(bytes.data(), bytes.size(), &err)) errs += "M0:" + err + " ";
    }
    bytes.clear();
    if (loader("m1_beads.ntm", bytes, &err)) {
        if (!m1_.Load(bytes.data(), bytes.size(), &err)) errs += "M1:" + err + " ";
    }
    bytes.clear();
    if (loader("m3_avatar.ntm", bytes, &err)) {
        if (!m3_.Load(bytes.data(), bytes.size(), &err)) errs += "M3:" + err + " ";
    }
    bytes.clear();
    if (m3_.Loaded() && loader("avatar_gallery_128d.json", bytes, &err) &&
        loader("avatar_gallery_128d_fp16.bin", binBytes, &err)) {
        if (!gallery_.Load(bytes.data(), bytes.size(), binBytes.data(), binBytes.size(), &err)) {
            errs += "Gal:" + err + " ";
        }
    }

    modelsLoaded_ = m0_.Loaded() || m1_.Loaded() || (m3_.Loaded() && gallery_.Loaded());
    if (modelsLoaded_) {
        bufM0_.resize(3 * kSceneWidth * kSceneHeight);
        bufM1L_.resize(3 * kBeadWidth * kBeadHeight);
        bufM1R_.resize(3 * kBeadWidth * kBeadHeight);
        bufM3L_.resize(3 * kAvatarSize * kAvatarSize);
        bufM3R_.resize(3 * kAvatarSize * kAvatarSize);
    }
    {
        std::lock_guard<std::mutex> lock(statusMu_);
        status_.loaded = modelsLoaded_;
        status_.hasM0 = m0_.Loaded();
        status_.hasM1 = m1_.Loaded();
        status_.hasM3 = m3_.Loaded() && gallery_.Loaded();
        status_.lastError = errs;
    }
    if (modelsLoaded_ && enabled_.load(std::memory_order_acquire)) {
        notifyActive(true);
    }
    return modelsLoaded_;
}

engine::Result Engine::AnalyzeAt(const RGBA* img, TimeNs at) {
    dirty_.store(false, std::memory_order_release);
    if (at == 0) at = NowNs();

    const bool on = enabled_.load(std::memory_order_acquire);
    if (!on && modelsLoaded_) {
        ReleaseModels();
    }

    engine::Result res = inner_ != nullptr ? inner_->AnalyzeAt(img, at) : engine::Result{};
    if (!on || img == nullptr) {
        return res;
    }
    bool continuityRescue = false;
    if (!res.Fighting || res.Uncertain) {
        const bool canRescue =
            res.Scene == "fight" && (res.LayoutProfile == "camp" || res.LayoutProfile == "duel");
        if (!canRescue) {
            if (!res.Fighting) resetFightCacheLocked();
            return res;
        }
        continuityRescue = true;
    }
    if (!ensureLoadedLocked()) {
        return res;
    }

    if (!res.LayoutProfile.empty() && !lastProfile_.empty() && res.LayoutProfile != lastProfile_) {
        resetFightCacheLocked();
    }
    if (!res.LayoutProfile.empty()) lastProfile_ = res.LayoutProfile;
    if (res.RoundOpening) {
        resetFightCacheLocked();
    }

    const FrameROIs rois = resolveFrameROIs(*img, res.Geometry);

    // 1. M0 场景弹窗门控（120ms 稳态周期，开局/延续救援/弹窗中每帧运行）。
    bool ranM0 = false;
    ScenePrediction scenePred;
    double m0Ms = 0.0;
    const bool wantM0 =
        m0_.Loaded() && (continuityRescue || lastM0At_ == 0 || lastModalGated_ || (at - lastM0At_) >= kM0IntervalNs);
    if (wantM0) {
        const TimeNs t0 = NowNs();
        CropRGBAToNCHW(*img, img->Bounds(), kSceneWidth, kSceneHeight, false, bufM0_.data());
        std::string err;
        if (m0_.Run(bufM0_.data(), wsM0_, &err)) {
            const auto& out = m0_.Output(wsM0_, 0);
            scenePred = DecodeSceneLogits(out.data.data(), static_cast<int>(out.data.size()));
            ranM0 = true;
            lastM0At_ = at;
        }
        m0Ms = static_cast<double>(NowNs() - t0) / 1e6;
        if (ranM0 && scenePred.fightProb < kDefaultM0MinFightProb) {
            lastModalGated_ = true;
            lastM3At_ = 0;
            cachedLeftNinja_.clear();
            cachedRightNinja_.clear();
            {
                std::lock_guard<std::mutex> lock(statusMu_);
                status_.m0Ms = m0Ms;
                status_.modalGated++;
            }
            res.Uncertain = true;
            res.Beads.clear();
            res.Name = "ai-neon";
            return res;
        }
        if (ranM0) lastModalGated_ = false;
    }

    // 2. M1 左右双侧 192x64 豆数（通过 nt::ParallelInvoke 零锁双核并行）。
    bool hasL = false, hasR = false;
    BeadPrediction predL, predR;
    double m1Ms = 0.0;
    if (m1_.Loaded() && (!rois.leftBead.Empty() || !rois.rightBead.Empty())) {
        const TimeNs t0 = NowNs();
        auto runLeft = [&]() {
            if (rois.leftBead.Empty()) return;
            CropRGBAToNCHW(*img, rois.leftBead, kBeadWidth, kBeadHeight, false, bufM1L_.data());
            std::string err;
            if (m1_.Run(bufM1L_.data(), wsM1L_, &err)) {
                predL = DecodeBeadLogits(m1_.Output(wsM1L_, 0).data.data(), m1_.Output(wsM1L_, 1).data.data(),
                                         kDefaultM1MinProb);
                hasL = true;
            }
        };
        auto runRight = [&]() {
            if (rois.rightBead.Empty()) return;
            CropRGBAToNCHW(*img, rois.rightBead, kBeadWidth, kBeadHeight, true, bufM1R_.data());
            std::string err;
            if (m1_.Run(bufM1R_.data(), wsM1R_, &err)) {
                predR = DecodeBeadLogits(m1_.Output(wsM1R_, 0).data.data(), m1_.Output(wsM1R_, 1).data.data(),
                                         kDefaultM1MinProb);
                hasR = true;
            }
        };
        ParallelInvoke(runLeft, runRight);
        m1Ms = static_cast<double>(NowNs() - t0) / 1e6;
    }

    // 零帧弹窗保护：若本帧跳过了 M0 且任一侧豆条被判定 !Safe（弹窗刚刚盖住 HUD），立即补跑一次 M0。
    if (!ranM0 && m0_.Loaded() && ((hasL && !predL.safe) || (hasR && !predR.safe))) {
        const TimeNs t0 = NowNs();
        CropRGBAToNCHW(*img, img->Bounds(), kSceneWidth, kSceneHeight, false, bufM0_.data());
        std::string err;
        if (m0_.Run(bufM0_.data(), wsM0_, &err)) {
            const auto& out = m0_.Output(wsM0_, 0);
            scenePred = DecodeSceneLogits(out.data.data(), static_cast<int>(out.data.size()));
            ranM0 = true;
            lastM0At_ = at;
        }
        m0Ms = static_cast<double>(NowNs() - t0) / 1e6;
        if (ranM0 && scenePred.fightProb < kDefaultM0MinFightProb) {
            lastModalGated_ = true;
            lastM3At_ = 0;
            cachedLeftNinja_.clear();
            cachedRightNinja_.clear();
            {
                std::lock_guard<std::mutex> lock(statusMu_);
                status_.m0Ms = m0Ms;
                status_.m1Ms = m1Ms;
                status_.modalGated++;
            }
            res.Uncertain = true;
            res.Beads.clear();
            res.Name = "ai-neon";
            return res;
        }
        if (ranM0) lastModalGated_ = false;
    }

    // 对局延续救援（Gated 主模板微降且旧 RGB 无法读红/紫/能量条豆时）：
    // 必须同时满足当帧 M0 确认对局 + M1 双侧安全可读，才恢复 Fighting=true；否则维持安全挂起。
    if (continuityRescue) {
        const bool m0Confirmed = ranM0 && scenePred.fightProb >= kDefaultM0MinFightProb;
        const bool bilateralSafe = hasL && predL.safe && hasR && predR.safe;
        if (!m0Confirmed || !bilateralSafe) {
            {
                std::lock_guard<std::mutex> lock(statusMu_);
                if (m0Ms > 0.0) status_.m0Ms = m0Ms;
                if (m1Ms > 0.0) status_.m1Ms = m1Ms;
            }
            res.Fighting = false;
            res.Uncertain = true;
            res.Name = "ai-neon";
            return res;
        }
        res.Fighting = true;
        res.Uncertain = false;
    }

    // 3. M3 校准头像特征匹配（开局/弹窗恢复/未确认 750ms / 已确认 2000ms，双侧并行）。
    double m3Ms = 0.0;
    const DurationNs m3Interval =
        (!cachedLeftNinja_.empty() && !cachedRightNinja_.empty()) ? kM3SettledIntervalNs : kM3InitialIntervalNs;
    const bool runM3 = m3_.Loaded() && gallery_.Loaded() && (lastM3At_ == 0 || (at - lastM3At_) >= m3Interval);
    if (runM3 && (!rois.leftAvatar.Empty() || !rois.rightAvatar.Empty())) {
        const TimeNs t0 = NowNs();
        AvatarMatch matchL, matchR;
        bool okL = false, okR = false;
        auto runAvL = [&]() {
            if (rois.leftAvatar.Empty()) return;
            CropRGBAToNCHW(*img, rois.leftAvatar, kAvatarSize, kAvatarSize, false, bufM3L_.data());
            std::string err;
            if (m3_.Run(bufM3L_.data(), wsM3L_, &err)) {
                const auto& out = m3_.Output(wsM3L_, 0);
                matchL = gallery_.Match(out.data.data(), static_cast<int>(out.data.size()), kDefaultM3MinScore,
                                        kDefaultM3MinMargin);
                okL = true;
            }
        };
        auto runAvR = [&]() {
            if (rois.rightAvatar.Empty()) return;
            CropRGBAToNCHW(*img, rois.rightAvatar, kAvatarSize, kAvatarSize, false, bufM3R_.data());
            std::string err;
            if (m3_.Run(bufM3R_.data(), wsM3R_, &err)) {
                const auto& out = m3_.Output(wsM3R_, 0);
                matchR = gallery_.Match(out.data.data(), static_cast<int>(out.data.size()), kDefaultM3MinScore,
                                        kDefaultM3MinMargin);
                okR = true;
            }
        };
        ParallelInvoke(runAvL, runAvR);
        m3Ms = static_cast<double>(NowNs() - t0) / 1e6;
        lastM3At_ = at;
        if (okL) cachedLeftNinja_ = matchL.matched ? matchL.entry.name : std::string();
        if (okR) cachedRightNinja_ = matchR.matched ? matchR.entry.name : std::string();
    }

    if (!cachedLeftNinja_.empty()) res.LeftNinja = cachedLeftNinja_;
    if (!cachedRightNinja_.empty()) res.RightNinja = cachedRightNinja_;

    if (hasL || hasR) {
        std::vector<engine::BeadInfo> aiBeads;
        aiBeads.reserve(12);
        if (hasL) {
            auto [slots, side] = beadPredToInfos(predL, rois.leftBead, true, res.LeftSlots);
            res.LeftSlots = slots;
            for (auto& b : side) aiBeads.push_back(std::move(b));
        } else {
            for (const auto& b : res.Beads)
                if (!b.Label.empty() && b.Label[0] == 'L') aiBeads.push_back(b);
        }
        if (hasR) {
            auto [slots, side] = beadPredToInfos(predR, rois.rightBead, false, res.RightSlots);
            res.RightSlots = slots;
            for (auto& b : side) aiBeads.push_back(std::move(b));
        } else {
            for (const auto& b : res.Beads)
                if (!b.Label.empty() && b.Label[0] == 'R') aiBeads.push_back(b);
        }
        res.Beads = std::move(aiBeads);
    }

    {
        std::lock_guard<std::mutex> lock(statusMu_);
        if (m0Ms > 0.0) status_.m0Ms = m0Ms;
        if (m1Ms > 0.0) status_.m1Ms = m1Ms;
        if (m3Ms > 0.0) status_.m3Ms = m3Ms;
    }
    res.Name = "ai-neon";
    return res;
}

}  // namespace nt::neural
