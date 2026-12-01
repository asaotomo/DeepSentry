package modelservice

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
)

var privateMarkerPattern = regexp.MustCompile(`\[\[DS_[0-9a-f]{24}_[0-9]+(?::[\p{L}\p{N} _.:%-]+)?\]\]`)

// RestoreLocalActionJSON restores values only at the local execution boundary.
// The caller must still validate and authorize the resulting action normally.
// Unlike public reports, executable arguments interpret fixed aliases as their
// configured targets. Nested JSON strings retain their escaping and numbers.
func (r *Redactor) RestoreLocalActionJSON(input json.RawMessage) (json.RawMessage, error) {
	if len(input) > maxResponseBytes || !json.Valid(input) {
		return nil, errors.New("工具参数不是有效的有界 JSON")
	}
	var value any
	decoder := json.NewDecoder(bytes.NewReader(input))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	remaining := maxResponseBytes
	value, err := r.restoreActionValue(value, &remaining, 0)
	if err != nil {
		return nil, err
	}
	result, err := json.Marshal(value)
	if err != nil || len(result) > maxResponseBytes {
		return nil, errors.New("本机还原后的工具参数过大")
	}
	return result, nil
}

func (r *Redactor) restoreActionValue(value any, remaining *int, depth int) (any, error) {
	if depth > 256 || *remaining < 0 {
		return nil, errors.New("工具参数结构过深或内容过大")
	}
	switch item := value.(type) {
	case string:
		for _, marker := range privateMarkerPattern.FindAllString(item, -1) {
			if _, known := r.original[marker]; !known {
				return nil, errors.New("工具使用了过期或未知的脱敏标记，请重新依据当前证据选择参数")
			}
		}
		for _, at := range r.aliasPattern(true).FindAllStringIndex(item, -1) {
			if raw, known := r.original[item[at[0]:at[1]]]; known && r.evidenceOnly[raw.raw] {
				return nil, errors.New("整体保护的日志片段只能作为证据，不能作为工具执行参数；请读取所需字段")
			}
		}
		if r.ContainsAlias(item) && json.Valid([]byte(item)) {
			var nested any
			decoder := json.NewDecoder(bytes.NewBufferString(item))
			decoder.UseNumber()
			if err := decoder.Decode(&nested); err != nil {
				return nil, err
			}
			nested, err := r.restoreActionValue(nested, remaining, depth+1)
			if err != nil {
				return nil, err
			}
			encoded, err := json.Marshal(nested)
			return string(encoded), err
		}
		// A standalone value is a typed argument, so decode its source JSON
		// spelling. Embedded aliases retain their byte spelling: a settings
		// request may itself contain a quoted JSON credential, and inserting
		// a decoded quote there would corrupt the next privacy pass.
		_, wholeValue := r.original[item]
		text, err := r.restoreText(item, r.aliasPattern(true), *remaining, wholeValue)
		if err != nil {
			return nil, err
		}
		*remaining -= len(text)
		return text, nil
	case []any:
		for i, child := range item {
			restored, err := r.restoreActionValue(child, remaining, depth+1)
			if err != nil {
				return nil, err
			}
			item[i] = restored
		}
	case map[string]any:
		for key, child := range item {
			restored, err := r.restoreActionValue(child, remaining, depth+1)
			if err != nil {
				return nil, err
			}
			item[key] = restored
		}
	}
	return value, nil
}
