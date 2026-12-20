//go:build windows

package hotkey

import (
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

var (
	user32               = syscall.NewLazyDLL("user32.dll")
	kernel32             = syscall.NewLazyDLL("kernel32.dll")
	procRegisterHotKey   = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey = user32.NewProc("UnregisterHotKey")
	procGetMessageW      = user32.NewProc("GetMessageW")
	procPeekMessageW     = user32.NewProc("PeekMessageW")
	procPostThreadMsgW   = user32.NewProc("PostThreadMessageW")
	procGetCurrentTID    = kernel32.NewProc("GetCurrentThreadId")
)

const (
	wmHotkey = 0x0312
	wmQuit   = 0x0012
	wmRebind = 0x8001 // WM_APP + 1
	wmStop   = 0x8002 // WM_APP + 2
	pmNoRem  = 0x0000
)

type winMSG struct {
	HWND    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	PtX     int32
	PtY     int32
}

type rebindReq struct {
	bindings []Binding
	reply    chan []BindResult
}

// Manager owns a dedicated Win32 message-loop thread that registers/unregisters
// global hotkeys cleanly without installing any keyboard hook.
type Manager struct {
	onTrigger func(id int)

	mu        sync.Mutex
	tid       uint32
	pending   *rebindReq
	closed    bool
	ready     chan struct{}
	done      chan struct{}
	closeOnce sync.Once
}

// New starts the background Win32 hotkey message loop.
func New(onTrigger func(id int)) *Manager {
	m := &Manager{
		onTrigger: onTrigger,
		ready:     make(chan struct{}),
		done:      make(chan struct{}),
	}
	go m.loop()
	<-m.ready
	return m
}

func (m *Manager) loop() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(m.done)

	tid, _, _ := procGetCurrentTID.Call()
	// Force Windows to create the thread's message queue before accepting PostThreadMessageW.
	var msg winMSG
	procPeekMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, pmNoRem)

	m.mu.Lock()
	m.tid = uint32(tid)
	m.mu.Unlock()
	close(m.ready)

	activeIDs := map[int]bool{}
	unregisterAll := func() {
		for id := range activeIDs {
			procUnregisterHotKey.Call(0, uintptr(id))
			delete(activeIDs, id)
		}
	}
	defer unregisterAll()

	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ret) <= 0 {
			return
		}
		switch msg.Message {
		case wmStop, wmQuit:
			return
		case wmHotkey:
			id := int(msg.WParam)
			if m.onTrigger != nil {
				go m.onTrigger(id)
			}
		case wmRebind:
			m.mu.Lock()
			req := m.pending
			m.pending = nil
			m.mu.Unlock()
			if req == nil {
				continue
			}
			unregisterAll()
			results := make([]BindResult, len(req.bindings))
			seen := map[string]string{}
			for i, b := range req.bindings {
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
				ok, _, callErr := procRegisterHotKey.Call(
					0,
					uintptr(b.ID),
					uintptr(ks.Modifiers|ModNoRepeat),
					uintptr(ks.VK),
				)
				if ok == 0 {
					res.Err = fmt.Sprintf("%s 已被其他程序占用（%v）", ks.Canonical, callErr)
				} else {
					res.Active = true
					activeIDs[b.ID] = true
				}
				results[i] = res
			}
			req.reply <- results
		}
	}
}

// SetBindings replaces all currently active global hotkeys with bindings.
func (m *Manager) SetBindings(bindings []Binding) []BindResult {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	if m.closed || m.tid == 0 {
		m.mu.Unlock()
		return nil
	}
	req := &rebindReq{
		bindings: append([]Binding(nil), bindings...),
		reply:    make(chan []BindResult, 1),
	}
	m.pending = req
	tid := m.tid
	m.mu.Unlock()

	ok, _, _ := procPostThreadMsgW.Call(uintptr(tid), wmRebind, 0, 0)
	if ok == 0 {
		return nil
	}
	select {
	case res := <-req.reply:
		return res
	case <-m.done:
		return nil
	}
}

// Close unregisters every hotkey and stops the message-loop thread.
func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.closeOnce.Do(func() {
		m.mu.Lock()
		m.closed = true
		tid := m.tid
		m.mu.Unlock()
		if tid != 0 {
			procPostThreadMsgW.Call(uintptr(tid), wmStop, 0, 0)
		}
		<-m.done
	})
}
