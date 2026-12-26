package creator

import "testing"

func TestEvidenceNeedsSemanticOrCorroboratedMatch(t *testing.T) {
	match := func(title string, score float64) []ScoredReference {
		return []ScoredReference{{Reference: Reference{ID: 1, Title: title}, Similarity: score}}
	}
	for _, tc := range []struct {
		query, title string
		score        float64
		want         bool
	}{
		{"纸纸纸纸纸张无关", "纸船", 0.50, false},
		{"雨夜停电", "雨夜的灯", 0.45, true},
		{"雨夜停电", "雨夜停电", 0.44, false},
		{"雨夜停电", "突然的黑暗", 0.53, true},
		{"雨夜停电", "雨伞", 0.52, false},
		{"A 雨 雨", "a雨", 0.49, true},
	} {
		if got := credibleQuery(tc.query, match(tc.title, tc.score), 0.45); got != tc.want {
			t.Errorf("%+v got %v", tc, got)
		}
	}
}
