package modelservice

import (
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type privacyRegion struct {
	from, to      int
	text          string
	sensitive     bool
	quoteAsScalar bool
	extraSecrets  []string
	matches       []span
	semanticSkip  bool
	semanticHint  string
	jsonString    bool
	jsonKey       bool
}

var inlineCredentialString = regexp.MustCompile(`(?i)(?:\b(?:` + credentialName + `|api[\t ]+key|user(?:name)?|account|login)\b|账号|帐户|账户|用户名|密码|口令|密钥)["']?` + parenthesizedFieldPattern + `\s*` + assignmentOperatorPattern + `\s*("(?:\\.|[^"\\\r\n])*")`)

func privacyRegions(input string) ([]privacyRegion, map[span]bool, error) {
	var yamlRegions []privacyRegion
	withoutBOM := strings.TrimPrefix(input, "\ufeff")
	document, wholeJSON := jsonBounds(withoutBOM, len(input)-len(withoutBOM), false)
	if !wholeJSON {
		var err error
		yamlRegions, err = yamlSensitiveRegions(input)
		if err != nil {
			return nil, nil, err
		}
	}
	jsonInput := input
	if len(yamlRegions) > 0 {
		// A YAML block value can itself contain JSON or Markdown. Exclude it
		// from JSON detection while keeping byte offsets into the original.
		view := []byte(input)
		for _, region := range yamlRegions {
			for i := region.from; i < region.to; i++ {
				view[i] = ' '
			}
		}
		jsonInput = string(view)
	}
	var documents []span
	if wholeJSON {
		documents = []span{document}
	} else {
		var err error
		documents, err = findJSONDocuments(jsonInput)
		if err != nil {
			return nil, nil, err
		}
	}
	regions := make([]privacyRegion, 0, 1+len(documents))
	var plainErr error
	quotedValues := make(map[span]bool)
	for _, region := range yamlRegions {
		if region.quoteAsScalar {
			quotedValues[span{region.from, region.to}] = true
		}
	}
	addPlain := func(from, to int) {
		// Quoted credentials in natural language have the same escaping as
		// JSON values. Keep the byte spelling for text roundtrips, and mark
		// the decoded value for executable arguments.
		if from < to {
			matches := inlineCredentialString.FindAllStringSubmatchIndex(input[from:to], maxPrivacyMatches+1)
			if len(matches) > maxPrivacyMatches {
				plainErr = errTooManyMatches
				return
			}
			cursor := from
			for _, match := range matches {
				start, end := from+match[2], from+match[3]
				var decoded string
				if json.Unmarshal([]byte(input[start:end]), &decoded) != nil || decoded == "" {
					continue
				}
				regions = append(regions, privacyRegion{from: cursor, to: start, text: input[cursor:start]})
				regions = append(regions, privacyRegion{from: start + 1, to: end - 1, text: decoded, sensitive: true, jsonString: true})
				cursor = end
			}
			from = cursor
		}
		if from < to {
			regions = append(regions, privacyRegion{from: from, to: to, text: input[from:to]})
		}
	}
	addNonJSON := func(from, to int) {
		for len(yamlRegions) > 0 && yamlRegions[0].from < to {
			region := yamlRegions[0]
			yamlRegions = yamlRegions[1:]
			addPlain(from, region.from)
			if region.sensitive {
				regions = append(regions, region)
			}
			from = region.to
		}
		addPlain(from, to)
	}
	end := 0
	for _, m := range documents {
		addNonJSON(end, m.from)
		if len(yamlRegions) > 0 && yamlRegions[0].from < m.to {
			return nil, nil, errors.New("JSON 文档与 YAML 字段重叠，请拆开后再脱敏")
		}
		doc := input[m.from:m.to]
		d := json.NewDecoder(strings.NewReader(doc))
		d.UseNumber()
		collector := jsonRegions{doc: doc, offset: m.from, decoder: d, regions: &regions, values: quotedValues}
		if err := collector.readValue(false, 0); err != nil {
			return nil, nil, err
		}
		end = m.to
	}
	addNonJSON(end, len(input))
	if plainErr != nil {
		return nil, nil, plainErr
	}
	return regions, quotedValues, nil
}

// Complete documents are handled above. In mixed text, only dedicated JSON
// log lines and explicit Markdown JSON blocks are parsed structurally.
func findJSONDocuments(input string) ([]span, error) {
	var out []span
	fenceStart := 0
	var closing string
	var offset int
	for line := range strings.SplitAfterSeq(input, "\n") {
		start := offset
		offset += len(line)
		trimmed := strings.TrimSpace(line)
		if closing != "" {
			if trimmed == closing {
				m, ok := jsonBounds(input[fenceStart:start], fenceStart, true)
				if !ok {
					return nil, errors.New("JSON 代码块格式无效，请修正后再脱敏")
				}
				out = append(out, m)
				closing = ""
			}
			continue
		}
		if strings.EqualFold(trimmed, "```json") || strings.EqualFold(trimmed, "~~~json") {
			fenceStart, closing = offset, trimmed[:3]
			continue
		}
		if m, ok := jsonBounds(line, start, false); ok {
			out = append(out, m)
			continue
		}
		// Log prefixes often precede a single object emitted by the logger.
		if at := strings.Index(line, " {"); at >= 0 {
			if m, ok := jsonBounds(line[at+1:], start+at+1, false); ok {
				out = append(out, m)
			}
		}
	}
	if closing != "" {
		return nil, errors.New("JSON 代码块缺少结束标记，请修正后再脱敏")
	}
	return out, nil
}

func jsonBounds(text string, offset int, allowScalar bool) (span, bool) {
	start := strings.TrimLeftFunc(text, unicode.IsSpace)
	end := strings.TrimRightFunc(start, unicode.IsSpace)
	if len(end) == 0 || (!allowScalar && end[0] != '{' && end[0] != '[') || !json.Valid([]byte(end)) {
		return span{}, false
	}
	from := offset + len(text) - len(start)
	return span{from, from + len(end)}, true
}

type jsonRegions struct {
	doc     string
	offset  int
	decoder *json.Decoder
	regions *[]privacyRegion
	values  map[span]bool
	key     string
}

func (j jsonRegions) readValue(sensitive bool, depth int) error {
	if depth > 256 {
		return errors.New("JSON 嵌套层数过多，无法安全脱敏")
	}
	start := j.nextOffset()
	if sensitive {
		var raw json.RawMessage
		if err := j.decoder.Decode(&raw); err != nil || len(raw) == 0 {
			return errors.New("无法定位 JSON 敏感字段")
		}
		end := int(j.decoder.InputOffset())
		switch raw[0] {
		case '"':
			var decoded string
			if err := json.Unmarshal(raw, &decoded); err != nil {
				return errors.New("无法读取 JSON 敏感字符串")
			}
			j.addString(start, end, decoded, true)
		case 'n': // null carries no credential value.
		default:
			j.values[span{j.offset + start, j.offset + end}] = true
		}
		return nil
	}
	token, err := j.decoder.Token()
	if err != nil {
		return errors.New("无法读取 JSON 脱敏位置")
	}
	switch value := token.(type) {
	case string:
		j.addString(start, int(j.decoder.InputOffset()), value, false)
	case json.Delim:
		for j.decoder.More() {
			secret := false
			child := j
			if value == '{' {
				keyStart := j.nextOffset()
				token, err := j.decoder.Token()
				key, ok := token.(string)
				if err != nil || !ok {
					return errors.New("无法读取 JSON 字段名")
				}
				j.addString(keyStart, int(j.decoder.InputOffset()), key, false)
				if key != "" {
					(*j.regions)[len(*j.regions)-1].semanticSkip = true
					(*j.regions)[len(*j.regions)-1].jsonKey = true
				}
				child.key = key
				secret = isSensitiveKey(key) || (isAccountKey(key) && j.doc[child.nextOffset()] == '"')
			}
			if err := child.readValue(secret, depth+1); err != nil {
				return err
			}
		}
		if _, err := j.decoder.Token(); err != nil {
			return errors.New("无法读取 JSON 结束位置")
		}
	}
	return nil
}

func (j jsonRegions) nextOffset() int {
	pos := int(j.decoder.InputOffset())
	for pos < len(j.doc) && strings.ContainsRune(" \r\n\t,:", rune(j.doc[pos])) {
		pos++
	}
	return pos
}

func (j jsonRegions) addString(from, to int, text string, sensitive bool) {
	if text != "" {
		*j.regions = append(*j.regions, privacyRegion{from: j.offset + from + 1, to: j.offset + to - 1, text: text, sensitive: sensitive, semanticHint: j.key, jsonString: true})
	}
}

func isSensitiveKey(name string) bool {
	name = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, name)
	if name == "auth" || name == "pwd" || name == "pin" || name == "otp" {
		return true
	}
	for _, suffix := range []string{"password", "passwd", "pwd", "passphrase", "apikey", "accesskey", "privatekey", "secretkey", "signingkey", "authkey", "secretid", "secret", "token", "authorization", "cookie", "credentials", "credential", "snmpcommunity", "communitystring", "clientassertion", "密码", "口令", "密钥"} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}

// An account object can contain public context alongside credentials. Only
// account string values are aliases; objects keep their fields independently.
func isAccountKey(name string) bool {
	name = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, name)
	switch name {
	case "user", "username", "account", "login", "sshuser", "telnetuser", "ftpuser", "consoleusername", "账号", "帐户", "账户", "用户名":
		return true
	}
	return false
}

// Raw spans keep escapes and whitespace byte-for-byte for local restoration.
func (r privacyRegion) rawMatches(input string) []span {
	if len(r.matches) == 0 {
		return nil
	}
	raw := input[r.from:r.to]
	if raw == r.text {
		for i := range r.matches {
			r.matches[i].from += r.from
			r.matches[i].to += r.from
		}
		return r.matches
	}
	if r.sensitive {
		return []span{{r.from, r.to}}
	}
	offsets := make([]int, len(r.text)+1)
	for rawAt, decodedAt := 0, 0; rawAt < len(raw); {
		_, decodedSize := utf8.DecodeRuneInString(r.text[decodedAt:])
		rawSize := decodedSize
		if raw[rawAt] == '\\' {
			rawSize = jsonEscapeSize(raw[rawAt:])
		}
		offsets[decodedAt] = rawAt
		decodedAt += decodedSize
		rawAt += rawSize
		offsets[decodedAt] = rawAt
	}
	for i, m := range r.matches {
		r.matches[i] = span{r.from + offsets[m.from], r.from + offsets[m.to]}
	}
	return r.matches
}

func jsonEscapeSize(raw string) int {
	if raw[1] != 'u' {
		return 2
	}
	if len(raw) >= 12 && raw[6:8] == `\u` {
		hi, _ := strconv.ParseUint(raw[2:6], 16, 16)
		lo, _ := strconv.ParseUint(raw[8:12], 16, 16)
		if hi >= 0xd800 && hi <= 0xdbff && lo >= 0xdc00 && lo <= 0xdfff {
			return 12
		}
	}
	return 6
}
