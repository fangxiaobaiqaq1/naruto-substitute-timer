// Package hotkey registers system-wide hotkeys for the companion skill timer
// using standard Win32 RegisterHotKey (no low-level keyboard hook).
package hotkey

import (
	"fmt"
	"strings"
)

// Win32 RegisterHotKey modifier bitflags.
const (
	ModAlt      uint32 = 0x0001
	ModControl  uint32 = 0x0002
	ModShift    uint32 = 0x0004
	ModWin      uint32 = 0x0008
	ModNoRepeat uint32 = 0x4000
)

// KeySpec is a parsed modifier + virtual-key specification.
type KeySpec struct {
	Modifiers uint32
	VK        uint32
	Canonical string
}

// Binding pairs a numeric action ID with a user-configured key string (e.g. "F1", "Alt+1").
type Binding struct {
	ID   int
	Name string
	Spec string
}

// BindResult reports the registration outcome of one binding.
type BindResult struct {
	ID        int
	Name      string
	Spec      string
	Canonical string
	Active    bool
	Err       string
}

var namedVK = map[string]struct {
	vk   uint32
	disp string
}{
	"F1":        {0x70, "F1"},
	"F2":        {0x71, "F2"},
	"F3":        {0x72, "F3"},
	"F4":        {0x73, "F4"},
	"F5":        {0x74, "F5"},
	"F6":        {0x75, "F6"},
	"F7":        {0x76, "F7"},
	"F8":        {0x77, "F8"},
	"F9":        {0x78, "F9"},
	"F10":       {0x79, "F10"},
	"F11":       {0x7A, "F11"},
	"F12":       {0x7B, "F12"},
	"NUM0":      {0x60, "Num0"},
	"NUM1":      {0x61, "Num1"},
	"NUM2":      {0x62, "Num2"},
	"NUM3":      {0x63, "Num3"},
	"NUM4":      {0x64, "Num4"},
	"NUM5":      {0x65, "Num5"},
	"NUM6":      {0x66, "Num6"},
	"NUM7":      {0x67, "Num7"},
	"NUM8":      {0x68, "Num8"},
	"NUM9":      {0x69, "Num9"},
	"NUMPAD0":   {0x60, "Num0"},
	"NUMPAD1":   {0x61, "Num1"},
	"NUMPAD2":   {0x62, "Num2"},
	"NUMPAD3":   {0x63, "Num3"},
	"NUMPAD4":   {0x64, "Num4"},
	"NUMPAD5":   {0x65, "Num5"},
	"NUMPAD6":   {0x66, "Num6"},
	"NUMPAD7":   {0x67, "Num7"},
	"NUMPAD8":   {0x68, "Num8"},
	"NUMPAD9":   {0x69, "Num9"},
	"NUM*":      {0x6A, "Num*"},
	"NUMMUL":    {0x6A, "Num*"},
	"NUM+":      {0x6B, "Num+"},
	"NUMADD":    {0x6B, "Num+"},
	"NUM-":      {0x6D, "Num-"},
	"NUMSUB":    {0x6D, "Num-"},
	"NUM.":      {0x6E, "Num."},
	"NUMDEC":    {0x6E, "Num."},
	"NUM/":      {0x6F, "Num/"},
	"NUMDIV":    {0x6F, "Num/"},
	"INS":       {0x2D, "Insert"},
	"INSERT":    {0x2D, "Insert"},
	"DEL":       {0x2E, "Delete"},
	"DELETE":    {0x2E, "Delete"},
	"HOME":      {0x24, "Home"},
	"END":       {0x23, "End"},
	"PGUP":      {0x21, "PgUp"},
	"PAGEUP":    {0x21, "PgUp"},
	"PGDN":      {0x22, "PgDn"},
	"PAGEDOWN":  {0x22, "PgDn"},
	"SPACE":     {0x20, "Space"},
	"TAB":       {0x09, "Tab"},
	"BACKSPACE": {0x08, "Backspace"},
	"BS":        {0x08, "Backspace"},
	"UP":        {0x26, "Up"},
	"DOWN":      {0x28, "Down"},
	"LEFT":      {0x25, "Left"},
	"RIGHT":     {0x27, "Right"},
	"CAPSLOCK":  {0x14, "CapsLock"},
	"PAUSE":     {0x13, "Pause"},
	"-":         {0xBD, "-"},
	"=":         {0xBB, "="},
	"[":         {0xDB, "["},
	"]":         {0xDD, "]"},
	"\\":        {0xDC, "\\"},
	";":         {0xBA, ";"},
	"'":         {0xDE, "'"},
	",":         {0xBC, ","},
	".":         {0xBE, "."},
	"/":         {0xBF, "/"},
	"`":         {0xC0, "`"},
}

// ParseKeySpec parses strings like "F1", "Alt+1", "Ctrl+Shift+Q", "Num1".
// An empty string returns a zero KeySpec with nil error (meaning unbound).
func ParseKeySpec(raw string) (KeySpec, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return KeySpec{}, nil
	}
	// Preserve trailing "+" when user writes "Num+" or "Ctrl++".
	tokens := splitKeyTokens(s)
	if len(tokens) == 0 {
		return KeySpec{}, nil
	}

	var mods uint32
	var mainKey string
	for _, tok := range tokens {
		up := strings.ToUpper(strings.TrimSpace(tok))
		if up == "" {
			continue
		}
		switch up {
		case "CTRL", "CONTROL":
			mods |= ModControl
		case "ALT":
			mods |= ModAlt
		case "SHIFT":
			mods |= ModShift
		case "WIN", "SUPER", "META":
			mods |= ModWin
		default:
			if mainKey != "" {
				return KeySpec{}, fmt.Errorf("快捷键 %q 包含多个主键", raw)
			}
			mainKey = up
		}
	}
	if mainKey == "" {
		return KeySpec{}, fmt.Errorf("快捷键 %q 缺少主键（例如 F1、Num1、Alt+1）", raw)
	}

	vk, disp, ok := lookupVK(mainKey)
	if !ok {
		return KeySpec{}, fmt.Errorf("不支持的按键 %q（支持 F1-F12、Num0-9、0-9、A-Z、Insert/Home/PgUp 等）", raw)
	}
	return KeySpec{
		Modifiers: mods,
		VK:        vk,
		Canonical: formatKey(mods, disp),
	}, nil
}

func splitKeyTokens(s string) []string {
	// Handle "Num+" specially so "+" is not split as separator.
	if strings.EqualFold(s, "Num+") {
		return []string{"Num+"}
	}
	var out []string
	var cur strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '+' {
			if cur.Len() > 0 {
				if strings.EqualFold(cur.String(), "Num") && (i == len(s)-1 || s[i+1] == ' ') {
					cur.WriteByte('+')
					continue
				}
				out = append(out, cur.String())
				cur.Reset()
				continue
			}
		}
		cur.WriteByte(s[i])
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func lookupVK(up string) (uint32, string, bool) {
	if v, ok := namedVK[up]; ok {
		return v.vk, v.disp, true
	}
	if len(up) == 1 {
		ch := up[0]
		if ch >= '0' && ch <= '9' {
			return uint32(ch), up, true
		}
		if ch >= 'A' && ch <= 'Z' {
			return uint32(ch), up, true
		}
	}
	return 0, "", false
}

func formatKey(mods uint32, disp string) string {
	var parts []string
	if mods&ModControl != 0 {
		parts = append(parts, "Ctrl")
	}
	if mods&ModAlt != 0 {
		parts = append(parts, "Alt")
	}
	if mods&ModShift != 0 {
		parts = append(parts, "Shift")
	}
	if mods&ModWin != 0 {
		parts = append(parts, "Win")
	}
	parts = append(parts, disp)
	return strings.Join(parts, "+")
}

// ValidateSpec returns the canonical display form of raw, or an error if invalid.
func ValidateSpec(raw string) (string, error) {
	ks, err := ParseKeySpec(raw)
	if err != nil {
		return "", err
	}
	return ks.Canonical, nil
}
