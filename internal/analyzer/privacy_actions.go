package analyzer

import (
	"encoding/json"

	"ai-edr/internal/modelservice"
)

type LocalActionRestoreError struct{ Err error }

func (e *LocalActionRestoreError) Error() string {
	return "本机工具参数需要修正：" + e.Err.Error()
}
func (e *LocalActionRestoreError) Unwrap() error { return e.Err }

// Restore executable values before the harness chooses the target, computes
// risk, validates arguments or asks for authorization. Provider-bound history
// goes through protectAgentMessages again; aliases never grant permissions.
func restoreLocalAgentAction(response *AgentResponse, redactor *modelservice.Redactor) error {
	encoded, err := json.Marshal(response)
	if err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		return err
	}
	for _, key := range []string{"thought", "reason", "final_report", "question", "options"} {
		delete(fields, key)
	}
	encoded, err = json.Marshal(fields)
	if err != nil {
		return err
	}
	encoded, err = redactor.RestoreLocalActionJSON(encoded)
	if err != nil {
		return err
	}
	updated := *response
	updated.ToolArgs, updated.ParallelTasks, updated.Todos = nil, nil, nil
	if err := json.Unmarshal(encoded, &updated); err != nil {
		return err
	}
	if updated.ToolCallArguments != "" {
		args, err := redactor.RestoreLocalActionJSON(json.RawMessage(updated.ToolCallArguments))
		if err != nil {
			return err
		}
		updated.ToolCallArguments = string(args)
	}
	updated.NativeToolCalls = append([]NativeToolCall(nil), response.NativeToolCalls...)
	for i := range updated.NativeToolCalls {
		args, err := redactor.RestoreLocalActionJSON(json.RawMessage(updated.NativeToolCalls[i].Arguments))
		if err != nil {
			return err
		}
		updated.NativeToolCalls[i].Arguments = string(args)
	}
	// Thinking is stored in native call history. Restore its references locally
	// so the next request can assign fresh aliases instead of reusing stale IDs.
	updated.ReasoningContent, err = redactor.Restore(updated.ReasoningContent)
	if err != nil {
		return err
	}
	*response = updated
	return nil
}
