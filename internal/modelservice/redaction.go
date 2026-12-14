package modelservice

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"ai-edr/internal/textutil"
)

const (
	MaxTextBytes              = 256 << 10
	maxAgentPrivacyBytes      = 4 << 20
	maxPrivacyMatches         = 4096
	maxPrivacyRepeatScanBytes = 128 << 20
)

var ErrPrivacyCapacity = errors.New("脱敏处理预算不足")

var errTooManyMatches = fmt.Errorf("%w：敏感项或扫描量过多", ErrPrivacyCapacity)

const credentialValue = `("(?:\\.|[^"\\\r\n])*"?|'(?:\\.|[^'\\\r\n])*'?|(?:\\.|[^\s"',;}\]&，；。()（）\\])+)` // #nosec G101 -- Regular expression for identifying values to redact.
const credentialName = `(?:password|passwd|pwd|passphrase|(?:api|access|refresh|session|private|client|secret|signing|auth)[_-]?(?:key|token|secret)|token|secret|secret[_-]?id|snmp[_-]?community|community[_-]?string|client[_-]?assertion)`

// Match assignment operators and Chinese phrases used when updating a value.
const credentialAssignment = `(?:改成|改为|换成|换为|设为|设置为|更新为|[:：=是为])`
const credentialAnnotation = `(?:[\t ]*[（(][^（）()\r\n]{1,96}[）)])?` // #nosec G101 -- Regular expression for optional parenthesized field annotations.
const devicePrompt = `(?:[^\t >#\r\n]{1,120}[>#][\t ]*|\[[^\]\r\n]{1,120}\][\t ]*)?`
const deviceCredentialTail = `([^\t \r\n][^\r\n]*?)[\t ]*\r?$` // #nosec G101 -- Regular expression for redacting device configuration values.

// Network, email and credential categories follow the local DataGuard rule set.
// These rules stay on whenever redaction is enabled. Optional rules with the same
// origin live in the built-in rule file and can be turned off individually.
var privacyPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?is)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?(?:-----END [A-Z0-9 ]*PRIVATE KEY-----|\z)`),
	regexp.MustCompile(`(?mi)^[\t ]*(?:(?:proxy-)?authorization|(?:set-)?cookie)[\t ]*:[\t ]*([^\r\n]+)`),
	regexp.MustCompile(`(?i)\b(?:bearer|basic)[\t ]+([A-Za-z0-9._~+/=-]{4,})`),
	regexp.MustCompile(`(?i)(?:\b(?:[a-z][a-z0-9_.-]*[_.-])?` + credentialName + `\b["']?` + credentialAnnotation + `(?:\s*` + credentialAssignment + `\s*|[\t ]+is[\t ]+)|(?:密码|口令|密钥|\bapi[\t ]+key\b)["']?` + credentialAnnotation + `\s*` + credentialAssignment + `\s*)` + credentialValue),
	// "username lab" is a configuration assignment. Bare "user" and "account"
	// are ordinary English words, so they only count with ":", "=" or "is".
	regexp.MustCompile(`(?i)(?:\busername\b["']?` + credentialAnnotation + `(?:\s*[:=]\s*|[\t ]+(?:is[\t ]+)?)|\b(?:user|account)\b["']?` + credentialAnnotation + `(?:\s*[:=]\s*|[\t ]+is[\t ]+)|\blogin\b["']?` + credentialAnnotation + `\s*[:=]\s*|(?:账号|帐户|账户|用户名)["']?` + credentialAnnotation + `(?:\s*[:：=是]\s*|[\t ]+))` + credentialValue),
	regexp.MustCompile(`(?i)(?:--(?:password|passwd|pass|token|secret|api-key)|sshpass[\t ]+-p)[\t ]+` + credentialValue),
	regexp.MustCompile(`(?mi)^[\t ]*(?:snmp-server[\t ]+community|snmp-agent[\t ]+community[\t ]+(?:read|write)(?:[\t ]+cipher)?)[\t ]+` + credentialValue),
	// Console configuration can store credentials after space-delimited
	// commands. Keep the command and encryption type visible for diagnosis.
	regexp.MustCompile(`(?mi)^[\t ]*` + devicePrompt + `(?:enable[\t ]+(?:password|secret)(?:[\t ]+level[\t ]+[0-9]{1,2})?|username[\t ]+[^\t \r\n]+(?:[\t ]+(?:privilege|view|algorithm-type)[\t ]+[^\t \r\n]+)*[\t ]+(?:password|secret))[\t ]+(?:[0-9][\t ]+)?` + deviceCredentialTail),
	regexp.MustCompile(`(?mi)^[\t ]*` + devicePrompt + `password[\t ]+[067][\t ]+` + deviceCredentialTail),
	regexp.MustCompile(`(?mi)^[\t ]*` + devicePrompt + `(?:local-user[\t ]+[^\t \r\n]+[\t ]+password|set[\t ]+authentication[\t ]+password)[\t ]+(?:cipher|irreversible-cipher|simple)[\t ]+` + deviceCredentialTail),
	regexp.MustCompile(`(?mi)^[\t ]*` + devicePrompt + `(?:set[\t ]+[^\r\n]*?[\t ]+)?encrypted-password[\t ]+` + credentialValue),
	// Detect URL and database credentials without discarding the endpoint.
	regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://([^/@\s]+)@`),
	regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^:/@\s]*:([^/@\s]+)@`),
	regexp.MustCompile(`(?i)\b[a-z0-9_.-]+:([^@\r\n"'<>]+)@(?:tcp|unix)\([^\r\n)]+\)/`),
	// Path-based webhook secrets are often embedded in logs.
	regexp.MustCompile(`(?i)https?://(?:hooks\.slack\.com/services/[a-z0-9_-]+/[a-z0-9_-]+|(?:canary\.|ptb\.)?discord(?:app)?\.com/api/(?:v[0-9]+/)?webhooks/[0-9]+|open\.(?:feishu\.cn|larksuite\.com)/open-apis/bot/v2/hook)/([a-z0-9_-]+)`),
	regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b|\b(?:sk-(?:proj-)?|ghp_|github_pat_)[A-Za-z0-9_-]{12,}\b|\beyJ[A-Za-z0-9_-]{6,}\.eyJ[A-Za-z0-9_-]{6,}\.[A-Za-z0-9_-]{8,}\b`),
	regexp.MustCompile(`\b(?:glpat-|xox[baprs]-|sk_(?:live|test)_|npm_)[A-Za-z0-9_-]{12,}|\b(?:AIza|LTAI|AKID)[A-Za-z0-9_-]{16,}`),
	regexp.MustCompile(`[A-Za-z0-9._%+-]+@(?:[A-Za-z0-9-]+\.)+[A-Za-z]{2,24}\b`),
	// Explicit account/password pairs keep both separators and field order,
	// allowing the planner to place each alias in the correct config field.
	regexp.MustCompile(`(?i)(?:账号密码|帳號密碼|账户密码|用户名[和/]密码|(?:user(?:name)?|account)\s*/\s*(?:password|passwd))\s*[:：是(（\[]*\s*([^\s/／()（）\[\],，;；]+)\s*[/／]`),
	regexp.MustCompile(`(?i)(?:账号密码|帳號密碼|账户密码|用户名[和/]密码|(?:user(?:name)?|account)\s*/\s*(?:password|passwd))\s*[:：是(（\[]*\s*[^\s/／()（）\[\],，;；]+\s*[/／]\s*([^\s)）\],，;；]+)`),
}

// privacyPatternKinds matches privacyPatterns one to one. Counts use these
// labels so a result log can say what was recognized without echoing a secret.
var privacyPatternKinds = []string{
	"凭据密钥", "凭据密钥", "凭据密钥", "凭据密钥", "凭据密钥", "凭据密钥", "凭据密钥",
	"凭据密钥", "凭据密钥", "凭据密钥", "凭据密钥", "凭据密钥", "凭据密钥", "凭据密钥",
	"Webhook 与接口", "凭据密钥", "凭据密钥", "个人信息", "凭据密钥", "凭据密钥",
}

const webURLNonBracket = `[^\s"'<>{}\[\](),]`

var (
	ipv4Pattern       = regexp.MustCompile(`\b(?:25[0-5]|2[0-4][0-9]|[01]?[0-9]{1,2})(?:\.(?:25[0-5]|2[0-4][0-9]|[01]?[0-9]{1,2})){3}\b`)
	ipv6Pattern       = regexp.MustCompile(`(?i)[a-f0-9]*:[a-f0-9:.]+(?:%[[:alnum:]_.-]+)?`)
	urlParamPattern   = regexp.MustCompile(`(?i)(?:&amp;|[?&#;])([a-z0-9%._-]+)=([^&#;\s"'<>{}\[\](),]+)`)
	webAddressPattern = regexp.MustCompile(`(?i)https?://(?:[^\s"'<>{}\[\](),/@]+@)?(?:\[` + webURLNonBracket + `+\]` + webURLNonBracket + `*|` + webURLNonBracket + `+)`)
	secretParamName   = regexp.MustCompile(`(?i)^(?:key|sig|signature|id[_-]?token|x-amz-(?:credential|security-token|signature)|x-goog-(?:credential|signature)|` + credentialName + `)$`)
)

type span struct{ from, to int }

type replacement struct {
	raw           string
	local         string // decoded JSON spelling, only for local execution
	quoteAsScalar bool
}

// Redactor holds reversible aliases only in memory, for one explicit request.
type Redactor struct {
	prefix         string
	patterns       []*regexp.Regexp
	patternKinds   []string
	aliases        map[replacement]string
	original       map[string]replacement
	preferred      map[string]string
	usedAliases    []string
	labeled        []labeledPrivacyPattern
	valueKind      map[string]string
	kindPlaces     map[string]int
	kindValues     map[string]int
	countedSecrets map[string]struct{}
	aliasPlaces    map[string]int
	preparation    []string
	evidenceOnly   map[string]bool
	context        context.Context
}

// Custom patterns use Go's regular-expression syntax. A single capture group
// indicates the sensitive portion while leaving the surrounding label intact.
func NewRedactor(custom []string, fixed ...AliasRule) (*Redactor, error) {
	return NewRedactorWithPatternRules(custom, nil, fixed...)
}

// WithContext makes cancellation apply to the optional local detector as well.
func (r *Redactor) WithContext(ctx context.Context) *Redactor {
	r.context = ctx
	return r
}

func NewRedactorWithPatternRules(custom []string, stored []PrivacyPatternRule, fixed ...AliasRule) (*Redactor, error) {
	if len(custom) > 64 || len(stored) > 192 {
		return nil, errors.New("自定义脱敏规则最多 64 条")
	}
	if len(privacyPatternKinds) != len(privacyPatterns) {
		return nil, errors.New("内置脱敏分类与规则不一致")
	}
	if err := ValidateAliasRules(fixed); err != nil {
		return nil, err
	}
	r := &Redactor{
		patterns:     append([]*regexp.Regexp(nil), privacyPatterns...),
		patternKinds: append([]string(nil), privacyPatternKinds...),
		aliases:      make(map[replacement]string), original: make(map[string]replacement),
		preferred: make(map[string]string, len(fixed)),
		valueKind: make(map[string]string), kindPlaces: make(map[string]int), kindValues: make(map[string]int),
	}
	for _, rule := range fixed {
		r.preferred[rule.Source] = rule.Alias
	}
	for i, rule := range stored {
		compiled, err := CompilePrivacyPatternRule(rule)
		if err != nil {
			return nil, fmt.Errorf("第 %d 条脱敏规则：%w", i+1, err)
		}
		r.patterns = append(r.patterns, compiled)
		r.patternKinds = append(r.patternKinds, privacyRuleKind(rule.Category))
		if rule.Label != "" {
			r.labeled = append(r.labeled, labeledPrivacyPattern{pattern: compiled, label: rule.Label})
		}
	}
	for i, expr := range custom {
		compiled, err := CompilePrivacyPattern(expr)
		if err != nil {
			return nil, fmt.Errorf("第 %d 条脱敏规则：%w", len(stored)+i+1, err)
		}
		r.patterns = append(r.patterns, compiled)
		r.patternKinds = append(r.patternKinds, "自定义规则")
	}
	if len(r.patternKinds) != len(r.patterns) {
		return nil, errors.New("脱敏规则分类数量不一致")
	}
	var nonce [12]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	r.prefix = "[[DS_" + hex.EncodeToString(nonce[:]) + "_"
	return r, nil
}

// CompilePrivacyPattern is shared by file rules and the settings interpreter.
func CompilePrivacyPattern(expr string) (*regexp.Regexp, error) {
	if len(expr) == 0 || len(expr) > 4096 {
		return nil, errors.New("脱敏表达式须为 1 到 4096 字节")
	}
	compiled, err := regexp.Compile(expr)
	if err != nil || compiled.NumSubexp() > 1 || compiled.MatchString("") {
		return nil, errors.New("脱敏表达式无效，须为非空匹配且最多包含一个捕获组")
	}
	return compiled, nil
}

func (r *Redactor) Mask(input string) (string, error) {
	return r.MaskWithSecrets(input)
}

func (r *Redactor) MaskWithSecrets(input string, secrets ...string) (string, error) {
	return r.maskFields([]string{input}, "", MaxTextBytes, secrets, nil)
}

// MaskWithPriorSecrets treats values detected in an earlier related request
// as sensitive without reusing its placeholder namespace.
func (r *Redactor) MaskWithPriorSecrets(input string, earlier *Redactor, secrets ...string) (string, error) {
	if earlier != nil {
		keys := append([]string(nil), secrets...)
		for _, value := range earlier.original {
			keys = append(keys, value.raw)
			if value.local != "" {
				keys = append(keys, value.local)
			}
		}
		secrets = keys
	}
	return r.MaskWithSecrets(input, secrets...)
}

// MaskAgentText gives one outbound request a single alias map, including
// repeated values in separate history entries and tool results.
func (r *Redactor) MaskAgentText(fields, configSecrets, historySecrets []string) ([]string, error) {
	return r.MaskAgentTextScoped(fields, configSecrets, historySecrets, nil)
}

// Scoped semantic scanning distinguishes user/tool data from protocol IDs and
// public system instructions. Rules and known mappings still cover every field.
func (r *Redactor) MaskAgentTextScoped(fields, configSecrets, historySecrets []string, semanticFields []bool) ([]string, error) {
	separator := "\n\x1e" + strings.TrimPrefix(r.prefix, "[[DS_") + "\x1f\n"
	total := len(separator) * max(0, len(fields)-1)
	for _, field := range fields {
		total += len(field)
		if total > maxAgentPrivacyBytes || strings.Contains(field, separator) {
			return nil, fmt.Errorf("%w：Agent 上下文超过 %d KiB 或包含无效边界", ErrPrivacyCapacity, maxAgentPrivacyBytes>>10)
		}
	}
	if len(fields) == 0 {
		return nil, nil
	}
	masked, err := r.maskFields(fields, separator, maxAgentPrivacyBytes, configSecrets, historySecrets, semanticFields)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(masked, separator)
	if len(parts) != len(fields) {
		return nil, errors.New("脱敏规则跨越了 Agent 消息边界")
	}
	return parts, nil
}

func (r *Redactor) maskFields(fields []string, separator string, limit int, knownKeys, historyKeys []string, scopes ...[]bool) (string, error) {
	if key := CurrentPrivacyRuntimeConfig().LocalAI.APIKey; key != "" && key != "none" {
		knownKeys = append(append([]string(nil), knownKeys...), key)
	}
	fields = append([]string(nil), fields...)
	for i, field := range fields {
		if !utf8.ValidString(field) {
			fields[i] = textutil.NormalizeUTF8(field)
			r.NotePreparation("已自动转换设备文本编码")
		}
	}
	input := strings.Join(fields, separator)
	if len(input) > limit {
		return "", fmt.Errorf("%w：待脱敏文本超过 %d KiB", ErrPrivacyCapacity, limit>>10)
	}
	// Use a fresh alias namespace if the source already contains the prefix.
	if strings.Contains(input, r.prefix) {
		return "", errors.New("输入占用了本次脱敏标记，请重试")
	}
	var regions []privacyRegion
	var encodedStrings []span
	quotedValues := make(map[span]bool)
	var rawCustom []span
	offset := 0
	for fieldIndex, field := range fields {
		fieldRegions, fieldValues, err := privacyRegions(field)
		if err != nil {
			if separator == "" || errors.Is(err, ErrPrivacyCapacity) {
				return "", err
			}
			// Device logs and truncated snippets need not be valid documents.
			// Conceal an unparseable field as a whole instead of stopping the
			// task or letting partially parsed credentials leave the machine.
			fieldRegions = []privacyRegion{{from: 0, to: len(field), text: field, sensitive: true}}
			fieldValues = nil
			if r.evidenceOnly == nil {
				r.evidenceOnly = make(map[string]bool)
			}
			r.evidenceOnly[field] = true
			r.noteSecret(field, "不完整日志片段")
			r.NotePreparation("已整体保护格式不完整的片段，原文保留在本机")
		}
		if len(fieldRegions) != 1 || fieldRegions[0].from != 0 || fieldRegions[0].to != len(field) {
			// Preserve custom rules that span a field label and value. The
			// decoded-string pass independently covers escaped values.
			matches, err := notedPatternMatches(field, r.patterns[len(privacyPatterns):], r.patternKinds[len(privacyPatterns):], r.noteSecret)
			if err != nil {
				return "", err
			}
			for _, m := range matches {
				rawCustom = append(rawCustom, span{m.from + offset, m.to + offset})
			}
		}
		for _, region := range fieldRegions {
			if len(scopes) > 0 && scopes[0] != nil && (fieldIndex >= len(scopes[0]) || !scopes[0][fieldIndex]) {
				region.semanticSkip = true
			}
			region.from += offset
			region.to += offset
			if region.jsonString {
				encodedStrings = append(encodedStrings, span{region.from, region.to})
			}
			regions = append(regions, region)
		}
		for m := range fieldValues {
			quotedValues[span{m.from + offset, m.to + offset}] = true
		}
		offset += len(field) + len(separator)
	}
	secrets := make(map[string]struct{})
	// A settings interpreter may reuse this request's map when masking its
	// saved state or validation feedback. Previously detected account values
	// must remain private even when the retry uses a different field name.
	for _, previous := range r.original {
		secrets[previous.raw] = struct{}{}
		if previous.local != "" {
			secrets[previous.local] = struct{}{}
		}
	}
	for source := range r.preferred {
		secrets[source] = struct{}{}
	}
	for _, key := range knownKeys {
		if len(key) >= 4 {
			secrets[key] = struct{}{}
		}
	}
	for _, key := range historyKeys {
		if key != "" {
			secrets[key] = struct{}{}
		}
	}
	for _, m := range rawCustom {
		if secret := strings.Trim(input[m.from:m.to], `"'`); len(secret) >= 4 {
			secrets[secret] = struct{}{}
		}
	}
	for _, region := range regions {
		for _, secret := range region.extraSecrets {
			secrets[secret] = struct{}{}
			if len(secrets) > maxPrivacyMatches {
				return "", errTooManyMatches
			}
		}
	}
	count := len(quotedValues) + len(rawCustom)
	if count > maxPrivacyMatches {
		return "", errTooManyMatches
	}
	for i := range regions {
		region := &regions[i]
		var repeats []span
		if region.sensitive {
			region.matches = []span{{0, len(region.text)}}
			repeats = region.matches
			r.noteSecret(region.text, "凭据密钥")
		} else {
			matches, matchedSecrets, err := r.textMatches(region.text)
			if err != nil {
				return "", err
			}
			region.matches, repeats = matches, matchedSecrets
			escaped, err := r.escapedURLMatches(region.text, secrets)
			if err != nil {
				return "", err
			}
			region.matches = append(region.matches, escaped...)
		}
		count += len(region.matches)
		if count > maxPrivacyMatches {
			return "", errTooManyMatches
		}
		for _, m := range repeats {
			secret := strings.Trim(region.text[m.from:m.to], `"'`)
			if len(secret) >= 4 {
				secrets[secret] = struct{}{}
			}
		}
	}
	semantic, err := r.semanticSecrets(regions, knownKeys)
	if err != nil {
		return "", err
	}
	for _, source := range semantic {
		secrets[source] = struct{}{}
	}
	// Models can copy a JSON-escaped spelling into plain prose or a nested
	// request. Protect those spellings as well as the decoded credential.
	var spellings []string
	for secret := range secrets {
		value := secret
		for range 2 {
			encoded, _ := json.Marshal(value)
			escaped := string(encoded[1 : len(encoded)-1])
			if escaped == value {
				break
			}
			spellings = append(spellings, escaped)
			value = escaped
		}
	}
	for _, spelling := range spellings {
		secrets[spelling] = struct{}{}
		if len(secrets) > maxPrivacyMatches {
			return "", errTooManyMatches
		}
	}
	if err := matchRepeatedSecrets(regions, secrets, count); err != nil {
		return "", err
	}
	matches := make([]span, 0, count)
	matches = append(matches, rawCustom...)
	hasUserAliases := len(r.preferred) != 0 || len(r.labeled) != 0
	for _, region := range regions {
		if hasUserAliases {
			for _, m := range region.matches {
				if secret := strings.Trim(region.text[m.from:m.to], `"'`); secret != "" {
					secrets[secret] = struct{}{}
				}
			}
		}
		matches = append(matches, region.rawMatches(input)...)
	}
	for m := range quotedValues {
		matches = append(matches, m)
	}
	// A replacement must not itself contain any protected value. Record these
	// spans after detecting repeats. They only affect alias selection.
	if hasUserAliases {
		for _, m := range matches {
			if secret := strings.Trim(input[m.from:m.to], `"'`); secret != "" {
				secrets[secret] = struct{}{}
			}
		}
	}
	// A decoded JSON string may contain the configured alias in an escaped
	// spelling. Treat either spelling as a collision before selecting aliases.
	availableAliases := make(map[string]string, len(r.preferred))
	for source, alias := range r.preferred {
		if aliasContainsSecret(alias, secrets) || !canUseFixedAlias(input, source, alias) {
			continue
		}
		blocked := false
		for _, region := range regions {
			if strings.Contains(region.text, alias) {
				blocked = true
				break
			}
		}
		if !blocked {
			availableAliases[source] = alias
		}
	}
	var labeled []labeledPrivacyPattern
	for _, rule := range r.labeled {
		if !aliasContainsSecret(rule.label, secrets) {
			labeled = append(labeled, rule)
		}
	}
	return r.replace(input, matches, quotedValues, availableAliases, labeled, encodedStrings), nil
}

func (r *Redactor) escapedURLMatches(text string, secrets map[string]struct{}) ([]span, error) {
	if !strings.Contains(text, "%") {
		return nil, nil
	}
	addresses := webAddressPattern.FindAllStringIndex(text, maxPrivacyMatches+1)
	if len(addresses) > maxPrivacyMatches {
		return nil, errTooManyMatches
	}
	var found []span
	var scanned int
	for _, m := range addresses {
		address := text[m[0]:m[1]]
		decoded, err := url.PathUnescape(address)
		if err != nil || decoded == address {
			continue
		}
		matches, _, err := r.textMatches(decoded)
		if err != nil {
			return nil, err
		}
		for key := range secrets {
			if len(key) > len(decoded) {
				continue
			}
			scanned += len(decoded)
			if scanned > maxPrivacyRepeatScanBytes {
				return nil, errTooManyMatches
			}
			for offset := 0; offset < len(decoded); {
				pos := strings.Index(decoded[offset:], key)
				if pos < 0 {
					break
				}
				start := offset + pos
				offset = start + len(key)
				matches = append(matches, span{start, offset})
				if len(found)+len(matches) > maxPrivacyMatches {
					return nil, errTooManyMatches
				}
			}
		}
		if len(matches) == 0 {
			continue
		}
		// PathUnescape yields one byte for each %XX escape. Map each decoded
		// boundary back to the original spelling, retaining public URL fields.
		offsets := make([]int, 0, len(decoded)+1)
		for i := 0; i < len(address); i++ {
			offsets = append(offsets, m[0]+i)
			if address[i] == '%' {
				i += 2
			}
		}
		offsets = append(offsets, m[1])
		for _, match := range matches {
			found = append(found, span{offsets[match.from], offsets[match.to]})
		}
		if len(found) > maxPrivacyMatches {
			return nil, errTooManyMatches
		}
	}
	return found, nil
}

func notedPatternMatches(input string, patterns []*regexp.Regexp, kinds []string, note func(secret, kind string)) ([]span, error) {
	var matches []span
	for i, pattern := range patterns {
		found := pattern.FindAllStringSubmatchIndex(input, maxPrivacyMatches+1)
		if len(found) > maxPrivacyMatches {
			return nil, errTooManyMatches
		}
		kind := ""
		if i < len(kinds) {
			kind = kinds[i]
		}
		for _, m := range found {
			if len(m) == 4 {
				m = m[2:]
			}
			if m[0] >= 0 && m[0] < m[1] {
				matches = append(matches, span{m[0], m[1]})
				if note != nil && kind != "" {
					note(input[m[0]:m[1]], kind)
				}
			}
		}
		if len(matches) > maxPrivacyMatches {
			return nil, errTooManyMatches
		}
	}
	return matches, nil
}

func privacyRuleKind(category string) string {
	if title := builtinCategoryNames[category]; title != "" {
		return title
	}
	return "自定义规则"
}

func unwrapPrivacySecret(secret string) string {
	if len(secret) > 2 && (secret[0] == '"' || secret[0] == '\'') && secret[len(secret)-1] == secret[0] {
		return secret[1 : len(secret)-1]
	}
	return secret
}

func (r *Redactor) noteSecret(secret, kind string) {
	secret = unwrapPrivacySecret(secret)
	if secret == "" || kind == "" {
		return
	}
	if _, ok := r.valueKind[secret]; ok {
		return
	}
	r.valueKind[secret] = kind
}

func (r *Redactor) recordReplacement(secret string) {
	if secret == "" {
		return
	}
	kind := r.valueKind[secret]
	if kind == "" {
		if _, ok := r.preferred[secret]; ok {
			kind = "固定替换"
		} else {
			kind = "已知敏感值"
		}
		r.valueKind[secret] = kind
	}
	if r.countedSecrets == nil {
		r.countedSecrets = map[string]struct{}{}
	}
	if _, seen := r.countedSecrets[secret]; !seen {
		r.countedSecrets[secret] = struct{}{}
		r.kindValues[kind]++
	}
	r.kindPlaces[kind]++
}

func (r *Redactor) textMatches(input string) ([]span, []span, error) {
	matches, err := notedPatternMatches(input, r.patterns, r.patternKinds, r.noteSecret)
	if err != nil {
		return nil, nil, err
	}
	fields := urlParamPattern.FindAllStringSubmatchIndex(input, maxPrivacyMatches+1)
	if len(fields) > maxPrivacyMatches {
		return nil, nil, errTooManyMatches
	}
	for _, f := range fields {
		name, err := url.QueryUnescape(input[f[2]:f[3]])
		if err == nil && secretParamName.MatchString(name) {
			matches = append(matches, span{f[4], f[5]})
			r.noteSecret(input[f[4]:f[5]], "凭据密钥")
		}
	}
	if len(matches) > maxPrivacyMatches {
		return nil, nil, errTooManyMatches
	}
	repeats := matches[:len(matches):len(matches)]
	ipv4 := ipv4Pattern.FindAllStringIndex(input, maxPrivacyMatches+1)
	ipv6 := ipv6Pattern.FindAllStringIndex(input, maxPrivacyMatches+1)
	if len(ipv4)+len(ipv6) > maxPrivacyMatches {
		return nil, nil, errTooManyMatches
	}
	for _, m := range ipv4 {
		matches = append(matches, span{m[0], m[1]})
		r.noteSecret(input[m[0]:m[1]], "网络标识")
	}
	for _, m := range ipv6 {
		start := m[0]
		raw := strings.TrimRight(input[start:m[1]], ".")
		before, _ := utf8.DecodeLastRuneInString(input[:start])
		if (unicode.IsLetter(before) || before == '_') && !strings.HasPrefix(raw, "::") {
			i := strings.IndexByte(raw, ':') + 1
			if ip, err := netip.ParseAddr(raw[i:]); err == nil && ip.Is6() {
				matches = append(matches, span{start + i, start + len(raw)})
				r.noteSecret(raw[i:], "网络标识")
				continue
			}
		}
		if ip, err := netip.ParseAddr(raw); err == nil && ip.Is6() {
			matches = append(matches, span{start, start + len(raw)})
			r.noteSecret(raw, "网络标识")
			continue
		}
		// A label such as IPv6:2001:db8::1 may contribute a stray colon.
		if i := strings.IndexByte(raw, ':'); i >= 0 && i+1 < len(raw) && raw[i+1] != ':' {
			if ip, err := netip.ParseAddr(raw[i+1:]); err == nil && ip.Is6() {
				matches = append(matches, span{start + i + 1, start + len(raw)})
				r.noteSecret(raw[i+1:], "网络标识")
			}
		}
	}
	return matches, repeats, nil
}

func matchRepeatedSecrets(regions []privacyRegion, secrets map[string]struct{}, count int) error {
	// Bound repeated-value detection for dense logs and configuration dumps.
	var scanned int
	for i := range regions {
		region := &regions[i]
		if region.sensitive {
			continue
		}
		for secret := range secrets {
			if region.jsonKey && region.text != secret {
				continue
			}
			if len(secret) > len(region.text) {
				continue
			}
			scanned += len(region.text)
			if scanned > maxPrivacyRepeatScanBytes {
				return errTooManyMatches
			}
			for offset := 0; offset < len(region.text); {
				pos := strings.Index(region.text[offset:], secret)
				if pos < 0 {
					break
				}
				start := offset + pos
				offset = start + len(secret)
				region.matches = append(region.matches, span{start, offset})
				count++
				if count > 2*maxPrivacyMatches {
					return errTooManyMatches
				}
			}
		}
	}
	return nil
}

func (r *Redactor) replace(input string, matches []span, quotedValues map[span]bool, availableAliases map[string]string, labeled []labeledPrivacyPattern, encodedStrings []span) string {
	sort.Slice(matches, func(i, j int) bool { return matches[i].from < matches[j].from })
	sort.Slice(encodedStrings, func(i, j int) bool { return encodedStrings[i].from < encodedStrings[j].from })
	var out strings.Builder
	var end, encodedIndex int
	for i := 0; i < len(matches); i++ {
		cur := matches[i]
		for i+1 < len(matches) && matches[i+1].from < cur.to {
			i++
			cur.to = max(cur.to, matches[i].to)
		}
		secret := input[cur.from:cur.to]
		quoteAsScalar := quotedValues[cur]
		// Keep paired quotes around sensitive string contents.
		if len(secret) > 2 && (secret[0] == '"' || secret[0] == '\'') && secret[len(secret)-1] == secret[0] {
			cur.from++
			cur.to--
			secret = input[cur.from:cur.to]
		}
		item := replacement{raw: secret, quoteAsScalar: quoteAsScalar}
		for encodedIndex < len(encodedStrings) && encodedStrings[encodedIndex].to <= cur.from {
			encodedIndex++
		}
		if encodedIndex < len(encodedStrings) && encodedStrings[encodedIndex].from <= cur.from && cur.to <= encodedStrings[encodedIndex].to {
			var decoded string
			if json.Unmarshal([]byte(`"`+secret+`"`), &decoded) == nil && decoded != secret {
				item.local = decoded
			}
		}
		alias := r.aliases[item]
		if alias == "" {
			preferred := availableAliases[secret]
			if _, taken := r.original[preferred]; preferred != "" && !taken {
				alias = preferred
				r.usedAliases = append(r.usedAliases, preferred)
			} else {
				if label := patternAliasLabel(secret, labeled); label != "" {
					alias = fmt.Sprintf("%s%d:%s]]", r.prefix, len(r.aliases)+1, label)
				} else {
					alias = fmt.Sprintf("%s%d]]", r.prefix, len(r.aliases)+1)
				}
			}
			r.aliases[item] = alias
			r.original[alias] = item
		}
		out.WriteString(input[end:cur.from])
		if quoteAsScalar {
			out.WriteByte('"')
		}
		out.WriteString(alias)
		if quoteAsScalar {
			out.WriteByte('"')
		}
		r.recordReplacement(secret)
		if r.aliasPlaces == nil {
			r.aliasPlaces = make(map[string]int)
		}
		r.aliasPlaces[alias]++
		end = cur.to
	}
	out.WriteString(input[end:])
	return out.String()
}

// Summary describes what this redactor removed from the outbound prompt.
// It never includes the original secret text.
func (r *Redactor) Summary() string {
	summary := r.formatSummary("本次发给模型的内容", "原文留在本机，已做智能映射，回复时按映射还原。")
	if r != nil && len(r.preparation) > 0 {
		if summary == "" {
			summary = "智能脱敏"
		}
		summary += "\n" + strings.Join(r.preparation, "；") + "。"
	}
	return summary
}

func (r *Redactor) NotePreparation(notice string) {
	for _, existing := range r.preparation {
		if existing == notice {
			return
		}
	}
	r.preparation = append(r.preparation, notice)
}

// ShareSummary describes a text this redactor prepared for a report or hand-off.
func (r *Redactor) ShareSummary() string {
	return r.formatSummary("这段文本", "下方文本可写入报告或转发，原文不会返回。")
}

func (r *Redactor) formatSummary(subject, tail string) string {
	if r == nil || len(r.kindPlaces) == 0 {
		return ""
	}
	order := []string{"个人信息", "凭据密钥", "网络标识", "Webhook 与接口", "固定替换", "自定义规则", "已知敏感值"}
	seen := map[string]bool{}
	var parts []string
	places, values := 0, 0
	add := func(kind string) {
		n := r.kindPlaces[kind]
		if n == 0 || seen[kind] {
			return
		}
		seen[kind] = true
		places += n
		values += r.kindValues[kind]
		parts = append(parts, fmt.Sprintf("%s %d", kind, n))
	}
	for _, kind := range order {
		add(kind)
	}
	extras := make([]string, 0)
	for kind, n := range r.kindPlaces {
		if n > 0 && !seen[kind] {
			extras = append(extras, kind)
		}
	}
	sort.Strings(extras)
	for _, kind := range extras {
		add(kind)
	}
	if places == 0 {
		return ""
	}
	count := fmt.Sprintf("已脱敏 %d 处", places)
	if values > 0 && values != places {
		count = fmt.Sprintf("已脱敏 %d 处，对应 %d 个敏感值", places, values)
	}
	return fmt.Sprintf("智能脱敏 · %s识别 %d 类敏感信息，%s（%s）。%s", subject, len(parts), count, strings.Join(parts, " · "), tail)
}

func (r *Redactor) Restore(output string) (string, error) {
	if len(r.original) == 0 {
		return output, nil
	}
	return r.restoreText(output, r.aliasPattern(true), maxResponseBytes)
}

// ContainsAlias identifies substituted text without retrieving its original.
func (r *Redactor) ContainsAlias(text string) bool {
	if len(r.original) == 0 {
		return false
	}
	for _, span := range r.aliasPattern(true).FindAllStringIndex(text, -1) {
		alias := text[span[0]:span[1]]
		if _, ok := r.original[alias]; ok && (strings.HasPrefix(alias, r.prefix) || fixedAliasBoundary(text, alias, span[0], span[1])) {
			return true
		}
	}
	return false
}

// RestoreGenerated restores request-scoped placeholders in text that can also
// quote third-party material. A fixed alias may occur there as ordinary text.
func (r *Redactor) RestoreGenerated(output string) (string, error) {
	if len(r.original) == len(r.usedAliases) {
		return output, nil
	}
	return r.restoreText(output, r.aliasPattern(false), maxResponseBytes)
}

func (r *Redactor) aliasPattern(includeFixed bool) *regexp.Regexp {
	patterns := []string{regexp.QuoteMeta(r.prefix) + `[0-9]+(?::[\p{L}\p{N} _.:%-]+)?\]\]`}
	if includeFixed {
		for _, alias := range r.usedAliases {
			patterns = append(patterns, regexp.QuoteMeta(alias))
		}
	}
	return regexp.MustCompile(strings.Join(patterns, "|"))
}

func (r *Redactor) restoreText(output string, knownAlias *regexp.Regexp, limit int, local ...bool) (string, error) {
	var result strings.Builder
	written, cursor := 0, 0
	for {
		m := knownAlias.FindStringIndex(output[cursor:])
		if m == nil {
			if result.Len()+len(output)-written > limit {
				return "", errors.New("还原后的模型响应过大")
			}
			result.WriteString(output[written:])
			return result.String(), nil
		}
		start, end := cursor+m[0], cursor+m[1]
		cursor = end
		alias := output[start:end]
		original, ok := r.original[alias]
		if !ok || (!strings.HasPrefix(alias, r.prefix) && !fixedAliasBoundary(output, alias, start, end)) {
			continue
		}
		if len(local) > 0 && local[0] && original.local != "" {
			original.raw = original.local
		}
		if original.quoteAsScalar && start > written && output[start-1] == '"' && end < len(output) && output[end] == '"' {
			start--
			end++
			cursor = end
		}
		if result.Len()+start-written+len(original.raw) > limit {
			return "", errors.New("还原后的模型响应过大")
		}
		result.WriteString(output[written:start])
		result.WriteString(original.raw)
		written = end
	}
}
