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
		if got := credibleQuery(tc.query, match(tc.title, tc.score), 0.45, false); got != tc.want {
			t.Errorf("%+v got %v", tc, got)
		}
	}
}

func TestWeakSecondaryDoesNotAuthorizeQuery(t *testing.T) {
	matches := []ScoredReference{
		{Reference: Reference{Title: "车站的慢钟"}, Similarity: .4917},
		{Reference: Reference{Title: "红色的站名", Surface: "列车员提醒乘客将手表拨快两小时"}, Similarity: .4587},
	}
	if credibleQuery("地铁末班车延长了两小时", matches, DefaultV4EvidenceFloor, true) {
		t.Fatal("weak secondary approved unrelated query")
	}
	if !credibleQuery("单光源产生两个反向移动的投影", []ScoredReference{{Reference: Reference{Title: "移动的两个投影"}, Similarity: .4825}}, DefaultV4EvidenceFloor, true) {
		t.Fatal("lost supported match")
	}
}

func TestJointEvidenceRequiresIndependentMatches(t *testing.T) {
	q := "图书馆日期或明信片邮戳"
	rows := []ScoredReference{
		{Reference: Reference{ID: 1, Title: "图书馆"}, Similarity: .50},
		{Reference: Reference{ID: 2, Title: "明信片"}, Similarity: .49},
	}
	if credibleQuery(q, rows, .48, false) || !credibleQuery(q, rows, .48, true) {
		t.Fatal("independent pair")
	}
	rows[1].Title = "图书馆日"
	if credibleQuery(q, rows, .48, true) {
		t.Fatal("overlapping match counted twice")
	}
	rows[1].Title = "明信片"
	rows[1].Similarity = .46
	if credibleQuery(q, rows, .48, true) {
		t.Fatal("subthreshold secondary")
	}
}
