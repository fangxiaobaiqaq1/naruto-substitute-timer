package hotkey

import "testing"

func TestParseKeySpec(t *testing.T) {
	cases := []struct {
		in   string
		mods uint32
		vk   uint32
		want string
	}{
		{"", 0, 0, ""},
		{"f1", 0, 0x70, "F1"},
		{"F12", 0, 0x7B, "F12"},
		{"alt+1", ModAlt, '1', "Alt+1"},
		{"Ctrl+Shift+Q", ModControl | ModShift, 'Q', "Ctrl+Shift+Q"},
		{"numpad3", 0, 0x63, "Num3"},
		{"Num+", 0, 0x6B, "Num+"},
		{"Ctrl+Num+", ModControl, 0x6B, "Ctrl+Num+"},
		{"pgup", 0, 0x21, "PgUp"},
	}
	for _, tc := range cases {
		ks, err := ParseKeySpec(tc.in)
		if err != nil {
			t.Errorf("ParseKeySpec(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if ks.Modifiers != tc.mods || ks.VK != tc.vk || ks.Canonical != tc.want {
			t.Errorf("ParseKeySpec(%q) = %+v, want mods=%x vk=%x canonical=%q", tc.in, ks, tc.mods, tc.vk, tc.want)
		}
	}

	for _, bad := range []string{"Ctrl+", "F13", "A+B", "NotAKey"} {
		if _, err := ParseKeySpec(bad); err == nil {
			t.Errorf("ParseKeySpec(%q) expected error, got nil", bad)
		}
	}
}

func TestManagerDuplicateDetection(t *testing.T) {
	m := New(nil)
	defer m.Close()
	res := m.SetBindings([]Binding{
		{ID: 1, Name: "一技能", Spec: "F1"},
		{ID: 2, Name: "二技能", Spec: "f1"},
	})
	if len(res) != 2 {
		t.Fatalf("len(res) = %d, want 2", len(res))
	}
	if res[1].Err == "" {
		t.Fatalf("expected duplicate error on second binding, got %+v", res[1])
	}
}
