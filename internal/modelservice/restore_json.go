package modelservice

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
)

// RestoreJSON replaces request-scoped random aliases in string values. Public
// result text can use a fixed alias independently of this request. JSON encoding
// escapes restored quotes and leaves field names and numeric precision intact.
func (r *Redactor) RestoreJSON(input json.RawMessage) (json.RawMessage, error) {
	return r.restoreJSON(input, false)
}

func (r *Redactor) restoreJSON(input json.RawMessage, includeFixed bool) (json.RawMessage, error) {
	if len(r.original) == 0 || (!includeFixed && len(r.original) == len(r.usedAliases)) {
		return input, nil
	}
	if len(input) > maxResponseBytes || !json.Valid(input) {
		return nil, errors.New("无法还原无效或过大的 JSON 响应")
	}
	var value any
	decoder := json.NewDecoder(bytes.NewReader(input))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return nil, errors.New("无法解析待还原的 JSON 响应")
	}
	remaining := maxResponseBytes
	value, err := r.restoreJSONValue(value, r.aliasPattern(includeFixed), &remaining, 0)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(value)
	if err != nil || len(data) > maxResponseBytes {
		return nil, errors.New("还原后的 JSON 响应无效或过大")
	}
	return data, nil
}

func (r *Redactor) restoreJSONValue(value any, aliases *regexp.Regexp, remaining *int, depth int) (any, error) {
	if depth > 256 {
		return nil, errors.New("待还原的 JSON 嵌套层数过多")
	}
	switch item := value.(type) {
	case string:
		text, err := r.restoreText(item, aliases, *remaining)
		if err != nil {
			return nil, err
		}
		*remaining -= len(text)
		return text, nil
	case []any:
		for i, nested := range item {
			updated, err := r.restoreJSONValue(nested, aliases, remaining, depth+1)
			if err != nil {
				return nil, err
			}
			item[i] = updated
		}
	case map[string]any:
		for key, nested := range item {
			updated, err := r.restoreJSONValue(nested, aliases, remaining, depth+1)
			if err != nil {
				return nil, err
			}
			item[key] = updated
		}
	}
	return value, nil
}
