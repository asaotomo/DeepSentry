package desktop

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func waitQueryArgs() map[string]string {
	return map[string]string{"action": "query", "text": "Send", "role": "Button", "match_mode": "exact", "wait_ms": "2500"}
}

func TestWaitQueryBoundsAndImmediateCompatibility(t *testing.T) {
	for _, raw := range []string{"", "-1", "0", "499", "10001", "1.0", "abc"} {
		args := waitQueryArgs()
		args["wait_ms"] = raw
		if _, err := parseQuery(args); err == nil {
			t.Fatalf("accepted query wait_ms=%q", raw)
		}
	}
	for _, raw := range []string{"500", "10000"} {
		args := waitQueryArgs()
		args["wait_ms"] = raw
		req, err := parseQuery(args)
		if err != nil || req.QueryWait == 0 {
			t.Fatalf("rejected query wait_ms=%q: %v", raw, err)
		}
	}
	s, b := queryFixture(t)
	calls := 0
	b.queryHook = func() { calls++ }
	o := query(t, s).Observation
	raw, _ := json.Marshal(o.Query)
	if calls != 1 || o.ID == "" || string(raw) != `{"visited_nodes":7,"truncated":false}` {
		t.Fatalf("changed immediate query: calls=%d, query=%s", calls, raw)
	}
}

func TestWaitQueryReturnsOnlyRevalidatedElements(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, b := queryFixture(t)
		b.captureHook = func(string) { t.Fatal("query captured screen") }
		calls := 0
		b.queryHook = func() {
			calls++
			if b.request.ExpectAppID != b.state.AppID || b.request.ExpectWindowID != b.state.WindowID || b.request.MatchMode != "exact" {
				t.Fatal("query lost its target or selector")
			}
			b.search.Truncated = true
			b.search.StopReason = "max_nodes"
			b.search.Elements = nil
			if calls == 1 {
				return
			}
			el := namedElements()[0]
			el.Identity = "id-1"
			if calls >= 3 {
				el.Identity = "id-2"
			}
			if calls >= 4 {
				el.X++
			}
			if calls == 5 {
				// A new matching node may shift result indices. Its presence
				// in just one sample cannot authorize a click.
				other := el
				other.Path = "7"
				el.Index = 1
				b.search.Elements = append(b.search.Elements, other)
			}
			b.search.Elements = append(b.search.Elements, el)
		}
		r := s.Call(t.Context(), "test-session", waitQueryArgs())
		if !r.OK || r.Observation == nil || r.Observation.Query == nil || calls != 5 {
			t.Fatalf("query returned early/late after %d attempts: %+v", calls, r)
		}
		o := r.Observation
		q := o.Query
		if !q.Stable || q.Attempts != 5 || q.ElapsedMS != 800 || !q.Truncated || q.StopReason != "max_nodes" || q.ReadOnly {
			t.Fatalf("query metadata lost: %+v", q)
		}
		if o.ID == "" || o.Path != "" || len(o.Elements) != 1 || o.Elements[0].Index != 1 || b.calls != 0 || b.released {
			t.Fatalf("unexpected stable matches: %+v", o)
		}
		args := map[string]string{"action": "click_element", "element_index": "0", "action_id": "unstable-match-01", "observation_id": o.ID}
		if got := s.Call(t.Context(), "test-session", args); got.Category != "stale_element" || b.calls != 0 {
			t.Fatalf("new match was authorized: %+v", got)
		}
		args["element_index"] = "1"
		args["action_id"] = "stable-match-01"
		b.captureHook = nil
		got := s.Call(t.Context(), "test-session", args)
		if !got.OK || b.calls != 1 || b.last.ExpectIdentity != "id-2" || b.last.ExpectFrame != [4]int{-99, 10, 50, 25} {
			t.Fatalf("stable match lost native binding: %+v", got)
		}
	})
}

func TestWaitQueryTimeoutInvalidatesOldTargets(t *testing.T) {
	for _, scenario := range []string{"empty", "disabled", "secure", "offscreen", "changing", "missing-path"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, b := queryFixture(t)
				old := query(t, s).Observation
				b.search.Truncated = true
				b.search.StopReason = "max_nodes"
				calls := 0
				b.queryHook = func() {
					calls++
					b.search.Elements = namedElements()[:1]
					el := &b.search.Elements[0]
					switch scenario {
					case "empty":
						b.search.Elements = nil
					case "disabled":
						enabled := false
						el.Enabled = &enabled
					case "secure":
						el.Secure = true
					case "offscreen":
						el.X = 500
					case "changing":
						el.X += calls
					case "missing-path":
						el.Path = ""
					}
				}
				args := waitQueryArgs()
				args["wait_ms"] = "500"
				start := time.Now()
				r := s.Call(t.Context(), "test-session", args)
				if r.Category != "query_timeout" || r.Observation != nil || s.observation != nil || calls != 3 || time.Since(start) != 500*time.Millisecond || !strings.Contains(r.Error, "truncated=true") {
					t.Fatalf("invalid timeout %d calls %v: %+v", calls, time.Since(start), r)
				}
				if got := s.Call(t.Context(), "test-session", clickArgs(old)); got.Category != "stale_observation" || b.calls != 0 {
					t.Fatalf("previous frame still usable: %+v", got)
				}
			})
		})
	}
}

func TestWaitQueryTruncatedGapRequiresFreshPair(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, b := queryFixture(t)
		calls := 0
		b.queryHook = func() {
			calls++
			b.search = ElementQueryResult{Elements: namedElements()[:1], VisitedNodes: 7}
			if calls == 2 {
				b.search = ElementQueryResult{Truncated: true, StopReason: "timeout"}
			}
		}
		got := s.QueryReadOnly(t.Context(), "text", waitQueryArgs())
		if !got.OK || got.Observation == nil || got.Observation.Query == nil || calls != 4 {
			t.Fatalf("expected two fresh matches after incomplete query: calls=%d, result=%+v", calls, got)
		}
		q := got.Observation.Query
		if q.Truncated || !q.ReadOnly || !q.Stable || q.Attempts != 4 || got.Observation.ID != "" || s.lockFile != nil || s.observation != nil || s.owner != "" {
			t.Fatalf("invalid read-only query after retry: %+v", q)
		}
	})
}

func TestWaitQueryCancellationAndForegroundChange(t *testing.T) {
	for _, scenario := range []string{"cancel", "stop", "window", "application", "permission"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, b := queryFixture(t)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				want := "desktop_changed"
				calls := 0
				b.queryHook = func() {
					calls++
					if calls == 1 {
						switch scenario {
						case "cancel":
							want = "cancelled"
							time.AfterFunc(30*time.Millisecond, cancel)
						case "stop":
							want = "cancelled"
							time.AfterFunc(30*time.Millisecond, func() { s.Call(ctx, "operator", map[string]string{"action": "stop"}) })
						}
						return
					}
					switch scenario {
					case "window":
						b.state.WindowID = "other"
					case "application":
						b.state.AppID = "other"
					case "permission":
						b.state.Ready = false
					}
				}
				got := s.Call(ctx, "test-session", waitQueryArgs())
				if got.Category != want || s.lockFile != nil || s.observation != nil || b.released || b.calls != 0 || (want == "cancelled" && calls != 1) {
					t.Fatalf("expected %s, %d calls: %+v", want, calls, got)
				}
			})
		})
	}
}

func TestQueryReadOnlyNeverIssuesInputLease(t *testing.T) {
	s, b := queryFixture(t)
	for _, action := range []string{"observe", "click", "release", "stop", ""} {
		if res := s.QueryReadOnly(t.Context(), "text", map[string]string{"action": action}); res.Category != "invalid_arguments" {
			t.Fatalf("read-only call accepted %s", action)
		}
	}
	got := s.QueryReadOnly(t.Context(), "text", map[string]string{"action": "query", "text": "Send"})
	if !got.OK || got.Observation == nil || got.Observation.ID != "" || !got.Observation.Query.ReadOnly || len(got.Observation.Elements) != 1 || s.owner != "" || s.lockFile != nil || s.observation != nil {
		t.Fatalf("unsafe read-only observation: %+v", got)
	}
	s.Call(t.Context(), "text", map[string]string{"action": "release"})
	if b.released || b.calls != 0 {
		t.Fatal("read-only query sent input")
	}
	old := query(t, s).Observation
	for _, session := range []string{"test-session", "other"} {
		if r := s.QueryReadOnly(t.Context(), session, waitQueryArgs()); r.Category != "desktop_owned" || s.observation != old {
			t.Fatalf("read-only query interrupted an existing session: %+v", r)
		}
	}
}

func TestMacAccessibilityOnlyQueriesCannotAuthorizeInput(t *testing.T) {
	s, b := queryFixture(t)
	b.state.Driver = "macos-coregraphics"
	b.state.Ready = false
	b.state.QueryReady = true
	b.state.Reason = "missing recording permission"
	b.captureHook = func(string) { t.Fatal("captured without recording permission") }
	q := query(t, s)
	if q.Observation.ID != "" || !q.Observation.Query.ReadOnly || s.owner != "" || s.lockFile != nil || s.observation != nil || q.Observation.State.Ready {
		t.Fatalf("AX-only query issued an input lease: %+v", q)
	}
	if r := s.Call(t.Context(), "test-session", map[string]string{"action": "click_element", "observation_id": "", "action_id": "ax-only-input", "element_index": "0"}); r.OK || b.calls != 0 {
		t.Fatalf("AX-only query allowed input: %+v", r)
	}
	if got := s.SelfCheck(t.Context()); got.State == nil || got.State.Ready || b.released {
		t.Fatalf("selfcheck changed readiness: %+v", got)
	}
	if got := s.Call(t.Context(), "test-session", map[string]string{"action": "observe"}); got.OK {
		t.Fatalf("AX-only observation allowed screenshot: %+v", got)
	}
	b.queryHook = func() { b.state.QueryReady = false }
	if got := s.Call(t.Context(), "test-session", waitQueryArgs()); got.Category != "desktop_changed" {
		t.Fatalf("permission revocation ignored: %+v", got)
	}
	b.queryHook = func() { t.Fatal("unauthorized backend query") }
	for _, state := range []State{
		b.state,
		{Driver: "macos-coregraphics", QueryReady: true, Width: 100, Height: 50, AppID: "app"},
		{Driver: "windows-sendinput", QueryReady: true, Width: 100, Height: 50, AppID: "app", WindowID: "handle"},
	} {
		b.state = state
		if got := s.Call(t.Context(), "test-session", map[string]string{"action": "query", "role": "Button"}); got.Category != "unavailable" {
			t.Fatalf("accepted missing permission or window: %+v", got)
		}
	}
}
