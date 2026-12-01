package modelservice

import (
	"encoding/json"
	"strings"
)

// ReportReferences keeps only the aliases cited by a parsed final report.
// The message that owns the references keeps its original masked content.
func (r *Redactor) ReportReferences(text string) *Redactor {
	if len(r.original) == 0 {
		return nil
	}
	references := &Redactor{prefix: r.prefix, original: make(map[string]replacement)}
	for _, match := range r.aliasPattern(true).FindAllStringIndex(text, -1) {
		alias := text[match[0]:match[1]]
		value, known := r.original[alias]
		if !known {
			continue
		}
		if !strings.HasPrefix(alias, r.prefix) {
			if !fixedAliasBoundary(text, alias, match[0], match[1]) {
				continue
			}
			if _, found := references.original[alias]; !found {
				references.usedAliases = append(references.usedAliases, alias)
			}
		}
		references.original[alias] = value
	}
	if len(references.original) == 0 {
		return nil
	}
	return references
}

// UnmaskReportHistory is for the local copy of a known model report. The
// caller must mask the result again before passing it to a provider.
func (r *Redactor) UnmaskReportHistory(text string) (string, []string, error) {
	var err error
	if json.Valid([]byte(text)) {
		var restored json.RawMessage
		restored, err = r.restoreJSON(json.RawMessage(text), true)
		text = string(restored)
	} else {
		text, err = r.Restore(text)
	}
	if err != nil {
		return "", nil, err
	}
	known := make([]string, 0, len(r.original))
	for _, value := range r.original {
		known = append(known, value.raw)
	}
	return text, known, nil
}
