package desktop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// ElementQueryResult describes completeness within the configured search
// budget. Zero matches with Truncated=true never proves a control is absent.
type ElementQueryResult struct {
	Elements     []Element `json:"-"`
	VisitedNodes int       `json:"visited_nodes"`
	Truncated    bool      `json:"truncated"`
	StopReason   string    `json:"stop_reason,omitempty"`
	Attempts     int       `json:"attempts,omitempty"`
	Stable       bool      `json:"stable,omitempty"`
	ElapsedMS    int64     `json:"elapsed_ms,omitempty"`
	ReadOnly     bool      `json:"read_only,omitempty"`
}

type QueryBackend interface {
	Query(context.Context, Request) (ElementQueryResult, error)
}

func parseQuery(args map[string]string) (Request, error) {
	r := Request{Action: "query", Text: strings.TrimSpace(args["text"]), Role: strings.TrimSpace(args["role"]), MatchMode: args["match_mode"], Limit: 20, MaxNodes: 500}
	if r.Text == "" && r.Role == "" {
		return r, fmt.Errorf("query requires text and/or role")
	}
	if len([]rune(r.Text)) > 160 || len([]rune(r.Role)) > 80 || strings.ContainsRune(r.Text+r.Role, 0) {
		return r, fmt.Errorf("query text/role must be bounded (160/80 characters) without NUL")
	}
	if r.MatchMode == "" {
		r.MatchMode = "contains"
	}
	if r.MatchMode != "contains" && r.MatchMode != "exact" {
		return r, fmt.Errorf("match_mode must be contains or exact; exact never falls back to contains")
	}
	if raw, ok := args["wait_ms"]; ok {
		ms, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil || ms < 500 || ms > 10000 {
			return r, fmt.Errorf("query wait_ms must be 500..10000, or omit it for a single search")
		}
		r.QueryWait = time.Duration(ms) * time.Millisecond
	}
	for _, field := range []struct {
		name string
		dst  *int
		max  int
	}{{"limit", &r.Limit, 80}, {"max_nodes", &r.MaxNodes, 2000}} {
		if raw, ok := args[field.name]; ok {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 1 || n > field.max {
				return r, fmt.Errorf("%s must be 1..%d", field.name, field.max)
			}
			*field.dst = n
		}
	}
	return r, nil
}

// QueryReadOnly lets a text-only caller inspect the foreground accessibility
// tree. No screenshot, actionable observation, or session lease is issued.
func (s *Service) QueryReadOnly(ctx context.Context, session string, args map[string]string) Result {
	if !strings.EqualFold(strings.TrimSpace(args["action"]), "query") {
		return failure("invalid_arguments", fmt.Errorf("only query is permitted in a read-only element search"))
	}
	return s.call(ctx, session, args, true)
}

func (s *Service) query(parent context.Context, session string, args map[string]string, probeOnly bool) Result {
	req, err := parseQuery(args)
	if err != nil {
		return failure("invalid_arguments", err)
	}
	// Even an empty/failed new search invalidates the old targets.
	s.observation = nil
	b, ok := s.backend.(QueryBackend)
	if !ok {
		return failure("unsupported", fmt.Errorf("targeted accessibility query unavailable; use observe"))
	}
	if err = s.lockDesktop(); err != nil {
		return failure("desktop_owned", err)
	}
	defer func() {
		if s.owner == "" {
			s.unlockDesktop()
		}
	}()
	start := time.Now()
	ctx := parent
	if req.QueryWait > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(parent, req.QueryWait)
		defer cancel()
	}
	after, search, issue := s.queryTargets(ctx, b, req)
	if err = parent.Err(); err != nil {
		return failure("cancelled", err)
	}
	if ctx.Err() != nil {
		return failure("query_timeout", fmt.Errorf("no stable target confirmed in %d ms (%d attempts, last search truncated=%t); refine the query or observe again", req.QueryWait.Milliseconds(), search.Attempts, search.Truncated))
	}
	if issue != nil {
		return failure(issue.category, issue)
	}
	if req.QueryWait > 0 {
		search.ElapsedMS = time.Since(start).Milliseconds()
	}
	obs := &Observation{Width: after.Width, Height: after.Height, CoordinateSpace: "desktop_points", Grounding: "element", At: s.now(), State: after, Query: &search, Elements: search.Elements}
	if probeOnly || !after.Ready {
		search.ReadOnly = true
		obs.GroundingNote = "read-only query; this result cannot authorize input"
		return Result{OK: true, Observation: obs, RetrySafe: true}
	}
	id := make([]byte, 16)
	if _, err = rand.Read(id); err != nil {
		return failure("artifact_failed", err)
	}
	// No image is fabricated. The only permissible input from this observation
	// is an element action, which revalidates the live native target.
	obs.ID = hex.EncodeToString(id)
	obs.GroundingNote = "query has no screenshot; only element actions are allowed; exact matching never falls back"
	s.observation = obs
	s.owner = session
	s.renewLease()
	return Result{OK: true, Observation: obs, RetrySafe: true}
}

// Never follow a focus change to a different window while waiting. Both native
// drivers verify the expected app/window before traversing the tree. Re-read
// the desktop after each traversal as well, including the final successful one.
func (s *Service) queryTargets(ctx context.Context, b QueryBackend, req Request) (State, ElementQueryResult, *callError) {
	var last ElementQueryResult
	before, err := s.backend.Status(ctx)
	if err != nil {
		return State{}, last, &callError{"unavailable", err.Error()}
	}
	axOnly := before.Driver == "macos-coregraphics" && before.QueryReady && !before.Ready
	if (!before.Ready && !axOnly) || before.Width <= 0 || before.Height <= 0 {
		return State{}, last, &callError{"unavailable", "desktop unavailable: " + before.Reason}
	}
	if (req.QueryWait > 0 || axOnly) && (before.AppID == "" || before.WindowID == "") {
		return State{}, last, &callError{"unavailable", "cannot bind the foreground application and window; focus the target and query again"}
	}
	req.ExpectAppID, req.ExpectWindowID = before.AppID, before.WindowID
	var previous map[queryTarget]bool
	for ctx.Err() == nil {
		if req.QueryWait > 0 {
			last.Attempts++
		}
		search, err := b.Query(ctx, req)
		if err != nil {
			return State{}, last, &callError{"query_failed", err.Error()}
		}
		search.Attempts = last.Attempts
		last = search
		after, err := s.backend.Status(ctx)
		if err != nil {
			return State{}, last, &callError{"unavailable", err.Error()}
		}
		if !sameDesktop(before, after) {
			return State{}, last, &callError{"desktop_changed", "desktop changed during query; query again"}
		}
		elements := scaleElements(last.Elements, after, after.Width, after.Height)
		if req.QueryWait == 0 {
			last.Elements = elements
			return after, last, nil
		}
		previous, last.Elements = stableTargets(previous, elements)
		if len(last.Elements) > 0 {
			last.Stable = true
			return after, last, nil
		}
		select {
		case <-ctx.Done():
		case <-time.After(200 * time.Millisecond):
		}
	}
	return State{}, last, &callError{"cancelled", ctx.Err().Error()}
}

// Result indices can shift when unrelated controls appear. Compare the
// private native path, identity, action capabilities and unclipped frame,
// then return the current index. Never expose this key to the model.
type queryTarget struct {
	path, identity, role, name, value, description string
	frame                                          [4]int
	press, settable                                bool
}

func stableTargets(previous map[queryTarget]bool, elements []Element) (map[queryTarget]bool, []Element) {
	current := make(map[queryTarget]bool, len(elements))
	var stable []Element
	for _, el := range elements {
		if el.Path == "" || el.Secure || (el.Enabled != nil && !*el.Enabled) {
			continue
		}
		key := queryTarget{el.Path, el.Identity, el.Role, el.Name, el.Value, el.Description, el.frame, el.Press, el.Settable}
		current[key] = true
		if previous[key] {
			stable = append(stable, el)
		}
	}
	return current, stable
}
