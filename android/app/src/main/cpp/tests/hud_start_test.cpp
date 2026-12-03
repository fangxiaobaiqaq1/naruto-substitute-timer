// Host-only regressions for internal/engine/gated.go + internal/scene/scene.go
// (+ the rgb energy-gauge row re-read).
// Run tests/hud_start_test.sh; this directory is outside the APK's src/ glob.
#include <algorithm>
#include <cmath>
#include <cstdlib>
#include <functional>
#include <iostream>
#include <memory>
#include <string>
#include <vector>

#include "nt/assets.h"
#include "nt/engine.h"
#include "nt/frame.h"
#include "nt/match.h"
#include "nt/ninja.h"
#include "nt/ninja_internal.h"
#include "nt/rgb.h"
#include "nt/rgb_internal.h"
#include "nt/scene.h"

namespace {
using namespace nt;
using namespace nt::engine;

int checks = 0;
void check(bool ok, const std::string& message) {
    ++checks;
    if (!ok) {
        std::cerr << "FAIL: " << message << '\n';
        std::exit(1);
    }
}

void testXiayinJinyingSkin() {
    for (const Color c : {Color{90, 0, 0, 255}, Color{100, 5, 5, 255}, Color{110, 15, 15, 255}})
        check(rgb::specialPixel(ninja::Red, c.R, c.G, c.B) == detect::StateDark, "Jinying dark-red core");
    for (const Color c : {Color{111, 0, 0, 255}, Color{100, 16, 0, 255}, Color{100, 0, 16, 255}, Color{0, 0, 0, 255}})
        check(rgb::specialPixel(ninja::Red, c.R, c.G, c.B) == detect::StateUnknown, "ambiguous red remains unknown");
    for (const std::string& name : {ninja::SasukeXiayin, ninja::SasukeJinying, std::string("宇智波佐助[须佐能乎]")}) {
        ninja::AvatarMatch m;
        m.Name = name;
        const auto r = ninja::avatarReadout(m);
        const bool special = name == ninja::SasukeXiayin || name == ninja::SasukeJinying;
        check(r.Name == name && r.AvatarName == name && r.Slots == (special ? 4 : 0) &&
                  r.Palette_ == (special ? ninja::Xiayin : ninja::Palette::None) && r.RowOffsetY == (special ? 9 : 0) &&
                  ninja::avatarVariantPolicy(name) == special,
              "exact Xiayin skin policy and strict avatar margin");
    }
}

Result hud(int left = 4, int right = 4) {
    Result r;
    r.Name = "rgb-duel";
    r.LayoutProfile = "duel";
    r.LeftSlots = left;
    r.RightSlots = right;
    for (char side : {'L', 'R'}) {
        for (int i = 0; i < (side == 'L' ? left : right); ++i) {
            BeadInfo b;
            b.Label = std::string(1, side) + std::to_string(i + 1);
            b.Lit = side == 'L' && i == 0;
            b.Gold = side == 'R' && i < 4; // Gold is available even if Lit is false.
            b.Conf = 1;
            r.Beads.push_back(b);
        }
    }
    return r;
}

struct Inner : Engine, LayoutPreferrer {
    Result result = hud();
    int calls = 0;
    std::string preferred;
    Result AnalyzeAt(const RGBA* img, TimeNs) override {
        if (img) ++calls;
        return img ? result : Result{};
    }
    void Prefer(const std::string& profile) override { preferred = profile; }
};

struct SupportOnly : Gate, FightSupportGate {
    GateDecision decision{GateUncertain, "", .31, "", false};
    bool support = true;
    int supportCalls = 0;
    GateDecision DecideAt(const RGBA*, TimeNs) override { return decision; }
    bool SupportsFight(const RGBA*, const std::string&) override {
        ++supportCalls;
        return support;
    }
};

struct StartGate : SupportOnly, HUDStartGate {
    GateDecision candidate{GateFight, "fight", .91, "duel", false};
    int starts = 0;
    std::string sampledProfile;
    GateDecision StartFight(const RGBA*, const std::string& profile) override {
        ++starts;
        sampledProfile = profile;
        return candidate;
    }
};

struct NamedStartGate : StartGate, IdentifiedStartGate {
    GateDecision identified{GateFight, "fight", .88, "duel", false};
    int named = 0;
    GateDecision StartIdentifiedFight(const RGBA*, const std::string&) override {
        ++named;
        return identified;
    }
};

// One control starts a covered-marker fight only for a complete HUD that also names a ninja:
// such a HUD is put to the one-control entry (which accepts two controls as well), any other
// to the two-control entry, each frame to one of them; a ninja without a control starts nothing.
// Mirrors TestIdentifiedEntryNeedsNinjaOnCompleteHUD (internal/engine/start_fight_test.go).
void testIdentifiedEntry() {
    RGBA img = RGBA::New(MakeRect(0, 0, 128, 128));
    const GateDecision fight{GateFight, "fight", .9, "duel", false}, refused{GateUncertain, "", 0, "", false};
    struct Case {
        const char* name;
        std::string left, right;
        GateDecision two, one;
        bool unknown, want;
        int twoCalls, named;
    };
    const std::vector<Case> cases = {
        {"left ninja, one control", "宇智波佐助[侠隐江湖]", "", refused, fight, false, true, 0, 1},
        {"right ninja, one control", "", "神秘面具男", refused, fight, false, true, 0, 1},
        {"no ninja, one control", "", "", refused, fight, false, false, 1, 0},
        {"ninja, no control", "宇智波佐助[侠隐江湖]", "", refused, refused, false, false, 0, 1},
        {"two controls need no ninja", "", "", fight, refused, false, true, 1, 0},
        {"ninja, two controls", "漩涡鸣人", "", fight, fight, false, true, 0, 1},
        {"ninja on an incomplete HUD", "宇智波佐助[侠隐江湖]", "", refused, fight, true, false, 0, 0},
        {"another profile's entry", "宇智波佐助[侠隐江湖]", "", refused, GateDecision{GateFight, "fight", .9, "camp", false},
         false, false, 0, 1},
    };
    for (const auto& tc : cases) {
        auto inner = std::make_shared<Inner>();
        inner->result.LeftNinja = tc.left;
        inner->result.RightNinja = tc.right;
        inner->result.Beads[0].Unknown = tc.unknown;
        auto gate = std::make_shared<NamedStartGate>();
        gate->candidate = tc.two;
        gate->identified = tc.one;
        const Result r = NewGated(gate, inner)->AnalyzeAt(&img, Second);
        check(r.Fighting == tc.want && !r.RoundOpening && gate->starts == tc.twoCalls && gate->named == tc.named,
              std::string("identified entry: ") + tc.name);
        if (tc.want) {
            check(r.Scene == "fight" && r.LayoutProfile == "duel" && inner->preferred == "duel",
                  std::string("identified entry keeps scene and profile: ") + tc.name);
        }
    }
    // A gate without the one-control entry is unchanged by a ninja on the HUD.
    auto inner = std::make_shared<Inner>();
    inner->result.LeftNinja = "宇智波佐助[侠隐江湖]";
    auto gate = std::make_shared<StartGate>();
    gate->candidate = refused;
    check(!NewGated(gate, inner)->AnalyzeAt(&img, Second).Fighting && gate->starts == 1,
          "identified entry: a two-control gate stays a two-control gate");
}

void testCompleteHUDAndGated() {
    RGBA img = RGBA::New(MakeRect(0, 0, 128, 128));
    struct Case {
        const char* name;
        std::function<void(Result&)> change;
        bool valid = false;
    };
    const std::vector<Case> cases = {
        {"complete four-slot rows", [](Result&) {}, true},
        {"complete six-slot rows", [](Result& r) { r = hud(6, 6); }, true},
        {"mixed four/six-slot rows", [](Result& r) { r = hud(4, 6); }, true},
        {"unknown expected slots", [](Result& r) { r.LeftSlots = r.RightSlots = 0; }, true},
        {"confidence boundary", [](Result& r) { r.Beads[0].Conf = .6; }, true},
        {"unknown profile", [](Result& r) { r.LayoutProfile = "custom"; }},
        {"left expected six, sampled four", [](Result& r) { r.LeftSlots = 6; }},
        {"right expected six, sampled four", [](Result& r) { r.RightSlots = 6; }},
        {"sampled six, expected four", [](Result& r) { r = hud(6, 6); r.LeftSlots = 4; }},
        {"missing right slot", [](Result& r) { r.Beads.pop_back(); }},
        {"missing left row", [](Result& r) { r.Beads.erase(r.Beads.begin(), r.Beads.begin() + 4); }},
        {"unknown slot", [](Result& r) { r.Beads[0].Unknown = true; }},
        {"low confidence", [](Result& r) { r.Beads[0].Conf = std::nextafter(.6, 0.); }},
        {"duplicate label", [](Result& r) { r.Beads[1].Label = "L1"; }},
        {"skipped label", [](Result& r) { r.Beads[1].Label = "L3"; }},
        {"long label", [](Result& r) { r.Beads[1].Label = "L02"; }},
        {"reordered labels", [](Result& r) { std::swap(r.Beads[0], r.Beads[1]); }},
        {"illegal blue prefix", [](Result& r) { r.Beads[2].Lit = true; }},
        {"illegal gold prefix", [](Result& r) { r.Beads[2].Gold = true; }},
    };
    for (const auto& tc : cases) {
        auto inner = std::make_shared<Inner>();
        tc.change(inner->result);
        check(hasCompleteHUD(inner->result) == tc.valid, tc.name);
        auto gate = std::make_shared<StartGate>();
        auto g = NewGated(gate, inner);
        Result r = g->AnalyzeAt(&img, Second);
        check(r.Fighting == tc.valid && r.Uncertain == !tc.valid, std::string(tc.name) + ": gated");
        check(gate->starts == (tc.valid ? 1 : 0) && inner->calls == 1,
              std::string(tc.name) + ": fresh sample precedes start");
        check(inner->preferred == (tc.valid ? "duel" : ""), std::string(tc.name) + ": preference");
        if (tc.valid) {
            check(r.Scene == "fight" && r.GateScore == .91 && !r.RoundOpening &&
                  gate->sampledProfile == "duel", "start preserves decision metadata");
        }
    }
    for (int slots : {4, 6}) {
        for (int mask = 0; mask < (1 << slots); ++mask) {
            for (int side = 0; side < 2; ++side) {
                Result r = hud(slots, slots);
                for (int i = 0; i < slots; ++i) {
                    auto& b = r.Beads[side * slots + i];
                    b.Lit = (mask & (1 << i)) != 0;
                    b.Gold = false;
                }
                check(hasCompleteHUD(r) == ((mask & (mask + 1)) == 0), "all four/six-slot prefix patterns");
            }
        }
    }

    for (const GateDecision& d : {
            GateDecision{GateNotFight, "result", .99, "", false},
            GateDecision{GateNotFight, "", .99, "", false},
            GateDecision{GateUncertain, "vs", .99, "", false},
            GateDecision{GateUncertain, "unsupported-resolution", 0, "", false},
            GateDecision{GateBlank, "blank", 0, "", false}}) {
        auto gate = std::make_shared<StartGate>();
        gate->decision = d;
        auto inner = std::make_shared<Inner>();
        auto g = NewGated(gate, inner);
        Result r = g->AnalyzeAt(&img, Second);
        check(!r.Fighting && r.Scene == d.SceneID && gate->starts == 0, "explicit decisions cannot be bypassed");
        check(inner->calls == (d.Kind == GateNotFight ? 0 : 1), "ordinary page sampling policy preserved");
    }
    {
        auto gate = std::make_shared<StartGate>();
        auto inner = std::make_shared<Inner>();
        inner->result.Uncertain = true;
        auto g = NewGated(gate, inner);
        check(!g->AnalyzeAt(&img, Second).Fighting && gate->starts == 0, "uncertain inner result cannot start");
        check(!g->AnalyzeAt(nullptr, 2 * Second).Fighting && gate->starts == 0, "nil frame cannot start");
    }
    for (GateDecision candidate : {GateDecision{GateFight, "fight", .99, "camp", false},
                                  GateDecision{GateUncertain, "", 0, "", false}}) {
        auto gate = std::make_shared<StartGate>();
        gate->candidate = candidate;
        auto inner = std::make_shared<Inner>();
        auto g = NewGated(gate, inner);
        check(!g->AnalyzeAt(&img, Second).Fighting && gate->starts == 1 && inner->preferred.empty(),
              "only a fight candidate in the sampled profile can start");
    }
    {
        auto gate = std::make_shared<SupportOnly>();
        auto g = NewGated(gate, std::make_shared<Inner>());
        check(!g->AnalyzeAt(&img, Second).Fighting && gate->supportCalls == 0,
              "support-only gate cannot cold start");
    }
    {
        auto gate = std::make_shared<StartGate>();
        auto inner = std::make_shared<Inner>();
        auto g = NewGated(gate, inner);
        check(g->AnalyzeAt(&img, Second).Fighting, "cold start establishes context");
        inner->result = hud(3, 3);
        check(g->AnalyzeAt(&img, 2 * Second).Fighting && gate->starts == 1 && gate->supportCalls == 1,
              "established continuation keeps bilateral three-slot rule");
        gate->support = false;
        Result held = g->AnalyzeAt(&img, 3 * Second);
        check(!held.Fighting && held.Uncertain && held.Scene == "fight", "lost control holds, not counts");
        gate->decision = GateDecision{GateUncertain, "vs", .99, "", false};
        check(!g->AnalyzeAt(&img, 4 * Second).Fighting, "explicit page clears cold-start context");
        gate->decision = GateDecision{GateUncertain, "", 0, "", false};
        gate->support = true;
        check(!g->AnalyzeAt(&img, 5 * Second).Fighting && gate->starts == 1,
              "old context cannot resume after explicit page");
    }
}

// A layout binding left by an earlier page must not keep the covered-marker entry from a duel
// whose own rows are complete. Recorded on a phone-sized capture (HUD scale 1.0): a matching
// page gave "camp" one legal side from a single bead-coloured spot, and on the duel HUD the camp
// slots fall on the neighbouring duel beads, so one camp side stayed legal and the engine never
// let go of it. Real rgb engine, no assets; mirrors internal/engine/rgb/stale_binding_test.go.
void testStaleLayoutBinding() {
    const config::Config cfg = config::Default();
    const Color blue{40, 200, 255, 255}, dark{28, 54, 98, 255};
    const auto layout = std::make_shared<ConfiguredLayout>(detect::ModeAuto, cfg.Layout);
    const auto blank = [] {
        RGBA img = RGBA::New(MakeRect(0, 0, 960, 540));
        for (int y = 0; y < 540; ++y)
            for (int x = 0; x < 960; ++x) img.SetRGBA(x, y, Color{32, 32, 32, 255});
        return img;
    };
    const auto bead = [](RGBA& img, const detect::BeadPosition& p, Color c) {
        const int rx = 5, ry = 7;  // 4.8 x 6.5 reference px at scale 1
        for (int dy = -ry; dy <= ry; ++dy)
            for (int dx = -rx; dx <= rx; ++dx)
                if (detect::InBeadDiamond(0, 0, 2 * rx, 2 * ry, dx, dy)) img.SetRGBA(p.X + dx, p.Y + dy, c);
    };
    RGBA page = blank(), fight = blank();
    const detect::ContentArea area = layout->ContentArea(&fight).first;
    for (const auto& p : layout->PositionsIn("camp", area))
        if (p.Side == "right" && p.Idx == 0) bead(page, p, blue);
    for (const auto& p : layout->PositionsIn("duel", area)) bead(fight, p, p.Idx < 2 ? blue : dark);
    const TimeNs t0 = 1700000000LL * Second;
    const auto only = [&](const char* profile, const RGBA& img) {
        rgb::Engine e(layout, cfg.Vision);
        e.Prefer(profile);
        return e.AnalyzeAt(&img, t0);
    };
    // The situation itself; without it the checks below would prove nothing.
    check(rgb::legalSides(only("camp", page).Beads) == 1 && rgb::legalSides(only("duel", page).Beads) == 0,
          "stale binding: the page gives camp one legal side");
    check(hasCompleteHUD(only("duel", fight)) && rgb::legalSides(only("camp", fight).Beads) == 1 &&
              !hasCompleteHUD(only("camp", fight)),
          "stale binding: complete duel rows leave camp one legal side");
    {
        rgb::Engine alone(layout, cfg.Vision);
        check(alone.AnalyzeAt(&page, t0).LayoutProfile == "camp" &&
                  alone.AnalyzeAt(&fight, t0 + 400 * Millisecond).LayoutProfile == "camp",
              "stale binding: the engine alone keeps the page's layout");
    }
    // Whatever the page was (unknown, or a recognised hold page), the first duel frame starts.
    for (const char* pageScene : {"", "queue", "vs"}) {
        auto gate = std::make_shared<StartGate>();
        gate->decision = GateDecision{GateUncertain, pageScene, .31, "", false};
        auto g = NewGated(gate, std::make_shared<rgb::Engine>(layout, cfg.Vision));
        check(!g->AnalyzeAt(&page, t0).Fighting && gate->starts == 0, "stale binding: the page is not a fight");
        gate->decision = GateDecision{GateUncertain, "", .31, "", false};
        const Result r = g->AnalyzeAt(&fight, t0 + 400 * Millisecond);
        check(r.Fighting && r.LayoutProfile == "duel" && hasCompleteHUD(r) && gate->starts == 1 &&
                  gate->sampledProfile == "duel",
              std::string("stale binding: the duel starts after page \"") + pageScene + "\"");
    }
    // The binding goes only when nothing supports it: a complete HUD keeps it although the
    // entry is refused, and so does a fight context while the HUD is hidden.
    {
        auto gate = std::make_shared<StartGate>();
        gate->candidate = GateDecision{GateUncertain, "", 0, "", false};
        auto inner = std::make_shared<Inner>();
        inner->preferred = "duel";
        auto g = NewGated(gate, inner);
        check(!g->AnalyzeAt(&fight, t0).Fighting && gate->starts == 1 && inner->preferred == "duel",
              "stale binding: a complete HUD keeps its layout");
        inner->result.Beads[0].Unknown = true;
        check(!g->AnalyzeAt(&fight, t0 + Second).Fighting && inner->preferred.empty(),
              "stale binding: an incomplete HUD without a fight context drops it");
    }
    {
        auto gate = std::make_shared<StartGate>();
        auto inner = std::make_shared<Inner>();
        auto g = NewGated(gate, inner);
        check(g->AnalyzeAt(&fight, t0).Fighting && inner->preferred == "duel", "stale binding: fight context");
        gate->support = false;
        inner->result.Beads[0].Unknown = true;
        const Result held = g->AnalyzeAt(&fight, t0 + Second);
        check(!held.Fighting && held.Scene == "fight" && inner->preferred == "duel",
              "stale binding: an occluded fight keeps its layout");
    }
}

// Real NCC, not injected scores: every marker is an 8x8 patch of a deterministic
// random frame. ROI geometry is exactly representable at this reference size.
struct SceneFixture {
    RGBA img = RGBA::New(MakeRect(0, 0, 128, 128));
    std::shared_ptr<scene::Catalog> c = std::make_shared<scene::Catalog>();
    SceneFixture() {
        uint32_t seed = 17;
        for (int y = 0; y < 128; ++y) {
            for (int x = 0; x < 128; ++x) {
                seed = seed * 1664525u + 1013904223u;
                uint8_t v = static_cast<uint8_t>(seed >> 24);
                img.SetRGBA(x, y, Color{v, v, v, 255});
            }
        }
        c->mode = detect::ModeStretch;
        c->layoutCfg.ReferenceWidth = c->layoutCfg.ReferenceHeight = 128;
        c->cfg.MinFightScore = .82;
        c->fightSet.insert("fight");
    }
    void add(Rect roi, Point peak, bool continuation = true, const std::string& profile = "duel",
             const std::string& sceneID = "fight") {
        scene::template_ t;
        t.spec.ID = "control-" + std::to_string(c->templates.size());
        t.spec.Scene = sceneID;
        t.spec.LayoutProfile = profile;
        t.spec.ContinuationOnly = continuation;
        t.spec.Anchor = "left";
        t.spec.Threshold = .9;
        t.spec.ROI = {roi.Min.X / 128., roi.Min.Y / 128., roi.Dx() / 128., roi.Dy() / 128.};
        t.refW = t.refH = 128;
        RGBA patch = img.SubImage(Rect(peak, peak.Add(Pt(8, 8))));
        t.gray = match::ToGray(&patch);
        c->templates.push_back(t);
        c->preparedValid = false;
    }
    void pair(const std::string& profile = "duel") {
        add(MakeRect(0, 0, 32, 32), Pt(8, 8), true, profile);
        add(MakeRect(64, 0, 96, 32), Pt(72, 8), true, profile);
    }
    void erase(Rect r) {
        for (int y = r.Min.Y; y < r.Max.Y; ++y)
            for (int x = r.Min.X; x < r.Max.X; ++x) img.SetRGBA(x, y, Color{64, 64, 64, 255});
    }
};

void testStartFight() {
    for (const std::string profile : {"duel", "camp"}) {
        SceneFixture f;
        f.pair(profile);
        auto d = f.c->StartFight(&f.img, profile);
        check(d.Kind == GateFight && d.SceneID == "fight" && d.LayoutProfile == profile &&
              d.Confidence >= .999 && !d.RoundOpening, "independent accepted control pair starts");
        auto inner = std::make_shared<Inner>();
        inner->result.LayoutProfile = profile;
        auto g = NewGated(f.c, inner);
        check(g->AnalyzeAt(&f.img, Second).Fighting && inner->preferred == profile,
              "actual Catalog integrates with HUDStartGate");
        check(f.c->StartFight(&f.img, "custom").Kind == GateUncertain &&
              f.c->StartFight(nullptr, profile).Kind == GateUncertain, "unsupported input rejected");
        RGBA empty;
        check(f.c->StartFight(&empty, profile).Kind == GateUncertain, "empty geometry rejected");
    }
    {
        SceneFixture f;
        f.add(MakeRect(0, 0, 32, 32), Pt(8, 8));
        auto g = NewGated(f.c, std::make_shared<Inner>());
        check(f.c->SupportsFight(&f.img, "duel") && !g->AnalyzeAt(&f.img, Second).Fighting,
              "one current control can continue but cannot cold start");
        // Independence is judged on the matched controls (Hit::Bounds), as in Go's
        // "same region twice": the same control found by a second template is one region.
        f.add(MakeRect(0, 0, 32, 32), Pt(8, 8));
        check(f.c->StartFight(&f.img, "duel").Kind == GateUncertain, "duplicate control is not independent");
    }
    // Two 8x8 controls 5 / 6 px apart overlap by 24 / 16 px of 64: more than a quarter is one region.
    for (int dx : {5, 6}) {
        SceneFixture f;
        f.add(MakeRect(0, 0, 32, 32), Pt(8, 8));
        f.add(MakeRect(0, 0, 32, 32), Pt(8 + dx, 8));
        check((f.c->StartFight(&f.img, "duel").Kind == GateFight) == (dx == 6),
              "overlap independence uses the original strict quarter-area limit");
    }
    for (const std::string sceneID : {"fight", "result", "vs"}) {
        for (bool continuation : {false, true}) {
            SceneFixture f;
            f.pair();
            f.add(MakeRect(0, 64, 32, 96), Pt(8, 72), continuation,
                  sceneID == "fight" ? "camp" : "", sceneID);
            f.c->minimumRegions[sceneID] = 3;
            f.c->cfg.MinOtherScore = 1.01;
            auto d = f.c->StartFight(&f.img, "duel");
            check(d.Kind == GateUncertain, "any accepted page/conflicting profile vetoes even after two controls");
        }
    }
    {
        SceneFixture f;
        f.add(MakeRect(0, 0, 32, 32), Pt(8, 8));
        f.add(MakeRect(64, 0, 96, 32), Pt(72, 8), false);
        check(f.c->StartFight(&f.img, "duel").Kind == GateUncertain, "primary marker is not a second continuation");
    }
    // Where the two-control entry accepts, the one-control entry gives the same decision
    // (Gated asks only one of them per frame).
    for (const std::string profile : {"duel", "camp"}) {
        SceneFixture f;
        f.pair(profile);
        const auto two = f.c->StartFight(&f.img, profile), one = f.c->StartIdentifiedFight(&f.img, profile);
        check(two.Kind == GateFight && one.Kind == two.Kind && one.SceneID == two.SceneID &&
                  one.Confidence == two.Confidence && one.LayoutProfile == two.LayoutProfile &&
                  one.RoundOpening == two.RoundOpening,
              "both entries agree on two controls");
    }
    // The one-control entry (a ninja was read on the HUD): one current control, nothing else relaxed.
    for (const std::string profile : {"duel", "camp"}) {
        SceneFixture f;
        f.add(MakeRect(0, 0, 32, 32), Pt(8, 8), true, profile);
        const auto d = f.c->StartIdentifiedFight(&f.img, profile);
        check(d.Kind == GateFight && d.SceneID == "fight" && d.LayoutProfile == profile && d.Confidence >= .999 &&
                  !d.RoundOpening && f.c->StartFight(&f.img, profile).Kind == GateUncertain,
              "one accepted control starts only the identified entry");
        check(f.c->StartIdentifiedFight(&f.img, "custom").Kind == GateUncertain &&
                  f.c->StartIdentifiedFight(nullptr, profile).Kind == GateUncertain,
              "identified entry rejects unsupported input");
        auto inner = std::make_shared<Inner>();
        inner->result.LayoutProfile = profile;
        check(!NewGated(f.c, inner)->AnalyzeAt(&f.img, Second).Fighting, "one control without a ninja cannot cold start");
        inner->result.RightNinja = "神秘面具男";
        check(NewGated(f.c, inner)->AnalyzeAt(&f.img, Second).Fighting && inner->preferred == profile,
              "actual Catalog starts an identified HUD on one control");
        f.erase(MakeRect(0, 0, 32, 32));
        check(f.c->StartIdentifiedFight(&f.img, profile).Kind == GateUncertain, "the control must be present now");
    }
    for (const std::string sceneID : {"fight", "result", "vs"}) {
        for (bool continuation : {false, true}) {
            SceneFixture f;
            f.add(MakeRect(0, 0, 32, 32), Pt(8, 8));
            f.add(MakeRect(0, 64, 32, 96), Pt(8, 72), continuation, sceneID == "fight" ? "camp" : "", sceneID);
            f.c->minimumRegions[sceneID] = 3;
            f.c->cfg.MinOtherScore = 1.01;
            check(f.c->StartIdentifiedFight(&f.img, "duel").Kind == GateUncertain,
                  "any accepted page/conflicting profile vetoes the identified entry too");
        }
    }
    {
        SceneFixture f;
        f.add(MakeRect(64, 0, 96, 32), Pt(72, 8), false);
        check(f.c->StartIdentifiedFight(&f.img, "duel").Kind == GateUncertain, "a primary marker is not a control");
    }
    {
        SceneFixture f;
        f.add(MakeRect(64, 0, 96, 32), Pt(72, 8));
        Color px = f.img.RGBAAt(72, 8);
        uint8_t v = static_cast<uint8_t>(255 - px.R);
        f.img.SetRGBA(72, 8, Color{v, v, v, 255});
        const double confidence = f.c->ScoreAll(&f.img)[0].Value;
        check(confidence >= .9 && confidence < 1, "identified threshold boundary fixture");
        f.c->cfg.MinFightScore = confidence;
        const auto d = f.c->StartIdentifiedFight(&f.img, "duel");
        check(d.Kind == GateFight && d.Confidence == confidence, "identified entry: inclusive configured minimum");
        f.c->cfg.MinFightScore = std::nextafter(confidence, 1.);
        check(f.c->StartIdentifiedFight(&f.img, "duel").Kind == GateUncertain, "identified entry: MinFightScore cannot be bypassed");
        f.c->cfg.MinFightScore = .82;
        f.c->templates[0].spec.Threshold = std::nextafter(confidence, 1.);
        f.c->preparedValid = false;
        check(f.c->StartIdentifiedFight(&f.img, "duel").Kind == GateUncertain, "identified entry: the template's own threshold stays");
    }
    {
        SceneFixture f;
        f.pair();
        f.c->templates[1].spec.LayoutProfile.clear();
        check(f.c->StartFight(&f.img, "duel").Kind == GateFight, "unbound control remains compatible");
        f.erase(MakeRect(64, 0, 96, 32));
        check(f.c->StartFight(&f.img, "duel").Kind == GateUncertain, "both controls must be present now");
    }
    {
        SceneFixture f;
        f.pair();
        Color px = f.img.RGBAAt(72, 8);
        uint8_t v = static_cast<uint8_t>(255 - px.R);
        f.img.SetRGBA(72, 8, Color{v, v, v, 255});
        auto hits = f.c->ScoreAll(&f.img);
        double confidence = std::min(hits[0].Value, hits[1].Value);
        check(confidence >= .9 && confidence < 1, "threshold boundary fixture");
        f.c->cfg.MinFightScore = confidence;
        auto d = f.c->StartFight(&f.img, "duel");
        check(d.Kind == GateFight && d.Confidence == confidence, "minimum accepted score, inclusive config threshold");
        f.c->cfg.MinFightScore = std::nextafter(confidence, 1.);
        check(f.c->StartFight(&f.img, "duel").Kind == GateUncertain, "MinFightScore cannot be bypassed");
        f.c->cfg.MinFightScore = .82;
        f.c->templates[1].spec.Threshold = std::nextafter(confidence, 1.);
        f.c->preparedValid = false;
        check(f.c->StartFight(&f.img, "duel").Kind == GateUncertain, "original per-template thresholds are not relaxed");
    }
}

void testSupportHints() {
    SceneFixture f;
    f.add(MakeRect(0, 0, 64, 32), Pt(8, 8));
    for (int y = 0; y < 8; ++y)
        for (int x = 0; x < 8; ++x) f.img.SetRGBA(48 + x, 8 + y, f.img.RGBAAt(8 + x, 8 + y));
    f.img.SetRGBA(48, 8, Color{127, 127, 127, 255});
    auto [ca, ok] = f.c->contentArea(&f.img);
    check(ok, "hint fixture geometry");
    f.c->prepare(ca);
    f.c->setHint(0, Pt(48, 8), true);
    scene::templateHint hint;
    check(f.c->SupportsFight(&f.img, "duel") && f.c->hint(0, hint) && hint.peak == Pt(48, 8),
          "accepted remembered peak wins before higher full-ROI peak");
    f.erase(MakeRect(46, 6, 58, 18));
    check(f.c->SupportsFight(&f.img, "duel") && f.c->hint(0, hint) && hint.peak == Pt(8, 8),
          "hint miss falls back to current full ROI and refreshes peak");
    check(!f.c->SupportsFight(&f.img, "camp"), "continuation hint cannot cross profiles");
    f.erase(MakeRect(0, 0, 64, 32));
    check(!f.c->SupportsFight(&f.img, "duel") && !f.c->hint(0, hint), "full miss clears stale hint");
    f.c->setHint(0, Pt(8, 8), true);
    ca.W *= 2;
    f.c->prepare(ca);
    check(!f.c->hint(0, hint), "geometry change invalidates hints");
}

// defaultBoxes saves every default box of r unchanged (docs/区域校准.md 每帧几何).
config::RegionCalibration defaultBoxes(const Result& r) {
    config::RegionCalibration c;
    c.Profile = r.LayoutProfile;
    c.LeftBeads = r.Geometry[0].BeadBox;
    c.RightBeads = r.Geometry[1].BeadBox;
    c.LeftAvatar = r.Geometry[0].AvatarBox;
    c.RightAvatar = r.Geometry[1].AvatarBox;
    return c;
}

bool sameBeads(const Result& a, const Result& b) {
    if (a.Beads.size() != b.Beads.size() || a.LayoutProfile != b.LayoutProfile) return false;
    for (size_t i = 0; i < a.Beads.size(); ++i) {
        const BeadInfo &x = a.Beads[i], &y = b.Beads[i];
        if (x.X != y.X || x.Y != y.Y || x.Label != y.Label || x.Lit != y.Lit || x.Gold != y.Gold ||
            x.Unknown != y.Unknown || x.Conf != y.Conf)
            return false;
    }
    return true;
}

bool sameRegions(const Result& a, const Result& b) {
    for (int i = 0; i < 2; ++i) {
        const SideGeometry &x = a.Geometry[i], &y = b.Geometry[i];
        if (x.Beads != y.Beads || x.NameROI != y.NameROI || x.AvatarROI != y.AvatarROI) return false;
    }
    return true;
}

// Mirrors internal/engine/rgb/energy_gauge_test.go without assets (no title or
// portrait): a thin orange gauge on the default row and beans 13px@540 lower
// read via the guarded re-read; a white flash or broad gold wash over an
// ordinary row stays unknown although the scenery below reads as four darks.
void testEnergyGaugeRow() {
    const config::Config cfg = config::Default();
    const Color gold{255, 200, 0, 255}, blue{40, 200, 255, 255}, dark{28, 54, 98, 255};
    for (Point size : {Pt(1280, 720), Pt(1920, 1080), Pt(2400, 1080)}) {
        for (int cover = 0; cover < 4; ++cover) {  // 0/1: gauge left/right, 2: white flash, 3: gold wash
            auto layout = std::make_shared<ConfiguredLayout>(detect::ModeAuto, cfg.Layout);
            RGBA img = RGBA::New(MakeRect(0, 0, size.X, size.Y));
            auto fill = [&](Rect r, Color c) {
                for (int y = r.Min.Y; y < r.Max.Y; ++y)
                    for (int x = r.Min.X; x < r.Max.X; ++x) img.SetRGBA(x, y, c);
            };
            fill(img.Bounds(), Color{32, 32, 32, 255});
            const detect::ContentArea area = layout->ContentArea(&img).first;
            const double s = area.HUDScale(960, 540);
            auto px = [&](double v) { return static_cast<int>(std::round(v * s)); };
            std::vector<detect::BeadPosition> rows[2];
            for (const auto& p : layout->PositionsIn("duel", area)) rows[p.Side == "right"].push_back(p);
            const int special = cover == 1 ? 1 : 0;
            int want[2][4];
            for (int side = 0; side < 2; ++side) {
                const auto& row = rows[side];
                const int x0 = std::min(row[0].X, row[3].X), x1 = std::max(row[0].X, row[3].X);
                fill(MakeRect(x0 - px(10), row[0].Y + px(8), x1 + px(10) + 1, row[0].Y + px(22) + 1),
                     Color{21, 40, 57, 255});
                const bool gauge = cover < 2 && side == special;
                if (gauge) fill(MakeRect(x0 - px(10), row[0].Y - px(2), x1 + px(10) + 1, row[0].Y + px(2) + 1),
                                Color{245, 150, 40, 255});
                const Color beans[4] = {gauge ? gold : blue, blue, dark, dark};
                for (int i = 0; i < 4; ++i) {
                    const auto& p = row[i];
                    const double ly = p.LY + (gauge ? ninja::EnergyGaugeRowOffset * 900 / 540 : 0);
                    const int y = area.MapHUDPixel(p.LX, ly, side == 1, 1600, 900).Y;
                    const int rx = px(4.8), ry = px(6.5);
                    for (int dy = -ry; dy <= ry; ++dy)
                        for (int dx = -rx; dx <= rx; ++dx)
                            if (detect::InBeadDiamond(0, 0, 2 * rx, 2 * ry, dx, dy))
                                img.SetRGBA(p.X + dx, y + dy, beans[i]);
                    want[side][i] = y;
                }
            }
            if (cover >= 2) {
                const int half = px(cover == 2 ? 3 : 9);
                const auto& row = rows[0];
                fill(MakeRect(row[0].X - px(10), row[0].Y - half, row[3].X + px(10) + 1, row[0].Y + half + 1),
                     cover == 2 ? Color{255, 255, 255, 255} : gold);
            }
            rgb::Engine e(layout, cfg.Vision);
            e.Prefer("duel");
            const Result r = e.AnalyzeAt(&img, 1700000000LL * Second);
            check(r.Beads.size() == 8, "energy gauge: eight slots");
            for (const BeadInfo& b : r.Beads) {
                const int side = b.Label[0] == 'R', i = b.Label[1] - '1';
                const bool covered = cover >= 2 && side == 0;
                const bool lit = i < 2, isGold = cover < 2 && side == special && i == 0;
                check(covered ? b.Unknown && !b.Lit
                              : !b.Unknown && b.Lit == lit && b.Gold == isGold && std::abs(b.Y - want[side][i]) <= 1,
                      "energy gauge row " + std::to_string(size.X) + " case " + std::to_string(cover) + " " + b.Label);
            }
            // The geometry reports the re-read row; its default boxes read it again.
            config::LayoutConfig saved = cfg.Layout;
            saved.Calibration = defaultBoxes(r);
            rgb::Engine again(std::make_shared<ConfiguredLayout>(detect::ModeAuto, saved), cfg.Vision);
            again.Prefer("duel");
            const Result r2 = again.AnalyzeAt(&img, 1700000000LL * Second);
            check(sameBeads(r2, r) && sameRegions(r2, r), "energy gauge: default boxes reproduce the row");
            for (int side = 0; side < 2; ++side) {
                std::vector<Point> centres;
                for (const BeadInfo& b : r.Beads)
                    if (b.Label[0] == "LR"[side]) centres.push_back(Pt(b.X, b.Y));
                check(r.Geometry[side].Beads == centres && r.Geometry[side].BeadBox.Width > 0 &&
                          r.Geometry[side].AvatarBox.Width > 0,
                      "energy gauge: geometry beads are the sampled centres");
            }
        }
    }
}
// Region calibration (docs/区域校准.md), mirrors internal/engine and
// internal/engine/rgb calibration tests: box transform for both profiles,
// unset = automatic, beads read on a HUD the automatic layout misses.
void testRegionCalibration() {
    config::Config cfg = config::Default();
    const int w = 2388, h = 1668;
    RGBA img = RGBA::New(MakeRect(0, 0, w, h));
    for (int y = 0; y < h; ++y)
        for (int x = 0; x < w; ++x) img.SetRGBA(x, y, Color{32, 32, 32, 255});
    ConfiguredLayout automatic(detect::ModeAuto, cfg.Layout);
    const detect::ContentArea area = automatic.ContentArea(&img).first;
    config::RegionCalibration lobby;
    lobby.Profile = "lobby";
    lobby.LeftBeads = config::NormalizedRect{.1, .1, .1, .1};
    cfg.Layout.Calibration = lobby;
    ConfiguredLayout ignored(detect::ModeAuto, cfg.Layout);
    for (const char* profile : {"camp", "duel"}) {
        const auto a = automatic.PositionsInImage(profile, &img, area), b = ignored.PositionsInImage(profile, &img, area);
        check(a.size() == b.size(), "unset calibration size");
        for (size_t i = 0; i < a.size(); ++i)
            check(a[i].X == b[i].X && a[i].Y == b[i].Y && a[i].Cal == nullptr && b[i].Cal == nullptr,
                  "unset calibration keeps automatic positions");
    }
    // Boxes around a device HUD drawn at 1.7 px per reference unit.
    config::RegionCalibration c;
    c.Profile = "duel";
    const double s = 1.7, pl = 77.0 / 3 * s, pr = 25 * s;
    c.LeftBeads = config::NormalizedRect{(330 - pl / 2) / w, (250 - 11.0) / h, 4 * pl / w, 22.0 / h};
    c.RightBeads = config::NormalizedRect{(2041 + pr / 2 - 4 * pr) / w, (250 - 11.0) / h, 4 * pr / w, 22.0 / h};
    cfg.Layout.Calibration = c;
    auto layout = std::make_shared<ConfiguredLayout>(detect::ModeAuto, cfg.Layout);
    const Color blue{40, 200, 255, 255}, dark{28, 54, 98, 255};
    const int rx = static_cast<int>(std::round(4.8 * s * 1600 / 960)), ry = static_cast<int>(std::round(6.5 * s * 1600 / 960));
    for (const char* profile : {"duel", "camp"}) {
        const config::LayoutProfile ref = cfg.Layout.Profile(profile);
        const auto positions = layout->PositionsInImage(profile, &img, area);
        check(positions.size() == 8, "calibrated slot count");
        for (const auto& p : positions) {
            const bool right = p.Side == "right";
            const config::NormalizedPoint n = (right ? ref.Right : ref.Left).NominalCenters[p.Idx];
            const double x = (right ? 2041.0 : 330.0) + s * (n.X * 1600 - (right ? 1423 : 172));
            const double y = 250.0 + s * (n.Y * 900 - 103);
            check(p.Cal != nullptr && std::abs(p.Cal->Scale - s) < 1e-9 &&
                      p.X == static_cast<int>(std::round(x)) && p.Y == static_cast<int>(std::round(y)),
                  std::string("calibrated transform ") + profile + " " + p.Side + std::to_string(p.Idx));
        }
    }
    // Draw duel beans (L: 2 lit, R: 3 lit) where the calibration says.
    int lit = 0;
    for (const auto& p : layout->PositionsInImage("duel", &img, area)) {
        const bool on = p.Idx < (p.Side == "right" ? 3 : 2);
        lit += on;
        for (int dy = -ry; dy <= ry; ++dy)
            for (int dx = -rx; dx <= rx; ++dx)
                if (detect::InBeadDiamond(0, 0, 2 * rx, 2 * ry, dx, dy)) img.SetRGBA(p.X + dx, p.Y + dy, on ? blue : dark);
    }
    rgb::Engine calibrated(layout, cfg.Vision);
    calibrated.Prefer("duel");
    const Result res = calibrated.AnalyzeAt(&img, 1700000000LL * Second);
    int read = 0, known = 0;
    for (const auto& b : res.Beads) {
        read += b.Lit && !b.Unknown;
        known += !b.Unknown;
    }
    check(res.Beads.size() == 8 && known == 8 && read == lit, "calibrated beans read");
    rgb::Engine plain(std::make_shared<ConfiguredLayout>(detect::ModeAuto, config::Default().Layout), cfg.Vision);
    plain.Prefer("duel");
    known = 0;
    for (const auto& b : plain.AnalyzeAt(&img, 1700000000LL * Second).Beads) known += !b.Unknown;
    check(known == 0, "automatic layout misses the device HUD");
    // A box drawn exactly around the implied portrait inverts AvatarRegion.
    for (double scale : {1280.0 / 960, 1.5, 2.0, 3.0}) {
        for (bool left : {true, false}) {
            const Rect want = ninja::AvatarRegion(Pt(int(400 * scale), int(62 * scale)), scale, left);
            const double side = 68.5 * scale;
            double got = 0;
            const Rect r = ninja::AvatarRegionFromBox(want.Min.X + (left ? 42 : 36) * scale - side / 2,
                                                      want.Min.Y + 49.5 * scale - side / 2, side, side, left, got);
            check(std::abs(got - scale) < 1e-9 && std::abs(r.Min.X - want.Min.X) <= 1 && std::abs(r.Min.Y - want.Min.Y) <= 1,
                  "avatar box inverts AvatarRegion");
        }
    }
}

// Special rows on calibrated sides (docs/区域校准.md 「校准值是标准忍者值」),
// mirrors internal/engine/rgb/calibration_special_test.go without the avatar
// catalog: the saved boxes are the ORDINARY standard rows of three devices the
// automatic layout misses, and every special row is derived from them at the
// side's calibrated scale: Minato/Itachi +13@540 (title, or the unidentified
// thin gauge), Itachi's right-HUD portrait check at the calibrated window,
// Xiayin +9@540 purple/red, Obito purple, Naruto red, Hashirama's six warm
// slots, Madara warm. Name strips are deterministic block patterns registered
// under the real template names (real NCC like SceneFixture, no repository
// assets); the store is cleared afterwards.
struct CalibDevice {
    const char* name;
    Point size;
    double x0[2], y0[2], s[2];  // duel bead 0 and scale (px per 1600x900 unit) per side
    const char* profile;          // the ordinary frame the boxes were drawn on
};

const Color kBlue{40, 200, 255, 255}, kDark{28, 54, 98, 255}, kGold{255, 200, 0, 255}, kWarm{240, 65, 18, 255},
    kPurple{220, 60, 250, 255}, kPurpleDark{40, 15, 80, 255}, kRed{240, 95, 80, 255}, kRedDark{40, 10, 15, 255};

struct Slot {
    Color c;
    bool lit, gold;
};
const Slot sB{kBlue, true, false}, sD{kDark, false, false}, sG{kGold, true, true}, sW{kWarm, true, false},
    sWG{kGold, true, false},  // the warm palette reads a gold core as a warm light
    sP{kPurple, true, false}, sPD{kPurpleDark, false, false}, sR{kRed, true, false}, sRD{kRedDark, false, false},
    sJRD{Color{100, 5, 5, 255}, false, false}; // 烬影绝踪 empty core, distinct from the old dim red.

struct CalibHUD {
    const CalibDevice& d;
    RGBA img;
    explicit CalibHUD(const CalibDevice& dev) : d(dev), img(RGBA::New(MakeRect(0, 0, dev.size.X, dev.size.Y))) {
        fill(img.Bounds(), Color{32, 32, 32, 255});
    }
    void fill(Rect r, Color c) {
        r = r.Intersect(img.Bounds());
        for (int y = r.Min.Y; y < r.Max.Y; ++y)
            for (int x = r.Min.X; x < r.Max.X; ++x) img.SetRGBA(x, y, c);
    }
    static const std::vector<config::NormalizedPoint>& centres(const std::string& profile, int side) {
        static const config::LayoutProfile camp = config::Default().Layout.Profile("camp"),
                                           duel = config::Default().Layout.Profile("duel");
        const config::LayoutProfile& p = profile == "duel" ? duel : camp;
        return side ? p.Right.NominalCenters : p.Left.NominalCenters;
    }
    double s960(int side) const { return d.s[side] * 1600 / 960; }
    // point maps a 1600x900 reference point through the side's transform.
    void point(int side, double x, double y, double& fx, double& fy) const {
        const config::NormalizedPoint c0 = centres("duel", side)[0];
        fx = d.x0[side] + d.s[side] * (x - c0.X * 1600);
        fy = d.y0[side] + d.s[side] * (y - c0.Y * 900);
    }
    void bead0(int side, const std::string& profile, double& x, double& y) const {
        const config::NormalizedPoint c = centres(profile, side)[0];
        point(side, c.X * 1600, c.Y * 900, x, y);
    }
    // beans draws one diamond per slot (5/6 extrapolated) dy@540 lower.
    std::vector<Point> beans(int side, const std::string& profile, double dy, const std::vector<Slot>& slots) {
        const auto& c = centres(profile, side);
        const double pitch = (c[3].X - c[0].X) * 1600 / 3, s = s960(side);
        const int rx = std::max(2, static_cast<int>(std::round(4.8 * s))), ry = std::max(3, static_cast<int>(std::round(6.5 * s)));
        std::vector<Point> out;
        for (size_t i = 0; i < slots.size(); ++i) {
            const double x = i < 4 ? c[i].X * 1600 : c[0].X * 1600 + static_cast<double>(i) * pitch;
            double fx = 0, fy = 0;
            point(side, x, c[0].Y * 900 + dy * 900 / 540, fx, fy);
            const Point p = Pt(static_cast<int>(std::round(fx)), static_cast<int>(std::round(fy)));
            for (int yy = -ry; yy <= ry; ++yy)
                for (int xx = -rx; xx <= rx; ++xx)
                    if (detect::InBeadDiamond(0, 0, 2 * rx, 2 * ry, xx, yy)) img.SetRGBA(p.X + xx, p.Y + yy, slots[i].c);
            out.push_back(p);
        }
        return out;
    }
    // beadBox is the player's box around the profile's four ordinary slots.
    config::NormalizedRect beadBox(int side, const std::string& profile) const {
        const auto& c = centres(profile, side);
        double x0 = 0, y0 = 0;
        bead0(side, profile, x0, y0);
        const double pitch = std::abs(c[3].X - c[0].X) * 1600 / 3 * d.s[side], height = 13 * s960(side);
        const double left = side ? x0 + pitch / 2 - 4 * pitch : x0 - pitch / 2;
        const double W = d.size.X, H = d.size.Y;
        return config::NormalizedRect{left / W, (y0 - height / 2) / H, 4 * pitch / W, height / H};
    }
    // portraitBox is the diamond portrait frame's bounding box (frame pixels).
    void portraitBox(int side, const std::string& profile, double& x, double& y, double& w) const {
        double bx = 0, by = 0;
        bead0(side, profile, bx, by);
        const double s = s960(side), half = 68.5 * s / 2;
        x = bx + (side ? 41.0 : -38.0) * s - half;
        y = by - 12.5 * s - half;
        w = 2 * half;
    }
    config::NormalizedRect portraitRect(int side, const std::string& profile) const {
        double x = 0, y = 0, w = 0;
        portraitBox(side, profile, x, y, w);
        return config::NormalizedRect{x / d.size.X, y / d.size.Y, w / d.size.X, w / d.size.Y};
    }
    void stamp(const std::string& key, double scale, Point at) {
        const auto asset = AssetStore::Instance().Image(key);
        const Gray g = match::ToGrayAsset(*asset);
        const Gray s = match::ScaleGray(&g, static_cast<int>(std::round(g.Bounds().Dx() * scale)),
                                        static_cast<int>(std::round(g.Bounds().Dy() * scale)));
        for (int y = 0; y < s.Bounds().Dy(); ++y)
            for (int x = 0; x < s.Bounds().Dx(); ++x) {
                const uint8_t v = s.GrayAt(x, y);
                img.SetRGBA(at.X + x, at.Y + y, Color{v, v, v, 255});
            }
    }
    // title stamps a name strip above bead 0 like the real HUD.
    void title(int side, const std::string& profile, const std::string& file) {
        const std::string key = "ninja_templates/" + file + ".png";
        const double s = s960(side);
        double bx = 0, by = 0;
        bead0(side, profile, bx, by);
        const int w = static_cast<int>(std::round(AssetStore::Instance().Image(key)->Width * s));
        const int x = side ? static_cast<int>(std::round(bx - 8 * s)) - w : static_cast<int>(std::round(bx + 8 * s));
        stamp(key, s, Pt(x, static_cast<int>(std::round(by - 53.8 * s))));
    }
    // itachiPortrait stamps the right-HUD portrait (8, 9) units inside the
    // portrait window of this profile's frame box.
    void itachiPortrait(const std::string& profile) {
        double x = 0, y = 0, w = 0, scale = 0;
        portraitBox(1, profile, x, y, w);
        const Rect window = ninja::AvatarRegionFromBox(x, y, w, w, false, scale);
        stamp("ninja_templates/itachi_hyakusen_portrait.png", s960(1),
              window.Min.Add(Pt(static_cast<int>(std::round(8 * scale)), static_cast<int>(std::round(9 * scale)))));
    }
    // gauge is the thin orange energy gauge (±2@540) ON the standard row.
    void gauge(int side, const std::string& profile) {
        const auto& c = centres(profile, side);
        const double s = s960(side);
        double x0 = 0, y = 0, x3 = 0, y3 = 0;
        point(side, c[0].X * 1600, c[0].Y * 900, x0, y);
        point(side, c[3].X * 1600, c[3].Y * 900, x3, y3);
        const double outer = side ? x0 + 8 * s : x0 - 8 * s, inner = side ? x3 - 10 * s : x3 + 10 * s;
        const int cy = static_cast<int>(std::round(y)), half = static_cast<int>(std::round(2 * s));
        fill(MakeRect(static_cast<int>(std::round(std::min(outer, inner))), cy - half,
                      static_cast<int>(std::round(std::max(outer, inner))) + 1, cy + half + 1),
             Color{245, 150, 40, 255});
    }
    // healthBar (three sloping scanlines from bead 0 inwards) and the dark
    // scenery measured 8..22@540 below real rows.
    void healthBarAndScenery(int side, const std::string& profile) {
        const auto& c = centres(profile, side);
        double bx = 0, by = 0, x3 = 0, y = 0, hx = 0, hy = 0;
        bead0(side, profile, bx, by);
        point(side, c[3].X * 1600, c[3].Y * 900, x3, y);
        point(side, c[0].X * 1600, profile == "camp" ? 70 : 74, hx, hy);
        const double s = d.s[side], s9 = s960(side);
        const int cy = static_cast<int>(std::round(hy)), step = std::max(1, static_cast<int>(std::round(s)));
        const int length = static_cast<int>(200 * s), x = static_cast<int>(std::round(bx));
        for (int row = -1; row <= 1; ++row) {
            const int a = side ? x - length : x - row * step, b = side ? x + row * step + 1 : x + length;
            fill(MakeRect(a, cy + row * step, b, cy + row * step + 1), Color{240, 70, 10, 255});
        }
        fill(MakeRect(static_cast<int>(std::round(std::min(bx, x3) - 10 * s9)), static_cast<int>(std::round(by + 8 * s9)),
                      static_cast<int>(std::round(std::max(bx, x3) + 10 * s9)) + 1, static_cast<int>(std::round(by + 22 * s9)) + 1),
             Color{21, 40, 57, 255});
    }
};

// registerPattern adds a gray block pattern (4px blocks survive the reader's
// half-scale coarse locator) as a non-premultiplied asset.
void registerPattern(const std::string& file, int w, int h, uint32_t seed) {
    std::vector<uint8_t> px(static_cast<size_t>(4 * w * h));
    for (int y = 0; y < h; ++y)
        for (int x = 0; x < w; ++x) {
            uint32_t v = (static_cast<uint32_t>(x / 4) * 73856093u) ^ (static_cast<uint32_t>(y / 4) * 19349663u) ^ (seed * 83492791u);
            v = (v * 2654435761u) >> 24;
            uint8_t* p = &px[static_cast<size_t>(4 * (y * w + x))];
            p[0] = p[1] = p[2] = static_cast<uint8_t>(v);
            p[3] = 255;
        }
    AssetStore::Instance().AddImage("ninja_templates/" + file + ".png", w, h, px.data(), static_cast<size_t>(4 * w));
}

void testRegionCalibrationSpecialRows() {
    const config::Config cfg = config::Default();
    const struct {
        const char* file;
        int w, h;
    } strips[] = {{"minato_kyubi", 180, 21}, {"itachi_hyakusen", 167, 21}, {"itachi_hyakusen_portrait", 71, 71},
                  {"sasuke_xiayin", 167, 20}, {"obito", 172, 22}, {"naruto", 172, 23}, {"hashirama", 146, 20},
                  {"madara", 148, 21}};
    uint32_t seed = 1;
    for (const auto& strip : strips) registerPattern(strip.file, strip.w, strip.h, seed++);
    const CalibDevice devices[] = {
        {"tablet-2388x1668", Pt(2388, 1668), {330, 2041}, {250, 250}, {1.7, 1.7}, "duel"},
        {"ultrawide-3440x1440", Pt(3440, 1440), {535.2, 2956.8}, {164.8, 164.8}, {1.6, 1.6}, "camp"},
        {"tablet-2560x1600", Pt(2560, 1600), {318, 2200}, {190, 180}, {1.78, 1.70}, "duel"},
    };
    struct Variant {
        const char* name;
        std::string ninja;
        const char* title;
        bool itachi, gauge, rightOnly, portraits;
        double offset;
        std::vector<std::vector<Slot>> patterns;
    };
    const double e = ninja::EnergyGaugeRowOffset;
    const std::vector<Variant> variants = {
        {"minato-title", ninja::MinatoKyubi, "minato_kyubi", false, true, false, false, e, {{sG, sB, sD, sD}, {sB, sB, sB, sD}, {sD, sD, sD, sD}, {sG, sG, sG, sG}}},
        {"minato-gauge-only", "", "", false, true, false, false, e, {{sG, sG, sD, sD}, {sB, sB, sB, sB}, {sB, sD, sD, sD}, {sD, sD, sD, sD}}},
        {"itachi-title-portrait-box", ninja::ItachiHyakusen, "itachi_hyakusen", true, true, true, true, e, {{sB, sB, sG, sD}, {sD, sD, sD, sD}}},
        {"itachi-title-beads-only", ninja::ItachiHyakusen, "itachi_hyakusen", true, true, true, false, e, {{sG, sG, sG, sD}, {sB, sD, sD, sD}}},
        {"xiayin-purple", ninja::SasukeXiayin, "sasuke_xiayin", false, false, false, false, 9, {{sP, sP, sPD, sPD}, {sP, sP, sP, sP}, {sP, sPD, sPD, sPD}, {sP, sP, sP, sD}}},
        {"xiayin-red", ninja::SasukeXiayin, "sasuke_xiayin", false, false, false, false, 9, {{sR, sRD, sRD, sRD}, {sR, sR, sR, sRD}, {sJRD, sJRD, sJRD, sJRD}, {sR, sR, sJRD, sJRD}}},
        {"obito", ninja::Obito, "obito", false, false, false, false, 0, {{sP, sP, sPD, sD}, {sP, sP, sP, sPD}, {sPD, sPD, sPD, sPD}}},
        {"naruto", ninja::Naruto, "naruto", false, false, false, false, 0, {{sR, sR, sRD, sD}, {sR, sR, sR, sR}, {sR, sRD, sRD, sRD}}},
        {"hashirama", ninja::Hashirama, "hashirama", false, false, false, false, 0, {{sW, sW, sB, sW, sD, sD}, {sW, sW, sW, sW, sW, sD}, {sB, sB, sD, sD, sD, sD}, {sW, sWG, sW, sW, sW, sW}}},
        {"madara", ninja::Madara, "madara", false, false, false, false, 0, {{sW, sB, sD, sD}, {sW, sW, sW, sW}, {sWG, sW, sW, sD}}},
    };
    const std::vector<std::vector<Slot>> ordinaryRows = {{sB, sB, sD, sD}, {sG, sG, sG, sG}, {sG, sB, sB, sD}, {sD, sD, sD, sD}, {sB, sB, sB, sB}};
    auto analyze = [&](const config::RegionCalibration& c, const RGBA& img) {
        config::LayoutConfig layout = cfg.Layout;
        layout.Calibration = c;
        rgb::Engine e(std::make_shared<ConfiguredLayout>(detect::ModeAuto, layout), cfg.Vision);
        return e.AnalyzeAt(&img, 1700000000LL * Second);
    };
    // wantRow: labels, states, gold flags and sampled centres (±1px).
    auto wantRow = [](const Result& r, int side, const std::vector<Slot>& slots, const std::vector<Point>& centres,
                      const std::string& what) {
        size_t n = 0;
        for (const BeadInfo& b : r.Beads) {
            if (b.Label.empty() || b.Label[0] != "LR"[side]) continue;
            const size_t i = static_cast<size_t>(std::stoi(b.Label.substr(1)) - 1);
            check(i < slots.size(), what + ": slot " + b.Label);
            ++n;
            check(!b.Unknown && b.Lit == slots[i].lit && b.Gold == slots[i].gold &&
                      std::abs(b.X - centres[i].X) <= 1 && std::abs(b.Y - centres[i].Y) <= 1,
                  what + ": " + b.Label);
        }
        check(n == slots.size(), what + ": slot count");
    };
    // The reported bead box is the standard box of this frame's profile, and
    // the sampled row sits drop px below it.
    auto wantStandard = [](const Result& r, int side, const CalibHUD& h, const std::string& profile, double drop,
                           const std::string& what) {
        const config::NormalizedRect got = r.Geometry[side].BeadBox, want = h.beadBox(side, profile);
        const double W = h.d.size.X, H = h.d.size.Y;
        check(std::abs(got.X - want.X) * W <= .01 && std::abs(got.Width - want.Width) * W <= .01 &&
                  std::abs((got.Y + got.Height / 2) - (want.Y + want.Height / 2)) * H <= .01,
              what + ": standard bead box");
        double sum = 0;
        for (int i = 0; i < 4; ++i) sum += r.Geometry[side].Beads[static_cast<size_t>(i)].Y;
        check(std::abs(sum / 4 - (got.Y + got.Height / 2) * H - drop) <= 1, what + ": row drop");
    };
    int cases = 0;
    for (size_t di = 0; di < 3; ++di) {
        const CalibDevice& d = devices[di];
        const CalibHUD ref(d);
        config::RegionCalibration beadsOnly;
        beadsOnly.Profile = d.profile;
        beadsOnly.LeftBeads = ref.beadBox(0, d.profile);
        beadsOnly.RightBeads = ref.beadBox(1, d.profile);
        config::RegionCalibration full = beadsOnly;
        full.LeftAvatar = ref.portraitRect(0, d.profile);
        full.RightAvatar = ref.portraitRect(1, d.profile);
        for (int pi = 0; pi < 2; ++pi) {
            const std::string profile = pi ? "duel" : "camp";
            for (int side = 0; side < 2; ++side) {
                for (const Variant& v : variants) {
                    if (v.rightOnly && side == 0) continue;
                    const std::string what = std::string(d.name) + "/" + profile + "/" + "LR"[side] + "/" + v.name;
                    const std::vector<Slot>& slots = v.patterns[(di * 4 + static_cast<size_t>(pi * 2 + side)) % v.patterns.size()];
                    const std::vector<Slot>& others = ordinaryRows[(di + static_cast<size_t>(pi + side)) % ordinaryRows.size()];
                    CalibHUD h(d);
                    h.healthBarAndScenery(0, profile);
                    h.healthBarAndScenery(1, profile);
                    if (v.gauge) h.gauge(side, profile);
                    const auto centres = h.beans(side, profile, v.offset, slots);
                    const auto otherCentres = h.beans(1 - side, profile, 0, others);
                    if (*v.title) h.title(side, profile, v.title);
                    if (v.itachi) h.itachiPortrait(profile);
                    const Result r = analyze(v.portraits ? full : beadsOnly, h.img);
                    const std::string names[2] = {r.LeftNinja, r.RightNinja};
                    const int slotCount[2] = {r.LeftSlots, r.RightSlots};
                    check(r.LayoutProfile == profile && names[side] == v.ninja && names[1 - side].empty() &&
                              slotCount[side] == static_cast<int>(slots.size()) && slotCount[1 - side] == 4,
                          what + ": profile/names/slots");
                    wantRow(r, side, slots, centres, what);
                    wantRow(r, 1 - side, others, otherCentres, what + " other side");
                    wantStandard(r, side, h, profile, v.offset * h.s960(side), what);
                    wantStandard(r, 1 - side, h, profile, 0, what + " other side");
                    if (v.ninja.empty() && di != 1) {
                        // The automatic scale would re-read a different row.
                        const double automatic = ConfiguredLayout(detect::ModeAuto, cfg.Layout).ContentArea(&h.img).first.HUDScale(960, 540);
                        check(std::abs(std::round(v.offset * automatic) - std::round(v.offset * h.s960(side))) >= 2,
                              what + ": the device scale discriminates");
                    }
                    // The reported boxes are standard: saving them reproduces the analysis.
                    const Result again = analyze(defaultBoxes(r), h.img);
                    check(sameBeads(again, r) && sameRegions(again, r) && again.LeftNinja == r.LeftNinja &&
                              again.RightNinja == r.RightNinja,
                          what + ": saved reported boxes");
                    ++cases;
                }
            }
            // Controls: the ordinary frame under the same calibration reads its
            // standard rows; boxes misdrawn by a few px or a quarter pitch
            // sideways never derive a special row, even from a gold row.
            const std::vector<Slot> gold = {sG, sG, sG, sG};
            const std::vector<Slot>& mixed = ordinaryRows[std::vector<size_t>{0, 2, 3, 4}[(di * 2 + static_cast<size_t>(pi)) % 4]];
            const std::vector<Slot>* rows[2] = {&gold, &mixed};
            if ((di + static_cast<size_t>(pi)) % 2 == 1) std::swap(rows[0], rows[1]);
            CalibHUD h(d);
            std::vector<Point> centres[2];
            for (int side = 0; side < 2; ++side) {
                h.healthBarAndScenery(side, profile);
                centres[side] = h.beans(side, profile, 0, *rows[side]);
            }
            const std::string what = std::string(d.name) + "/" + profile + "/ordinary";
            const Result r = analyze(full, h.img);
            check(r.LayoutProfile == profile && r.LeftNinja.empty() && r.RightNinja.empty() && r.LeftSlots == 4 &&
                      r.RightSlots == 4,
                  what);
            for (int side = 0; side < 2; ++side) {
                wantRow(r, side, *rows[side], centres[side], what);
                wantStandard(r, side, h, profile, 0, what);
            }
            const Result again = analyze(defaultBoxes(r), h.img);
            check(sameBeads(again, r) && sameRegions(again, r), what + ": saved reported boxes");
            const double W = d.size.X, H = d.size.Y;
            const struct {
                double dx, dy, scale, pitches;
            } misdrawn[] = {{3, 3, 1, 0}, {-3, -2, 1.03, 0}, {2, -3, .97, 0}, {-2, 4, 1, 0}, {0, 0, 1, .25}, {0, 2, 1, -.25}};
            for (const auto& m : misdrawn) {
                auto off = [&](const config::NormalizedRect& b, double scale, double pitches) {
                    const double cx = b.X + b.Width / 2, cy = b.Y + b.Height / 2, w = b.Width * scale, hh = b.Height * scale;
                    return config::NormalizedRect{cx - w / 2 + m.dx / W + pitches * b.Width / 4, cy - hh / 2 + m.dy / H, w, hh};
                };
                config::RegionCalibration c = full;
                c.LeftBeads = off(*full.LeftBeads, m.scale, m.pitches);
                c.RightBeads = off(*full.RightBeads, m.scale, m.pitches);
                c.LeftAvatar = off(*full.LeftAvatar, 1, 0);
                c.RightAvatar = off(*full.RightAvatar, 1, 0);
                const Result bad = analyze(c, h.img);
                check(bad.LeftSlots == 4 && bad.RightSlots == 4 && bad.LeftNinja.empty() && bad.RightNinja.empty(),
                      what + ": misdrawn slots/names");
                for (const BeadInfo& b : bad.Beads) {
                    const int side = b.Label[0] == 'R', i = b.Label[1] - '1';
                    if (bad.LayoutProfile != profile) {
                        check(b.Unknown, what + ": misdrawn other profile reads nothing");
                        continue;
                    }
                    const Slot& want = (*rows[side])[static_cast<size_t>(i)];
                    check(std::abs(b.Y - centres[side][static_cast<size_t>(i)].Y) <= 6 &&
                              (b.Unknown || (b.Lit == want.lit && b.Gold == want.gold)),
                          what + ": misdrawn " + b.Label + " no special row, no contradicting vote");
                }
            }
        }
    }
    check(cases == 3 * 2 * (2 * 10 - 2), "calibrated special rows: case count");
    AssetStore::Instance().Clear();
    std::cout << "calibrated special rows: " << cases << " variant frames + 6 ordinary frames x 7 calibrations, "
              << checks << " checks so far\n";
}

// Per-frame geometry (docs/区域校准.md 每帧几何), mirrors
// internal/engine/configured_layout_geometry_test.go, internal/ninja/avatar_box_test.go
// and internal/frame/source_test.go.
void testFrameGeometry() {
    const config::Config cfg = config::Default();
    const auto f32 = [](config::NormalizedRect r) {
        return config::NormalizedRect{double(float(r.X)), double(float(r.Y)), double(float(r.Width)), double(float(r.Height))};
    };
    // Default bead boxes saved unchanged (and as float32) reproduce every row.
    config::RegionCalibration existing;
    existing.Profile = "duel";
    existing.LeftBeads = config::NormalizedRect{.127, .143, .081, .019};
    existing.RightBeads = config::NormalizedRect{.79, .151, .07, .02};
    int corrected = 0;
    std::vector<std::string> inconsistent;
    const Rect frames[] = {MakeRect(0, 0, 1280, 720),  MakeRect(0, 0, 1440, 900),  MakeRect(0, 0, 1600, 900),
                           MakeRect(0, 0, 1680, 1050), MakeRect(0, 0, 1920, 1080), MakeRect(0, 0, 2160, 1080),
                           MakeRect(0, 0, 2400, 1080), MakeRect(0, 0, 2400, 1350), MakeRect(0, 0, 2388, 1668),
                           MakeRect(0, 0, 2880, 1800), MakeRect(0, 0, 3440, 1440), MakeRect(17, 23, 17 + 2340, 23 + 1080)};
    for (const Rect& bounds : frames) {
        for (const std::string profile : {"camp", "duel"}) {
            for (bool calibrated : {false, true}) {
                const std::string name = std::to_string(bounds.Dx()) + "x" + std::to_string(bounds.Dy()) + "/" + profile;
                config::LayoutConfig layoutCfg = cfg.Layout;
                if (calibrated) layoutCfg.Calibration = existing;
                ConfiguredLayout l(detect::ModeAuto, layoutCfg);
                RGBA img = RGBA::New(bounds);
                if (bounds.Min == Point{})
                    for (int y = bounds.Min.Y; y < bounds.Max.Y; ++y)
                        for (int x = bounds.Min.X; x < bounds.Max.X; ++x) img.SetRGBA(x, y, Color{32, 32, 32, 255});
                const detect::ContentArea area = l.ContentArea(&img).first;
                check((bounds.Min != Point{}) != (area.X == bounds.Min.X), "geometry: letterboxed offset frame");
                // Health bars move wide rows inward (HP-bar x-correction).
                const double s = area.HUDScale(1600, 900);
                const int shift = static_cast<int>(std::round(14 * s)), step = std::max(1, static_cast<int>(std::round(s)));
                const int cy = area.Y + static_cast<int>(std::round((profile == "camp" ? 70 : 74) * s));
                const auto plain = l.PositionsIn(profile, area);
                for (const auto& first : plain) {
                    if (first.Idx != 0) continue;
                    const int direction = first.Side == "right" ? 1 : -1;
                    for (int row = -1; row <= 1; ++row) {
                        const int x = first.X - direction * shift + direction * row * step, length = static_cast<int>(200 * s);
                        const int x0 = direction == 1 ? x - length + 1 : x, x1 = direction == 1 ? x + 1 : x + length;
                        for (int px = x0; px < x1; ++px) img.SetRGBA(px, cy + row * step, Color{240, 70, 10, 255});
                    }
                }
                const auto want = l.PositionsInImage(profile, &img, area);
                corrected += !calibrated && want[0].X != plain[0].X;
                std::vector<detect::BeadPosition> rows[2];
                for (const auto& p : want) rows[p.Side == "right"].push_back(p);
                config::NormalizedRect boxes[2];
                bool exact[2];
                for (int side = 0; side < 2; ++side) {
                    const auto& row = rows[side];
                    config::NormalizedRect& box = boxes[side];
                    const bool ok = l.DefaultBeadBox(profile, row, img.Bounds(), area, box);
                    const double w = bounds.Dx(), h = bounds.Dy(), pitch = box.Width * w / 4;
                    const double x0 = bounds.Min.X + box.X * w, x1 = bounds.Min.X + (box.X + box.Width) * w;
                    check(ok && box.X >= 0 && box.Y >= 0 && box.X + box.Width <= 1 && box.Y + box.Height <= 1 &&
                              std::abs(box.Height * h - pitch) <= 1e-9 &&
                              std::abs(bounds.Min.Y + (box.Y + box.Height / 2) * h - row[0].Y) <= .5 &&
                              std::min(row[0].X, row[3].X) >= x0 + pitch / 2 - .5 &&
                              std::max(row[0].X, row[3].X) <= x1 - pitch / 2 + .5,
                          "geometry: bead box encloses " + name);
                    // One bead-0 point rounding every centre back (with the margin)?
                    const double rs = detect::RowHUDScale(row, area, 1600, 900);
                    double xlo = -1e300, xhi = 1e300, ylo = -1e300, yhi = 1e300;
                    for (const auto& b : row) {
                        const double dx = rs * (b.LX - row[0].LX), dy = rs * (b.LY - row[0].LY);
                        xlo = std::max(xlo, b.X - .5 - dx), xhi = std::min(xhi, b.X + .5 - dx);
                        ylo = std::max(ylo, b.Y - .5 - dy), yhi = std::min(yhi, b.Y + .5 - dy);
                    }
                    exact[side] = xhi - xlo > 2e-3 && yhi - ylo > 2e-3;
                    if (!exact[side]) inconsistent.push_back(name + "/" + row[0].Side + "/" + std::to_string(calibrated));
                }
                for (bool single : {false, true}) {
                    config::LayoutConfig saved = cfg.Layout;
                    config::RegionCalibration c;
                    c.Profile = profile;
                    c.LeftBeads = single ? f32(boxes[0]) : boxes[0];
                    c.RightBeads = single ? f32(boxes[1]) : boxes[1];
                    saved.Calibration = c;
                    const auto got = ConfiguredLayout(detect::ModeAuto, saved).PositionsInImage(profile, &img, area);
                    check(got.size() == want.size(), "geometry: saved box slot count");
                    std::vector<detect::BeadPosition> gotRows[2];
                    for (size_t i = 0; i < got.size(); ++i) {
                        const int dx = got[i].X - want[i].X, dy = got[i].Y - want[i].Y;
                        // No exact box: bead 0 (the name/portrait anchor) stays exact.
                        const bool loose = !exact[got[i].Side == "right"] && got[i].Idx > 0 && std::abs(dx) <= 1 && std::abs(dy) <= 1;
                        check(((dx == 0 && dy == 0) || loose) && detect::CalBeads(got[i].Cal),
                              "geometry: saved box reproduces " + name + " " + got[i].Side + std::to_string(got[i].Idx));
                        gotRows[got[i].Side == "right"].push_back(got[i]);
                    }
                    for (int side = 0; side < 2; ++side) {
                        for (const auto& ref : {Pt(1600, 900), Pt(1920, 1080), Pt(960, 540)}) {
                            const double a = detect::RowHUDScale(rows[side], area, ref.X, ref.Y);
                            const double b = detect::RowHUDScale(gotRows[side], area, ref.X, ref.Y);
                            check(std::abs(a - b) <= (single ? 1e-6 : 1e-12) * a, "geometry: saved box scale " + name);
                        }
                    }
                }
            }
        }
    }
    check(corrected == 6, "geometry: HP-bar x-correction on every wide frame");
    check(inconsistent == std::vector<std::string>{"1440x900/camp/left/0", "2400x1350/camp/left/0"},
          "geometry: rows without an exact box");
    // Default avatar boxes convert back to their window and scale; only the
    // 38s/62s double-tie scales (1.25, 1.75) give a window 1px shorter.
    std::vector<double> scales = {1280.0 / 960, 1.25, 1.5, 1.75, 2, 2.4875, 3};
    for (double s = .5; s < 4; s += .0137) scales.push_back(s);
    int tall = 0;
    for (double scale : scales) {
        for (Point first : {Pt(155, 61), Pt(402, 125), Pt(2041, 250), Pt(3001, 20)}) {
            for (bool left : {true, false}) {
                const Rect window = ninja::AvatarRegion(first, scale, left);
                double x = 0, y = 0, w = 0, h = 0;
                ninja::AvatarBoxFromRegion(window, scale, left, x, y, w, h);
                check(w == h && std::abs(w - 68.5 * scale) <= 1e-9, "geometry: square avatar box");
                for (bool single : {false, true}) {
                    const auto g = [&](double v) { return single ? double(float(v)) : v; };
                    double gotScale = 0;
                    const Rect got = ninja::AvatarRegionFromBox(g(x), g(y), g(w), g(h), left, gotScale);
                    check(std::abs(gotScale - scale) <= 1e-6 * scale, "geometry: avatar box scale");
                    if (got == window) continue;
                    check(std::fmod(scale * 4, 2) == 1 && got.Min == window.Min && got.Max.X == window.Max.X &&
                              got.Max.Y == window.Max.Y - 1,
                          "geometry: avatar box window");
                    ++tall;
                }
            }
        }
    }
    check(tall == 2 * 2 * 4 * 2, "geometry: tie windows only at scales 1.25 and 1.75");
    // A frame reused from the duplicate cache carries the geometry it reuses.
    struct GeometryEngine : Engine {
        int calls = 0;
        Result AnalyzeAt(const RGBA*, TimeNs) override {
            ++calls;
            Result r;
            r.Name = "geometry";
            r.Geometry[1].Beads = {Pt(300, 40), Pt(280, 40)};
            r.Geometry[1].NameROI = MakeRect(1, 2, 3, 4);
            r.Geometry[1].BeadBox = config::NormalizedRect{.7, .1, .2, .05};
            return r;
        }
    } eng;
    RGBA still = RGBA::New(MakeRect(0, 0, 400, 250));
    frame::DedupedAnalysis d;
    const auto first = d.analyze(&still, &eng, detect::ModeStretch, Second, Second, "sdk");
    const auto second = d.analyze(&still, &eng, detect::ModeStretch, 2 * Second, 2 * Second, "sdk");
    check(eng.calls == 1 && second.Reused && first.Res.Geometry[1].Beads == second.Res.Geometry[1].Beads &&
              second.Res.Geometry[1].NameROI == MakeRect(1, 2, 3, 4) && second.Res.Geometry[1].BeadBox.X == .7 &&
              second.Res.Geometry[0].Beads.empty(),
          "geometry: reused frame carries the geometry");
}
} // namespace

int main() {
    testXiayinJinyingSkin();
    testEnergyGaugeRow();  // first: independent of the scene/gate checks below
    testRegionCalibration();
    testRegionCalibrationSpecialRows();
    testFrameGeometry();
    testCompleteHUDAndGated();
    testIdentifiedEntry();
    testStaleLayoutBinding();
    testStartFight();
    testSupportHints();
    std::cout << "HUD start/continuation regressions: " << checks << " checks passed\n";
}
