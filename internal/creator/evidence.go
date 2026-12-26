package creator

import (
	"strings"
	"unicode"
)

// V4 requires a stronger anchor than the inclusion floor for secondary
// candidates. Tune these thresholds separately on the labeled query suites.
const DefaultV4EvidenceFloor = 0.48

// A shared subject can dominate a long Chinese query. Only challenge a
// single, borderline anchor. Count distinct supporting characters outside
// the exact leading phrases, without sending a second query to the provider.
func topicOnly(query string, matches []ScoredReference) bool {
	if len(matches) == 0 || matches[0].Similarity >= .60 ||
		(len(matches) > 1 && matches[1].Similarity >= .53) {
		return false
	}
	runes := []rune(query)
	significant := func(r rune) bool {
		return unicode.Is(unicode.Han, r) && !strings.ContainsRune("的是了着在有把被与和上", r)
	}
	han := 0
	for _, r := range runes {
		if unicode.Is(unicode.Han, r) {
			han++
		}
	}
	if han < 9 {
		return false
	}
	doc := matches[0].Reference
	subject := make(map[rune]bool)
	inSurface := false
	for i := 0; i < len(runes)/2; i++ {
		if !significant(runes[i]) || !significant(runes[i+1]) {
			continue
		}
		pair := string(runes[i : i+2])
		if strings.Contains(doc.Surface, pair) {
			inSurface = true
		} else if !strings.Contains(doc.Title, pair) {
			continue
		}
		subject[runes[i]], subject[runes[i+1]] = true, true
	}
	if !inSurface {
		return false
	}
	var first rune
	for _, r := range runes {
		if significant(r) && !subject[r] && (strings.ContainsRune(doc.Surface, r) || strings.ContainsRune(doc.Title, r)) {
			if first != 0 && r != first {
				return false
			}
			first = r
		}
	}
	// One corroborating character can suffice if a single bigram accounts
	// for the overlap and the semantic match is above the weak band.
	return first == 0 || len(subject) > 2 || matches[0].Similarity < .57
}

// Gate the query, not each candidate. Once there is a credible anchor the
// existing fusion may still retrieve secondary examples of the same device.
func credibleQuery(query string, matches []ScoredReference, minimum float64, combine bool) bool {
	var letters map[rune]bool
	var firstMatch string
	var firstHits int
	for i, match := range matches {
		if match.Similarity < minimum {
			continue
		}
		if match.Similarity >= 0.53 {
			return true
		}
		// A weak semantic match needs independent surface evidence. Count each
		// distinct letter once so a repeated character cannot dominate the query.
		text := strings.ToLower(match.Title + " " + match.Surface)
		if letters == nil {
			letters = map[rune]bool{}
			for _, r := range strings.ToLower(query) {
				if unicode.IsLetter(r) || unicode.IsDigit(r) {
					letters[r] = true
				}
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
		// A multi-topic query can have two independent anchors. Only use
		// the top pair, with distinct corroboration from both. Never let a
		// long tail of unrelated references collectively pass the gate.
		if !combine || len(letters) < 10 {
			continue
		}
		if i == 0 {
			firstMatch, firstHits = text, hits
		}
		if i == 1 && firstHits >= 2 && hits >= 2 && match.ID != matches[0].ID {
			shared := 0
			for r := range letters {
				if strings.ContainsRune(text, r) && strings.ContainsRune(firstMatch, r) {
					shared++
				}
			}
			if firstHits-shared >= 2 && hits-shared >= 2 && (firstHits+hits-shared)*2 >= len(letters) {
				return true
			}
		}
	}
	return false
}
