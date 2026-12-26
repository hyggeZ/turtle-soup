// Package learning only sees public query/title/surface pairs. Decisions are
// per candidate, never a replacement for the retrieval or authorization gates.
package learning

import (
	"math"
	"strings"
	"unicode"
)

const Algorithm = "public-overlap-v1"

type Weights [6]float64
type Features [6]float64

func normalize(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

func overlap(q, s string, n int) float64 {
	runes := []rune(q)
	seen := map[string]bool{}
	hits := 0
	for i := 0; i+n <= len(runes); i++ {
		token := string(runes[i : i+n])
		if !seen[token] && strings.Contains(s, token) {
			hits++
		}
		seen[token] = true
	}
	return float64(hits) / float64(max(1, len(seen)))
}

func Extract(query, title, surface string) Features {
	q, t, s := normalize(query), normalize(title), normalize(surface)
	text := t + " " + s
	exact := 0.
	if q != "" && strings.Contains(text, q) {
		exact = 1
	}
	return Features{1, overlap(q, text, 1), overlap(q, text, 2), overlap(q, text, 3), overlap(q, t, 1), exact}
}

func (w Weights) Score(x Features) float64 {
	z := 0.
	for i, v := range x {
		z += v * w[i]
	}
	return 1 / (1 + math.Exp(-z))
}

func (w Weights) Keep(query, title, surface string) bool {
	return w.Score(Extract(query, title, surface)) >= 0.5
}

type pair struct {
	x Features
	y bool
}

// Class-balanced logistic loss, bounded epochs and a fixed prior. Refit from
// scratch on each snapshot so revoked samples cannot survive in a warm start.
func fit(train []pair) Weights {
	w := Weights{0, 1, 1, 0, 0, 0}
	counts := [2]int{}
	for _, p := range train {
		if p.y {
			counts[1]++
		} else {
			counts[0]++
		}
	}
	for range 160 {
		var gradient Weights
		for _, p := range train {
			label := 0
			if p.y {
				label = 1
			}
			delta := (w.Score(p.x) - float64(label)) / float64(2*counts[label])
			for j, v := range p.x {
				gradient[j] += delta * v
			}
		}
		for j, g := range gradient {
			if j > 0 {
				g += 0.005 * w[j]
			}
			w[j] -= 0.8 * g
		}
	}
	return w
}
