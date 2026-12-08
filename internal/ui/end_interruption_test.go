package ui

import (
	"narutotimer/internal/frame"
	"strings"
	"testing"
	"time"
)

func TestUncertainAnimationBreaksExitVotes(t *testing.T) {
	for _, gap := range []frame.Frame{{Hold: true}, {Scene: "vs", Hold: true}, {Scene: "result", Hold: true}} {
		at := time.Unix(1700000000, 0)
		frames := []frame.Frame{{Fighting: true, Scene: "fight", LayoutProfile: "duel", Beads: testBeads(4, 4), CapturedAt: at}}
		for i := 1; i <= 20; i++ {
			f := frame.Frame{Scene: "result"}
			if i%2 == 0 {
				f = gap
			}
			f.CapturedAt = at.Add(time.Duration(i) * 20 * time.Millisecond)
			frames = append(frames, f)
		}
		s := testSession(frames)
		for range frames {
			s.captureOnce()
		}
		if !s.fighting {
			t.Fatalf("interrupted/duplicate result hits accumulated into exit: %+v", gap)
		}
	}
}

func TestLongCinematicHoldsMatchAndClockWithoutBeanVotes(t *testing.T) {
	at := time.Unix(1700000000, 0)
	frames := []frame.Frame{
		{Fighting: true, Scene: "fight", LayoutProfile: "duel", Beads: testBeads(4, 4), CapturedAt: at},
		{Fighting: true, Scene: "fight", LayoutProfile: "duel", Beads: testBeads(3, 4), CapturedAt: at.Add(20 * time.Millisecond)},
		{Fighting: true, Scene: "fight", LayoutProfile: "duel", Beads: testBeads(3, 4), CapturedAt: at.Add(40 * time.Millisecond)},
	}
	for i := 1; i <= 150; i++ {
		frames = append(frames, frame.Frame{Hold: true, Scene: "blank", CapturedAt: at.Add(40*time.Millisecond + time.Duration(i)*20*time.Millisecond)})
	}
	s := testSession(frames)
	for i := range frames {
		s.captureOnce()
		if i < 3 {
			continue
		}
		if !s.fighting || s.left.EventCount() != 1 || !s.left.Active() {
			t.Fatal("animation reset clock or invented event")
		}
		if line := s.statusLine(); !strings.Contains(line, "决斗场 · 画面遮挡") || !strings.Contains(line, "左?/右?") {
			t.Fatalf("misleading cinematic status: %s", line)
		}
	}
}

func TestExitRejectsRepeatedTimestampButAcceptsStaticPage(t *testing.T) {
	at := time.Unix(1700000000, 0)
	s := testSession(nil)
	s.applyScene(frame.Frame{Fighting: true, Scene: "fight", CapturedAt: at})
	for range 20 {
		s.applyScene(frame.Frame{Scene: "result", CapturedAt: at.Add(time.Millisecond)})
	}
	if !s.fighting {
		t.Fatal("same captured frame reset match")
	}
	for i := 1; i <= 10; i++ {
		s.applyScene(frame.Frame{Scene: "result", Duplicate: true, CapturedAt: at.Add(time.Duration(i+1) * 20 * time.Millisecond)})
	}
	if s.fighting {
		t.Fatal("fresh captures of static result cannot exit")
	}
}

func TestUnrecognizedNonFightHoldWaitsForClockThenExitsAndClearsAutoSide(t *testing.T) {
	at := time.Unix(1700000000, 0)
	var frames []frame.Frame
	frames = append(frames,
		frame.Frame{Fighting: true, Scene: "fight", LayoutProfile: "duel", Beads: testBeads(4, 4), PlayerSide: "left", PlayerName: "鸣人", CapturedAt: at},
		frame.Frame{Fighting: true, Scene: "fight", LayoutProfile: "duel", Beads: testBeads(4, 3), CapturedAt: at.Add(20 * time.Millisecond)},
		frame.Frame{Fighting: true, Scene: "fight", LayoutProfile: "duel", Beads: testBeads(4, 3), CapturedAt: at.Add(40 * time.Millisecond)},
	)
	for i := 1; i <= 32; i++ {
		frames = append(frames, frame.Frame{
			Hold:       true,
			Scene:      "fight",
			CapturedAt: at.Add(40*time.Millisecond + time.Duration(i)*500*time.Millisecond),
		})
	}
	s := testSession(frames)
	s.cfg.UI.PlayerSide = "auto"
	s.cfg.UI.PlayerNames = []string{"鸣人"}
	s.side = ""
	for i := 0; i < 3+18; i++ {
		s.captureOnce()
	}
	// 9.0 s into sticky hold: past 8 s, but the 15 s right countdown is still running.
	if !s.fighting || s.side != "left" || len(s.right.LatestRemaining(at.Add(9040*time.Millisecond))) == 0 {
		t.Fatalf("9 s hold dropped active countdown or side early: fighting=%v side=%q", s.fighting, s.side)
	}
	for i := 3 + 18; i < len(frames); i++ {
		s.captureOnce()
	}
	// 16.0 s into sticky hold: countdown has expired and >= 8 s unbroken non-fight hold elapsed.
	if s.fighting || s.side != "" || s.autoIdentity.Side != "" || s.right.EventCount() != 0 {
		t.Fatalf("expired sticky hold kept stale match/side: fighting=%v side=%q cached=%q events=%d",
			s.fighting, s.side, s.autoIdentity.Side, s.right.EventCount())
	}
}
