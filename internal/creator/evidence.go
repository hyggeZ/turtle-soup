package creator

import (
	"strings"
	"unicode"
)

// Gate the query, not each candidate. Once there is a credible anchor the
// existing fusion may still retrieve secondary examples of the same device.
func credibleQuery(query string, matches []ScoredReference, minimum float64) bool {
	for _, match := range matches {
		if match.Similarity < minimum {
			continue
		}
		if match.Similarity >= 0.53 {
			return true
		}
		// A weak semantic match needs independent surface evidence. Count each
		// distinct letter once so a repeated character cannot dominate the query.
		text := strings.ToLower(match.Title + " " + match.Surface)
		letters := map[rune]bool{}
		for _, r := range strings.ToLower(query) {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				letters[r] = true
			}
		}
		hits := 0
		for r := range letters {
			if strings.ContainsRune(text, r) {
				hits++
			}
		}
		if hits >= 2 && hits*5 >= len(letters)*2 {
			return true
		}
	}
	return false
}
