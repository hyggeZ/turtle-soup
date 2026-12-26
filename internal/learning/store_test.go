package learning

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"turtle-soup/internal/testfixture"
)

func TestConsentAndLifecycle(t *testing.T) {
	db := testfixture.Postgres(t)
	ctx := t.Context()
	s := Store{DB: db}
	if _, err := db.Exec(ctx, `
 INSERT INTO users(username,password_hash) SELECT 'lab_'||i,'x' FROM generate_series(1,8)i;
 INSERT INTO soups(author_id,title,surface,answer,genre,difficulty,horror)
 SELECT 2, CASE WHEN i%2=0 THEN '雨夜里的第'||i||'号来信' ELSE '消失的时钟' END,'过了午夜','私人汤底','本格',3,0 FROM generate_series(1,200)i;
 INSERT INTO creator_runs(owner_id,skill,status) SELECT i%5+1,'reference','completed' FROM generate_series(1,200)i;
 INSERT INTO creator_reference_feedback(run_id,soup_id,version,query_hash,query_text,label,revision,consent)
 SELECT id,id,version,'x','雨夜里的第'||id||'号来信',CASE WHEN id%2=0 THEN 'helpful' ELSE 'irrelevant' END,1,id<>200 FROM soups;
 INSERT INTO learning_reviews(run_id,soup_id,revision,reviewer_id,approved)
 SELECT id,id,1,7,true FROM soups WHERE id<199`); err != nil {
		t.Fatal(err)
	}
	dashboard := func() Dashboard {
		d, err := s.Dashboard(ctx, 7)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	d := dashboard()
	raw, _ := json.Marshal(d)
	if len(d.Queue) != 1 || d.Approved != 198 || d.Pending != 1 || strings.Contains(string(raw), "私人汤底") {
		t.Fatalf("bad queue %s", raw)
	}
	act := Action{Name: "approve", Run: 199, Soup: 199, Revision: 1}
	for _, bad := range []Action{{Name: "approve", Run: 200, Soup: 200, Revision: 1}, {Name: "approve", Run: 199, Soup: 199, Revision: 2}} {
		if err := s.Apply(ctx, 7, bad); !errors.Is(err, ErrConflict) {
			t.Fatalf("unauthorized or stale %v", err)
		}
	}
	if err := s.Apply(ctx, 5, act); !errors.Is(err, ErrConflict) {
		t.Fatalf("self review %v", err)
	}
	if err := s.Apply(ctx, 7, act); err != nil {
		t.Fatal(err)
	}
	if err := s.Apply(ctx, 8, act); err != ErrConflict {
		t.Fatalf("duplicate review %v", err)
	}
	d = dashboard()
	if !d.Report.Ready || d.Candidate == 0 || d.Active != 0 || len(d.Queue) != 0 {
		t.Fatalf("bad proposal %+v", d)
	}
	t.Logf("train=%d validation=%d kept=%d/%d wrong=%d/%d", d.Report.Train, d.Report.Validation, d.Report.Kept, d.Report.Positive, d.Report.FalsePositive, d.Report.Negative)
	if _, ok := s.Live(ctx); ok {
		t.Fatal("unpublished model live")
	}
	if err := s.Apply(ctx, 7, Action{Name: "rebuild"}); err != nil || dashboard().Candidate != d.Candidate {
		t.Fatal("candidate not idempotent", err)
	}
	publish := Action{Name: "publish", Candidate: d.Candidate, Epoch: d.Epoch}
	ch := make(chan error, 2)
	for _, admin := range []int64{7, 8} {
		go func() { ch <- s.Apply(ctx, admin, publish) }()
	}
	a, b := <-ch, <-ch
	if !(a == nil && b == ErrConflict || b == nil && a == ErrConflict) {
		t.Fatalf("publish race %v %v", a, b)
	}
	w, ok := s.Live(ctx)
	if !ok || w != d.Report.Weights {
		t.Fatal("missing model")
	}
	if err := s.Apply(ctx, 7, Action{Name: "rollback", Epoch: d.Epoch}); err != ErrConflict {
		t.Fatalf("stale rollback %v", err)
	}
	if err := s.Apply(ctx, 7, Action{Name: "rollback", Epoch: dashboard().Epoch}); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Live(ctx); ok {
		t.Fatal("rollback ignored")
	}
	publish.Epoch = dashboard().Epoch
	if err := s.Apply(ctx, 7, publish); err != nil {
		t.Fatal(err)
	}
	score := func(ctx context.Context, in []PublicPair) ([]float64, error) {
		if len(in) != 199 {
			t.Fatal("unexpected consent count", len(in))
		}
		result := make([]float64, len(in))
		for i, p := range in {
			if p.Query == p.Title {
				result[i] = .8
			}
		}
		return result, nil
	}
	stats, err := s.Shadow(ctx, score, .5)
	if err != nil || stats.Positive != 99 || stats.Negative != 100 || stats.Kept != 99 || stats.FalsePositive != 0 {
		t.Fatal(stats, err)
	}
	if d := dashboard(); d.Shadow == nil || *d.Shadow != stats || d.Active != publish.Candidate {
		t.Fatal("shadow affected published release")
	}
	var ghost int64
	if err := db.QueryRow(ctx, "SELECT id FROM learning_candidates WHERE algorithm=$1", ShadowAlgorithm).Scan(&ghost); err != nil {
		t.Fatal(err)
	}
	if err := s.Apply(ctx, 7, Action{Name: "publish", Candidate: ghost, Epoch: dashboard().Epoch}); err != ErrConflict {
		t.Fatal("shadow can be published", err)
	}
	if _, err := s.Shadow(ctx, func(ctx context.Context, in []PublicPair) ([]float64, error) {
		if _, err := db.Exec(ctx, "UPDATE creator_reference_feedback SET consent=false,revision=revision+1 WHERE run_id=198"); err != nil {
			t.Fatal(err)
		}
		return score(ctx, in)
	}, .5); err != ErrConflict {
		t.Fatal("withdrawn sample counted", err)
	}
	if dashboard().Shadow != nil {
		t.Fatal("stale shadow visible")
	}
	// Restore only the synthetic test fixture before testing other invalidations.
	if _, err := db.Exec(ctx, "UPDATE creator_reference_feedback SET consent=true,revision=1 WHERE run_id=198"); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		"UPDATE soups SET hidden_at=now(),hidden_by=7 WHERE id=2",
		"UPDATE soups SET hidden_at=NULL,hidden_by=NULL WHERE id=2; UPDATE soups SET version=version+1 WHERE id=2",
		"UPDATE soups SET version=version-1 WHERE id=2; UPDATE creator_runs SET created_at=now()-interval '31 days' WHERE id=1",
		"UPDATE creator_runs SET created_at=now() WHERE id=1; UPDATE creator_reference_feedback SET consent=false,label=NULL,query_text=NULL,revision=2 WHERE run_id=199",
	} {
		if _, err := db.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
		if _, ok := s.Live(ctx); ok || dashboard().Active != 0 {
			t.Fatal("stale model served", sql)
		}
	}
	if err := s.Apply(ctx, 7, Action{Name: "publish", Epoch: dashboard().Epoch, Candidate: d.Candidate}); err != ErrConflict {
		t.Fatalf("stale publication %v", err)
	}
}
