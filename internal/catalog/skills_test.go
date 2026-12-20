package catalog

import (
	"testing"
)

func TestDefaultSkillBookNinjaAndSkinLookup(t *testing.T) {
	sb := DefaultSkillBook()

	// Base ninja by canonical name
	minato := sb.LookupNinja("波风水门")
	if !minato.Matched || minato.Skill1Seconds <= 0 || minato.Skill2Seconds <= 0 {
		t.Fatalf("expected 波风水门 to resolve exact skills, got %+v", minato)
	}
	if minato.Skill1Estimated || minato.Skill2Estimated {
		t.Fatalf("expected exact catalog cooldowns for 波风水门, got %+v", minato)
	}

	// Skin must inherit base ninja's exact skills via baseNinjaId
	skin := sb.LookupNinja("波风水门[百战]")
	if !skin.Matched || skin.Skill1Name != minato.Skill1Name || skin.Skill1Seconds != minato.Skill1Seconds || skin.Skill2Seconds != minato.Skill2Seconds {
		t.Fatalf("skin 波风水门[百战] mismatch: got %+v want base %+v", skin, minato)
	}

	// Fullwidth brackets should normalize identically
	fullwidth := sb.LookupNinja("波风水门［百战］")
	if !fullwidth.Matched || fullwidth.Skill1Seconds != minato.Skill1Seconds {
		t.Fatalf("fullwidth bracket lookup failed: %+v", fullwidth)
	}

	// Numeric ninjaId lookup (鸣人 900010 -> 10s / 12s)
	naruto := sb.LookupNinja("900010")
	if !naruto.Matched || naruto.Skill1Seconds != 10 || naruto.Skill2Seconds != 12 {
		t.Fatalf("expected 鸣人 900010 -> 10s/12s, got %+v", naruto)
	}

	// Unknown ninja cleanly falls back to defaults with Estimated=true
	unknown := sb.LookupNinja("不存在的忍者")
	if unknown.Matched || !unknown.Skill1Estimated || !unknown.Skill2Estimated {
		t.Fatalf("expected estimated fallback for unknown ninja, got %+v", unknown)
	}
	if unknown.Skill1Seconds != DefaultSkill1Seconds || unknown.Skill2Seconds != DefaultSkill2Seconds {
		t.Fatalf("unexpected fallback durations: %+v", unknown)
	}
}

func TestDefaultSkillBookSecretScrollsAndSummon(t *testing.T) {
	sb := DefaultSkillBook()

	if sb.SummonCooldownSeconds() != 15 {
		t.Fatalf("summon cooldown = %v, want fixed 15s", sb.SummonCooldownSeconds())
	}
	if len(sb.Scrolls()) < 45 {
		t.Fatalf("expected >=45 official scrolls, got %d", len(sb.Scrolls()))
	}

	cases := []struct {
		query string
		want  float64
	}{
		{"霸体", 35},
		{"禁术·阴愈伤灭", 35},
		{"气旋", 20},
		{"散", 25},
		{"解术·散", 25},
		{"查克拉", 40},
		{"冻雪", 25},
		{"雷电击", 18},
		{"风杀阵", 20},
		{"地动", 10},
		{"扦插", 35},
		{"燕吹雪", 12},
		{"真空波", 18},
		{"手里剑护身", 20},
		{"一字连柱", 12},
	}
	for _, tc := range cases {
		sc, ok := sb.LookupScroll(tc.query)
		if !ok {
			t.Errorf("scroll %q not found", tc.query)
			continue
		}
		if sc.MaxLevelSeconds != tc.want {
			t.Errorf("scroll %q (%s) maxLevelSeconds = %v, want %v", tc.query, sc.Name, sc.MaxLevelSeconds, tc.want)
		}
	}
}
