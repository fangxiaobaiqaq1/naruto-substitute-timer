//go:build !windows

package hotkey

import "fmt"

// Manager is a no-op stub on non-Windows builds while still validating key specs.
type Manager struct {
	onTrigger func(id int)
}

func New(onTrigger func(id int)) *Manager {
	return &Manager{onTrigger: onTrigger}
}

func (m *Manager) SetBindings(bindings []Binding) []BindResult {
	results := make([]BindResult, len(bindings))
	seen := map[string]string{}
	for i, b := range bindings {
		res := BindResult{ID: b.ID, Name: b.Name, Spec: b.Spec}
		ks, err := ParseKeySpec(b.Spec)
		if err != nil {
			res.Err = err.Error()
			results[i] = res
			continue
		}
		if ks.VK == 0 {
			results[i] = res
			continue
		}
		res.Canonical = ks.Canonical
		if prev, dup := seen[ks.Canonical]; dup {
			res.Err = fmt.Sprintf("与「%s」按键重复（%s）", prev, ks.Canonical)
			results[i] = res
			continue
		}
		seen[ks.Canonical] = b.Name
		res.Err = "全局快捷键仅在 Windows 生效"
		results[i] = res
	}
	return results
}

func (m *Manager) Close() {}
