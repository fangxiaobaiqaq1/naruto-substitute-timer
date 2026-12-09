//go:build windows

package updates

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestApplyReplacesOnlyExeAndRetainsRecoverableOldVersion(t *testing.T) {
	if elevatedSplitToken() {
		t.Skip("the updater refuses to run elevated; run the tests from an unelevated shell")
	}
	cache := t.TempDir()
	t.Setenv("LOCALAPPDATA", cache)
	dir := t.TempDir()
	target := filepath.Join(dir, "timer-app.exe")
	incoming := filepath.Join(Directory(), "download", "timer-app.exe")
	os.MkdirAll(filepath.Dir(incoming), 0700)
	old := []byte("previous executable")
	next := []byte("new verified executable")
	os.WriteFile(target, old, 0700)
	os.WriteFile(incoming, next, 0700)
	config := []byte(`{"player":"preserve me"}`)
	os.WriteFile(filepath.Join(dir, "config.json"), config, 0600)
	hash := sha256.Sum256(next)
	p := Plan{Parent: 0xfffffffc, Target: target, Incoming: incoming, Hash: hex.EncodeToString(hash[:]), Size: int64(len(next)), Version: "v0.2.0"}
	if e := apply(p, "", false); e != nil {
		t.Fatal(e)
	}
	got, _ := os.ReadFile(target)
	if string(got) != string(next) {
		t.Fatal("new executable not installed")
	}
	got, _ = os.ReadFile(target + ".previous")
	if string(got) != string(old) {
		t.Fatal("backup lost")
	}
	got, _ = os.ReadFile(filepath.Join(dir, "config.json"))
	if string(got) != string(config) {
		t.Fatal("settings changed")
	}
	os.WriteFile(incoming, []byte("tampered"), 0700)
	if e := apply(p, "", false); e == nil {
		t.Fatal("tampered update installed")
	}
	got, _ = os.ReadFile(target)
	if string(got) != string(next) {
		t.Fatal("failed update touched current binary")
	}
}

func TestHelperWaitForKill(t *testing.T) {
	if os.Getenv("TIMER_TEST_HELPER_WAIT") != "1" {
		return
	}
	time.Sleep(30 * time.Second)
}

func TestWaitForParentHandlesExitedZombieProcess(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^$")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := uint32(cmd.Process.Pid)
	// Keep a handle open across process exit so OpenProcess still succeeds on
	// the terminated process while QueryFullProcessImageName would return
	// ERROR_GEN_FAILURE (31).
	keepAlive, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
	if err != nil {
		_ = cmd.Process.Kill()
		t.Fatal(err)
	}
	defer windows.CloseHandle(keepAlive)
	_ = cmd.Wait()

	readyName, readyEvent, err := createReadyEvent()
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(readyEvent)

	if err := waitForParent(Plan{Parent: pid, Target: exe, ReadyEvent: readyName}); err != nil {
		t.Fatalf("waitForParent failed on exited zombie process: %v", err)
	}
	if res, err := windows.WaitForSingleObject(readyEvent, 0); err != nil || res != windows.WAIT_OBJECT_0 {
		t.Fatalf("ready event was not signaled: res=%d err=%v", res, err)
	}
}

func TestWaitForParentSignalsReadyEventBeforeParentExits(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestHelperWaitForKill$")
	cmd.Env = append(os.Environ(), "TIMER_TEST_HELPER_WAIT=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	readyName, readyEvent, err := createReadyEvent()
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(readyEvent)

	done := make(chan error, 1)
	go func() {
		done <- waitForParent(Plan{
			Parent:     uint32(cmd.Process.Pid),
			Target:     exe,
			ReadyEvent: readyName,
		})
	}()

	res, err := windows.WaitForSingleObject(readyEvent, 5000)
	if err != nil || res != windows.WAIT_OBJECT_0 {
		t.Fatalf("ready event not signaled while parent alive: res=%d err=%v", res, err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("waitForParent returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("waitForParent did not return after parent exited")
	}
}

func TestRetryTransientFileOp(t *testing.T) {
	attempts := 0
	err := retryTransientFileOp(func() error {
		attempts++
		if attempts < 3 {
			return windows.ERROR_SHARING_VIOLATION
		}
		return nil
	})
	if err != nil || attempts != 3 {
		t.Fatalf("expected success on attempt 3, got err=%v attempts=%d", err, attempts)
	}

	attempts = 0
	permanent := errors.New("permanent failure")
	err = retryTransientFileOp(func() error {
		attempts++
		return permanent
	})
	if !errors.Is(err, permanent) || attempts != 1 {
		t.Fatalf("expected immediate failure on non-transient error, got err=%v attempts=%d", err, attempts)
	}
}
