package harness

import (
	"ai-edr/internal/config"
	"sync"
)

// One pool per wave, with an ordered queue. In particular, a serial change
// wave must run in the requested order, regardless of goroutine scheduling.
func runSubAgentJobs(count, limit int, stop <-chan struct{}, run func(int)) {
	if count == 0 || shouldStop(stop) {
		return
	}
	if limit < 2 {
		for i := range count {
			if shouldStop(stop) {
				return
			}
			run(i)
		}
		return
	}
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range min(limit, count) {
		wg.Go(func() {
			for i := range jobs {
				if shouldStop(stop) {
					return
				}
				run(i)
			}
		})
	}
	defer wg.Wait()
	defer close(jobs)
	for i := range count {
		select {
		case <-stop:
			return
		case jobs <- i:
		}
	}
}

// A coordinator releases its model slot before delegating, so even a cap of
// one works when multiple coordinators have children on the same parent.
func (a *DeepAgent) childModelSlots() chan struct{} {
	a.subAgentTurnMu.Lock()
	defer a.subAgentTurnMu.Unlock()
	if a.modelSlots == nil {
		a.modelSlots = make(chan struct{}, a.budgetPolicy.Normalized().SubagentConcurrency)
	}
	return a.modelSlots
}

func (r *SubAgentRunner) acquireModelSlot() (release func(), ok bool) {
	if shouldStop(r.Stop) {
		return nil, false
	}
	if r.Parent == nil {
		return func() {}, true
	}
	slots := r.Parent.childModelSlots()
	select {
	case slots <- struct{}{}:
		if shouldStop(r.Stop) {
			<-slots
			return nil, false
		}
		return func() { <-slots }, true
	case <-r.Stop:
		return nil, false
	}
}

func (m *SubAgentMiddleware) waveLimit(wave subAgentWave) int {
	limit := m.Parent.budgetPolicy.Normalized().SubagentConcurrency
	if m.scopedTarget != nil {
		return min(limit, wave.concurrency, 4)
	}
	// Only independent, local read-only work may exceed the default wave size.
	if wave.phase == "只读" && limit > config.DefaultSubagentConcurrency {
		for _, task := range wave.run {
			if task.TargetSelector != "" {
				return wave.concurrency
			}
		}
		return min(limit, len(wave.run))
	}
	return min(limit, wave.concurrency)
}
