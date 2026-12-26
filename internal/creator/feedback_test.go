package creator

import (
	"context"
	"errors"
	"strings"
	"testing"

	"turtle-soup/internal/harness"
)

func TestCitationReceiptConsentAndRevocation(t *testing.T) {
	s := replicas(t)
	ctx := t.Context()
	db := s[0].DB
	run, err := s[0].Start(ctx, 1, "reference", "trace")
	if err != nil {
		t.Fatal(err)
	}
	if err = s[0].Finish(ctx, run, "completed", ""); err != nil {
		t.Fatal(err)
	}
	ref := Reference{Title: "钟声", Surface: "午夜准时响起钟声"}
	if err = db.QueryRow(ctx, `INSERT INTO soups(author_id,title,surface,answer,genre,difficulty,horror)
		VALUES(2,$1,$2,'作者私有内容','本格',3,0) RETURNING id`, ref.Title, ref.Surface).Scan(&ref.ID); err != nil {
		t.Fatal(err)
	}
	const query = "午夜钟声"
	ids, err := s[0].RecordCitations(ctx, run, query, []Reference{ref})
	if err != nil || len(ids) != 1 || ids[0] != ref.ID {
		t.Fatalf("receipts: %v %v", ids, err)
	}
	assertRow := func(revision int, query, label string) {
		t.Helper()
		var rev int
		var q, l string
		if err := db.QueryRow(ctx, "SELECT revision,coalesce(query_text,''),coalesce(label,'') FROM creator_reference_feedback").Scan(&rev, &q, &l); err != nil || rev != revision || q != query || l != label {
			t.Fatalf("bad receipt: rev=%d q=%q label=%q err=%v", rev, q, l, err)
		}
	}
	assertRow(0, "", "")
	v := Vote{RunID: run, SoupID: ref.ID, Label: "helpful", Query: query}
	if err = s[1].SaveVote(ctx, 2, v); !errors.Is(err, errClosed) {
		t.Fatal("another account could vote")
	}
	v.Query = "替换为其他词条"
	if err = s[1].SaveVote(ctx, 1, v); !errors.Is(err, errClosed) {
		t.Fatal("modified query accepted")
	}
	v.Query = query
	results := make(chan error, 12)
	for i := range 12 {
		go func() { results <- s[i%2].SaveVote(ctx, 1, v) }()
	}
	for range 12 {
		if err = <-results; err != nil {
			t.Fatal(err)
		}
	}
	assertRow(1, query, "helpful")
	v.Label = "irrelevant"
	if err = s[1].SaveVote(ctx, 1, v); err != nil {
		t.Fatal(err)
	}
	assertRow(2, query, "irrelevant")
	if _, err = db.Exec(ctx, "UPDATE soups SET version=version+1 WHERE id=$1", ref.ID); err != nil {
		t.Fatal(err)
	}
	if err = s[1].SaveVote(ctx, 1, v); !errors.Is(err, errClosed) {
		t.Fatal("old vote used against new version")
	}
	v.Label = ""
	if err = s[1].SaveVote(ctx, 2, v); err != nil {
		t.Fatal(err)
	}
	assertRow(2, query, "irrelevant")
	if err = s[1].SaveVote(ctx, 1, v); err != nil {
		t.Fatal(err)
	}
	assertRow(3, "", "")
}

func TestReferenceSkillCannotRewriteAuthorQuery(t *testing.T) {
	m := fixtureModel(func(msg []harness.Message, _ []harness.Definition) (harness.Reply, error) {
		if len(msg) == 2 {
			return requested("s", "search_public", `{"query":"private rewrite"}`), nil
		}
		if !strings.Contains(msg[3].Content, "钟声") {
			t.Fatal("lost author query")
		}
		return harness.Reply{Message: harness.Message{Content: `{"advice":"比较钟声","referenceIds":[3]}`}}, nil
	})
	emb := blockingEmbedding(func(_ context.Context, inputs []string) ([][]float64, error) {
		if len(inputs) != 1 || inputs[0] != "钟声" {
			t.Error("unexpected external query")
		}
		return [][]float64{{1}}, nil
	})
	ref := Reference{ID: 3, Title: "午夜钟声"}
	svc := Service{Model: m, Search: Search{Catalog: fixtureCatalog{ref}, Embedding: emb, Index: relevanceVector{{Reference: ref, Similarity: 0.9}}}}
	out, err := svc.Run(t.Context(), Input{Skill: "reference", PublicQuery: "钟声", Task: "查找"}, func(harness.Event) {})
	if err != nil || out.SearchMode != "hybrid_index" || len(out.References) != 1 {
		t.Fatalf("%v %v", out, err)
	}
}
