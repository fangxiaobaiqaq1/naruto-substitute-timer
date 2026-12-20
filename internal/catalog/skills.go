package catalog

import (
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"narutotimer/assets"
)

const (
	// DefaultSkill1Seconds and DefaultSkill2Seconds are sensible fallbacks when
	// an opponent ninja has not been recognized yet or uses dynamic/scripted CDs.
	DefaultSkill1Seconds = 10.0
	DefaultSkill2Seconds = 12.0
	// DefaultSummonSeconds is the fixed duel arena shared summon cast cooldown.
	DefaultSummonSeconds = 15.0
	// DefaultScrollName is the default selected secret scroll in the companion timer.
	DefaultScrollName = "霸体"
)

// NinjaSkills describes the opponent ninja's skill-1 (slot 201) and skill-2 (slot 301)
// names and cooldown durations resolved from the unpacked game catalog.
type NinjaSkills struct {
	NinjaID         int
	NinjaName       string
	Matched         bool
	Skill1Name      string
	Skill1Seconds   float64
	Skill1Estimated bool
	Skill2Name      string
	Skill2Seconds   float64
	Skill2Estimated bool
}

// SecretScroll describes one official secret scroll and its max-level (Lv.30) cooldown.
type SecretScroll struct {
	ID              int      `json:"id"`
	Name            string   `json:"name"`
	ShortName       string   `json:"shortName"`
	MaxLevelSeconds float64  `json:"maxLevelSeconds"`
	Lv1Seconds      float64  `json:"lv1Seconds"`
	Aliases         []string `json:"aliases"`
}

// SummonBeast describes one duel-arena summon beast (all share the fixed 15s summon cooldown).
type SummonBeast struct {
	Name    string   `json:"name"`
	Popular bool     `json:"popular,omitempty"`
	Aliases []string `json:"aliases,omitempty"`
	Custom  bool     `json:"-"`
}

// SkillBook provides read-only lookups for ninja skill cooldowns (vision_catalog.json +
// avatars/index.json), max-level secret scroll cooldowns, and duel-arena summon beasts.
type SkillBook struct {
	byNinjaID             map[int]NinjaSkills
	byName                map[string]NinjaSkills
	scrolls               []SecretScroll
	scrollByKey           map[string]SecretScroll
	defaultStarredScrolls []string
	summons               []SummonBeast
	defaultStarredSummons []string
	summonSec             float64
	summonWords           []string
	ninjaNames            []string
	allNinjas             []NinjaSkills
}

var (
	defaultSkillBookOnce sync.Once
	defaultSkillBook     *SkillBook
)

// DefaultSkillBook returns the singleton SkillBook loaded from embedded game catalogs.
func DefaultSkillBook() *SkillBook {
	defaultSkillBookOnce.Do(func() {
		defaultSkillBook = loadEmbeddedSkillBook()
	})
	return defaultSkillBook
}

func loadEmbeddedSkillBook() *SkillBook {
	sb := &SkillBook{
		byNinjaID:   make(map[int]NinjaSkills, 2500),
		byName:      make(map[string]NinjaSkills, 3000),
		scrollByKey: make(map[string]SecretScroll, 256),
		summonSec:   DefaultSummonSeconds,
	}

	// 1. Parse vision_catalog.json (2,490 game records: slot 201 = 一技能, slot 301 = 二技能).
	var vc struct {
		Ninjas []struct {
			NinjaID int    `json:"ninjaId"`
			Name    string `json:"name"`
			Skills  []struct {
				Slot    int     `json:"slot"`
				Name    string  `json:"name"`
				Seconds float64 `json:"seconds"`
			} `json:"skills"`
		} `json:"ninjas"`
	}
	if json.Unmarshal(assets.VisionCatalog, &vc) == nil {
		for _, n := range vc.Ninjas {
			if n.NinjaID <= 0 {
				continue
			}
			var s1Name, s2Name string
			var s1Sec, s2Sec float64
			for _, sk := range n.Skills {
				switch sk.Slot {
				case 201:
					if s1Name == "" {
						s1Name = strings.TrimSpace(sk.Name)
					}
					if s1Sec <= 0 && sk.Seconds > 0 {
						s1Sec = sk.Seconds
					}
				case 301:
					if s2Name == "" {
						s2Name = strings.TrimSpace(sk.Name)
					}
					if s2Sec <= 0 && sk.Seconds > 0 {
						s2Sec = sk.Seconds
					}
				}
			}
			if s1Name == "" && s2Name == "" && s1Sec <= 0 && s2Sec <= 0 {
				continue
			}
			entry := NinjaSkills{
				NinjaID:       n.NinjaID,
				NinjaName:     strings.TrimSpace(n.Name),
				Matched:       true,
				Skill1Name:    s1Name,
				Skill1Seconds: s1Sec,
				Skill2Name:    s2Name,
				Skill2Seconds: s2Sec,
			}
			sb.byNinjaID[n.NinjaID] = entry
			if key := normSkillKey(entry.NinjaName); key != "" {
				// Prefer playable base ninja IDs (90xxxx) over variant/boss duplicates.
				prev, exists := sb.byName[key]
				if !exists || preferNinjaEntry(entry, prev) {
					sb.byName[key] = entry
				}
			}
		}
	}

	// 2. Parse avatars/index.json so all A/S canonical names and skins resolve to
	//    their exact baseNinjaId * 10 entry in vision_catalog.json.
	var av struct {
		Entries []struct {
			ID            string `json:"id"`
			BaseNinjaID   string `json:"baseNinjaId"`
			CanonicalName string `json:"canonicalName"`
			Ninja         string `json:"ninja"`
			Form          string `json:"form"`
		} `json:"entries"`
	}
	seenDisplay := make(map[string]bool, 512)
	if json.Unmarshal(assets.ASAvatarIndex, &av) == nil {
		for _, e := range av.Entries {
			name := strings.TrimSpace(e.CanonicalName)
			if name == "" {
				continue
			}
			baseStr := strings.TrimSpace(e.BaseNinjaID)
			if baseStr == "" {
				baseStr = strings.TrimSpace(e.ID)
			}
			baseID, err := strconv.Atoi(baseStr)
			if err != nil || baseID <= 0 {
				continue
			}
			nid := baseID * 10
			var entry NinjaSkills
			if base, ok := sb.byNinjaID[nid]; ok {
				entry = base
				entry.NinjaName = name
				sb.byName[normSkillKey(name)] = entry
				if rawID, err := strconv.Atoi(strings.TrimSpace(e.ID)); err == nil && rawID > 0 {
					sb.byNinjaID[rawID] = entry
				}
			} else {
				entry = NinjaSkills{
					NinjaID:         nid,
					NinjaName:       name,
					Skill1Name:      "一技能",
					Skill1Seconds:   DefaultSkill1Seconds,
					Skill1Estimated: true,
					Skill2Name:      "二技能",
					Skill2Seconds:   DefaultSkill2Seconds,
					Skill2Estimated: true,
				}
			}
			if !seenDisplay[name] {
				seenDisplay[name] = true
				sb.ninjaNames = append(sb.ninjaNames, name)
				sb.allNinjas = append(sb.allNinjas, normalizeNinjaEntry(entry))
			}
		}
	}
	// Also append remaining distinct playable 90xxxx ninjas from vision_catalog.json
	// (B/C rank and older ninjas) so EVERY ninja in the game table is searchable & editable.
	for _, n := range vc.Ninjas {
		if n.NinjaID < 900000 || n.NinjaID >= 910000 || n.NinjaID%10 != 0 {
			continue
		}
		name := strings.TrimSpace(n.Name)
		if name == "" || seenDisplay[name] {
			continue
		}
		entry, ok := sb.byNinjaID[n.NinjaID]
		if !ok || (entry.Skill1Name == "" && entry.Skill2Name == "") {
			continue
		}
		seenDisplay[name] = true
		sb.ninjaNames = append(sb.ninjaNames, name)
		sb.allNinjas = append(sb.allNinjas, normalizeNinjaEntry(entry))
	}

	// 3. Parse secret_scrolls.json (official 1.78.78.8 max-level secret scrolls + structured summons).
	var sc struct {
		SummonCooldownSeconds float64        `json:"summonCooldownSeconds"`
		DefaultStarredScrolls []string       `json:"defaultStarredScrolls"`
		Summons               []SummonBeast  `json:"summons"`
		SummonAliases         []string       `json:"summonAliases"`
		Scrolls               []SecretScroll `json:"scrolls"`
	}
	if json.Unmarshal(assets.SecretScrolls, &sc) == nil {
		if sc.SummonCooldownSeconds > 0 {
			sb.summonSec = sc.SummonCooldownSeconds
		}
		sb.defaultStarredScrolls = append([]string(nil), sc.DefaultStarredScrolls...)
		sb.summons = append([]SummonBeast(nil), sc.Summons...)
		seenWord := make(map[string]bool, 64)
		addSummonWord := func(w string) {
			w = strings.TrimSpace(w)
			if w == "" || seenWord[w] {
				return
			}
			seenWord[w] = true
			sb.summonWords = append(sb.summonWords, w)
		}
		for _, sm := range sb.summons {
			name := strings.TrimSpace(sm.Name)
			if name != "" {
				addSummonWord(name)
				if sm.Popular {
					sb.defaultStarredSummons = append(sb.defaultStarredSummons, name)
				}
			}
			for _, a := range sm.Aliases {
				addSummonWord(a)
			}
		}
		for _, a := range sc.SummonAliases {
			addSummonWord(a)
		}
		sb.scrolls = append([]SecretScroll(nil), sc.Scrolls...)
		for _, item := range sb.scrolls {
			for _, k := range []string{item.Name, item.ShortName} {
				if nk := normSkillKey(k); nk != "" {
					sb.scrollByKey[nk] = item
				}
			}
			for _, alias := range item.Aliases {
				if nk := normSkillKey(alias); nk != "" {
					if _, exists := sb.scrollByKey[nk]; !exists {
						sb.scrollByKey[nk] = item
					}
				}
			}
		}
	}
	if len(sb.summons) == 0 {
		sb.summons = []SummonBeast{
			{Name: "通灵", Popular: true, Aliases: []string{"通灵", "通灵兽", "交通灵"}},
			{Name: "熊猫", Popular: true, Aliases: []string{"熊猫", "忍熊"}},
			{Name: "螃蟹", Popular: true, Aliases: []string{"螃蟹"}},
			{Name: "猿魔", Popular: true, Aliases: []string{"猿魔"}},
		}
		sb.defaultStarredSummons = []string{"通灵", "熊猫", "螃蟹", "猿魔"}
	}
	return sb
}

func preferNinjaEntry(candidate, existing NinjaSkills) bool {
	cScore := ninjaEntryScore(candidate)
	eScore := ninjaEntryScore(existing)
	if cScore != eScore {
		return cScore > eScore
	}
	return candidate.NinjaID < existing.NinjaID
}

func ninjaEntryScore(n NinjaSkills) int {
	score := 0
	if n.NinjaID >= 900000 && n.NinjaID < 910000 && n.NinjaID%10 == 0 {
		score += 4
	}
	if n.Skill1Seconds > 0 {
		score += 2
	}
	if n.Skill2Seconds > 0 {
		score += 2
	}
	return score
}

// LookupNinja resolves skill 1 and skill 2 names & cooldowns for the given ninja name or ID.
// Missing or script-driven cooldown slots fall back cleanly to DefaultSkill1Seconds/DefaultSkill2Seconds
// with Skill1Estimated/Skill2Estimated set to true.
func (sb *SkillBook) LookupNinja(query string) NinjaSkills {
	out := NinjaSkills{
		NinjaName:       strings.TrimSpace(query),
		Skill1Name:      "一技能",
		Skill1Seconds:   DefaultSkill1Seconds,
		Skill1Estimated: true,
		Skill2Name:      "二技能",
		Skill2Seconds:   DefaultSkill2Seconds,
		Skill2Estimated: true,
	}
	if sb == nil || out.NinjaName == "" {
		return out
	}

	var found NinjaSkills
	var ok bool
	if n, err := strconv.Atoi(out.NinjaName); err == nil && n > 0 {
		if found, ok = sb.byNinjaID[n]; !ok {
			found, ok = sb.byNinjaID[n*10]
		}
	}
	if !ok {
		key := normSkillKey(out.NinjaName)
		found, ok = sb.byName[key]
		if !ok {
			// Try stripping bracket variant (e.g. "波风水门[未知皮肤]" -> "波风水门").
			if idx := strings.IndexByte(key, '['); idx > 0 {
				found, ok = sb.byName[key[:idx]]
			}
		}
	}
	if !ok {
		return out
	}
	out.NinjaID = found.NinjaID
	out.Matched = true
	if found.Skill1Name != "" {
		out.Skill1Name = found.Skill1Name
	}
	if found.Skill1Seconds > 0 {
		out.Skill1Seconds = found.Skill1Seconds
		out.Skill1Estimated = false
	}
	if found.Skill2Name != "" {
		out.Skill2Name = found.Skill2Name
	}
	if found.Skill2Seconds > 0 {
		out.Skill2Seconds = found.Skill2Seconds
		out.Skill2Estimated = false
	}
	return out
}

// Scrolls returns a copy of all official secret scrolls in display priority order.
func (sb *SkillBook) Scrolls() []SecretScroll {
	if sb == nil {
		return nil
	}
	out := make([]SecretScroll, len(sb.scrolls))
	copy(out, sb.scrolls)
	return out
}

// LookupScroll resolves a secret scroll by full name, short name, or alias.
func (sb *SkillBook) LookupScroll(query string) (SecretScroll, bool) {
	if sb == nil {
		return SecretScroll{}, false
	}
	k := normSkillKey(query)
	if k == "" {
		return SecretScroll{}, false
	}
	s, ok := sb.scrollByKey[k]
	return s, ok
}

// SummonCooldownSeconds returns the fixed summon cast cooldown (15s).
func (sb *SkillBook) SummonCooldownSeconds() float64 {
	if sb == nil || sb.summonSec <= 0 {
		return DefaultSummonSeconds
	}
	return sb.summonSec
}

// SummonAliases returns voice/text aliases that refer to opponent summon casts.
func (sb *SkillBook) SummonAliases() []string {
	if sb == nil {
		return nil
	}
	return append([]string(nil), sb.summonWords...)
}

// Summons returns all built-in duel-arena summons followed by any deduplicated user custom summons.
func (sb *SkillBook) Summons(customSummons ...string) []SummonBeast {
	if sb == nil {
		return nil
	}
	out := make([]SummonBeast, 0, len(sb.summons)+len(customSummons))
	seen := make(map[string]bool, len(sb.summons)+len(customSummons))
	for _, sm := range sb.summons {
		nk := normSkillKey(sm.Name)
		if nk == "" || seen[nk] {
			continue
		}
		seen[nk] = true
		cp := sm
		cp.Aliases = append([]string(nil), sm.Aliases...)
		out = append(out, cp)
	}
	for _, raw := range customSummons {
		name := strings.TrimSpace(raw)
		nk := normSkillKey(name)
		if nk == "" || seen[nk] {
			continue
		}
		seen[nk] = true
		out = append(out, SummonBeast{
			Name:    name,
			Aliases: []string{name},
			Custom:  true,
		})
	}
	return out
}

// SearchSummons filters built-in + custom summons by name or alias.
func (sb *SkillBook) SearchSummons(query string, customSummons ...string) []SummonBeast {
	all := sb.Summons(customSummons...)
	q := normSkillKey(query)
	if q == "" {
		return all
	}
	out := make([]SummonBeast, 0, len(all))
	for _, sm := range all {
		matched := strings.Contains(normSkillKey(sm.Name), q)
		if !matched {
			for _, a := range sm.Aliases {
				if strings.Contains(normSkillKey(a), q) {
					matched = true
					break
				}
			}
		}
		if matched {
			out = append(out, sm)
		}
	}
	return out
}

// DefaultStarredScrolls returns the built-in popular duel-arena secret scrolls.
func (sb *SkillBook) DefaultStarredScrolls() []string {
	if sb == nil || len(sb.defaultStarredScrolls) == 0 {
		return []string{"霸体", "解术·散", "气旋", "解术·复", "查克拉", "冻雪", "扦插", "地动", "雷电击", "风杀阵"}
	}
	return append([]string(nil), sb.defaultStarredScrolls...)
}

// DefaultStarredSummons returns the built-in popular duel-arena summons.
func (sb *SkillBook) DefaultStarredSummons() []string {
	if sb == nil || len(sb.defaultStarredSummons) == 0 {
		return []string{"通灵", "熊猫", "螃蟹", "猿魔", "二尾", "梦貘", "蜃", "蛞蝓", "万蛇"}
	}
	return append([]string(nil), sb.defaultStarredSummons...)
}

// NinjaNames returns the canonical playable ninja + skin list for quick manual selection.
func (sb *SkillBook) NinjaNames() []string {
	if sb == nil {
		return nil
	}
	return append([]string(nil), sb.ninjaNames...)
}

// AllNinjas returns the deduplicated playable ninja skill catalog (A/S roster + skins
// followed by other playable ninjas from vision_catalog.json).
func (sb *SkillBook) AllNinjas() []NinjaSkills {
	if sb == nil {
		return nil
	}
	out := make([]NinjaSkills, len(sb.allNinjas))
	copy(out, sb.allNinjas)
	return out
}

// SearchNinjas filters AllNinjas by ninja name, ID, or skill 1/2 name.
func (sb *SkillBook) SearchNinjas(query string) []NinjaSkills {
	if sb == nil {
		return nil
	}
	q := normSkillKey(query)
	if q == "" {
		return sb.AllNinjas()
	}
	out := make([]NinjaSkills, 0, 32)
	for _, n := range sb.allNinjas {
		if strings.Contains(normSkillKey(n.NinjaName), q) ||
			strings.Contains(normSkillKey(n.Skill1Name), q) ||
			strings.Contains(normSkillKey(n.Skill2Name), q) ||
			strings.Contains(strconv.Itoa(n.NinjaID), q) {
			out = append(out, n)
		}
	}
	return out
}

// SearchScrolls filters Scrolls by full name, short name, or alias.
func (sb *SkillBook) SearchScrolls(query string) []SecretScroll {
	if sb == nil {
		return nil
	}
	q := normSkillKey(query)
	if q == "" {
		return sb.Scrolls()
	}
	out := make([]SecretScroll, 0, 16)
	for _, sc := range sb.scrolls {
		matched := strings.Contains(normSkillKey(sc.Name), q) || strings.Contains(normSkillKey(sc.ShortName), q)
		if !matched {
			for _, a := range sc.Aliases {
				if strings.Contains(normSkillKey(a), q) {
					matched = true
					break
				}
			}
		}
		if matched {
			out = append(out, sc)
		}
	}
	return out
}

func normalizeNinjaEntry(n NinjaSkills) NinjaSkills {
	if n.Skill1Name == "" {
		n.Skill1Name = "一技能"
	}
	if n.Skill1Seconds <= 0 {
		n.Skill1Seconds = DefaultSkill1Seconds
		n.Skill1Estimated = true
	}
	if n.Skill2Name == "" {
		n.Skill2Name = "二技能"
	}
	if n.Skill2Seconds <= 0 {
		n.Skill2Seconds = DefaultSkill2Seconds
		n.Skill2Estimated = true
	}
	return n
}

// NormSkillKey normalizes a ninja/scroll name for map lookups across overrides.
func NormSkillKey(s string) string { return normSkillKey(s) }

func normSkillKey(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	repl := strings.NewReplacer(
		"［", "[", "］", "]",
		"（", "(", "）", ")",
		"·", "", "・", "", "•", "", ".", "",
	)
	s = repl.Replace(s)
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, s)
}
