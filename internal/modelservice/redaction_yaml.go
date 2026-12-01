package modelservice

import (
	"errors"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Recognize literal and folded mapping values in pasted YAML, including keys
// in compact sequences. Capture the key and the scalar header separately.
const yamlKeyPrefix = `^ *(?:- +)*('(?:[^']|'')*'|"(?:[^"\\]|\\.)*"|[^ :#'"\[\]{},\t][^:#'"\[\]{},\t]*?)[ \t]*:`

var yamlBlockHeader = regexp.MustCompile(yamlKeyPrefix + `[ \t]+((?:(?:&[^ \t]+|![^ \t]+)[ \t]+){0,2}[|>](?:[1-9][+-]?|[+-][1-9]?)?)(?:[ \t]+#.*|[ \t]*)$`)
var yamlCredentialGroup = regexp.MustCompile(yamlKeyPrefix + `[ \t]*(?:&[^\s\[\]{},]+[ \t]*)?(\[.*|\{.*|\*[^\s\[\]{},]+(?:[ \t]+#.*)?|#.*)?$`)

type yamlCredentialBlock struct {
	indent, firstLine, from, to int
}

func yamlSensitiveRegions(input string) ([]privacyRegion, error) {
	var regions []privacyRegion
	var offset, flowEnd int
	var group *yamlCredentialBlock
	var jsonFence string
	appendGroup := func(from, to, parseFrom int) error {
		region, err := yamlGroupRegion(input, from, to, parseFrom)
		if err != nil {
			return err
		}
		regions = append(regions, region)
		if len(regions) > maxPrivacyMatches {
			return errTooManyMatches
		}
		return nil
	}
	parentIndent := -1
	for line := range strings.SplitAfterSeq(input, "\n") {
		start := offset
		offset += len(line)
		line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		if start < flowEnd {
			continue
		}
		if start == 0 {
			withoutBOM := strings.TrimPrefix(line, "\ufeff")
			start = len(line) - len(withoutBOM)
			line = withoutBOM
		}
		body := strings.TrimLeft(line, " ")
		indent := len(line) - len(body)
		trimmed := strings.TrimSpace(body)
		if jsonFence != "" {
			if trimmed == jsonFence {
				jsonFence = ""
			}
			continue
		}
		if group != nil {
			if body == "" || strings.HasPrefix(body, "#") {
				continue
			}
			sequenceItem := body == "-" || strings.HasPrefix(body, "- ") || strings.HasPrefix(body, "-\t")
			if indent > group.indent || (indent == group.indent && sequenceItem) {
				if group.firstLine < 0 {
					group.firstLine = start
				}
				if group.from < 0 {
					if indent == group.indent && body == "-" {
						continue
					}
					group.from = start + indent
					if indent == group.indent {
						// An indentless sequence needs its first dash to
						// remain a sequence after the value is concealed.
						group.from += 2
					}
				}
				group.to = start + len(line)
				continue
			}
			if group.from >= 0 && group.to > group.from {
				if err := appendGroup(group.from, group.to, group.firstLine); err != nil {
					return nil, err
				}
			}
			group = nil
		}
		if parentIndent >= 0 && body == "" {
			continue
		}
		if parentIndent >= 0 && indent > parentIndent {
			regions = append(regions, privacyRegion{from: start + indent, to: start + len(line), text: body, sensitive: true})
		} else {
			parentIndent = -1
			if strings.EqualFold(trimmed, "```json") || strings.EqualFold(trimmed, "~~~json") {
				jsonFence = trimmed[:3]
				continue
			}
			if m := yamlBlockHeader.FindStringSubmatchIndex(line); m != nil && sensitiveYAMLKey(line[m[2]:m[3]]) {
				parentIndent = m[2]
				// Leave the scalar header in place and exclude it from text patterns.
				regions = append(regions, privacyRegion{from: start + m[4], to: start + m[5]})
			} else if m := yamlCredentialGroup.FindStringSubmatchIndex(line); m != nil && sensitiveYAMLKey(line[m[2]:m[3]]) {
				if m[4] == -1 || line[m[4]] == '#' {
					group = &yamlCredentialBlock{indent: m[2], firstLine: -1, from: -1}
				} else if line[m[4]] == '*' {
					return nil, errors.New("YAML 凭据字段使用了别名，请展开后再脱敏")
				} else {
					from := start + m[4]
					end, err := yamlFlowEnd(input, from)
					if err != nil {
						return nil, err
					}
					if err := appendGroup(from, end, from); err != nil {
						return nil, err
					}
					flowEnd = end
				}
			}
		}
		if len(regions) > maxPrivacyMatches {
			return nil, errTooManyMatches
		}
	}
	if group != nil && group.from >= 0 && group.to > group.from {
		if err := appendGroup(group.from, group.to, group.firstLine); err != nil {
			return nil, err
		}
	}
	return regions, nil
}

func sensitiveYAMLKey(key string) bool {
	if (key[0] == '"' || key[0] == '\'') && yaml.Unmarshal([]byte(key), &key) != nil {
		return false
	}
	return isSensitiveKey(key)
}

func yamlGroupRegion(input string, from, to, parseFrom int) (privacyRegion, error) {
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(input[parseFrom:to]), &root); err != nil {
		return privacyRegion{}, errors.New("YAML 凭据组格式无法解析，请检查缩进、括号和别名")
	}
	// The whole group is concealed. Record decoded leaf values as well to
	// catch copies outside the group, including a different escape spelling.
	var values []string
	pending := []*yaml.Node{&root}
	for len(pending) != 0 {
		node := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		switch node.Kind {
		case yaml.ScalarNode:
			if node.Tag != "!!null" && len(node.Value) >= 4 {
				if len(values) == maxPrivacyMatches {
					return privacyRegion{}, errTooManyMatches
				}
				values = append(values, node.Value)
			}
		case yaml.MappingNode:
			for i := 1; i < len(node.Content); i += 2 {
				pending = append(pending, node.Content[i])
			}
		default:
			pending = append(pending, node.Content...)
		}
	}
	return privacyRegion{from: from, to: to, text: input[from:to], sensitive: true, quoteAsScalar: true, extraSecrets: values}, nil
}

func yamlFlowEnd(input string, start int) (int, error) {
	var quote byte
	depth := 0
	for i := start; i < len(input); i++ {
		ch := input[i]
		if quote != 0 {
			if (quote == '"' && ch == '\\') || (quote == '\'' && ch == '\'' && i+1 < len(input) && input[i+1] == '\'') {
				i++
			} else if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '[', '{':
			depth++
		case ']', '}':
			depth--
			if depth == 0 {
				return i + 1, nil
			}
		case '"', '\'':
			if i > start && strings.ContainsRune(" \t\r\n[:,{", rune(input[i-1])) {
				quote = ch
			}
		case '#':
			if i > start && strings.ContainsRune(" \t\r\n", rune(input[i-1])) {
				if newline := strings.IndexByte(input[i:], '\n'); newline >= 0 {
					i += newline
				} else {
					return 0, errors.New("YAML 凭据组缺少结束括号")
				}
			}
		}
	}
	return 0, errors.New("YAML 凭据组缺少结束括号")
}
