package modelservice

import (
	"sort"
	"strings"
)

// RecountOutboundMappings excludes intermediate text aliases that the protocol
// later drops or rewrites into legal call IDs. Counts describe the sent text.
func (r *Redactor) RecountOutboundMappings(texts []string) {
	if r == nil || len(r.original) == 0 {
		return
	}
	places := make(map[string]int)
	pattern := r.aliasPattern(true)
	for _, text := range texts {
		for _, span := range pattern.FindAllStringIndex(text, -1) {
			alias := text[span[0]:span[1]]
			if _, ok := r.original[alias]; ok && (strings.HasPrefix(alias, r.prefix) || fixedAliasBoundary(text, alias, span[0], span[1])) {
				places[alias]++
			}
		}
	}
	r.aliasPlaces = places
	r.kindPlaces, r.kindValues = make(map[string]int), make(map[string]int)
	seen := make(map[string]bool)
	for alias, count := range places {
		raw := r.original[alias].raw
		kind := r.valueKind[raw]
		r.kindPlaces[kind] += count
		if !seen[raw] {
			r.kindValues[kind]++
			seen[raw] = true
		}
	}
}

// LocalRedactionMapping is an in-memory display snapshot. Originals must never
// enter model messages, audit reports, checkpoints or serialized UI events.
type LocalRedactionMapping struct {
	Category    string
	Original    string `json:"-"`
	Replacement string `json:"-"`
	Occurrences int
}

// LocalMappings returns actual replacements, including configured fixed aliases,
// rather than generating example placeholders from category totals.
func (r *Redactor) LocalMappings() []LocalRedactionMapping {
	if r == nil {
		return nil
	}
	rows := make([]LocalRedactionMapping, 0, len(r.aliasPlaces))
	for alias, places := range r.aliasPlaces {
		original, ok := r.original[alias]
		if !ok || places == 0 {
			continue
		}
		rows = append(rows, LocalRedactionMapping{Category: r.valueKind[original.raw], Original: original.raw, Replacement: alias, Occurrences: places})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Category != rows[j].Category {
			return rows[i].Category < rows[j].Category
		}
		if rows[i].Original != rows[j].Original {
			return rows[i].Original < rows[j].Original
		}
		return rows[i].Replacement < rows[j].Replacement
	})
	return rows
}
