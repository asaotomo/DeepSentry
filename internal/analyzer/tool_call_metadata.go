package analyzer

import (
	"bytes"
	"encoding/json"
)

// UnmarshalJSON retains provider-specific fields for the next tool turn.
func (call *ToolCall) UnmarshalJSON(data []byte) error {
	type wireToolCall ToolCall
	var decoded wireToolCall
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	for _, name := range []string{"id", "type", "function", "index", "_gemini"} {
		delete(fields, name)
	}
	*call = ToolCall(decoded)
	if len(fields) > 0 {
		call.Extra = fields
	}
	return nil
}

func (call ToolCall) MarshalJSON() ([]byte, error) {
	type wireToolCall ToolCall
	data, err := json.Marshal(wireToolCall(call))
	if err != nil || len(call.Extra) == 0 {
		return data, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	for name, value := range call.Extra {
		switch name {
		case "id", "type", "function", "index", "_gemini":
			continue
		}
		fields[name] = value
	}
	return json.Marshal(fields)
}

type streamToolCall struct {
	Index int
	Call  ToolCall
}

func (delta *streamToolCall) UnmarshalJSON(data []byte) error {
	var index struct {
		Index int `json:"index"`
	}
	if err := json.Unmarshal(data, &index); err != nil {
		return err
	}
	delta.Index = index.Index
	return json.Unmarshal(data, &delta.Call)
}

// Later chunks update scalar metadata and merge nested objects. A null chunk
// leaves the previously received field available for the next request.
func mergeToolCallExtras(target, incoming map[string]json.RawMessage) map[string]json.RawMessage {
	for name, value := range incoming {
		if len(value) == 0 || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			continue
		}
		if target == nil {
			target = make(map[string]json.RawMessage)
		}
		var left, right map[string]json.RawMessage
		if json.Unmarshal(target[name], &left) == nil && left != nil && json.Unmarshal(value, &right) == nil && right != nil {
			merged, _ := json.Marshal(mergeToolCallExtras(left, right))
			target[name] = merged
			continue
		}
		target[name] = append(json.RawMessage(nil), value...)
	}
	return target
}
