package app

import (
	"fmt"
	"math"
	"time"
)

// recoveryReuseWindow is how far from a cooldown end a one-frame +1 still
// counts as that bean's recovery. The clock starts at the first frame that
// showed the drop, so the recovery shows up within about one capture interval
// of the computed end; the window adds margin for jitter.
const recoveryReuseWindow = 250 * time.Millisecond

// SideClock 跟踪一侧替身冷却。
// 掉 1 颗豆 = 放替身；一次掉光（4 或 6）= 大招，不计时。
// 开钟时刻 = 第一帧不再显示原豆数的 CapturedAt：通常就是第一次看到掉豆的那一帧；
// 掉豆前那几帧看不清（豆被用掉时自己的闪光就会遮住几帧）时，是看不清的第一帧。
// 剩余 = cd − (now − CapturedAt)。确认只用来判定“是不是真掉豆”，不加进剩余。
type SideClock struct {
	lastReady       int
	hasPrev         bool
	ends            []time.Time
	due             []time.Time // Ends passed within recoveryReuseWindow, not yet matched by a recovery.
	pendingReady    int
	pendingAt       time.Time
	pendingHits     int
	pendingRecovery time.Time // The cooldown end a pending +1 matches; zero if none.
	observedAt      time.Time
	validAt         time.Time
	maxGap          time.Duration
	inheritedReturn bool
	lastEventAt     time.Time
	lastEventEnd    time.Time
	eventCount      uint64 // Confirmed events in this match; independent of active timers.
	eventSerial     uint64
	// gapFrom is the first frame after validAt that no longer showed the count:
	// the start of an unreadable stretch, or a pending drop's first sighting when
	// the stretch interrupted it. Zero while the last frame was readable.
	gapFrom time.Time
}

func (c *SideClock) Observe(ready int, fighting bool, capturedAt time.Time, cd time.Duration, confirmNeed int) {
	if capturedAt.IsZero() {
		capturedAt = time.Now()
	}
	if confirmNeed < 1 {
		confirmNeed = 1
	}
	if !fighting {
		c.InvalidateObservation(capturedAt)
		return
	}
	// 同一张截图以及乱序结果都不能为事件再投一票。
	if !c.observedAt.IsZero() && !capturedAt.After(c.observedAt) {
		return
	}
	c.observedAt = capturedAt
	gapFrom := c.gapFrom
	c.gapFrom = time.Time{}
	if c.maxGap > 0 && !c.validAt.IsZero() && capturedAt.Sub(c.validAt) > c.maxGap {
		c.hasPrev = false
		c.clearPending()
	}
	c.validAt = capturedAt
	c.expire(capturedAt)
	if !c.hasPrev {
		c.inheritedReturn = false
		c.lastReady = ready
		c.hasPrev = true
		c.clearPending()
		return
	}
	if ready == c.lastReady {
		if !c.reuseAfterRecovery(ready) {
			c.inheritedReturn = false
			c.clearPending()
			return
		}
		// A bean used again as soon as it recovers is lit for at most one frame.
		// That +1 matched the bean's cooldown end, so it was the recovery, and
		// this frame is the first evidence of the next substitute: confirm it
		// like any other drop, from this frame.
		c.useRecovery(c.pendingRecovery)
		c.lastReady = ready + 1
	}
	// 恢复也需要连续的新观测，至少两帧才能排除单帧闪亮。
	// 不能因另一颗豆还在冷却就禁止恢复，否则恢复后再使用会漏计。
	if ready > c.lastReady && confirmNeed < 2 {
		confirmNeed = 2
	}
	if c.inheritedReturn && confirmNeed < 2 {
		confirmNeed = 2
	}
	if c.pendingHits == 0 || c.pendingReady != ready {
		c.pendingReady = ready
		c.pendingAt = capturedAt
		// The bean being used flashes, so a substitute's own frames are often
		// unreadable: a drop first seen right after such a stretch (within maxGap,
		// else the baseline was resynchronized above) dates from its start. That
		// is never later than the drop became visible, the safe side for a timer
		// that says when the opponent can substitute again.
		if ready < c.lastReady && !gapFrom.IsZero() {
			c.pendingAt = gapFrom
		}
		c.pendingHits = 1
		c.pendingRecovery = time.Time{}
		if ready == c.lastReady+1 && !c.inheritedReturn {
			c.pendingRecovery = c.expectedRecovery(capturedAt)
		}
	} else {
		c.pendingHits++
	}
	if c.pendingHits < confirmNeed {
		return
	}
	if ready > c.lastReady {
		// A confirmed recovery accounts for its cooldown end: a later glint
		// near the same end must not pair with it again.
		c.useRecovery(c.pendingRecovery)
	}
	// A lower count on the far side of a character-swap animation establishes
	// what is visible NOW. Even repeated lower frames cannot prove a drop was
	// observed in this round. Preserve existing clocks/counts, not this inference.
	if c.lastReady-ready == 1 && !c.inheritedReturn {
		c.ends = append(c.ends, c.pendingAt.Add(cd))
		c.lastEventAt = c.pendingAt
		c.lastEventEnd = c.pendingAt.Add(cd)
		c.eventCount++
		c.eventSerial++
	}
	c.lastReady = ready
	c.inheritedReturn = false
	c.clearPending()
}

// ResumeInheritedObservation resumes a positively identified in-match swap.
// Beans belong to the side, not the newly visible character. Keep lastReady
// until it is seen again or a different return count is confirmed twice; that
// difference only calibrates the baseline, NEVER starts a new clock. This is
// an evidence boundary, not a timed ban on genuine post-baseline substitutes.
// Never overwrite lastReady with a single return flash. Only the first fresh observation is
// allowed across this explicit pause; subsequent observation gaps still obey
// maxGap. Geometry/topology changes already set hasPrev=false and take priority.
// This does NOT authorize continuity across capture failure or unknown scenes.
func (c *SideClock) ResumeInheritedObservation(at time.Time) bool {
	if !at.IsZero() && !c.observedAt.IsZero() && !at.After(c.observedAt) {
		return false
	}
	c.validAt = time.Time{}
	c.gapFrom = time.Time{}
	c.clearPending()
	c.inheritedReturn = c.hasPrev
	return true
}

// InvalidateObservation 中断待确认事件，保留已确认的豆数和正在走的计时。
// 看不清的帧可以让 UI 沿用显示，但不能沿用上次观测来凑确认帧数。
func (c *SideClock) InvalidateObservation(capturedAt time.Time) {
	if capturedAt.IsZero() {
		capturedAt = time.Now()
	}
	// Remember where the count stopped being visible (see gapFrom). A pending
	// drop was seen earlier still; its votes go, its first sighting does not.
	if c.gapFrom.IsZero() && c.hasPrev && !c.validAt.IsZero() && capturedAt.After(c.validAt) {
		c.gapFrom = capturedAt
		if c.pendingHits > 0 && c.pendingReady < c.lastReady && c.pendingAt.Before(capturedAt) {
			c.gapFrom = c.pendingAt
		}
	}
	if c.observedAt.IsZero() || capturedAt.After(c.observedAt) {
		c.observedAt = capturedAt
	}
	c.clearPending()
}

// HoldObservation maintains continuity only for a newly acquired, identical
// pixel frame matching the latest observed count. It never adds a confirmation
// vote, repairs an expired gap, or accepts a synthetic heartbeat/replayed time.
func (c *SideClock) HoldObservation(ready int, capturedAt time.Time) bool {
	if capturedAt.IsZero() || !c.hasPrev || c.validAt.IsZero() || !capturedAt.After(c.observedAt) {
		return false
	}
	expected := c.lastReady
	if c.pendingHits > 0 {
		expected = c.pendingReady
	}
	if ready != expected || (c.maxGap > 0 && capturedAt.Sub(c.validAt) > c.maxGap) {
		return false
	}
	c.observedAt, c.validAt = capturedAt, capturedAt
	c.gapFrom = time.Time{}
	return true
}

func (c *SideClock) clearPending() {
	c.pendingReady = 0
	c.pendingAt = time.Time{}
	c.pendingHits = 0
	c.pendingRecovery = time.Time{}
}

// reuseAfterRecovery reports whether the pending candidate is exactly one
// fresh frame of ready+1 that matched a cooldown end. Any interruption since
// (unknown frame, swap, other count) has cleared or replaced the candidate.
func (c *SideClock) reuseAfterRecovery(ready int) bool {
	return c.pendingHits == 1 && c.pendingReady == ready+1 && !c.pendingRecovery.IsZero()
}

// expectedRecovery returns a cooldown end within recoveryReuseWindow of at
// (the first in event order), or zero. due holds ends that have passed, ends
// the running ones.
func (c *SideClock) expectedRecovery(at time.Time) time.Time {
	for _, end := range c.due {
		if at.Sub(end) <= recoveryReuseWindow {
			return end
		}
	}
	for _, end := range c.ends {
		if end.Sub(at) <= recoveryReuseWindow {
			return end
		}
	}
	return time.Time{}
}

// useRecovery removes a matched cooldown end, so one recovery pairs with at
// most one observation. A running clock it ends early has visibly recovered.
func (c *SideClock) useRecovery(end time.Time) {
	if end.IsZero() {
		return
	}
	for _, list := range []*[]time.Time{&c.due, &c.ends} {
		for i, value := range *list {
			if value.Equal(end) {
				*list = append((*list)[:i], (*list)[i+1:]...)
				return
			}
		}
	}
}

func (c *SideClock) expire(now time.Time) {
	alive := c.ends[:0]
	for _, end := range c.ends {
		if end.After(now) {
			alive = append(alive, end)
		} else {
			c.due = append(c.due, end)
		}
	}
	c.ends = alive
	// An end older than the window can no longer pair with a +1 seen from now on.
	recent := c.due[:0]
	for _, end := range c.due {
		if now.Sub(end) <= recoveryReuseWindow {
			recent = append(recent, end)
		}
	}
	c.due = recent
}

func (c *SideClock) Remaining(now time.Time) []float64 {
	out := make([]float64, 0, len(c.ends))
	for _, end := range c.ends {
		sec := end.Sub(now).Seconds()
		if sec > 0 {
			out = append(out, sec)
		}
	}
	return out
}

// LatestRemaining is the current substitute's clock. A previous clock with a
// small timing error must not hide the newly confirmed event. Keep the latest
// end separately: expiring it must never reveal an older, longer clock again.
func (c *SideClock) LatestRemaining(now time.Time) []float64 {
	if sec := c.lastEventEnd.Sub(now).Seconds(); sec > 0 && !c.lastEventEnd.IsZero() {
		return []float64{sec}
	}
	return nil
}

// LatestRemainingFor projects an alternative duration from the SAME confirmed
// substitute timestamp. It never creates a second event or revives a pre-reset
// event. The boolean distinguishes a completed countdown from no event at all.
func (c *SideClock) LatestRemainingFor(now time.Time, duration time.Duration) (float64, bool) {
	if c.lastEventEnd.IsZero() || duration <= 0 {
		return 0, false
	}
	return max(0, c.lastEventAt.Add(duration).Sub(now).Seconds()), true
}

// EventCount does not fall when a cooldown expires, a frame is obscured, or the
// source is resized. Reset starts numbering at zero for a new match.
func (c *SideClock) EventCount() uint64 { return c.eventCount }

func (c *SideClock) DisplayKey(now time.Time) int {
	secs := c.Remaining(now)
	if len(secs) == 0 {
		return 0
	}
	return DisplayTenths(secs[0]) + len(secs)*10000
}

func (c *SideClock) Active() bool {
	return len(c.ends) > 0
}

func (c *SideClock) LastReady() int { return c.lastReady }

// SetObservationGap bounds how far apart independent visual evidence may be.
// A longer gap resynchronizes the baseline instead of inventing an event time.
func (c *SideClock) SetObservationGap(d time.Duration) { c.maxGap = d }

// LastEvent returns the acquisition time of the first confirming observation.
// Serial remains monotonic across scene resets, allowing reliable diagnostics.
func (c *SideClock) LastEvent() (time.Time, uint64) { return c.lastEventAt, c.eventSerial }

func (c *SideClock) Reset() {
	c.inheritedReturn = false
	c.lastReady = 0
	c.hasPrev = false
	c.ends = c.ends[:0]
	c.due = c.due[:0]
	c.observedAt = time.Time{}
	c.validAt = time.Time{}
	c.lastEventEnd = time.Time{}
	c.eventCount = 0
	c.gapFrom = time.Time{}
	c.clearPending()
}

// ResetRound clears the visual baseline and any clock that belonged to the
// prior round, but deliberately keeps the match-wide event number and serial.
// The overlay's "第 N 次" counts confirmed opponent substitutes in the match;
// a new round must not fabricate another event or make that count jump back.
func (c *SideClock) ResetRound() {
	c.inheritedReturn = false
	c.lastReady = 0
	c.hasPrev = false
	c.ends = c.ends[:0]
	c.due = c.due[:0]
	c.observedAt = time.Time{}
	c.validAt = time.Time{}
	c.lastEventEnd = time.Time{}
	c.gapFrom = time.Time{}
	c.clearPending()
}

// ResyncObservation forgets the old visual baseline after capture geometry or
// source changes. Existing cooldowns keep running; the next trusted frame only
// establishes the new baseline, so remapping pixels cannot invent a bean drop.
func (c *SideClock) ResyncObservation() {
	c.inheritedReturn = false
	c.hasPrev = false
	c.validAt = time.Time{}
	c.gapFrom = time.Time{}
	c.clearPending()
}

// SyncReady 切回对局时只校准豆数，不开新钟。
func (c *SideClock) SyncReady(ready int) {
	c.inheritedReturn = false
	c.lastReady = ready
	c.hasPrev = true
	c.gapFrom = time.Time{}
	c.clearPending()
}

// DisplayTenths 把剩余收成 0.1 秒一格：14.87 → 148，14.80 → 148，14.79 → 147。
func DisplayTenths(sec float64) int {
	if sec <= 0 {
		return 0
	}
	return int(math.Floor(sec*10 + 1e-9))
}

// FormatCD 按 0.1 秒跳动：15.0 → 14.9 → … → 0.1 → —。
// 内核仍用时间戳算剩余，界面只在这一格变化时换字。
func FormatCD(secs []float64) string {
	if len(secs) == 0 {
		return "—"
	}
	n := DisplayTenths(secs[0])
	if n <= 0 {
		return "—"
	}
	return fmt.Sprintf("%.1f", float64(n)/10)
}

// NextTenthDelay 等到下一格 0.1 再醒。没到点不刷。
func NextTenthDelay(sec float64) time.Duration {
	n := DisplayTenths(sec)
	if n <= 0 {
		return 80 * time.Millisecond
	}
	until := sec - float64(n)/10
	d := time.Duration(until*float64(time.Second)) + 3*time.Millisecond
	if d < 4*time.Millisecond {
		d = 4 * time.Millisecond
	}
	if d > 110*time.Millisecond {
		d = 110 * time.Millisecond
	}
	return d
}
