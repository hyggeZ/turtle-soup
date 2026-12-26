package creator

import "testing"

func TestTopicGuardChecksIndependentSupport(t *testing.T) {
	const query = "纸船沉入湖底导致水鸟飞走"
	weak := Reference{ID: 1, Title: "河里的纸船", Surface: "小孩看到纸船时突然笑了。"}
	for _, tc := range []struct {
		name, q, surface string
		first, second    float64
		block            bool
	}{
		{"only subject", query, weak.Surface, .56, .4, true},
		{"strong signal", query, weak.Surface, .60, .4, false},
		{"two semantic anchors", query, weak.Surface, .54, .53, false},
		{"short query", "纸船沉入湖底", weak.Surface, .55, 0, false},
		{"mixed short query", "paper boat 纸船沉入湖底", weak.Surface, .55, 0, false},
		{"title alone", query, "小孩突然笑了。", .55, 0, false},
		{"independent evidence", query, "小孩看见纸船下沉后飞奔。", .55, 0, false},
		{"single supporting character", query, "他把纸船放到湖里。", .57, 0, false},
		{"repeated supporting character", query, "他把纸船放到湖里，又去另一个湖玩。", .55, 0, true},
		{"three character phrase", "小纸船沉入湖底导致水鸟飞走", "他把小纸船放到湖里。", .57, 0, true},
		{"empty", "", weak.Surface, .55, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := weak
			doc.Surface = tc.surface
			matches := []ScoredReference{{Reference: doc, Similarity: tc.first}, {Reference: Reference{ID: 2}, Similarity: tc.second}}
			if topicOnly(tc.q, matches) != tc.block {
				t.Fatalf("unexpected topic check for %q", tc.q)
			}
		})
	}
	if topicOnly(query, nil) {
		t.Fatal("no candidate")
	}
}

func TestTopicGuardPreservesLiteralFallbackAndLegacy(t *testing.T) {
	const query = "纸船沉入湖底导致水鸟飞走"
	weak := Reference{ID: 1, Title: "河里的纸船", Surface: "小孩看到纸船时突然笑了。"}
	literal := Reference{ID: 2, Title: query}
	search := Search{
		Index: relevanceVector{{Reference: weak, Similarity: .55}}, Catalog: fixedReferences{weak},
		Embedding: relevanceEmbedding(true), MinSimilarity: DefaultV4Similarity, EvidenceFloor: DefaultV4EvidenceFloor,
	}
	check := func(want int64) {
		t.Helper()
		r, err := search.Find(t.Context(), query, true)
		if err != nil || r.Mode != "hybrid_index" || (want == 0 && len(r.References) != 0) || (want > 0 && (len(r.References) != 1 || r.References[0].ID != want)) {
			t.Fatalf("want %d got %+v err=%v", want, r, err)
		}
	}
	check(1)
	search.CheckTopic = true
	check(0)
	search.Catalog = fixedReferences{weak, literal}
	check(2)
}
