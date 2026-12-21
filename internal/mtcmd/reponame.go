package mtcmd

import (
	"path/filepath"
	"strings"
	"unicode"
)

// repoShortName abbreviates a repo's base name for a PR tag: the uppercase
// first letter of each word ("referral_assistant" -> "RA"). Words split on
// any rune that isn't a letter or digit, and at camelCase boundaries
// ("myRepo" -> "MR", "HTTPServer" -> "HS"). A one-word name is returned
// whole, since a single letter is hard to recognize.
func repoShortName(base string) string {
	words := splitWords(base)
	if len(words) < 2 {
		return base
	}
	var b strings.Builder
	for _, w := range words {
		b.WriteRune(unicode.ToUpper([]rune(w)[0]))
	}
	return b.String()
}

// splitWords breaks s into words on non letter/digit runes and camelCase
// boundaries, dropping empty words.
func splitWords(s string) []string {
	rs := []rune(s)
	var words []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			words = append(words, string(cur))
			cur = nil
		}
	}
	for i, r := range rs {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			flush()
			continue
		}
		if unicode.IsUpper(r) && len(cur) > 0 {
			prev := rs[i-1]
			nextLower := i+1 < len(rs) && unicode.IsLower(rs[i+1])
			if unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && nextLower) {
				flush()
			}
		}
		cur = append(cur, r)
	}
	flush()
	return words
}

// repoShortNames maps each repo path to its short name. Repos whose short
// names collide fall back to their full base names, so two tags in one line
// never read the same for different repos.
func repoShortNames(repoPaths []string) map[string]string {
	short := make(map[string]string, len(repoPaths))
	owners := map[string]map[string]bool{}
	for _, p := range repoPaths {
		s := repoShortName(filepath.Base(p))
		short[p] = s
		if owners[s] == nil {
			owners[s] = map[string]bool{}
		}
		owners[s][p] = true
	}
	for p, s := range short {
		if len(owners[s]) > 1 {
			short[p] = filepath.Base(p)
		}
	}
	return short
}
