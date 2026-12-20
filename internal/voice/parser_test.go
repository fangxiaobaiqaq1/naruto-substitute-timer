package voice

import (
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"narutotimer/internal/catalog"
	"narutotimer/internal/config"
)

func TestPhraseToPPinyinAndKWSKeywords(t *testing.T) {
	cases := []struct {
		in   string
		want string
		syls int
	}{
		{"曼波", "m àn b ō", 2},
		{"一技能", "y ī j ì n éng", 3},
		{"二技能", "èr j ì n éng", 3},
		{"1", "y ī", 1},
		{"2", "èr", 1},
		{"1技能", "y ī j ì n éng", 3},
		{"霸体", "b à t ǐ", 2},
		{"气旋", "q ì x uán", 2},
		{"飞雷神", "f ēi l éi sh én", 3},
		{"通灵", "t ōng l íng", 2},
	}
	for _, tc := range cases {
		got, syls, ok := PhraseToPPinyin(tc.in)
		if !ok || got != tc.want || syls != tc.syls {
			t.Errorf("PhraseToPPinyin(%q) = (%q, %d, %v), want (%q, %d, true)", tc.in, got, syls, ok, tc.want, tc.syls)
		}
	}

	buf := BuildKWSKeywords([]string{"曼波", "1", "一技能"}, 0.25)
	if !strings.Contains(buf, "m àn b ō :1.50 #0.25 @曼波") {
		t.Fatalf("missing 曼波 line in KWS buffer:\n%s", buf)
	}
	if !strings.Contains(buf, "y ī :1.00 #0.45 @1") {
		t.Fatalf("expected conservative threshold for 1-syllable trigger '1':\n%s", buf)
	}
}

func TestParserCustomAliasesAndPerNinjaNicknames(t *testing.T) {
	p := NewParser(catalog.DefaultSkillBook())
	p.ApplyCustom(CustomKeywords{
		Skill1:        []string{"曼波", "1"},
		Skill2:        []string{"2"},
		OpponentNinja: "波风水门[百战]",
		NinjaOverrides: map[string]config.NinjaCooldownOverride{
			"波风水门[百战]": {
				Skill1Aliases: []string{"飞雷神", "苦无"},
				Skill2Aliases: []string{"丸子"},
			},
		},
		ScrollOverrides: map[string]config.ScrollCooldownOverride{
			"霸体": {Seconds: 32, Aliases: []string{"金身"}},
		},
	})

	cases := []struct {
		in         string
		wantKind   CommandKind
		wantScroll string
	}{
		{"曼波", CommandSkill1, ""},
		{"1", CommandSkill1, ""},
		{"2", CommandSkill2, ""},
		{"飞雷神", CommandSkill1, ""},
		{"苦无", CommandSkill1, ""},
		{"丸子", CommandSkill2, ""},
		{"金身", CommandScrollNamed, "霸体"},
		{"一技能", CommandSkill1, ""},
		{"二技能", CommandSkill2, ""},
		{"秘卷", CommandScroll, ""},
		{"密卷", CommandScroll, ""},
		{"霸体", CommandScrollNamed, "霸体"},
		{"气旋", CommandScrollNamed, "气旋"},
		{"解术散", CommandScrollNamed, "解术·散"},
		{"交散", CommandScrollNamed, "解术·散"},
		{"查克拉", CommandScrollNamed, "查克拉"},
		{"通灵", CommandSummon, ""},
		{"熊猫", CommandSummon, ""},
		{"重置副计时", CommandReset, ""},
		{"无关的话", CommandNone, ""},
	}
	for _, tc := range cases {
		cmd := p.Parse(tc.in)
		if cmd.Kind != tc.wantKind || cmd.ScrollName != tc.wantScroll {
			t.Errorf("Parse(%q) = %+v, want kind=%v scroll=%q", tc.in, cmd, tc.wantKind, tc.wantScroll)
		}
	}

	kws := p.ActiveKWSKeywords(0.25)
	for _, want := range []string{"@曼波", "@飞雷神", "@丸子", "@金身", "@1", "@2"} {
		if !strings.Contains(kws, want) {
			t.Errorf("active KWS keywords missing %q", want)
		}
	}

	for _, ph := range p.GrammarPhrases() {
		if utf8.RuneCountInString(ph) < 2 {
			t.Errorf("single-rune phrase %q should not be in legacy SAPI grammar", ph)
		}
	}
}

func TestDebouncer(t *testing.T) {
	d := NewDebouncer(1200 * time.Millisecond)
	t0 := time.Date(2026, 12, 18, 21, 0, 0, 0, time.UTC)

	if !d.Allow(CommandSkill1, t0) {
		t.Fatal("first skill1 should be allowed")
	}
	if d.Allow(CommandSkill1, t0.Add(500*time.Millisecond)) {
		t.Fatal("duplicate skill1 within window should be blocked")
	}
	if !d.Allow(CommandSkill2, t0.Add(500*time.Millisecond)) {
		t.Fatal("different slot skill2 should be allowed")
	}
	if !d.Allow(CommandSkill1, t0.Add(1300*time.Millisecond)) {
		t.Fatal("skill1 after debounce window should be allowed")
	}

	if !d.Allow(CommandScrollNamed, t0) {
		t.Fatal("first named scroll should be allowed")
	}
	if d.Allow(CommandScroll, t0.Add(400*time.Millisecond)) {
		t.Fatal("generic scroll right after named scroll should be debounced")
	}
}

func TestFuzzyPinyinHomophonesAndStreamingScan(t *testing.T) {
	p := NewParser(catalog.DefaultSkillBook())
	p.ApplyCustom(CustomKeywords{
		Skill1:        []string{"曼波", "1"},
		Skill2:        []string{"2"},
		OpponentNinja: "波风水门[百战]",
		NinjaOverrides: map[string]config.NinjaCooldownOverride{
			"波风水门[百战]": {Skill1Aliases: []string{"飞雷神"}},
		},
	})

	// Real-world ASR homophones & dialect accents MUST all match cleanly!
	homophones := []struct {
		in         string
		wantKind   CommandKind
		wantScroll string
	}{
		{"漫波", CommandSkill1, ""},
		{"慢播", CommandSkill1, ""},
		{"而技能", CommandSkill2, ""},
		{"二记能", CommandSkill2, ""},
		{"2技能", CommandSkill2, ""},
		{"通林", CommandSummon, ""},
		{"同林", CommandSummon, ""},
		{"统领", CommandSummon, ""},
		{"密卷", CommandScroll, ""},
		{"迷卷", CommandScroll, ""},
		{"米卷", CommandScroll, ""},
		{"把题", CommandScrollNamed, "霸体"},
		{"起旋", CommandScrollNamed, "气旋"},
		{"擦克拉", CommandScrollNamed, "查克拉"},
		{"非雷神", CommandSkill1, ""},
		{"螃蟹", CommandSummon, ""},
		{"散", CommandScrollNamed, "解术·散"},
		{"三", CommandScrollNamed, "解术·散"},
		{"闪", CommandScrollNamed, "解术·散"},
		{"复", CommandScrollNamed, "解术·复"},
		{"负", CommandScrollNamed, "解术·复"},
		{"霸气", CommandScrollNamed, "霸体"},
		{"霸题", CommandScrollNamed, "霸体"},
		{"大题", CommandScrollNamed, "霸体"},
		{"洞穴", CommandScrollNamed, "冻雪"},
		{"千差", CommandScrollNamed, "扦插"},
		{"封沙", CommandScrollNamed, "风杀阵"},
		{"烈言谈", CommandScrollNamed, "裂炎弹"},
		{"豪言时", CommandScrollNamed, "豪炎矢"},
		{"物引", CommandScrollNamed, "雾隐之术"},
		{"雷电机", CommandScrollNamed, "雷电击"},
		{"一", CommandSkill1, ""},
		{"二", CommandSkill2, ""},
	}
	for _, tc := range homophones {
		cmd := p.Parse(tc.in)
		if cmd.Kind != tc.wantKind || cmd.ScrollName != tc.wantScroll {
			t.Errorf("Parse homophone(%q) = %+v, want kind=%v scroll=%q", tc.in, cmd, tc.wantKind, tc.wantScroll)
		}
	}

	// Incremental streaming scan over continuous speech without pausing:
	hits, consumed := p.ScanStream("对面一技能霸体二技能通灵", 0, false)
	if len(hits) != 4 {
		t.Fatalf("expected 4 streaming hits in continuous speech, got %d: %+v", len(hits), hits)
	}
	if hits[0].Command.Kind != CommandSkill1 ||
		hits[1].Command.Kind != CommandScrollNamed || hits[1].Command.ScrollName != "霸体" ||
		hits[2].Command.Kind != CommandSkill2 ||
		hits[3].Command.Kind != CommandSummon {
		t.Fatalf("unexpected streaming hits order: %+v", hits)
	}
	// Feeding same text again with updated cursor must emit zero duplicate hits.
	hits2, _ := p.ScanStream("对面一技能霸体二技能通灵", consumed, false)
	if len(hits2) != 0 {
		t.Fatalf("expected 0 duplicate hits after cursor advance, got %+v", hits2)
	}

	// Single-syllable custom trigger ("2" / "二") fires at endpoint for standalone callout,
	// but NOT inside casual longer conversation ("我有一个二百块").
	epHits, _ := p.ScanStream("二", 0, true)
	if len(epHits) != 1 || epHits[0].Command.Kind != CommandSkill2 {
		t.Fatalf("expected standalone '二' at endpoint -> Skill2, got %+v", epHits)
	}
	chatHits, _ := p.ScanStream("我有一个好消息", 0, true)
	if len(chatHits) != 0 {
		t.Fatalf("casual chat should not trigger single-char '1', got %+v", chatHits)
	}
}

func TestRegionalAccentSoftMatchingAndZeroChatFalsePositives(t *testing.T) {
	p := NewParser(catalog.DefaultSkillBook())
	p.ApplyCustom(CustomKeywords{Skill1: []string{"曼波"}})

	// Regional dialect pronunciations & SenseVoice outputs for Naruto commands:
	accentCases := []struct {
		in         string
		wantKind   CommandKind
		wantScroll string
	}{
		{"把地", CommandScrollNamed, "霸体"},
		{"巴蒂", CommandScrollNamed, "霸体"},
		{"怕体", CommandScrollNamed, "霸体"},
		{"话体", CommandScrollNamed, "霸体"},
		{"八台", CommandScrollNamed, "霸体"},
		{"伞", CommandScrollNamed, "解术·散"},
		{"开撒", CommandScrollNamed, "解术·散"},
		{"撒了", CommandScrollNamed, "解术·散"},
		{"东林", CommandSummon, ""},
		{"通您", CommandSummon, ""},
		{"唐蟹", CommandSummon, ""},
		{"密权", CommandScroll, ""},
		{"机选", CommandScrollNamed, "气旋"},
		{"通雪", CommandScrollNamed, "冻雪"},
		{"检查", CommandScrollNamed, "扦插"},
		{"先查", CommandScrollNamed, "扦插"},
		{"阴语上面", CommandScrollNamed, "霸体"},
		{"护饮", CommandScrollNamed, "雾隐之术"},
		{"饭弹", CommandScrollNamed, "宇智波反弹"},
		{"一技冷", CommandSkill1, ""},
		{"二技冷", CommandSkill2, ""},
	}
	for _, tc := range accentCases {
		hits, _ := p.ScanStream(tc.in, 0, true)
		if len(hits) == 0 || hits[0].Command.Kind != tc.wantKind || hits[0].Command.ScrollName != tc.wantScroll {
			t.Errorf("ScanStream(%q) = %+v, want kind=%v scroll=%q", tc.in, hits, tc.wantKind, tc.wantScroll)
		}
	}

	// Normal gaming conversation sentences MUST NOT false-trigger!
	chatNegatives := []string{
		"兄弟这把稳了",
		"我去喝口水",
		"对面替身好了",
		"大招留着别交",
		"今天天气不错",
		"上路上路快撤",
		"别急别急等一下",
		"拉扯一下距离",
		"这个人走位好怪",
		"网卡了刚才卡了一下",
		"差一点点就赢了",
		"可以打可以打",
		"走位躲过去",
		"等他先手吧",
		"先骗个替身",
		"血量还有一半",
		"直接开大带走",
		"好好好漂亮",
		"没事还有机会",
		"这局算了下一把",
		"来吧来吧继续",
		"声音大一点",
		"麦克风正常吗",
		"我先吃个饭",
		"一会儿再玩",
	}
	for _, sentence := range chatNegatives {
		hits, _ := p.ScanStream(sentence, 0, true)
		if len(hits) != 0 {
			t.Errorf("FALSE POSITIVE on normal chat %q -> %+v", sentence, hits)
		}
	}
}

func TestAcousticTemplateStoreDTWAndPersistence(t *testing.T) {
	synthTone := func(f1, f2 float64, durSec float64) []float32 {
		n := int(durSec * acousticSampleRate)
		out := make([]float32, n)
		for i := 0; i < n; i++ {
			tm := float64(i) / acousticSampleRate
			// Smooth frequency sweep + harmonic formant envelope to simulate distinct syllables
			freq := f1 + (f2-f1)*(float64(i)/float64(n))
			env := math.Sin(math.Pi * float64(i) / float64(n))
			v := 0.35*math.Sin(2*math.Pi*freq*tm) + 0.18*math.Sin(2*math.Pi*(freq*2.3)*tm) + 0.10*math.Sin(2*math.Pi*(freq*3.7)*tm)
			out[i] = float32(v * env)
		}
		return out
	}

	path := filepath.Join(t.TempDir(), "voice_templates.json")
	store := NewTemplateStoreWithMirror(path, "")

	bati := synthTone(280, 920, 0.45)
	san := synthTone(1800, 520, 0.32)
	other := synthTone(650, 1450, 0.50)

	if _, err := store.AddFromSamples(bati, CommandScrollNamed, "霸体", "霸体", "把地"); err != nil {
		t.Fatalf("AddFromSamples(霸体): %v", err)
	}
	if _, err := store.AddFromSamples(san, CommandScrollNamed, "解术·散", "解术·散", "撒"); err != nil {
		t.Fatalf("AddFromSamples(散): %v", err)
	}

	// Reload from disk and verify persistence
	reloaded := NewTemplateStoreWithMirror(path, "")
	if reloaded.Count() != 2 {
		t.Fatalf("reloaded count = %d, want 2", reloaded.Count())
	}

	// Slightly faster variant of bati should match 霸体
	batiFast := synthTone(285, 910, 0.38)
	m, ok := reloaded.Match(batiFast, 0.72)
	if !ok || m.Command.Kind != CommandScrollNamed || m.Command.ScrollName != "霸体" {
		t.Fatalf("expected batiFast to match 霸体, got ok=%v m=%+v", ok, m)
	}

	// Distinct trajectory should NOT match
	if m2, ok2 := reloaded.Match(other, 0.72); ok2 {
		t.Fatalf("unexpected match on distinct audio: %+v", m2)
	}
}
