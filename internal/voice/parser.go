// Package voice provides local offline Chinese streaming speech recognition and
// toneless fuzzy-pinyin command matching for triggering the companion skill timer.
package voice

import (
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"narutotimer/internal/catalog"
	"narutotimer/internal/config"
)

// CommandKind identifies the action decoded from a recognized Chinese phrase.
type CommandKind int

const (
	CommandNone CommandKind = iota
	CommandSkill1
	CommandSkill2
	CommandScroll
	CommandScrollNamed
	CommandSummon
	CommandReset
)

func (k CommandKind) String() string {
	switch k {
	case CommandSkill1:
		return "一技能"
	case CommandSkill2:
		return "二技能"
	case CommandScroll:
		return "秘卷"
	case CommandScrollNamed:
		return "指定秘卷"
	case CommandSummon:
		return "通灵"
	case CommandReset:
		return "重置副计时"
	default:
		return ""
	}
}

// Command is one parsed voice trigger command.
type Command struct {
	Kind          CommandKind
	ScrollName    string // populated when Kind == CommandScrollNamed
	MatchedPhrase string
}

// StreamHit represents one incremental command matched inside a streaming transcript.
type StreamHit struct {
	Command    Command
	SpokenText string // exact substring spoken by user / transcribed by ASR
}

// Event is emitted by a live voice Engine on status changes or recognized commands.
type Event struct {
	Type       string  // "ready", "heard", "command", "error", "stopped", "level"
	Recognizer string  // e.g. "Zipformer-CTC" or "MS-2052-80-DESK"
	Text       string  // raw recognized text / keyword
	Confidence float64 // [0, 1]
	Level      float32 // microphone RMS input level [0, 1]
	Command    Command // non-zero when Type == "command"
	Message    string  // human-readable status / error message
	At         time.Time
}

// CustomKeywords holds all user-editable global trigger words, per-ninja skill
// nicknames, per-scroll custom aliases, custom summons, and the active opponent ninja name.
type CustomKeywords struct {
	Skill1          []string
	Skill2          []string
	Scroll          []string
	Summon          []string
	Reset           []string
	CustomSummons   []string
	OpponentNinja   string
	NinjaOverrides  map[string]config.NinjaCooldownOverride
	ScrollOverrides map[string]config.ScrollCooldownOverride
	SummonOverrides map[string]config.SummonAliasOverride
}

type fuzzyRule struct {
	phrase   string
	syls     []string
	softSyls []string
	cmd      Command
	priority int // higher = user custom / opponent ninja > built-ins
}

// Parser maps recognized Chinese text (streaming ASR or SAPI) to companion timer commands
// using exact match + toneless accent-tolerant fuzzy pinyin sequence matching.
type Parser struct {
	mu             sync.RWMutex
	book           *catalog.SkillBook
	custom         CustomKeywords
	exact          map[string]Command
	multiRules     []fuzzyRule // >= 2 syllables, sorted by (len desc, priority desc)
	singleRules    []fuzzyRule // 1-syllable explicit user triggers ("1", "2", "散"), matched standalone
	kwsPhrases     []string
	grammarPhrases []string
}

var (
	skill1Phrases = []string{"一技能", "技能一", "对面一技能", "交一技能", "放一技能", "一技"}
	skill2Phrases = []string{"二技能", "技能二", "对面二技能", "交二技能", "放二技能", "两技能", "二技"}
	scrollPhrases = []string{"秘卷", "密卷", "对面秘卷", "对面密卷", "交秘卷", "交密卷", "放秘卷", "放密卷", "秘转", "秘诀", "秘传"}
	resetPhrases  = []string{"重置副计时", "清空副计时", "重置技能", "清空计时"}

	// Acoustic-prior variants frequently produced by general-domain Chinese CTC / SenseVoice ASR
	// for rare Naruto Mobile secret scroll names (all matched via toneless fuzzy pinyin).
	scrollAcousticAliases = map[string][]string{
		"霸体":    {"霸气", "大题", "大体", "巴特", "怕体", "发体", "八踢", "话体", "话题", "把地", "巴蒂", "八第", "八台", "把题", "阴语上面", "英语上面", "阴愈上面", "阴语商面"},
		"气旋":    {"气权", "气选", "器选", "戏选", "气轩"},
		"解术·散":  {"散", "解术散", "结束散", "解说散", "接数散", "开撒", "放撒", "对面撒", "撒了", "散了", "开沙"},
		"解术·复":  {"复", "解术复", "结束复", "交复", "对面复", "交负", "开复"},
		"查克拉":   {"炸克拉", "扎克拉", "差克拉", "卡克拉"},
		"冻雪":    {"动学", "东雪", "通雪"},
		"扦插":    {"迁拆", "前叉", "潜插", "先查", "检查"},
		"地动":    {"体动", "递动", "地洞"},
		"雷电击":   {"来电击", "雷电", "雷电机"},
		"风杀阵":   {"封沙", "风沙", "分杀"},
		"裂炎弹":   {"烈言谈", "裂炎谈", "烈焰弹", "猎言谈"},
		"豪炎矢":   {"豪言时", "豪言事", "豪炎石", "豪眼史", "豪岩史"},
		"雾隐之术":  {"无影", "物引", "护饮"},
		"宇智波反弹": {"反谈", "防弹", "饭弹"},
		"忍体术·御": {"放反", "方反"},
		"除魔":    {"出魔", "初魔"},
		"神威":    {"身位", "深微"},
		"压害":    {"压海", "亚海"},
		"雷云":    {"来云", "雷运"},
		"地走":    {"低走", "地咒"},
	}

	// Acoustic-prior homophones frequently produced by Chinese ASR for Naruto summon names.
	summonAcousticAliases = map[string][]string{
		"通灵":   {"同龄", "统领", "铜铃", "通令", "痛灵", "通领", "通淋"},
		"熊猫":   {"胸毛", "兄猫", "雄猫", "忍熊"},
		"螃蟹":   {"唐蟹", "旁蟹", "庞蟹", "胖蟹", "盘蟹", "螃谢", "棒蟹"},
		"猿魔":   {"圆魔", "原魔", "元魔", "园魔", "远魔", "猴子", "老猴子"},
		"二尾":   {"二位", "耳位", "又旅", "猫又"},
		"梦貘":   {"梦魔", "梦莫", "梦末", "猛魔"},
		"蜃":    {"贝壳", "大贝壳", "慎", "甚", "肾"},
		"蛞蝓":   {"阔鱼", "括鱼", "扩鱼", "活鱼", "过鱼", "蜗牛", "奶妈"},
		"万蛇":   {"完蛇", "晚蛇", "玩蛇", "万设"},
		"乌鸦":   {"无压", "屋雅", "乌雅"},
		"蛤蟆仙人": {"哈马仙人", "蛤妈仙人", "二仙"},
		"镰鼬":   {"连又", "联友", "连游", "镰刀鼬"},
		"山椒鱼":  {"山交鱼", "三椒鱼", "山胶鱼"},
		"鲛鲨":   {"交杀", "教杀", "鲨鱼"},
		"守鹤":   {"手鹤", "首鹤", "收鹤", "一尾"},
		"辛牙":   {"新牙", "心牙", "星牙"},
		"忍犬":   {"人犬", "任犬", "帕克"},
		"忍龟":   {"人龟", "任龟", "乌龟"},
		"变色龙":  {"变色隆", "变射龙"},
		"威装须佐": {"微装", "威装", "须佐通灵"},
		"怒鬼":   {"努鬼", "路鬼"},
		"外道魔像": {"外道", "魔像"},
		"九喇嘛":  {"九拉马", "九尾通灵"},
	}
)

// NewParser builds a voice command parser from book (defaults to catalog.DefaultSkillBook()).
func NewParser(book *catalog.SkillBook) *Parser {
	if book == nil {
		book = catalog.DefaultSkillBook()
	}
	p := &Parser{book: book}
	p.ApplyCustom(CustomKeywords{})
	return p
}

// ApplyCustom updates user-defined trigger phrases, per-ninja skill nicknames,
// per-scroll aliases, and the current opponent ninja's skill names.
func (p *Parser) ApplyCustom(c CustomKeywords) {
	if p == nil {
		return
	}
	exact := make(map[string]Command, 512)
	var multiRules []fuzzyRule
	var singleRules []fuzzyRule
	seenMulti := make(map[string]int, 512)  // joined fuzzy syls -> index in multiRules
	seenSingle := make(map[string]int, 64)  // single fuzzy syl -> index in singleRules
	var kwsList []string
	var grammarList []string
	seenKWS := make(map[string]bool, 256)
	seenGrammar := make(map[string]bool, 256)

	addKWS := func(phrase string, allowSingle bool) {
		phrase = strings.TrimSpace(phrase)
		if phrase == "" || seenKWS[phrase] {
			return
		}
		if !allowSingle && utf8.RuneCountInString(phrase) < 2 {
			return
		}
		seenKWS[phrase] = true
		kwsList = append(kwsList, phrase)
	}
	addGrammar := func(phrase string) {
		phrase = strings.TrimSpace(phrase)
		if phrase == "" || seenGrammar[phrase] {
			return
		}
		if utf8.RuneCountInString(phrase) < 2 {
			return
		}
		seenGrammar[phrase] = true
		grammarList = append(grammarList, phrase)
	}
	register := func(phrase string, cmd Command, inKWS, inGrammar, allowSingle bool, priority int) {
		phrase = strings.TrimSpace(phrase)
		k := normVoiceText(phrase)
		if k == "" {
			return
		}
		cc := cmd
		cc.MatchedPhrase = phrase
		if priority >= 100 || exact[k].Kind == CommandNone {
			exact[k] = cc
		}
		syls := ToFuzzySyllables(phrase)
		softSyls := make([]string, len(syls))
		for i, s := range syls {
			softSyls[i] = DialectSoftSyllable(s)
		}
		if len(syls) >= 2 {
			key := strings.Join(syls, " ")
			if idx, exists := seenMulti[key]; !exists {
				seenMulti[key] = len(multiRules)
				multiRules = append(multiRules, fuzzyRule{phrase: phrase, syls: syls, softSyls: softSyls, cmd: cc, priority: priority})
			} else if priority > multiRules[idx].priority {
				multiRules[idx] = fuzzyRule{phrase: phrase, syls: syls, softSyls: softSyls, cmd: cc, priority: priority}
			}
		} else if len(syls) == 1 && allowSingle {
			key := syls[0]
			if idx, exists := seenSingle[key]; !exists {
				seenSingle[key] = len(singleRules)
				singleRules = append(singleRules, fuzzyRule{phrase: phrase, syls: syls, softSyls: softSyls, cmd: cc, priority: priority})
			} else if priority > singleRules[idx].priority {
				singleRules[idx] = fuzzyRule{phrase: phrase, syls: syls, softSyls: softSyls, cmd: cc, priority: priority}
			}
		}
		if inKWS {
			addKWS(phrase, allowSingle)
		}
		if inGrammar {
			addGrammar(phrase)
		}
	}

	// 1. User's custom global triggers take highest priority (including single-char "1"/"2" or slang like "曼波").
	for _, ph := range c.Skill1 {
		register(ph, Command{Kind: CommandSkill1}, true, true, true, 200)
	}
	for _, ph := range c.Skill2 {
		register(ph, Command{Kind: CommandSkill2}, true, true, true, 200)
	}
	for _, ph := range c.Scroll {
		register(ph, Command{Kind: CommandScroll}, true, true, true, 200)
	}
	for _, ph := range c.Summon {
		register(ph, Command{Kind: CommandSummon}, true, true, true, 200)
	}
	for _, ph := range c.Reset {
		register(ph, Command{Kind: CommandReset}, true, true, true, 200)
	}

	// 2. Current opponent ninja's custom skill nicknames + official skill names.
	if opp := strings.TrimSpace(c.OpponentNinja); opp != "" {
		oppKey := catalog.NormSkillKey(opp)
		for k, ov := range c.NinjaOverrides {
			if catalog.NormSkillKey(k) == oppKey {
				for _, a := range ov.Skill1Aliases {
					register(a, Command{Kind: CommandSkill1}, true, true, true, 180)
				}
				for _, a := range ov.Skill2Aliases {
					register(a, Command{Kind: CommandSkill2}, true, true, true, 180)
				}
			}
		}
		ns := p.book.LookupNinja(opp)
		if ns.Matched {
			if s1 := cleanSkillSpokenName(ns.Skill1Name); utf8.RuneCountInString(s1) >= 2 && utf8.RuneCountInString(s1) <= 6 {
				register(s1, Command{Kind: CommandSkill1}, true, true, false, 150)
			}
			if s2 := cleanSkillSpokenName(ns.Skill2Name); utf8.RuneCountInString(s2) >= 2 && utf8.RuneCountInString(s2) <= 6 {
				register(s2, Command{Kind: CommandSkill2}, true, true, false, 150)
			}
		}
	} else {
		for _, ov := range c.NinjaOverrides {
			for _, a := range ov.Skill1Aliases {
				register(a, Command{Kind: CommandSkill1}, true, true, true, 140)
			}
			for _, a := range ov.Skill2Aliases {
				register(a, Command{Kind: CommandSkill2}, true, true, true, 140)
			}
		}
	}

	// 3. Built-in base triggers (priority 100).
	for _, ph := range skill1Phrases {
		register(ph, Command{Kind: CommandSkill1}, true, true, false, 100)
	}
	for _, ph := range skill2Phrases {
		register(ph, Command{Kind: CommandSkill2}, true, true, false, 100)
	}
	for _, ph := range scrollPhrases {
		register(ph, Command{Kind: CommandScroll}, true, true, false, 100)
	}
	for _, ph := range resetPhrases {
		register(ph, Command{Kind: CommandReset}, true, true, false, 100)
	}

	// 4. All summon phrases, structured beasts, custom summons & per-summon overrides (all -> fixed 15s summon!).
	for _, alias := range p.book.SummonAliases() {
		isMulti := utf8.RuneCountInString(alias) >= 2
		register(alias, Command{Kind: CommandSummon}, isMulti, isMulti, !isMulti && alias == "蜃", 80)
	}
	for _, sm := range p.book.Summons(c.CustomSummons...) {
		isMulti := utf8.RuneCountInString(sm.Name) >= 2
		pri := 80
		if sm.Custom {
			pri = 175
		}
		register(sm.Name, Command{Kind: CommandSummon}, true, true, !isMulti, pri)
		if !isMulti {
			register("交"+sm.Name, Command{Kind: CommandSummon}, true, true, false, pri)
			register("对面"+sm.Name, Command{Kind: CommandSummon}, true, true, false, pri)
		}
		for _, a := range sm.Aliases {
			aMulti := utf8.RuneCountInString(a) >= 2
			register(a, Command{Kind: CommandSummon}, aMulti, aMulti, !aMulti && sm.Custom, pri)
		}
		if extra, ok := summonAcousticAliases[sm.Name]; ok {
			for _, ea := range extra {
				eaSingle := utf8.RuneCountInString(ea) == 1
				register(ea, Command{Kind: CommandSummon}, false, false, eaSingle, 65)
			}
		}
	}
	for _, ov := range c.SummonOverrides {
		for _, ua := range ov.Aliases {
			register(ua, Command{Kind: CommandSummon}, true, true, true, 175)
		}
	}

	// 5. All 54 official Lv.30 secret scrolls + user per-scroll custom aliases.
	scrollOvByNorm := make(map[string]config.ScrollCooldownOverride, len(c.ScrollOverrides))
	for k, ov := range c.ScrollOverrides {
		if nk := catalog.NormSkillKey(k); nk != "" {
			scrollOvByNorm[nk] = ov
		}
	}
	for _, sc := range p.book.Scrolls() {
		cmd := Command{Kind: CommandScrollNamed, ScrollName: sc.ShortName}
		cleanFull := strings.ReplaceAll(sc.Name, "·", "")
		cleanShort := strings.ReplaceAll(sc.ShortName, "·", "")
		ov, hasOv := scrollOvByNorm[catalog.NormSkillKey(sc.ShortName)]
		if !hasOv {
			ov, hasOv = scrollOvByNorm[catalog.NormSkillKey(sc.Name)]
		}

		register(sc.Name, cmd, false, false, false, 60)
		register(cleanFull, cmd, false, true, false, 60)
		register(sc.ShortName, cmd, false, false, false, 70)
		register(cleanShort, cmd, utf8.RuneCountInString(cleanShort) >= 2, utf8.RuneCountInString(cleanShort) >= 2, false, 70)

		for _, alias := range sc.Aliases {
			cleanAlias := strings.ReplaceAll(alias, "·", "")
			isMulti := utf8.RuneCountInString(cleanAlias) >= 2
			// Allow iconic 1-char scroll callouts (e.g. "散" -> 解术·散) when spoken standalone!
			register(cleanAlias, cmd, isMulti, isMulti, !isMulti, 70)
			if !isMulti {
				register("交"+cleanAlias, cmd, true, true, false, 70)
				register("对面"+cleanAlias, cmd, true, true, false, 70)
				register("秘卷"+cleanAlias, cmd, false, true, false, 70)
			}
		}
		if extra, ok := scrollAcousticAliases[sc.ShortName]; ok {
			for _, ea := range extra {
				isSingle := utf8.RuneCountInString(ea) == 1
				register(ea, cmd, false, false, isSingle, 65)
			}
		}
		if hasOv {
			for _, ua := range ov.Aliases {
				register(ua, cmd, true, true, true, 170)
			}
		}
	}

	// Sort multi-syllable fuzzy rules by (length DESC, priority DESC) so longest/custom match wins.
	sort.Slice(multiRules, func(i, j int) bool {
		if len(multiRules[i].syls) != len(multiRules[j].syls) {
			return len(multiRules[i].syls) > len(multiRules[j].syls)
		}
		return multiRules[i].priority > multiRules[j].priority
	})
	sort.Slice(singleRules, func(i, j int) bool {
		return singleRules[i].priority > singleRules[j].priority
	})

	p.mu.Lock()
	p.custom = c
	p.exact = exact
	p.multiRules = multiRules
	p.singleRules = singleRules
	p.kwsPhrases = kwsList
	p.grammarPhrases = grammarList
	p.mu.Unlock()
}

// GrammarPhrases returns the bounded Chinese phrase list passed to legacy Windows SAPI grammar.
func (p *Parser) GrammarPhrases() []string {
	if p == nil {
		return nil
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return append([]string(nil), p.grammarPhrases...)
}

// ActiveKWSPhrases returns active trigger phrases.
func (p *Parser) ActiveKWSPhrases() []string {
	if p == nil {
		return nil
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return append([]string(nil), p.kwsPhrases...)
}

// ActiveKWSKeywords formats the active keywords buffer (kept for compatibility/tests).
func (p *Parser) ActiveKWSKeywords(threshold float64) string {
	return BuildKWSKeywords(p.ActiveKWSPhrases(), threshold)
}

// Parse resolves raw recognized Chinese text into a companion timer Command using
// exact match first, then toneless accent-tolerant fuzzy pinyin sequence matching.
func (p *Parser) Parse(raw string) Command {
	if p == nil {
		return Command{}
	}
	k := normVoiceText(raw)
	if k == "" {
		return Command{}
	}
	p.mu.RLock()
	defer p.mu.RUnlock()

	if cmd, ok := p.exact[k]; ok {
		return cmd
	}
	// Exact substring match (>= 2 runes, prefer longest).
	var best Command
	bestLen := 0
	for key, cmd := range p.exact {
		if utf8.RuneCountInString(key) < 2 {
			continue
		}
		if strings.Contains(k, key) && len(key) > bestLen {
			best = cmd
			bestLen = len(key)
		}
	}
	if best.Kind != CommandNone {
		return best
	}

	// Toneless accent-tolerant fuzzy pinyin matching (handles homophones like 漫波->曼波, 通林->通灵, 密卷->秘卷, 而技能->二技能).
	syls := ToFuzzySyllables(raw)
	if len(syls) == 0 {
		return Command{}
	}
	for _, r := range p.multiRules {
		if containsSyllables(syls, r.syls) {
			return r.cmd
		}
	}
	// Stage-2 bounded regional-accent soft fallback (only primary rules priority>=70, max 1 soft substitution).
	softSyls := toSoftSyllables(syls)
	for i := range p.multiRules {
		r := &p.multiRules[i]
		if r.priority < 70 {
			continue
		}
		if containsSoftSyllables(syls, softSyls, r.syls, r.softSyls) {
			return r.cmd
		}
	}
	if len(syls) == 1 {
		for _, r := range p.singleRules {
			if r.syls[0] == syls[0] {
				return r.cmd
			}
		}
	}
	return Command{}
}

// ScanStream incrementally scans a live streaming ASR transcript starting at consumedRunes.
// It matches multi-syllable commands immediately (zero wait for silence) using toneless fuzzy
// pinyin, advancing nextConsumed past matched spans so continuous speech ("一技能霸体二技能通灵")
// fires every slot cleanly in one breath. Standalone 1-syllable user custom triggers ("1", "2")
// fire at isEndpoint when the whole utterance is short (<= 2 syllables).
func (p *Parser) ScanStream(fullText string, consumedRunes int, isEndpoint bool) (hits []StreamHit, nextConsumed int) {
	if p == nil {
		return nil, consumedRunes
	}
	runes := []rune(fullText)
	if consumedRunes < 0 {
		consumedRunes = 0
	}
	if consumedRunes > len(runes) {
		consumedRunes = len(runes)
	}
	tail := string(runes[consumedRunes:])
	syls, endRune := ToFuzzySyllablesWithSpans(tail)
	nextConsumed = consumedRunes
	if len(syls) == 0 {
		return nil, nextConsumed
	}

	p.mu.RLock()
	defer p.mu.RUnlock()

	softSyls := toSoftSyllables(syls)
	pos := 0
	for pos < len(syls) {
		var matched *fuzzyRule
		for i := range p.multiRules {
			r := &p.multiRules[i]
			if len(r.syls) > len(syls)-pos {
				continue
			}
			if matchSyllablesAt(syls, pos, r.syls) {
				matched = r
				break // multiRules is already sorted by (len DESC, priority DESC)
			}
		}
		// Stage-2 bounded dialect fallback at endpoint (or when >= 2 syllables available without Stage-1 hit):
		// only primary rules (priority >= 70) and max 1 soft dialect substitution, avoiding double-hop drift.
		if matched == nil && isEndpoint {
			for i := range p.multiRules {
				r := &p.multiRules[i]
				if r.priority < 70 || len(r.syls) > len(syls)-pos {
					continue
				}
				if matchSoftSyllablesAt(syls, softSyls, pos, r.syls, r.softSyls) {
					matched = r
					break
				}
			}
		}
		if matched != nil {
			endIdx := pos + len(matched.syls) - 1
			// Compute spoken substring from tail
			startR := 0
			if pos > 0 {
				startR = endRune[pos-1]
			}
			endR := endRune[endIdx]
			tailRunes := []rune(tail)
			spoken := strings.TrimSpace(string(tailRunes[startR:endR]))
			hits = append(hits, StreamHit{
				Command:    matched.cmd,
				SpokenText: spoken,
			})
			nextConsumed = consumedRunes + endR
			pos = endIdx + 1
			continue
		}
		pos++
	}

	// Standalone 1-syllable triggers (e.g. "散", "复", or user custom "1", "2"):
	// fire on endpoint when spoken alone (1 syllable) or with a brief filler/verb ("交散", "开散", "散了").
	if isEndpoint && len(hits) == 0 && consumedRunes == 0 && len(p.singleRules) > 0 {
		var candidates []string
		switch len(syls) {
		case 1:
			candidates = syls
		case 2:
			if singleTriggerFillers[syls[0]] {
				candidates = syls[1:2]
			} else if singleTriggerFillers[syls[1]] {
				candidates = syls[0:1]
			}
		}
		for _, s := range candidates {
			for i := range p.singleRules {
				if p.singleRules[i].syls[0] == s {
					hits = append(hits, StreamHit{
						Command:    p.singleRules[i].cmd,
						SpokenText: strings.TrimSpace(fullText),
					})
					nextConsumed = len(runes)
					return hits, nextConsumed
				}
			}
		}
	}
	return hits, nextConsumed
}

var singleTriggerFillers = map[string]bool{
	"en": true, "a": true, "o": true, "le": true, "ba": true, "ha": true,
	"jiao": true, "fang": true, "kai": true, "ta": true, "ge": true, "you": true, "la": true,
}

func toSoftSyllables(syls []string) []string {
	out := make([]string, len(syls))
	for i, s := range syls {
		out[i] = DialectSoftSyllable(s)
	}
	return out
}

// matchSoftSyllablesAt checks if haystack[pos:pos+len(needle)] matches needle under
// bounded regional-accent equivalence: every syllable must be soft-equal, at least
// one syllable must be fuzzy-exact, and at most 1 (or 2 for >=4 syls) soft substitutions occur.
func matchSoftSyllablesAt(haystack, haySoft []string, pos int, needle, needleSoft []string) bool {
	L := len(needle)
	if L < 2 || pos+L > len(haystack) {
		return false
	}
	softDiffs := 0
	maxDiffs := 1
	if L >= 4 {
		maxDiffs = 2
	}
	for i := 0; i < L; i++ {
		if haystack[pos+i] == needle[i] {
			continue
		}
		if haySoft[pos+i] != needleSoft[i] {
			return false
		}
		softDiffs++
		if softDiffs > maxDiffs {
			return false
		}
	}
	return softDiffs > 0
}

func containsSoftSyllables(haystack, haySoft, needle, needleSoft []string) bool {
	if len(needle) < 2 || len(needle) > len(haystack) {
		return false
	}
	for i := 0; i <= len(haystack)-len(needle); i++ {
		if matchSoftSyllablesAt(haystack, haySoft, i, needle, needleSoft) {
			return true
		}
	}
	return false
}

func matchSyllablesAt(haystack []string, pos int, needle []string) bool {
	for i, w := range needle {
		if haystack[pos+i] != w {
			return false
		}
	}
	return true
}

func containsSyllables(haystack, needle []string) bool {
	if len(needle) == 0 || len(needle) > len(haystack) {
		return false
	}
	for i := 0; i <= len(haystack)-len(needle); i++ {
		if matchSyllablesAt(haystack, i, needle) {
			return true
		}
	}
	return false
}

func cleanSkillSpokenName(name string) string {
	name = strings.TrimSpace(name)
	if idx := strings.IndexAny(name, "·・"); idx >= 0 {
		left := strings.TrimSpace(name[:idx])
		right := strings.TrimSpace(name[idx+len("·"):])
		if utf8.RuneCountInString(right) >= 2 && utf8.RuneCountInString(right) <= 5 {
			return right
		}
		if utf8.RuneCountInString(left) >= 2 && utf8.RuneCountInString(left) <= 5 {
			return left
		}
	}
	return strings.NewReplacer("·", "", "・", "", "！", "", "!", "", "（", "", "）", "").Replace(name)
}

// ParseAliasList splits comma/Chinese-comma/newline/space separated user aliases cleanly.
func ParseAliasList(raw string) []string {
	raw = strings.NewReplacer("，", ",", "、", ",", "\n", ",", "\r", ",", ";", ",", "；", ",").Replace(raw)
	var out []string
	seen := make(map[string]bool)
	for _, part := range strings.Split(raw, ",") {
		p := strings.TrimSpace(part)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

// FormatAliasList joins user aliases for display in text inputs.
func FormatAliasList(list []string) string {
	return strings.Join(list, "，")
}

// Debouncer prevents duplicate triggers of the same slot within a short window.
type Debouncer struct {
	mu       sync.Mutex
	window   time.Duration
	lastSeen map[CommandKind]time.Time
}

func NewDebouncer(window time.Duration) *Debouncer {
	if window <= 0 {
		window = 1200 * time.Millisecond
	}
	return &Debouncer{
		window:   window,
		lastSeen: make(map[CommandKind]time.Time, 8),
	}
}

func (d *Debouncer) SetWindow(window time.Duration) {
	if window < 0 {
		window = 0
	}
	d.mu.Lock()
	d.window = window
	d.mu.Unlock()
}

// Allow returns true if kind has not been accepted within the debounce window.
func (d *Debouncer) Allow(kind CommandKind, now time.Time) bool {
	if kind == CommandNone {
		return false
	}
	if now.IsZero() {
		now = time.Now()
	}
	bucket := kind
	if bucket == CommandScrollNamed {
		bucket = CommandScroll
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if prev, ok := d.lastSeen[bucket]; ok && now.Sub(prev) < d.window {
		return false
	}
	d.lastSeen[bucket] = now
	return true
}

func normVoiceText(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, s)
}
