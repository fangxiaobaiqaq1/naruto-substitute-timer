// Host-only accuracy, parity, memory-lifecycle, and performance verifier for nt::neural.
#include <cmath>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <fstream>
#include <memory>
#include <string>
#include <vector>

#include "nt/neural.h"
#include "nt/parallel.h"
#include "nt/time.h"

namespace {

bool readFile(const std::string& path, std::vector<uint8_t>& out) {
    std::ifstream f(path, std::ios::binary | std::ios::ate);
    if (!f) return false;
    const auto sz = f.tellg();
    if (sz < 0) return false;
    out.resize(static_cast<size_t>(sz));
    f.seekg(0, std::ios::beg);
    return static_cast<bool>(f.read(reinterpret_cast<char*>(out.data()), sz));
}

struct DummyInner final : public nt::engine::Engine {
    nt::engine::Result AnalyzeAt(const nt::RGBA*, nt::TimeNs) override {
        nt::engine::Result r;
        r.Fighting = true;
        r.LayoutProfile = "duel";
        r.Name = "rgb-duel";
        r.LeftSlots = 4;
        r.RightSlots = 4;
        return r;
    }
};

}  // namespace

int main(int argc, char** argv) {
    if (argc < 2) {
        std::fprintf(stderr, "usage: neural_host_test <repo_root> [--verify <vectors.bin>]\n");
        return 2;
    }
    const std::string repo = argv[1];
    const std::string dir = repo + "/models/mobile/";

    std::vector<uint8_t> b0, b1, b3, galMeta, galBin;
    if (!readFile(dir + "m0_scene.ntm", b0) || !readFile(dir + "m1_beads.ntm", b1) ||
        !readFile(dir + "m3_avatar.ntm", b3) || !readFile(dir + "avatar_gallery_128d.json", galMeta) ||
        !readFile(dir + "avatar_gallery_128d_fp16.bin", galBin)) {
        std::fprintf(stderr, "FAIL: cannot read mobile model files from %s\n", dir.c_str());
        return 1;
    }

    nt::neural::Net m0, m1, m3;
    nt::neural::AvatarGallery gallery;
    std::string err;
    const nt::TimeNs tLoad0 = nt::NowNs();
    if (!m0.Load(b0.data(), b0.size(), &err)) {
        std::fprintf(stderr, "FAIL: m0 load: %s\n", err.c_str());
        return 1;
    }
    if (!m1.Load(b1.data(), b1.size(), &err)) {
        std::fprintf(stderr, "FAIL: m1 load: %s\n", err.c_str());
        return 1;
    }
    if (!m3.Load(b3.data(), b3.size(), &err)) {
        std::fprintf(stderr, "FAIL: m3 load: %s\n", err.c_str());
        return 1;
    }
    if (!gallery.Load(galMeta.data(), galMeta.size(), galBin.data(), galBin.size(), &err)) {
        std::fprintf(stderr, "FAIL: gallery load: %s\n", err.c_str());
        return 1;
    }
    const double loadMs = static_cast<double>(nt::NowNs() - tLoad0) / 1e6;
    std::printf("Loaded M0(%dx%dx%d) M1(%dx%dx%d,out=%d) M3(%dx%dx%d) Gallery(%zu x %dd) in %.2f ms (PackMR=%d)\n",
                m0.InC(), m0.InH(), m0.InW(), m1.InC(), m1.InH(), m1.InW(), m1.NumOutputs(), m3.InC(), m3.InH(),
                m3.InW(), gallery.Count(), gallery.Dim(), loadMs, nt::neural::GemmPackMR());

    if (argc >= 4 && std::strcmp(argv[2], "--verify") == 0) {
        std::ifstream vf(argv[3], std::ios::binary);
        if (!vf) {
            std::fprintf(stderr, "FAIL: cannot open %s\n", argv[3]);
            return 1;
        }
        uint32_t count = 0;
        vf.read(reinterpret_cast<char*>(&count), 4);
        nt::neural::Workspace ws;
        int m0Total = 0, m0Agree = 0, m0FightAgree = 0;
        int m1Total = 0, m1SlotAgree = 0, m1SafeAgree = 0, m1OffAgree = 0;
        int m3Total = 0, m3MatchAgree = 0;
        double m0MaxErr = 0, m1MaxErr = 0, m3MinCos = 1.0;

        for (uint32_t i = 0; i < count; ++i) {
            uint32_t modelId = 0, inLen = 0, out0Len = 0, out1Len = 0;
            vf.read(reinterpret_cast<char*>(&modelId), 4);
            vf.read(reinterpret_cast<char*>(&inLen), 4);
            std::vector<float> inp(inLen);
            vf.read(reinterpret_cast<char*>(inp.data()), static_cast<std::streamsize>(inLen * 4));
            vf.read(reinterpret_cast<char*>(&out0Len), 4);
            std::vector<float> ref0(out0Len);
            if (out0Len > 0) vf.read(reinterpret_cast<char*>(ref0.data()), static_cast<std::streamsize>(out0Len * 4));
            vf.read(reinterpret_cast<char*>(&out1Len), 4);
            std::vector<float> ref1(out1Len);
            if (out1Len > 0) vf.read(reinterpret_cast<char*>(ref1.data()), static_cast<std::streamsize>(out1Len * 4));

            if (modelId == 0) {
                if (!m0.Run(inp.data(), ws, &err)) {
                    std::fprintf(stderr, "FAIL: m0 run: %s\n", err.c_str());
                    return 1;
                }
                const auto& got = m0.Output(ws, 0).data;
                for (size_t k = 0; k < ref0.size(); ++k) {
                    m0MaxErr = std::max(m0MaxErr, std::fabs(static_cast<double>(got[k] - ref0[k])));
                }
                auto pGot = nt::neural::DecodeSceneLogits(got.data(), static_cast<int>(got.size()));
                auto pRef = nt::neural::DecodeSceneLogits(ref0.data(), static_cast<int>(ref0.size()));
                ++m0Total;
                if (pGot.classId == pRef.classId) ++m0Agree;
                if ((pGot.fightProb >= 0.55f) == (pRef.fightProb >= 0.55f)) ++m0FightAgree;
            } else if (modelId == 1) {
                if (!m1.Run(inp.data(), ws, &err)) {
                    std::fprintf(stderr, "FAIL: m1 run: %s\n", err.c_str());
                    return 1;
                }
                const auto& g0 = m1.Output(ws, 0).data;
                const auto& g1 = m1.Output(ws, 1).data;
                for (size_t k = 0; k < ref0.size(); ++k)
                    m1MaxErr = std::max(m1MaxErr, std::fabs(static_cast<double>(g0[k] - ref0[k])));
                for (size_t k = 0; k < ref1.size(); ++k)
                    m1MaxErr = std::max(m1MaxErr, std::fabs(static_cast<double>(g1[k] - ref1[k])));
                auto pGot = nt::neural::DecodeBeadLogits(g0.data(), g1.data(), 0.72f);
                auto pRef = nt::neural::DecodeBeadLogits(ref0.data(), ref1.data(), 0.72f);
                ++m1Total;
                bool eqSlots = true;
                for (int s = 0; s < 6; ++s)
                    if (pGot.slots[s] != pRef.slots[s]) eqSlots = false;
                if (eqSlots) ++m1SlotAgree;
                if (pGot.safe == pRef.safe && pGot.litCount == pRef.litCount && pGot.activeSlots == pRef.activeSlots)
                    ++m1SafeAgree;
                if (pGot.energyOffset == pRef.energyOffset) ++m1OffAgree;
            } else if (modelId == 3) {
                if (!m3.Run(inp.data(), ws, &err)) {
                    std::fprintf(stderr, "FAIL: m3 run: %s\n", err.c_str());
                    return 1;
                }
                const auto& g0 = m3.Output(ws, 0).data;
                double dot = 0, ng = 0, nr = 0;
                for (size_t k = 0; k < ref0.size(); ++k) {
                    dot += static_cast<double>(g0[k]) * ref0[k];
                    ng += static_cast<double>(g0[k]) * g0[k];
                    nr += static_cast<double>(ref0[k]) * ref0[k];
                }
                const double cosSim = dot / (std::sqrt(ng * nr) + 1e-12);
                m3MinCos = std::min(m3MinCos, cosSim);
                auto mg = gallery.Match(g0.data(), static_cast<int>(g0.size()), 0.76f, 0.12f);
                auto mr = gallery.Match(ref0.data(), static_cast<int>(ref0.size()), 0.76f, 0.12f);
                ++m3Total;
                if (mg.matched == mr.matched && (!mg.matched || mg.entry.id == mr.entry.id)) ++m3MatchAgree;
            }
        }
        std::printf("PARITY M0: %d/%d class (%.2f%%), %d/%d fightGate (%.2f%%), max_abs_err=%.5f\n",
                    m0Agree, m0Total, m0Total ? 100.0 * m0Agree / m0Total : 0.0,
                    m0FightAgree, m0Total, m0Total ? 100.0 * m0FightAgree / m0Total : 0.0, m0MaxErr);
        std::printf("PARITY M1: %d/%d slots (%.2f%%), %d/%d safe+lit (%.2f%%), %d/%d offset, max_abs_err=%.5f\n",
                    m1SlotAgree, m1Total, m1Total ? 100.0 * m1SlotAgree / m1Total : 0.0,
                    m1SafeAgree, m1Total, m1Total ? 100.0 * m1SafeAgree / m1Total : 0.0,
                    m1OffAgree, m1Total, m1MaxErr);
        std::printf("PARITY M3: %d/%d match (%.2f%%), min_cosine=%.6f\n",
                    m3MatchAgree, m3Total, m3Total ? 100.0 * m3MatchAgree / m3Total : 0.0, m3MinCos);
        if ((m0Total > 0 && m0FightAgree < m0Total - 1) || (m1Total > 0 && m1SafeAgree < m1Total - 1) ||
            (m3Total > 0 && m3MatchAgree < m3Total - 1) || m3MinCos < 0.999) {
            std::fprintf(stderr, "FAIL: parity below threshold!\n");
            return 1;
        }
    }

    // Benchmark 1080p zero-alloc Crop + M0 + M1(L||R) + M3(L||R)
    const int W = 1920, H = 1080;
    std::vector<uint8_t> rgba(static_cast<size_t>(W) * H * 4, 128);
    for (int i = 0; i < W * H * 4; i += 4) {
        rgba[i] = static_cast<uint8_t>((i >> 2) & 0xFF);
        rgba[i + 1] = static_cast<uint8_t>((i >> 6) & 0xFF);
        rgba[i + 2] = static_cast<uint8_t>((i >> 10) & 0xFF);
        rgba[i + 3] = 255;
    }
    nt::RGBA img(rgba.data(), W * 4, nt::MakeRect(0, 0, W, H));
    std::vector<float> buf0(3 * 160 * 96), buf1L(3 * 192 * 64), buf1R(3 * 192 * 64), buf3L(3 * 64 * 64),
        buf3R(3 * 64 * 64);
    nt::neural::Workspace ws0, ws1L, ws1R, ws3L, ws3R;

    const nt::Rect rL = nt::MakeRect(140, 80, 420, 180);
    const nt::Rect rR = nt::MakeRect(1500, 80, 1780, 180);
    const nt::Rect aL = nt::MakeRect(50, 25, 160, 135);
    const nt::Rect aR = nt::MakeRect(1760, 25, 1870, 135);

    // Warmup
    nt::neural::CropRGBAToNCHW(img, img.Bounds(), 160, 96, false, buf0.data());
    nt::neural::CropRGBAToNCHW(img, rL, 192, 64, false, buf1L.data());
    nt::neural::CropRGBAToNCHW(img, rR, 192, 64, true, buf1R.data());
    nt::neural::CropRGBAToNCHW(img, aL, 64, 64, false, buf3L.data());
    nt::neural::CropRGBAToNCHW(img, aR, 64, 64, false, buf3R.data());
    m0.Run(buf0.data(), ws0, &err);
    m1.Run(buf1L.data(), ws1L, &err);
    m1.Run(buf1R.data(), ws1R, &err);
    m3.Run(buf3L.data(), ws3L, &err);
    m3.Run(buf3R.data(), ws3R, &err);

    const int N = 40;
    nt::TimeNs t0 = nt::NowNs();
    for (int i = 0; i < N; ++i) {
        nt::neural::CropRGBAToNCHW(img, img.Bounds(), 160, 96, false, buf0.data());
        nt::neural::CropRGBAToNCHW(img, rL, 192, 64, false, buf1L.data());
        nt::neural::CropRGBAToNCHW(img, rR, 192, 64, true, buf1R.data());
    }
    const double cropMs = static_cast<double>(nt::NowNs() - t0) / 1e6 / N;

    t0 = nt::NowNs();
    for (int i = 0; i < N; ++i) m0.Run(buf0.data(), ws0, &err);
    const double m0Ms = static_cast<double>(nt::NowNs() - t0) / 1e6 / N;

    t0 = nt::NowNs();
    for (int i = 0; i < N; ++i) m1.Run(buf1L.data(), ws1L, &err);
    const double m1SingleMs = static_cast<double>(nt::NowNs() - t0) / 1e6 / N;

    t0 = nt::NowNs();
    for (int i = 0; i < N; ++i) {
        nt::ParallelInvoke([&] { m1.Run(buf1L.data(), ws1L, &err); }, [&] { m1.Run(buf1R.data(), ws1R, &err); });
    }
    const double m1ParMs = static_cast<double>(nt::NowNs() - t0) / 1e6 / N;

    t0 = nt::NowNs();
    for (int i = 0; i < N; ++i) {
        nt::ParallelInvoke([&] { m3.Run(buf3L.data(), ws3L, &err); }, [&] { m3.Run(buf3R.data(), ws3R, &err); });
    }
    const double m3ParMs = static_cast<double>(nt::NowNs() - t0) / 1e6 / N;

    std::printf("BENCH (N=%d): Crop3=%.3fms  M0=%.2fms  M1(1x)=%.2fms  M1(L||R)=%.2fms  M3(L||R)=%.2fms\n",
                N, cropMs, m0Ms, m1SingleMs, m1ParMs, m3ParMs);

    // Lifecycle test: Engine ON -> OFF (releases models) -> ON (reloads)
    nt::neural::SetAssetLoader([dir](const char* name, std::vector<uint8_t>& out, std::string* e) {
        if (!readFile(dir + name, out)) {
            if (e) *e = std::string("missing ") + name;
            return false;
        }
        return true;
    });
    nt::neural::Engine eng(std::make_shared<DummyInner>(), true);
    auto r1 = eng.AnalyzeAt(&img, 1000000000LL);
    auto st1 = eng.Status();
    if (!st1.loaded || !st1.hasM0 || !st1.hasM1 || !st1.hasM3 || r1.Name != "ai-neon") {
        std::fprintf(stderr, "FAIL: Engine initial AI load/run failed (loaded=%d name=%s err=%s)\n", st1.loaded,
                     r1.Name.c_str(), st1.lastError.c_str());
        return 1;
    }
    eng.SetEnabled(false);
    auto r2 = eng.AnalyzeAt(&img, 2000000000LL);
    auto st2 = eng.Status();
    if (st2.enabled || st2.loaded || r2.Name != "rgb-duel") {
        std::fprintf(stderr, "FAIL: Engine disable did not release models (enabled=%d loaded=%d name=%s)\n",
                     st2.enabled, st2.loaded, r2.Name.c_str());
        return 1;
    }
    eng.SetEnabled(true);
    auto r3 = eng.AnalyzeAt(&img, 3000000000LL);
    auto st3 = eng.Status();
    if (!st3.enabled || !st3.loaded || r3.Name != "ai-neon") {
        std::fprintf(stderr, "FAIL: Engine re-enable failed (enabled=%d loaded=%d name=%s)\n",
                     st3.enabled, st3.loaded, r3.Name.c_str());
        return 1;
    }
    if (!eng.ReloadModels() || !eng.Status().loaded) {
        std::fprintf(stderr, "FAIL: Engine hot-reload failed\n");
        return 1;
    }
    nt::neural::SetAssetLoader([](const char*, std::vector<uint8_t>&, std::string* e) {
        if (e) *e = "simulated corrupt model";
        return false;
    });
    if (eng.ReloadModels() || eng.Status().loaded) {
        std::fprintf(stderr, "FAIL: Engine hot-reload should fail cleanly on corrupt loader\n");
        return 1;
    }
    std::printf("LIFECYCLE PASS: ON(ai-neon) -> OFF(rgb-duel, models freed) -> ON(ai-neon) -> HotReload(OK+FailSafe)\n");
    return 0;
}
