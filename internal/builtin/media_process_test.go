package builtin

import (
	"context"
	"testing"
)

func TestMediaToolConnectsOrdinaryAgentRequestsToOperatorPipeline(t *testing.T) {
	old := MediaExecutor
	t.Cleanup(func() { MediaExecutor = old })
	const request = "把 ./handover.md 整理成播客"
	called := false
	MediaExecutor = func(ctx context.Context, text string) (string, error) {
		if text != request || ctx != t.Context() {
			t.Fatal("media request or cancellation scope lost")
		}
		called = true
		return "音频已生成", nil
	}
	result, err := MediaProcess(t.Context(), request)
	if err != nil || !called || result != "音频已生成" {
		t.Fatalf("media tool not connected: %q %v", result, err)
	}
}
