package voice

import (
	"bufio"
	"bytes"
	"fmt"
	"strings"
	"sync"
	"unicode"

	"narutotimer/assets"
)

var (
	ppinyinOnce sync.Once
	ppinyinMap  map[rune]string
	fuzzyMap    map[rune]string
)

var digitPPinyin = map[rune]string{
	'0': "l íng",
	'1': "y ī",
	'2': "èr",
	'3': "s ān",
	'4': "s ì",
	'5': "w ǔ",
	'6': "l iù",
	'7': "q ī",
	'8': "b ā",
	'9': "j iǔ",
}

var digitFuzzy = map[rune]string{
	'0': "lin",
	'1': "yi",
	'2': "er",
	'3': "san",
	'4': "si",
	'5': "wu",
	'6': "liu",
	'7': "qi",
	'8': "ba",
	'9': "jiu",
}

var toneStripReplacer = strings.NewReplacer(
	"ā", "a", "á", "a", "ǎ", "a", "à", "a",
	"ē", "e", "é", "e", "ě", "e", "è", "e",
	"ī", "i", "í", "i", "ǐ", "i", "ì", "i",
	"ō", "o", "ó", "o", "ǒ", "o", "ò", "o",
	"ū", "u", "ú", "u", "ǔ", "u", "ù", "u",
	"ǖ", "v", "ǘ", "v", "ǚ", "v", "ǜ", "v", "ü", "v",
	"ń", "n", "ň", "n", "ǹ", "n", "ḿ", "m",
	" ", "",
)

// normalizeFuzzySyllable strips tones and folds common Mandarin dialect mergers
// (in/ing, en/eng, zh/z, ch/c, sh/s) so homophones & accents match reliably:
//   - 曼波 / 漫波 / 慢播 -> man bo
//   - 二技能 / 而技能 / 二记能 / 2技能 -> er ji nen
//   - 通灵 / 通林 / 同林 / 统领 -> tong lin
//   - 秘卷 / 密卷 / 迷卷 -> mi juan
//   - 查克拉 / 擦克拉 -> ca ke la
func normalizeFuzzySyllable(pp string) string {
	s := strings.ToLower(toneStripReplacer.Replace(pp))
	if s == "" {
		return ""
	}
	switch {
	case strings.HasPrefix(s, "zh"):
		s = "z" + s[2:]
	case strings.HasPrefix(s, "ch"):
		s = "c" + s[2:]
	case strings.HasPrefix(s, "sh"):
		s = "s" + s[2:]
	}
	switch {
	case strings.HasSuffix(s, "ing"):
		s = s[:len(s)-1] // ing -> in
	case strings.HasSuffix(s, "eng"):
		s = s[:len(s)-1] // eng -> en
	}
	return s
}

// DialectSoftSyllable maps a toneless fuzzy syllable into a coarser regional-accent
// equivalence bucket (l↔n, f↔h, b↔p, d↔t, g↔k, j↔q, z↔c, an↔ang).
// Used ONLY as a bounded Stage-2 fallback on multi-syllable commands (max 1 soft
// substitution per 2–3 syllable command) so regional accents match without false triggers.
func DialectSoftSyllable(fuzzy string) string {
	s := strings.TrimSpace(strings.ToLower(fuzzy))
	if s == "" {
		return ""
	}
	switch s[0] {
	case 'p':
		s = "b" + s[1:]
	case 't':
		s = "d" + s[1:]
	case 'k':
		s = "g" + s[1:]
	case 'q':
		s = "j" + s[1:]
	case 'c':
		s = "z" + s[1:]
	case 'n':
		s = "l" + s[1:]
	case 'h':
		s = "f" + s[1:]
	}
	if strings.HasSuffix(s, "ang") && len(s) > 3 {
		s = s[:len(s)-1] // ang/iang/uang -> an/ian/uan
	}
	return s
}

func loadPPinyinMap() map[rune]string {
	ppinyinOnce.Do(func() {
		m := make(map[rune]string, 21000)
		fm := make(map[rune]string, 21000)
		sc := bufio.NewScanner(bytes.NewReader(assets.HanziPPinyin))
		for sc.Scan() {
			line := sc.Text()
			tab := strings.IndexByte(line, '\t')
			if tab <= 0 {
				continue
			}
			rs := []rune(line[:tab])
			if len(rs) != 1 {
				continue
			}
			val := strings.TrimSpace(line[tab+1:])
			if val != "" {
				m[rs[0]] = val
				if f := normalizeFuzzySyllable(val); f != "" {
					fm[rs[0]] = f
				}
			}
		}
		ppinyinMap = m
		fuzzyMap = fm
	})
	return ppinyinMap
}

func loadFuzzyMap() map[rune]string {
	loadPPinyinMap()
	return fuzzyMap
}

// ToFuzzySyllables converts any Chinese/digit/letter phrase into toneless,
// accent-tolerant pinyin syllables (e.g. "曼波" -> ["man", "bo"], "二技能" -> ["er", "ji", "nen"]).
func ToFuzzySyllables(phrase string) []string {
	syls, _ := ToFuzzySyllablesWithSpans(phrase)
	return syls
}

// ToFuzzySyllablesWithSpans converts text into fuzzy syllables along with the
// exclusive rune end-index in []rune(text) for each syllable.
func ToFuzzySyllablesWithSpans(text string) (syls []string, endRune []int) {
	fm := loadFuzzyMap()
	runes := []rune(text)
	syls = make([]string, 0, len(runes))
	endRune = make([]int, 0, len(runes))
	for i, r := range runes {
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			continue
		}
		if f, ok := fm[r]; ok {
			syls = append(syls, f)
			endRune = append(endRune, i+1)
			continue
		}
		if f, ok := digitFuzzy[r]; ok {
			syls = append(syls, f)
			endRune = append(endRune, i+1)
			continue
		}
		lo := unicode.ToLower(r)
		if lo >= 'a' && lo <= 'z' {
			syls = append(syls, string(lo))
			endRune = append(endRune, i+1)
		}
	}
	return syls, endRune
}

// PhraseToPPinyin converts any Chinese/digit/letter phrase (e.g. "曼波", "1技能", "飞雷神")
// into space-separated partial-pinyin tokens.
func PhraseToPPinyin(phrase string) (tokens string, syllables int, ok bool) {
	m := loadPPinyinMap()
	var parts []string
	for _, r := range strings.TrimSpace(phrase) {
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			continue
		}
		if tok, found := m[r]; found {
			parts = append(parts, tok)
			syllables++
			continue
		}
		if tok, found := digitPPinyin[r]; found {
			parts = append(parts, tok)
			syllables++
			continue
		}
		up := unicode.ToUpper(r)
		if up >= 'A' && up <= 'Z' {
			parts = append(parts, string(up))
			syllables++
			continue
		}
	}
	if len(parts) == 0 {
		return "", 0, false
	}
	return strings.Join(parts, " "), syllables, true
}

// BuildKWSKeywords formats a deduplicated sherpa-onnx keywords buffer.
func BuildKWSKeywords(phrases []string, baseThreshold float64) string {
	if baseThreshold < 0.05 || baseThreshold > 0.90 {
		baseThreshold = 0.25
	}
	var b strings.Builder
	seen := make(map[string]bool, len(phrases))
	for _, raw := range phrases {
		label := strings.TrimSpace(raw)
		if label == "" {
			continue
		}
		tag := strings.Map(func(r rune) rune {
			if unicode.IsSpace(r) || r == '@' || r == '/' || r == ':' || r == '#' {
				return -1
			}
			return r
		}, label)
		if tag == "" {
			continue
		}
		toks, syls, ok := PhraseToPPinyin(label)
		if !ok || seen[toks] {
			continue
		}
		seen[toks] = true

		boost := 1.5
		thresh := baseThreshold
		switch {
		case syls <= 1:
			boost = 1.0
			thresh = baseThreshold + 0.20
			if thresh < 0.45 {
				thresh = 0.45
			}
		case syls >= 3:
			boost = 1.8
			thresh = baseThreshold - 0.05
			if thresh < 0.12 {
				thresh = 0.12
			}
		}
		if thresh > 0.85 {
			thresh = 0.85
		}
		fmt.Fprintf(&b, "%s :%.2f #%.2f @%s\n", toks, boost, thresh, tag)
	}
	return b.String()
}
