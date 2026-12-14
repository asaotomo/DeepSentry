package tui

import (
	"fmt"
	"strings"
	"time"

	"ai-edr/internal/harness"
)

// The renderer only consumes UI events. Worker state and mutable history
// belong to the runtime and must not be traversed from the render loop.
type taskStatus struct {
	started, stepStarted          time.Time
	workers, returned, incomplete int
}

func (s *taskStatus) record(e harness.UIEvent, now time.Time) {
	switch e.Kind {
	case harness.EventStepStart:
		s.stepStarted = now
	case harness.EventSubAgentStart:
		s.workers++
	case harness.EventSubAgentResult:
		s.returned++
		if e.Status == "failed" || e.Status == "incomplete" {
			s.incomplete++
		}
	}
}

func (m AgentModel) taskStatusText(now time.Time) string {
	label := m.statusContextText()
	if m.stopping {
		label = "正在停止"
	}
	if !m.running && m.pendingAsk == nil && m.pendingConfirm == nil {
		label = "空闲"
	}
	parts := []string{fmt.Sprintf("%s · 步骤 %d/%d · %s", label, m.currentStep, m.maxSteps, m.statusLine)}
	s := m.taskStatus
	if m.running && !s.started.IsZero() {
		since := func(start time.Time) string {
			if now.Before(start) {
				return "0s"
			}
			return now.Sub(start).Truncate(time.Second).String()
		}
		elapsed := "已运行 " + since(s.started)
		if !s.stepStarted.IsZero() {
			elapsed += " · 当前步骤 " + since(s.stepStarted)
		}
		parts = append(parts, elapsed)
	}
	if s.workers > 0 {
		workers := fmt.Sprintf("子任务已返回 %d/%d · 未完成 %d", s.returned, s.workers, s.incomplete)
		if !m.running && s.workers > s.returned {
			workers += fmt.Sprintf(" · 未返回 %d", s.workers-s.returned)
		}
		parts = append(parts, workers)
	}
	parts = append(parts, m.sessionStatsText(false))
	return strings.Join(parts, "\n")
}
