// Package desktop controls the local interactive desktop. It never redirects
// input to an SSH target and never equates input delivery with task success.
package desktop

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	_ "image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type State struct {
	Driver     string `json:"driver"`
	Ready      bool   `json:"ready"`
	QueryReady bool   `json:"query_ready,omitempty"`
	Reason     string `json:"reason,omitempty"`
	X          int    `json:"x"`
	Y          int    `json:"y"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	Foreground string `json:"foreground"`
	AppID      string `json:"app_id,omitempty"`
	WindowID   string `json:"window_id,omitempty"`
	Surface    string `json:"surface"`
}

// Element is one accessibility node from the focused window. Path is the
// helper's private child index and is never sent to the model.
type Element struct {
	Index       int    `json:"index"`
	Role        string `json:"role"`
	Name        string `json:"name,omitempty"`
	Press       bool   `json:"press,omitempty"`
	Settable    bool   `json:"settable,omitempty"`
	Value       string `json:"value,omitempty"`
	Identity    string `json:"-"`
	Description string `json:"-"`
	Enabled     *bool  `json:"enabled,omitempty"`
	Focused     bool   `json:"focused,omitempty"`
	Secure      bool   `json:"secure,omitempty"`
	X           int    `json:"x"`
	Y           int    `json:"y"`
	W           int    `json:"w"`
	H           int    `json:"h"`
	Path        string `json:"-"`
	frame       [4]int
}

func (e *Element) UnmarshalJSON(data []byte) error {
	var raw struct {
		Index       int    `json:"index"`
		Role        string `json:"role"`
		Name        string `json:"name"`
		Press       bool   `json:"press"`
		Settable    bool   `json:"settable"`
		Value       string `json:"value"`
		Identity    string `json:"identity"`
		Description string `json:"description"`
		Enabled     *bool  `json:"enabled"`
		Focused     bool   `json:"focused"`
		Secure      bool   `json:"secure"`
		X           int    `json:"x"`
		Y           int    `json:"y"`
		W           int    `json:"w"`
		H           int    `json:"h"`
		Path        string `json:"path"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*e = Element{Index: raw.Index, Role: raw.Role, Name: raw.Name, Press: raw.Press, Settable: raw.Settable, X: raw.X, Y: raw.Y, W: raw.W, H: raw.H, Path: raw.Path}
	e.Value, e.Identity, e.Enabled, e.Focused, e.Secure = raw.Value, raw.Identity, raw.Enabled, raw.Focused, raw.Secure
	e.Description = raw.Description
	e.frame = [4]int{raw.X, raw.Y, raw.W, raw.H}
	if e.Secure {
		e.Value = ""
		e.Settable = false
	}
	return nil
}

type Request struct {
	Action            string        `json:"action"`
	X                 int           `json:"x,omitempty"`
	Y                 int           `json:"y,omitempty"`
	ToX               int           `json:"to_x,omitempty"`
	ToY               int           `json:"to_y,omitempty"`
	Button            string        `json:"button,omitempty"`
	Text              string        `json:"text,omitempty"`
	Key               string        `json:"key,omitempty"`
	Amount            int           `json:"amount,omitempty"`
	Path              string        `json:"path,omitempty"`
	HasPoint          bool          `json:"has_point,omitempty"`
	ElementIndex      int           `json:"element_index,omitempty"`
	ElementPath       string        `json:"element_path,omitempty"`
	ExpectRole        string        `json:"expect_role,omitempty"`
	ExpectName        string        `json:"expect_name,omitempty"`
	ExpectValue       string        `json:"expect_value,omitempty"`
	ExpectIdentity    string        `json:"expect_identity,omitempty"`
	ExpectDescription string        `json:"expect_description,omitempty"`
	ExpectFrame       [4]int        `json:"expect_frame"`
	ExpectAppID       string        `json:"expect_app_id,omitempty"`
	ExpectWindowID    string        `json:"expect_window_id,omitempty"`
	Role              string        `json:"role,omitempty"`
	MatchMode         string        `json:"match_mode,omitempty"`
	Limit             int           `json:"limit,omitempty"`
	MaxNodes          int           `json:"max_nodes,omitempty"`
	QueryWait         time.Duration `json:"-"`
	Norm1000          bool          `json:"-"`
}
type Backend interface {
	Status(context.Context) (State, error)
	Capture(context.Context, string) error
	Elements(context.Context) (string, []Element, error)
	Input(context.Context, Request) error
	Release(context.Context) error
}
type Observation struct {
	ID              string              `json:"id"`
	Path            string              `json:"path"`
	SHA256          string              `json:"sha256"`
	Width           int                 `json:"width"`
	Height          int                 `json:"height"`
	CoordinateSpace string              `json:"coordinate_space"`
	Grounding       string              `json:"grounding,omitempty"`
	GroundingNote   string              `json:"grounding_note,omitempty"`
	Elements        []Element           `json:"elements,omitempty"`
	At              time.Time           `json:"at"`
	State           State               `json:"desktop"`
	Query           *ElementQueryResult `json:"query,omitempty"`
	CoordinateHint  string              `json:"coordinate_hint,omitempty"`
}
type Result struct {
	OK                  bool         `json:"ok"`
	Category            string       `json:"category,omitempty"`
	Error               string       `json:"error,omitempty"`
	State               *State       `json:"desktop,omitempty"`
	Observation         *Observation `json:"observation,omitempty"`
	InputDispatched     bool         `json:"input_dispatched"`
	InputMethod         string       `json:"input_method,omitempty"`
	OutcomeVerified     bool         `json:"outcome_verified"`
	DeliveryUncertain   bool         `json:"delivery_uncertain"`
	RetrySafe           bool         `json:"retry_safe"`
	Stopped             bool         `json:"stopped"`
	Apps                []DesktopApp `json:"apps,omitempty"`
	Aim                 *AimPoint    `json:"aim,omitempty"`
	AccessNote          string       `json:"access_note,omitempty"`
	Replayed            bool         `json:"replayed,omitempty"`
	ObservationRequired bool         `json:"observation_required,omitempty"`
}

// DesktopApp is the frontmost application reported by a read-only apps call.
// Background apps are not enumerated and cannot be targeted by element index.
type DesktopApp struct {
	ID    string `json:"id,omitempty"`
	Name  string `json:"name"`
	Front bool   `json:"front"`
}

// AimPoint is where a pointer action landed in the screenshot the model saw.
type AimPoint struct {
	X     int    `json:"x"`
	Y     int    `json:"y"`
	Space string `json:"space"`
}
type seenAction struct {
	digest        [32]byte
	result        Result
	observationID string
	at            time.Time
}

// Observations are single-use and expire after 60 seconds, so a receipt older
// than this can no longer authorize a replay and is safe to forget.
const seenRetention = 5 * time.Minute

func clipNote(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 160 {
		return string(r[:160]) + "…"
	}
	return s
}

func (s *Service) pruneSeen() {
	cutoff := s.now().Add(-seenRetention)
	for key, entry := range s.seen {
		if entry.at.Before(cutoff) {
			delete(s.seen, key)
		}
	}
}

func (s *Service) remember(key string, digest [32]byte, result Result) {
	// A receipt can only replay the current frame. Keeping previous element
	// trees here would retain thousands of windows' names and text values.
	entry := seenAction{digest: digest, result: result, at: s.now()}
	if obs := result.Observation; obs != nil {
		entry.observationID = obs.ID
		entry.result.Observation = nil
	}
	s.seen[key] = entry
}

type Service struct {
	backend     Backend
	dir         string
	gate        chan struct{}
	mu          sync.Mutex
	cancel      context.CancelFunc
	stopped     bool
	leaseUntil  time.Time
	leaseTimer  *time.Timer
	lockPath    string
	lockFile    *os.File
	owner       string
	observation *Observation
	seen        map[string]seenAction
	now         func() time.Time
}

func New(backend Backend, dir string) *Service {
	return &Service{backend: backend, dir: dir, gate: make(chan struct{}, 1), seen: map[string]seenAction{}, now: time.Now, lockPath: filepath.Join(dir, "desktop.lock")}
}

var Default = defaultService()

func defaultService() *Service {
	dir := filepath.Join("reports", "computer-use")
	if abs, err := filepath.Abs(dir); err == nil {
		// Later chdir calls must not split screenshots and quota across folders.
		dir = abs
	}
	s := New(newNativeBackend(), dir)
	if cache, err := os.UserCacheDir(); err == nil {
		s.lockPath = filepath.Join(cache, "deepsentry", "desktop.lock")
	}
	return s
}

// SelfCheck proves a real capture works, not just that permissions report
// ready. The test frame is deleted and the desktop released afterwards.
func (s *Service) SelfCheck(ctx context.Context) Result {
	const session = "diagnostic"
	status := s.Call(ctx, session, map[string]string{"action": "status"})
	if !status.OK || status.State == nil || !status.State.Ready {
		return status
	}
	shot := s.call(ctx, session, map[string]string{"action": "observe"}, true)
	if !shot.OK {
		shot.State = status.State
		shot.Category = "capture_failed"
		return shot
	}
	return status
}

func ReadOnly(action string) bool {
	return action == "status" || action == "apps" || action == "observe" || action == "query" || action == "stop" || action == "release" || action == "wait"
}

type callError struct {
	category string
	msg      string
}

func (e *callError) Error() string { return e.msg }

func sameDesktop(a, b State) bool {
	if a.Ready != b.Ready || a.Driver != b.Driver || a.Surface != b.Surface || a.X != b.X || a.Y != b.Y || a.Width != b.Width || a.Height != b.Height {
		return false
	}
	if a.AppID != b.AppID || a.WindowID != b.WindowID || a.QueryReady != b.QueryReady {
		return false
	}
	if a.Driver == "windows-sendinput" {
		// The helper reports HWND:title. Document titles can change without a
		// foreground switch; compare the stable HWND and keep rejecting new windows.
		ah, aok := windowsForegroundHandle(a.Foreground)
		bh, bok := windowsForegroundHandle(b.Foreground)
		if aok && bok {
			return ah == bh
		}
	}
	// The window title may change even though the process is the same.
	return a.AppID != "" || (a.Foreground == b.Foreground && a.Reason == b.Reason)
}

func windowsForegroundHandle(foreground string) (string, bool) {
	handle, _, ok := strings.Cut(foreground, ":")
	if !ok || handle == "" {
		return "", false
	}
	if n, err := strconv.ParseInt(handle, 10, 64); err != nil || n == 0 {
		return "", false
	}
	return handle, true
}

func (s *Service) waitAndObserve(ctx context.Context, session string, args map[string]string) Result {
	ms, err := strconv.Atoi(strings.TrimSpace(args["wait_ms"]))
	if err != nil || ms < 200 || ms > 3000 {
		return failure("invalid_arguments", fmt.Errorf("wait_ms must be 200..3000"))
	}
	if err = s.lockDesktop(); err != nil {
		return failure("desktop_owned", err)
	}
	timer := time.NewTimer(time.Duration(ms) * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		if s.owner == "" {
			s.unlockDesktop()
		}
		return failure("cancelled", ctx.Err())
	case <-timer.C:
	}
	res := s.observe(ctx)
	if !res.OK && s.owner == "" {
		s.unlockDesktop()
	}
	if res.OK {
		s.owner = session
		s.renewLease()
	}
	return res
}

func (s *Service) attachElements(ctx context.Context, obs *Observation) {
	obs.Grounding = "vision"
	grounding, elements, err := s.backend.Elements(ctx)
	if err != nil {
		obs.GroundingNote = "accessibility tree unavailable this frame (" + clipNote(err.Error()) + "); element clicks are off, use x,y from this screenshot"
		return
	}
	if grounding == "" || grounding == "vision" {
		return
	}
	if grounding == "unsupported" {
		obs.Grounding = "unsupported"
		return
	}
	scaled := scaleElements(elements, obs.State, obs.Width, obs.Height)
	if classifyGrounding(scaled) != "element" {
		return
	}
	obs.Grounding = "element"
	obs.Elements = scaled
	obs.GroundingNote = "bounded accessibility tree; missing controls may require a targeted query or screenshot coordinates"
}

func scaleElements(elements []Element, state State, shotW, shotH int) []Element {
	if state.Width <= 0 || state.Height <= 0 || shotW <= 0 || shotH <= 0 {
		return nil
	}
	out := make([]Element, 0, len(elements))
	for _, el := range elements {
		if el.Secure {
			el.Value, el.Settable = "", false
		}
		if el.frame == [4]int{} {
			el.frame = [4]int{el.X, el.Y, el.W, el.H}
		}
		el.X = scaleDelta(el.X-state.X, shotW, state.Width)
		el.Y = scaleDelta(el.Y-state.Y, shotH, state.Height)
		el.W = scaleDelta(el.W, shotW, state.Width)
		el.H = scaleDelta(el.H, shotH, state.Height)
		if el.W <= 0 || el.H <= 0 || el.X >= shotW || el.Y >= shotH || el.X+el.W <= 0 || el.Y+el.H <= 0 {
			continue
		}
		if el.X < 0 {
			el.W += el.X
			el.X = 0
		}
		if el.Y < 0 {
			el.H += el.Y
			el.Y = 0
		}
		if el.X+el.W > shotW {
			el.W = shotW - el.X
		}
		if el.Y+el.H > shotH {
			el.H = shotH - el.Y
		}
		if el.W <= 0 || el.H <= 0 {
			continue
		}
		out = append(out, el)
	}
	return out
}

func scaleDelta(delta, shot, desktop int) int {
	return int(int64(delta) * int64(shot) / int64(desktop))
}

func classifyGrounding(elements []Element) string {
	named := 0
	for _, el := range elements {
		if strings.TrimSpace(el.Name) != "" || strings.TrimSpace(el.Value) != "" {
			named++
		}
	}
	if named == 0 {
		return "vision"
	}
	return "element"
}

func bindElement(req *Request, obs *Observation) *callError {
	if req.Action != "click_element" && req.Action != "set_value" {
		return nil
	}
	if obs.Grounding == "unsupported" {
		return &callError{"unsupported", "click_element is not supported on this platform; use screenshot x,y"}
	}
	if obs.Grounding != "element" {
		return &callError{"vision_only", "无障碍树不可用或过于稀疏，请按截图像素使用 x,y"}
	}
	var el Element
	found := false
	for _, candidate := range obs.Elements {
		if candidate.Index == req.ElementIndex {
			el = candidate
			found = true
			break
		}
	}
	if !found || el.Path == "" {
		return &callError{"stale_element", "element_index 不属于当前截图，请重新 observe"}
	}
	if el.Enabled != nil && !*el.Enabled {
		return &callError{"element_disabled", "element is disabled; observe/query again after it becomes available"}
	}
	if el.Secure {
		return &callError{"secure_element", "authentication controls must be handled by the user"}
	}
	if req.Action == "set_value" && !el.Settable {
		return &callError{"not_settable", "该元素不能设值，请改用 click_element 或截图像素"}
	}
	req.ElementPath = el.Path
	req.ExpectRole = el.Role
	req.ExpectName = el.Name
	req.ExpectValue = el.Value
	req.ExpectIdentity = el.Identity
	req.ExpectDescription = el.Description
	req.ExpectFrame = el.frame
	if req.Action == "click_element" {
		req.X = el.X
		req.Y = el.Y
		if el.W > 1 {
			req.X += el.W / 2
		}
		if el.H > 1 {
			req.Y += el.H / 2
		}
		if req.X >= obs.Width {
			req.X = obs.Width - 1
		}
		if req.Y >= obs.Height {
			req.Y = obs.Height - 1
		}
		if req.X < 0 {
			req.X = 0
		}
		if req.Y < 0 {
			req.Y = 0
		}
		if el.Press && req.Button == "left" {
			req.Action = "press_element"
		}
	}
	return nil
}

func failure(category string, err error) Result {
	return Result{Category: category, Error: err.Error(), RetrySafe: true}
}
func (s *Service) Call(parent context.Context, session string, args map[string]string) Result {
	return s.call(parent, session, args, false)
}

func (s *Service) call(parent context.Context, session string, args map[string]string, probeOnly bool) Result {
	action := strings.ToLower(strings.TrimSpace(args["action"]))
	if session == "" {
		return failure("missing_session", fmt.Errorf("desktop control requires an identified local session"))
	}
	if action == "stop" {
		s.mu.Lock()
		s.stopped = true
		if s.cancel != nil {
			s.cancel()
		}
		s.mu.Unlock()
		return Result{OK: true, Stopped: true, RetrySafe: true}
	}
	if os.Getenv("DEEPSENTRY_COMPUTER_USE_DISABLED") == "1" {
		return failure("disabled", fmt.Errorf("computer_use disabled by operator environment"))
	}
	// Never wait behind another desktop call; the caller must observe again.
	select {
	case s.gate <- struct{}{}:
		defer func() { <-s.gate }()
	default:
		return failure("busy", fmt.Errorf("another desktop operation is in progress"))
	}
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	s.mu.Lock()
	s.cancel = cancel
	stopped := s.stopped
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.cancel = nil; s.mu.Unlock() }()
	if err := ctx.Err(); err != nil {
		return failure("cancelled", err)
	}
	if action == "status" || action == "apps" {
		state, err := s.backend.Status(ctx)
		// Once a lock or a different window has been observed, returning to
		// the same app cannot make an earlier screenshot current again.
		if s.observation != nil && (err != nil || !sameDesktop(state, s.observation.State)) {
			s.observation = nil
		}
		if err != nil {
			return failure("unavailable", err)
		}
		res := Result{OK: true, State: &state, Stopped: stopped, RetrySafe: true}
		if action == "apps" {
			res.Category = "apps"
			res.Apps = foregroundApps(state)
		}
		return res
	}
	if s.owner != "" && s.now().After(s.leaseUntil) {
		s.owner = ""
		s.observation = nil
		s.unlockDesktop()
	}
	if action == "resume" {
		if s.owner != "" && s.owner != session {
			return failure("desktop_owned", fmt.Errorf("only the owning session can resume desktop control"))
		}
		s.mu.Lock()
		s.stopped = false
		s.mu.Unlock()
		s.observation = nil
		return Result{OK: true, RetrySafe: true}
	}
	if action == "release" {
		if s.owner == "" {
			return Result{OK: true, RetrySafe: true}
		}
		if s.owner != "" && s.owner != session {
			return failure("desktop_owned", fmt.Errorf("desktop belongs to another session"))
		}
		if err := s.backend.Release(ctx); err != nil {
			return failure("release_failed", err)
		}
		s.owner = ""
		s.observation = nil
		s.unlockDesktop()
		return Result{OK: true, RetrySafe: true}
	}
	if stopped {
		return failure("stopped", fmt.Errorf("desktop input stopped; explicit resume then a fresh observe is required"))
	}
	if s.owner != "" && (probeOnly || s.owner != session) {
		return failure("desktop_owned", fmt.Errorf("desktop belongs to another session; release it there first"))
	}
	if action == "wait" {
		return s.waitAndObserve(ctx, session, args)
	}
	if action == "observe" {
		if err := s.lockDesktop(); err != nil {
			return failure("desktop_owned", err)
		}
		if probeOnly {
			// A diagnostic never owns input. Release only the file lock, since
			// backend.Release would synthesize mouse-up and key-up events.
			defer s.unlockDesktop()
			return s.capture(ctx, true)
		}
		res := s.observe(ctx)
		if !res.OK && s.owner == "" {
			s.unlockDesktop()
		}
		if res.OK {
			s.owner = session
			s.renewLease()
		}
		return res
	}
	if action == "query" {
		return s.query(ctx, session, args, probeOnly)
	}
	req, err := parseRequest(args)
	if err != nil {
		return failure("invalid_arguments", err)
	}
	id := args["action_id"]
	if len(id) < 8 || len(id) > 128 {
		return failure("invalid_action_id", fmt.Errorf("action_id must be 8..128 characters; reuse the same id on an uncertain retry"))
	}
	key := session + "\x00" + id
	raw, _ := json.Marshal(args)
	digest := sha256.Sum256(raw)
	if previous, ok := s.seen[key]; ok {
		if previous.digest != digest {
			return failure("id_conflict", fmt.Errorf("action_id already used with different arguments"))
		}
		res := previous.result
		res.Replayed = true
		if previous.observationID != "" {
			if obs := s.observation; obs != nil && obs.ID == previous.observationID && s.now().Sub(obs.At) <= 60*time.Second {
				res.Observation = obs
			} else {
				res.Aim = nil
				res.ObservationRequired = true
			}
		}
		return res
	}
	if len(s.seen) >= 4096 {
		s.pruneSeen()
	}
	// Recent receipts still guard against duplicate execution; never drop them.
	if len(s.seen) >= 4096 {
		return failure("action_limit", fmt.Errorf("more than 4096 desktop inputs in %s; wait a few minutes, then observe again", seenRetention))
	}
	obs := s.observation
	if obs == nil || obs.ID != args["observation_id"] || s.now().Sub(obs.At) > 60*time.Second {
		return failure("stale_observation", fmt.Errorf("observe again; input requires the current screenshot from this session, less than 60 seconds old"))
	}
	state, err := s.backend.Status(ctx)
	if err != nil {
		s.observation = nil
		return failure("unavailable", err)
	}
	if !state.Ready {
		s.observation = nil
		return failure("unavailable", fmt.Errorf("%s", state.Reason))
	}
	if s.now().Sub(obs.At) > 60*time.Second {
		s.observation = nil
		return failure("stale_observation", fmt.Errorf("observation expired during desktop status check; observe again"))
	}
	if !sameDesktop(state, obs.State) {
		s.observation = nil
		return failure("desktop_changed", fmt.Errorf("foreground application, permissions or display geometry changed; observe again"))
	}
	if err = desktopInputAllowed(obs.State, req.Action); err != nil {
		return failure("app_restricted", err)
	}
	if bindErr := bindElement(&req, obs); bindErr != nil {
		return failure(bindErr.category, bindErr)
	}
	if obs.Path == "" && req.Action != "click_element" && req.Action != "press_element" && req.Action != "set_value" {
		return failure("screenshot_required", fmt.Errorf("query provides element targets only; observe before coordinate, keyboard or scroll input"))
	}
	req.ExpectAppID, req.ExpectWindowID = obs.State.AppID, obs.State.WindowID
	aim, aimErr := screenshotAim(req, *obs)
	if aimErr != nil {
		return failure("out_of_bounds", aimErr)
	}
	if err = mapCoordinates(&req, *obs); err != nil {
		return failure("out_of_bounds", err)
	}
	// Reserve the id before touching the desktop, and consume the observation.
	uncertain := Result{Category: "input_uncertain", Error: "input may have been delivered; observe before any new action", DeliveryUncertain: true, RetrySafe: false}
	s.remember(key, digest, uncertain)
	s.observation = nil
	if err = s.audit(session, id, req.Action, "attempt"); err != nil {
		delete(s.seen, key)
		return failure("audit_failed", err)
	}
	s.mu.Lock()
	stopped = s.stopped
	s.mu.Unlock()
	if err = ctx.Err(); err != nil || stopped {
		if err == nil {
			err = fmt.Errorf("stopped")
		}
		res := failure("cancelled_before_input", fmt.Errorf("%v; no input was sent, but the screenshot is used up: observe again and use a new action_id", err))
		s.remember(key, digest, res)
		return res
	}
	err = s.backend.Input(ctx, req)
	var res Result
	if err != nil {
		cleanup, c := context.WithTimeout(context.Background(), 3*time.Second)
		_ = s.backend.Release(cleanup)
		c()
		res = uncertain
		res.Error = err.Error() + "; delivery uncertain, do not replay; observe first"
	} else {
		// Input is delivered, but only a model/user can validate the semantic goal.
		select {
		case <-ctx.Done():
		case <-time.After(250 * time.Millisecond):
		}
		res = s.observe(ctx)
		res.InputDispatched = true
		switch req.Action {
		case "press_element", "set_value":
			res.InputMethod = "accessibility"
		case "type", "key":
			res.InputMethod = "keyboard"
		default:
			res.InputMethod = "pointer"
		}
		res.RetrySafe = false
		if aim != nil {
			res.Aim = aim
		}
		res.AccessNote = desktopAccessNote(obs.State)
		if !res.OK {
			res.Category = "post_observation_failed"
			res.Error += "; input already sent, do not replay"
		}
	}
	s.renewLease()
	if err := s.audit(session, id, req.Action, res.Category); err != nil {
		res.Error += "; audit completion failed: " + err.Error()
	}
	s.remember(key, digest, res)
	return res
}
func (s *Service) observe(ctx context.Context) Result {
	return s.capture(ctx, false)
}

func (s *Service) capture(ctx context.Context, probeOnly bool) Result {
	// A failed refresh must never leave the previous frame actionable.
	s.observation = nil
	before, err := s.backend.Status(ctx)
	if err != nil {
		return failure("unavailable", err)
	}
	if !before.Ready {
		return failure("unavailable", fmt.Errorf("%s", before.Reason))
	}
	if before.Width <= 0 || before.Height <= 0 {
		return failure("unavailable", fmt.Errorf("invalid desktop geometry"))
	}
	if entries, e := os.ReadDir(s.dir); e == nil {
		var used int64
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), "screen-") && strings.HasSuffix(entry.Name(), ".png") {
				if info, e := entry.Info(); e == nil {
					used += info.Size()
				}
			}
		}
		if used > 512*1024*1024 {
			return failure("artifact_quota", fmt.Errorf("desktop screenshots exceed 512 MiB; archive/clean reports/computer-use before continuing"))
		}
	}
	if err = os.MkdirAll(s.dir, 0700); err != nil {
		return failure("artifact_failed", err)
	}
	idBytes := make([]byte, 16)
	if _, err = rand.Read(idBytes); err != nil {
		return failure("artifact_failed", err)
	}
	id := hex.EncodeToString(idBytes)
	path, err := filepath.Abs(filepath.Join(s.dir, "screen-"+id+".png"))
	if err != nil {
		return failure("artifact_failed", err)
	}
	// Restrict access before the backend writes any screen contents.
	reserved, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return failure("artifact_failed", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(path)
		}
	}()
	if err = reserved.Close(); err != nil {
		return failure("artifact_failed", err)
	}
	if err = s.backend.Capture(ctx, path); err != nil {
		return failure("capture_failed", err)
	}
	file, err := os.Open(path)
	if err != nil {
		return failure("capture_failed", err)
	}
	cfg, format, err := image.DecodeConfig(file)
	file.Close()
	if err != nil || format != "png" || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 64000000 {
		return failure("invalid_capture", fmt.Errorf("capture must be a PNG under 64 megapixels"))
	}
	st, err := os.Stat(path)
	if err != nil || st.Size() > 20*1024*1024 {
		return failure("invalid_capture", fmt.Errorf("capture exceeds 20 MiB limit"))
	}
	after, err := s.backend.Status(ctx)
	if err != nil {
		return failure("unavailable", err)
	}
	if !sameDesktop(before, after) {
		return failure("desktop_changed", fmt.Errorf("desktop changed during capture; observe again"))
	}
	if probeOnly {
		if err := os.Remove(path); err != nil {
			return failure("artifact_failed", fmt.Errorf("remove diagnostic screenshot: %w", err))
		}
		cleanup = false
		return Result{OK: true, RetrySafe: true}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return failure("artifact_failed", err)
	}
	if err = os.Chmod(path, 0600); err != nil {
		return failure("artifact_failed", err)
	}
	hash := sha256.Sum256(raw)
	obs := &Observation{ID: id, Path: path, SHA256: hex.EncodeToString(hash[:]), Width: cfg.Width, Height: cfg.Height, CoordinateSpace: "screenshot_pixels", CoordinateHint: coordinateHint(cfg.Width, cfg.Height), At: s.now(), State: after}
	s.attachElements(ctx, obs)
	// Tree collection can be slow or switch windows. Do not bind new-window
	// elements to a screenshot of the old window.
	final, err := s.backend.Status(ctx)
	if err != nil {
		return failure("unavailable", err)
	}
	if !sameDesktop(after, final) {
		return failure("desktop_changed", fmt.Errorf("desktop changed during element collection; observe again"))
	}
	if err := ctx.Err(); err != nil {
		return failure("cancelled", err)
	}
	s.observation = obs
	cleanup = false
	return Result{OK: true, Observation: obs, RetrySafe: true}
}
func parseRequest(args map[string]string) (Request, error) {
	r := Request{Action: strings.ToLower(strings.TrimSpace(args["action"])), Button: args["button"], Text: args["text"], Key: args["key"]}
	switch strings.ToLower(strings.TrimSpace(args["coord"])) {
	case "", "pixels", "pixel", "screenshot":
	case "norm1000", "normalized":
		r.Norm1000 = true
	default:
		return r, fmt.Errorf("coord must be pixels or norm1000")
	}
	if r.Button == "" {
		r.Button = "left"
	}
	if r.Button != "left" && r.Button != "right" && r.Button != "middle" {
		return r, fmt.Errorf("button must be left/right/middle")
	}
	num := func(key string) (int, error) {
		n, err := strconv.Atoi(args[key])
		if err != nil {
			return 0, fmt.Errorf("%s must be an integer", key)
		}
		return n, nil
	}
	switch r.Action {
	case "click", "double_click", "move", "drag":
		var err error
		r.X, err = num("x")
		if err != nil {
			return r, err
		}
		r.Y, err = num("y")
		if err != nil {
			return r, err
		}
		if r.Action == "drag" {
			r.ToX, err = num("to_x")
			if err != nil {
				return r, err
			}
			r.ToY, err = num("to_y")
			if err != nil {
				return r, err
			}
		}
	case "scroll":
		var err error
		r.Amount, err = num("amount")
		if err != nil {
			return r, err
		}
		if r.Amount == 0 || r.Amount < -10 || r.Amount > 10 {
			return r, fmt.Errorf("amount must be -10..-1 (up) or 1..10 (down)")
		}
		_, hasX := args["x"]
		_, hasY := args["y"]
		if hasX || hasY {
			if !hasX || !hasY || strings.TrimSpace(args["x"]) == "" || strings.TrimSpace(args["y"]) == "" {
				return r, fmt.Errorf("scroll x and y must be provided together")
			}
			r.X, err = num("x")
			if err != nil {
				return r, err
			}
			r.Y, err = num("y")
			if err != nil {
				return r, err
			}
			r.HasPoint = true
		}
	case "click_element":
		index, err := num("element_index")
		if err != nil || index < 0 {
			return r, fmt.Errorf("element_index must be a non-negative integer from the current screenshot")
		}
		r.ElementIndex = index
	case "set_value":
		index, err := num("element_index")
		if err != nil || index < 0 {
			return r, fmt.Errorf("element_index must be a non-negative integer from the current screenshot")
		}
		r.ElementIndex = index
		r.Text = args["text"]
		if r.Text == "" || len([]rune(r.Text)) > 2000 || strings.ContainsRune(r.Text, 0) {
			return r, fmt.Errorf("text must contain 1..2000 Unicode characters without NUL")
		}
	case "type":
		if r.Text == "" || len([]rune(r.Text)) > 2000 || strings.ContainsRune(r.Text, 0) {
			return r, fmt.Errorf("text must contain 1..2000 Unicode characters without NUL")
		}
	case "key":
		if err := validateKey(r.Key); err != nil {
			return r, err
		}
	default:
		return r, fmt.Errorf("unsupported desktop action %q", r.Action)
	}
	return r, nil
}
func validateKey(key string) error {
	parts := strings.Split(strings.ToUpper(key), "+")
	if len(parts) > 5 {
		return fmt.Errorf("too many key modifiers")
	}
	seen := map[string]bool{}
	for _, p := range parts[:len(parts)-1] {
		if (p != "CTRL" && p != "ALT" && p != "SHIFT" && p != "META") || seen[p] {
			return fmt.Errorf("invalid or repeated modifier %q", p)
		}
		seen[p] = true
	}
	k := parts[len(parts)-1]
	if len(k) == 1 && ((k[0] >= 'A' && k[0] <= 'Z') || (k[0] >= '0' && k[0] <= '9')) {
		return nil
	}
	switch k {
	case "ENTER", "TAB", "ESCAPE", "SPACE", "BACKSPACE", "DELETE", "UP", "DOWN", "LEFT", "RIGHT", "HOME", "END", "PAGEUP", "PAGEDOWN":
		return nil
	}
	return fmt.Errorf("unsupported key; use CTRL/ALT/SHIFT/META + A-Z, 0-9 or ENTER/TAB/ESCAPE/SPACE/BACKSPACE/DELETE/UP/DOWN/LEFT/RIGHT/HOME/END/PAGEUP/PAGEDOWN")
}
func coordinateHint(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	return fmt.Sprintf("pixels 0..%d x 0..%d, or coord=norm1000 with x,y in 0..1000", width-1, height-1)
}

func denormalize1000(value, size int) (int, error) {
	if size <= 0 {
		return 0, fmt.Errorf("screenshot size unavailable")
	}
	if value < 0 || value > 1000 {
		return 0, fmt.Errorf("norm1000 coordinate must be 0..1000")
	}
	if size == 1 {
		return 0, nil
	}
	return value * (size - 1) / 1000, nil
}

func screenshotAim(r Request, o Observation) (*AimPoint, error) {
	point := r.Action == "click" || r.Action == "double_click" || r.Action == "move" || r.Action == "drag" || (r.Action == "scroll" && r.HasPoint)
	if !point {
		return nil, nil
	}
	x, y := r.X, r.Y
	var err error
	if r.Norm1000 {
		if x, err = denormalize1000(r.X, o.Width); err != nil {
			return nil, err
		}
		if y, err = denormalize1000(r.Y, o.Height); err != nil {
			return nil, err
		}
	}
	return &AimPoint{X: x, Y: y, Space: "screenshot_pixels"}, nil
}

func foregroundApps(state State) []DesktopApp {
	foreground := strings.TrimSpace(state.Foreground)
	if foreground == "" {
		return []DesktopApp{}
	}
	id, name, ok := strings.Cut(foreground, ":")
	if !ok || strings.TrimSpace(name) == "" {
		return []DesktopApp{{Name: foreground, Front: true}}
	}
	return []DesktopApp{{ID: strings.TrimSpace(id), Name: strings.TrimSpace(name), Front: true}}
}

func mapCoordinates(r *Request, o Observation) error {
	point := r.Action == "click" || r.Action == "double_click" || r.Action == "move" || r.Action == "drag" || r.Action == "click_element" || r.Action == "press_element" || (r.Action == "scroll" && r.HasPoint)
	if !point {
		return nil
	}
	if r.Norm1000 && r.Action != "click_element" && r.Action != "press_element" {
		var err error
		if r.X, err = denormalize1000(r.X, o.Width); err != nil {
			return err
		}
		if r.Y, err = denormalize1000(r.Y, o.Height); err != nil {
			return err
		}
		if r.Action == "drag" {
			if r.ToX, err = denormalize1000(r.ToX, o.Width); err != nil {
				return err
			}
			if r.ToY, err = denormalize1000(r.ToY, o.Height); err != nil {
				return err
			}
		}
		r.Norm1000 = false
	}
	convert := func(x, y int) (int, int, error) {
		if x < 0 || y < 0 || x >= o.Width || y >= o.Height {
			return 0, 0, fmt.Errorf("coordinates outside screenshot %dx%d", o.Width, o.Height)
		}
		// Map the center of the screenshot pixel, not its left edge, so a
		// downscaled capture does not bias clicks toward the top-left.
		return o.State.X + int((2*int64(x)+1)*int64(o.State.Width)/(2*int64(o.Width))), o.State.Y + int((2*int64(y)+1)*int64(o.State.Height)/(2*int64(o.Height))), nil
	}
	var err error
	r.X, r.Y, err = convert(r.X, r.Y)
	if err != nil {
		return err
	}
	if r.Action == "drag" {
		r.ToX, r.ToY, err = convert(r.ToX, r.ToY)
	}
	return err
}
func (s *Service) audit(session, id, action, category string) error {
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(s.dir, "actions.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	return json.NewEncoder(f).Encode(map[string]any{"time": s.now().UTC(), "session": session, "action_id": id, "action": action, "category": category})
}

func (s *Service) lockDesktop() error {
	if s.lockFile != nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.lockPath), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(s.lockPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	if err = tryDesktopLock(f); err != nil {
		f.Close()
		return fmt.Errorf("another process owns the desktop: %w", err)
	}
	s.lockFile = f
	return nil
}
func (s *Service) unlockDesktop() {
	if s.leaseTimer != nil {
		s.leaseTimer.Stop()
	}
	if s.lockFile != nil {
		releaseDesktopLock(s.lockFile)
		s.lockFile.Close()
		s.lockFile = nil
	}
}

func (s *Service) renewLease() {
	s.leaseUntil = s.now().Add(5 * time.Minute)
	if s.leaseTimer != nil {
		s.leaseTimer.Stop()
	}
	s.leaseTimer = time.AfterFunc(5*time.Minute, s.expireLease)
}
func (s *Service) expireLease() {
	select {
	case s.gate <- struct{}{}:
		defer func() { <-s.gate }()
	default:
		time.AfterFunc(time.Second, s.expireLease)
		return
	}
	remaining := s.leaseUntil.Sub(s.now())
	if s.owner != "" && remaining <= 0 {
		s.owner = ""
		s.observation = nil
		s.unlockDesktop()
	} else if s.owner != "" {
		s.leaseTimer = time.AfterFunc(remaining, s.expireLease)
	}
}
