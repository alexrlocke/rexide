// Package match ranks items against a query in the same way as fzf.
//
// Scoring uses fzf's own algo package. The query parser and the tie-breaking
// rules are ports of fzf's src/pattern.go and src/result.go, which fzf does
// not export (MIT License, Copyright (c) 2013-2026 Junegunn Choi). See
// licenses/fzf.txt for its terms.
//
// fzf does not promise a stable Go API, so go.mod pins its version. The
// ranking tests in this package detect changes in behaviour when it is
// upgraded.
package match

import (
	"regexp"
	"strings"

	"github.com/junegunn/fzf/src/algo"
)

// termType is the kind of match that a term asks for.
type termType int

const (
	termFuzzy termType = iota
	termExact
	termExactBoundary
	termPrefix
	termSuffix
	termEqual
)

// algos holds the fzf matching function for each termType.
var algos = [...]algo.Algo{
	termFuzzy:         algo.FuzzyMatchV2,
	termExact:         algo.ExactMatchNaive,
	termExactBoundary: algo.ExactMatchBoundary,
	termPrefix:        algo.PrefixMatch,
	termSuffix:        algo.SuffixMatch,
	termEqual:         algo.EqualMatch,
}

// term is one word of a query.
type term struct {
	typ           termType
	inv           bool
	text          []rune
	caseSensitive bool
	normalize     bool
}

// termSet is a group of terms joined by "|". It matches when any term does.
type termSet []term

// Pattern is a parsed query. It supports fzf's extended search syntax and
// smart case:
//
//	word        fuzzy match
//	'word       exact match
//	'word'      exact match at word boundaries
//	^word       prefix match
//	word$       suffix match
//	^word$      whole-item match
//	!word       inverse match
//	a | b       either term
type Pattern struct {
	sets []termSet
	// plain reports whether every term is a positive fuzzy term. Extending a
	// plain query can only narrow its matches, so a search for the longer
	// query can start from the matches of the shorter one.
	plain bool
	text  string
}

var splitRegex = regexp.MustCompile(" +")

// Parse parses query. A query that is empty or all spaces has no terms and
// matches everything.
func Parse(query string) *Pattern {
	str := strings.TrimLeft(query, " ")
	for strings.HasSuffix(str, " ") && !strings.HasSuffix(str, "\\ ") {
		str = str[:len(str)-1]
	}
	p := &Pattern{plain: true, text: str}
	if str == "" {
		return p
	}
	str = strings.ReplaceAll(str, "\\ ", "\t")
	set := termSet{}
	switchSet, afterBar := false, false
	for _, token := range splitRegex.Split(str, -1) {
		typ, inv, text := termFuzzy, false, strings.ReplaceAll(token, "\t", " ")
		lower := strings.ToLower(text)
		caseSensitive := text != lower
		normalize := lower == string(algo.NormalizeRunes([]rune(lower)))
		if !caseSensitive {
			text = lower
		}
		if len(set) > 0 && !afterBar && text == "|" {
			switchSet, afterBar = false, true
			p.plain = false
			continue
		}
		afterBar = false
		if strings.HasPrefix(text, "!") {
			inv, typ, text = true, termExact, text[1:]
		}
		if text != "$" && strings.HasSuffix(text, "$") {
			typ, text = termSuffix, text[:len(text)-1]
		}
		if len(text) > 2 && strings.HasPrefix(text, "'") && strings.HasSuffix(text, "'") {
			typ, text = termExactBoundary, text[1:len(text)-1]
		} else if strings.HasPrefix(text, "'") {
			if inv {
				typ = termFuzzy
			} else {
				typ = termExact
			}
			text = text[1:]
		} else if strings.HasPrefix(text, "^") {
			if typ == termSuffix {
				typ = termEqual
			} else {
				typ = termPrefix
			}
			text = text[1:]
		}
		if len(text) == 0 {
			continue
		}
		if switchSet {
			p.sets = append(p.sets, set)
			set = termSet{}
		}
		runes := []rune(text)
		if normalize {
			runes = algo.NormalizeRunes(runes)
		}
		if inv || typ != termFuzzy {
			p.plain = false
		}
		set = append(set, term{typ: typ, inv: inv, text: runes, caseSensitive: caseSensitive, normalize: normalize})
		switchSet = true
	}
	if len(set) > 0 {
		p.sets = append(p.sets, set)
	}
	return p
}

// Empty reports whether the pattern has no terms.
func (p *Pattern) Empty() bool { return len(p.sets) == 0 }

// String returns the query without its surrounding spaces.
func (p *Pattern) String() string { return p.text }

// narrows reports whether every match of p is also a match of prev. If so, a
// search for p only needs to look at the matches of prev.
func (p *Pattern) narrows(prev *Pattern) bool {
	if prev == nil || !prev.plain || !p.plain {
		return false
	}
	// Each term of prev must be a prefix of the term at the same position in
	// p. A fuzzy match of a longer text implies a match of its prefix.
	if len(p.sets) < len(prev.sets) {
		return false
	}
	for i, s := range prev.sets {
		a, b := s[0], p.sets[i][0]
		if len(b.text) < len(a.text) || (a.caseSensitive && !b.caseSensitive) {
			return false
		}
		for j, r := range a.text {
			if b.text[j] != r {
				return false
			}
		}
	}
	return true
}
