package hudtext

import (
	"context"
	"image"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"narutotimer/internal/config"
	"narutotimer/internal/engine"
	"narutotimer/internal/match"
	"narutotimer/internal/ocr"
	"narutotimer/internal/safego"
)

const requestInterval = 400 * time.Millisecond
const refreshInterval = 2 * time.Second
const resultMaxAge = 2 * time.Second
const retryDelay = 5 * time.Second

type frameKey struct {
	bounds  image.Rectangle
	regions [2]image.Rectangle
	profile string
}
type job struct {
	generation uint64
	key        frameKey
	at         time.Time
	strips     [2]strip
	names      []string // exact account snapshot for a VS footer job
}
type completion struct {
	job    job
	titles [2]Title
	err    error
	proofs [2][2]*glyphEvidence // per side: ninja, exact account
}
type valueState struct {
	candidate, accepted string
	hits                int
	at                  time.Time
}

func (s *valueState) observe(value string, at time.Time) {
	if value == "" {
		*s = valueState{}
		return
	}
	if value != s.candidate {
		*s = valueState{candidate: value, hits: 1, at: at}
		return
	}
	if at.After(s.at) {
		s.hits++
		s.at = at
	}
	if s.hits >= 2 {
		s.accepted = value
	}
}

type sideState struct {
	signature                [32]byte
	ninja, account           valueState
	candidate                valueState
	ninjaProof, accountProof *glyphEvidence
}

// Engine decorates pixel detection with optional text evidence. The hot path
// NEVER waits for recognition, writes a PNG, starts a process or queues frames.
// One in-flight request and one result bound CPU, memory and stale work.
type Engine struct {
	inner                 engine.Engine
	reader                ocr.Recognizer
	cfg                   config.Config
	names                 func() []string
	dict                  Dictionary
	mu                    sync.Mutex
	enabled, closed, busy bool
	refresh, pollOCR      bool // re-run async evidence on identical pixels, not new bean votes
	generation            uint64
	key                   frameKey
	haveKey               bool
	lastAt, nextAt        time.Time
	namesKey              string    // Exact configured account list used by accepted OCR evidence.
	pausedAt              time.Time // Nonzero only during a bounded same-scene hold.
	retryAt               time.Time // backend failure, independent of scene generation
	sides                 [2]sideState
	names_                *nameLayout // cached for e.cfg.Layout; nil = rebuild
	namesBad              bool        // e.cfg.Layout has an invalid content mode
	status, lastError     string
	jobs                  chan job
	results               chan completion
	ctx                   context.Context
	cancel                context.CancelFunc
	wg                    sync.WaitGroup
}

func New(inner engine.Engine, cfg config.Config, reader ocr.Recognizer, names func() []string) *Engine {
	ctx, cancel := context.WithCancel(context.Background())
	if names == nil {
		stored := append([]string(nil), cfg.UI.PlayerNames...)
		names = func() []string { return stored }
	}
	e := &Engine{inner: inner, reader: reader, cfg: cfg, names: names, dict: NewDictionary(cfg.UI.SubstituteTable), enabled: cfg.UI.AutoTextRecognition, status: "waiting", jobs: make(chan job, 1), results: make(chan completion, 1), ctx: ctx, cancel: cancel}
	e.wg.Add(1)
	go e.work()
	return e
}

// configuredNames returns a stable, exact snapshot. Settings can change while
// OCR work is in flight; an old accepted account must never be reinterpreted as
// an opponent simply because the configured "my names" list changed.
func configuredNames(names []string) ([]string, string) {
	set := map[string]bool{}
	for _, name := range names {
		if name = strings.TrimSpace(name); name != "" {
			set[name] = true
		}
	}
	out := make([]string, 0, len(set))
	for name := range set {
		out = append(out, name)
	}
	sort.Strings(out)
	return out, strings.Join(out, "\x00")
}

func (e *Engine) work() {
	defer e.wg.Done()
	for {
		select {
		case <-e.ctx.Done():
			return
		case request := <-e.jobs:
			if e.ctx.Err() != nil {
				return
			}
			out := e.read(request)
			select {
			case e.results <- out:
			case <-e.ctx.Done():
				return
			}
		}
	}
}

// read runs one OCR job. A panic in the OCR backend or the text matching fails
// this job like a backend error (status "unavailable", retried later) instead
// of ending the process from this background goroutine.
func (e *Engine) read(request job) (out completion) {
	defer func() {
		if p := safego.Recovered(recover()); p != nil {
			safego.Report("text recognition", p)
			out = completion{job: request, err: p}
		}
	}()
	sheet := buildSheet(request.strips)
	ctx, cancel := context.WithTimeout(e.ctx, 3*time.Second)
	defer cancel()
	lines, err := sheet.read(ctx, e.reader)
	cancel()
	out = completion{job: request, err: err}
	if err == nil {
		for i, raw := range sheet.texts(lines) {
			if request.key.profile == "vs" {
				out.titles[i].Account = footerAccount(raw, request.names)
				// The whole footer signature binds the COMPLETE account. A local
				// prefix proof could survive an appended character in a new name.
				continue
			}
			out.titles[i] = e.dict.consensus(raw)
			out.proofs[i][0] = sheet.evidence(lines, request, i, out.titles[i].Ninja)
			if out.titles[i].Account != "" {
				out.proofs[i][1] = sheet.evidence(lines, request, i, "("+out.titles[i].Account+")")
			}
		}
	}
	return out
}

func (e *Engine) invalidate() {
	e.generation++
	e.haveKey = false
	e.sides = [2]sideState{}
	e.nextAt = time.Time{}
	e.pausedAt = time.Time{}
}

func (e *Engine) backendFailed(at time.Time, cause error) {
	e.status = "unavailable"
	e.lastError = "本机 OCR 暂不可用，仍使用模板/手动选择"
	if cause != nil {
		// Keep the useful initialization/timeout reason without an unbounded
		// runtime dump flooding the diagnostics label and capture log.
		detail := []rune(strings.Join(strings.Fields(cause.Error()), " "))
		if len(detail) > 320 {
			detail = append(detail[:320], '…')
		}
		e.lastError += ": " + string(detail)
	}
	e.retryAt = at.Add(retryDelay)
}

func (e *Engine) SetEnabled(enabled bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || e.enabled == enabled {
		return
	}
	e.enabled = enabled
	e.refresh = true
	e.invalidate()
	e.lastError = ""
	e.retryAt = time.Time{}
	if enabled {
		e.status = "waiting"
	} else {
		e.status = "off"
	}
}

// SetPreMatchSideRecognition controls VS footer OCR independently of battle
// title OCR. A setting change invalidates in-flight and accepted VS evidence.
// SetSkipClassicAvatars forwards the AI fast-path hint to the wrapped Gated/RGB engine.
func (e *Engine) SetSkipClassicAvatars(on bool) {
	if e == nil {
		return
	}
	if skipper, ok := e.inner.(interface{ SetSkipClassicAvatars(bool) }); ok {
		skipper.SetSkipClassicAvatars(on)
	}
}

func (e *Engine) SetPreMatchSideRecognition(on bool) {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	if e.cfg.UI.PreMatchSideRecognition != on {
		e.cfg.UI.PreMatchSideRecognition = on
		e.refresh = true
		e.invalidate()
	}
	e.mu.Unlock()
	if inner, ok := e.inner.(interface{ SetPreMatchSideRecognition(bool) }); ok {
		inner.SetPreMatchSideRecognition(on)
	}
}

// NeedsAnalysis lets a frozen loading screen consume completed OCR and submit
// its next bounded confirmation. Capture fingerprints still mark it Duplicate.
func (e *Engine) NeedsAnalysis(at time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return false
	}
	if at.IsZero() {
		at = time.Now()
	}
	_, namesKey := configuredNames(e.names())
	return e.refresh || namesKey != e.namesKey || len(e.results) > 0 ||
		(!e.lastAt.IsZero() && at.Before(e.lastAt)) || (!e.pausedAt.IsZero() && at.Sub(e.pausedAt) > textPauseTTL) ||
		(e.pollOCR && !e.busy && !at.Before(e.nextAt) && !at.Before(e.retryAt))
}

// SetCalibration applies a live region calibration (docs/区域校准.md) to
// the OCR name strips and the wrapped engine; text read with the old strips
// is discarded.
func (e *Engine) SetCalibration(c *config.RegionCalibration) {
	if c != nil {
		clone := *c
		for _, r := range []**config.NormalizedRect{&clone.LeftBeads, &clone.RightBeads, &clone.LeftAvatar, &clone.RightAvatar} {
			if *r != nil {
				v := **r
				*r = &v
			}
		}
		c = &clone
	}
	e.mu.Lock()
	e.cfg.Layout.Calibration = c
	e.names_, e.namesBad = nil, false
	e.invalidate()
	e.mu.Unlock()
	if inner, ok := e.inner.(engine.Calibrator); ok {
		inner.SetCalibration(c)
	}
}

func (e *Engine) CalibrationRevision() uint64 {
	if inner, ok := e.inner.(engine.Calibrator); ok {
		return inner.CalibrationRevision()
	}
	return 0
}

func (e *Engine) Analyze(img *image.RGBA) engine.Result { return e.AnalyzeAt(img, time.Now()) }
func (e *Engine) AnalyzeAt(img *image.RGBA, at time.Time) engine.Result {
	var res engine.Result
	if timed, ok := e.inner.(engine.TimedEngine); ok {
		res = timed.AnalyzeAt(img, at)
	} else {
		res = e.inner.Analyze(img)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.refresh, e.pollOCR = false, false
	if at.IsZero() {
		at = time.Now()
	}
	names, namesKey := configuredNames(e.names())
	if namesKey != e.namesKey {
		// Evidence belongs to the configured account list that produced it.
		// Clear old OCR results before treating a non-mine account as "opponent".
		e.invalidate()
		e.namesKey = namesKey
	}
	if !e.lastAt.IsZero() && at.Before(e.lastAt) {
		e.invalidate()
		// Replay/clock reversal starts a new time domain, not an infinite backoff.
		e.retryAt = time.Time{}
		e.lastError = ""
	}
	e.lastAt = at
	vs := e.cfg.UI.PreMatchSideRecognition && res.Scene == "vs" && len(names) > 0
	if res.Scene == "vs" && !e.cfg.UI.PreMatchSideRecognition {
		res.PlayerSide, res.PlayerName, res.OppName = "", "", ""
	}
	profile := res.LayoutProfile
	if vs {
		profile = "vs"
	}
	active := !e.closed && img != nil && (vs || (e.enabled && res.Fighting && !res.Uncertain && (profile == "duel" || profile == "camp")))
	var regions [2]image.Rectangle
	if active {
		var ok bool
		regions, ok = e.nameRegions(img, profile)
		active = ok
	}
	if !active {
		if !e.pauseText(img, res, at) && e.haveKey {
			e.invalidate()
		}
		select {
		case done := <-e.results:
			e.busy = false
			if done.err != nil && (e.enabled || e.cfg.UI.PreMatchSideRecognition) && !e.closed {
				e.backendFailed(at, done.err)
			}
		default:
		}
		if (!e.enabled && !e.cfg.UI.PreMatchSideRecognition) || e.closed {
			res.TextStatus = "off"
		} else {
			res.TextStatus = "waiting"
		}
		return res
	}
	if !e.pausedAt.IsZero() && at.Sub(e.pausedAt) > textPauseTTL {
		e.invalidate()
	}
	e.pausedAt = time.Time{}
	key := frameKey{bounds: img.Bounds(), regions: regions, profile: profile}
	if !e.haveKey || e.key != key {
		e.invalidate()
		e.key = key
		e.haveKey = true
		e.status = "waiting"
	}
	signatures, white := e.validateTextPixels(img, regions)
	select {
	case done := <-e.results:
		e.busy = false
		if done.err != nil {
			// Backend health outlives scene generations; only text evidence is stale.
			e.backendFailed(at, done.err)
		} else if done.job.generation == e.generation && done.job.key == key {
			if at.Sub(done.job.at) >= 0 && at.Sub(done.job.at) <= resultMaxAge {
				e.status = "pending"
				e.lastError = ""
				e.retryAt = time.Time{}
				for i, title := range done.titles {
					unchanged := signatures[i] == done.job.strips[i].signature
					s := &e.sides[i]
					observeBound(&s.ninja, &s.ninjaProof, title.Ninja, done.proofs[i][0], img, done.job.at, unchanged)
					observeBound(&s.account, &s.accountProof, title.Account, done.proofs[i][1], img, done.job.at, unchanged)
					if unchanged {
						s.candidate.observe(title.Candidate, done.job.at)
					}
				}
			}
		}
	default:
	}
	var known [2]Title
	for i, s := range e.sides {
		known[i] = Title{Ninja: s.ninja.accepted, Account: s.account.accepted}
		known[i].Candidate = s.candidate.accepted
	}
	used := false
	if res.LeftNinja == "" && known[0].Ninja != "" {
		res.LeftNinja = known[0].Ninja
		used = true
	}
	if res.RightNinja == "" && known[1].Ninja != "" {
		res.RightNinja = known[1].Ninja
		used = true
	}
	if res.LeftNinja == "" {
		res.LeftNinjaCandidate = known[0].Candidate
	}
	if res.RightNinja == "" {
		res.RightNinjaCandidate = known[1].Candidate
	}
	// Account matching remains exact and unique. OCR words are not commands,
	// fuzzy identities, aliases, or permission to override a template/manual side.
	// When our own title is covered, one verified account that is NOT in the
	// configured list proves that it belongs to the opponent, so our side is the
	// opposite one. The account has already passed two OCR variants and current
	// glyph-pixel validation; a single raw OCR word never gets this authority.
	if res.PlayerSide == "" && len(names) > 0 {
		mineNames := map[string]bool{}
		for _, name := range names {
			mineNames[name] = true
		}
		mine, other := [2]bool{}, [2]bool{}
		for i, title := range known {
			if title.Account == "" {
				continue
			}
			mine[i] = mineNames[title.Account]
			other[i] = !mine[i]
		}
		switch {
		case mine[0] != mine[1]:
			i := 0
			res.PlayerSide = "left"
			if mine[1] {
				i = 1
				res.PlayerSide = "right"
			}
			res.PlayerName = known[i].Account
			opp := 1 - i
			if other[opp] {
				res.OppName = known[opp].Account
			}
			used = true
		case other[0] != other[1]:
			// The known account is confirmed non-mine, so the unnamed side is us.
			i := 0
			res.PlayerSide = "right"
			if other[1] {
				i = 1
				res.PlayerSide = "left"
			}
			res.OppName = known[i].Account
			used = true
		}
	}
	needs := res.LeftNinja == "" || res.RightNinja == "" || (len(names) > 0 && res.PlayerSide == "")
	if vs {
		needs = res.PlayerSide == ""
	}
	// Derive UI status from CURRENT evidence/work. A remembered "ready" is not
	// evidence after the glyphs disappear, and an old error must not hide retry.
	switch {
	case needs && at.Before(e.retryAt):
		e.status = "unavailable"
	case used:
		e.status = "ready"
	case !needs:
		e.status = "template"
	case e.busy:
		e.status = "reading"
	case white[0] >= 12 || white[1] >= 12:
		e.status = "pending"
	default:
		e.status = "waiting"
	}
	// Even a stable base gets infrequent re-reads, allowing a later exact
	// version to be acquired. Missing-side retries cannot erase a proven field.
	e.pollOCR = (needs || used) && (white[0] >= 12 || white[1] >= 12)
	if e.pollOCR && !e.busy && !at.Before(e.nextAt) && !at.Before(e.retryAt) {
		request := job{generation: e.generation, key: key, at: at, names: names}
		for i, roi := range regions {
			request.strips[i] = strip{img: match.CropRGBA(img, roi), signature: signatures[i], white: white[i]}
		}
		select {
		case e.jobs <- request:
			e.busy = true
			e.nextAt = at.Add(requestInterval)
			if !needs {
				e.nextAt = at.Add(refreshInterval)
			}
			if e.status != "ready" {
				e.status = "reading"
			}
		default:
		}
	}
	res.TextStatus, res.TextError = e.status, ""
	if e.status == "unavailable" {
		res.TextError = e.lastError
	}
	return res
}

// nameRegions is nameRegions(img, e.cfg.Layout, profile) with the layout
// built once per configuration (caller holds mu).
func (e *Engine) nameRegions(img *image.RGBA, profile string) ([2]image.Rectangle, bool) {
	if e.names_ == nil && !e.namesBad {
		e.names_, _ = newNameLayout(e.cfg.Layout)
		e.namesBad = e.names_ == nil
	}
	if e.names_ == nil {
		return [2]image.Rectangle{}, false
	}
	return e.names_.regions(img, profile)
}

func (e *Engine) Close() error {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil
	}
	e.closed = true
	e.invalidate()
	e.mu.Unlock()
	e.cancel()
	err := e.reader.Close()
	e.wg.Wait()
	if closer, ok := e.inner.(io.Closer); ok {
		if closeErr := closer.Close(); err == nil {
			err = closeErr
		}
	}
	return err
}
