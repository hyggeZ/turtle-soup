package creator

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"turtle-soup/internal/harness"
	"turtle-soup/internal/testfixture"
)

func replicas(t *testing.T) [2]RunStore {
	t.Helper()
	db := testfixture.Postgres(t)
	peer, err := pgxpool.NewWithConfig(t.Context(), db.Config())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(peer.Close)
	if _, err := db.Exec(t.Context(), `INSERT INTO users(username,password_hash)
		SELECT 'author_'||n,'unused' FROM generate_series(1,40) n`); err != nil {
		t.Fatal(err)
	}
	return [2]RunStore{NewRunStore(db), NewRunStore(peer)}
}

// Each pool has its own sessions. All requests start behind the same barrier,
// and winners keep their slots until every contender has returned.
func compete(t *testing.T, stores [2]RunStore, owner func(int) int64, want int, rejection error) []int64 {
	t.Helper()
	const contenders = 32
	type outcome struct {
		id  int64
		err error
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	start := make(chan struct{})
	results := make(chan outcome, contenders)
	for i := range contenders {
		go func() {
			<-start
			id, err := stores[i%2].Start(ctx, owner(i), "compose", "fixture")
			results <- outcome{id, err}
		}()
	}
	begin := time.Now()
	close(start)
	var winners []int64
	for range contenders {
		r := <-results
		if r.err == nil && r.id > 0 {
			winners = append(winners, r.id)
		} else if !errors.Is(r.err, rejection) {
			t.Errorf("unexpected admission: id=%d err=%v", r.id, r.err)
		}
	}
	t.Logf("two pools: %d contenders, %d accepted, %d rejected in %v", contenders, len(winners), contenders-len(winners), time.Since(begin))
	if len(winners) != want {
		t.Fatalf("got %d reservations; want %d", len(winners), want)
	}
	return winners
}

func TestRunStoreDistributedAdmission(t *testing.T) {
	s := replicas(t)
	ctx := t.Context()
	one := func(int) int64 { return 1 }
	many := func(i int) int64 { return int64(i + 1) }
	winner := compete(t, s, one, 1, errBusy)[0]
	if err := s[1].Finish(ctx, winner, "completed", ""); err != nil {
		t.Fatal(err)
	}
	if err := s[0].Finish(ctx, winner, "failed", "stale"); !errors.Is(err, errClosed) {
		t.Fatalf("terminal task reopened: %v", err)
	}
	ids := compete(t, s, many, 6, errBusy)
	for _, id := range ids {
		if err := s[0].Finish(ctx, id, "completed", ""); err != nil {
			t.Fatal(err)
		}
	}
	db := s[0].DB
	if _, err := db.Exec(ctx, `INSERT INTO creator_runs(owner_id,skill,status)
		SELECT 40,'compose','completed' FROM generate_series(1,8)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s[1].Start(ctx, 40, "compose", ""); !errors.Is(err, errQuota) {
		t.Fatalf("personal cap: %v", err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO creator_runs(owner_id,skill,status)
		SELECT 1+n%32,'review','completed' FROM generate_series(1,84) n`); err != nil {
		t.Fatal(err)
	}
	compete(t, s, many, 1, errQuota)
	var total int
	if err := db.QueryRow(ctx, "SELECT count(*) FROM creator_runs").Scan(&total); err != nil || total != 100 {
		t.Fatalf("daily cap: total=%d, %v", total, err)
	}
}

func TestRunStoreExpiryRetentionAndOffsets(t *testing.T) {
	s := replicas(t)
	ctx := t.Context()
	db := s[0].DB
	if _, err := db.Exec(ctx, `INSERT INTO creator_runs(owner_id,skill,status,created_at)
		SELECT 1,'compose','completed',now()-interval '31 days' FROM generate_series(1,105)`); err != nil {
		t.Fatal(err)
	}
	var abandoned int64
	if err := db.QueryRow(ctx, `INSERT INTO creator_runs(owner_id,skill,status,created_at)
		VALUES(1,'compose','running',now()-interval '61 seconds') RETURNING id`).Scan(&abandoned); err != nil {
		t.Fatal(err)
	}
	id, err := s[1].Start(ctx, 1, "review", "trace")
	if err != nil {
		t.Fatal(err)
	}
	var old int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM creator_runs WHERE created_at<now()-interval '30 days'`).Scan(&old); err != nil || old != 5 {
		t.Fatalf("retention: %d %v", old, err)
	}
	offset := int64(0)
	event := harness.Event{Kind: "model", StartMS: &offset, MS: 5, Status: "ok"}
	if err := s[0].Append(ctx, abandoned, event); !errors.Is(err, errClosed) {
		t.Fatalf("late append: %v", err)
	}
	if err := s[0].Finish(ctx, abandoned, "completed", ""); !errors.Is(err, errClosed) {
		t.Fatalf("late finish: %v", err)
	}
	if err := s[0].Append(ctx, id, event); err != nil {
		t.Fatal(err)
	}
	if err := s[1].Finish(ctx, id, "completed", ""); err != nil {
		t.Fatal(err)
	}
	runs, err := s[0].Recent(ctx)
	if err != nil || len(runs) != 2 || runs[1].ErrorCode != "interrupted" || runs[1].Status != "failed" || len(runs[1].Events) != 0 ||
		runs[0].Status != "completed" || len(runs[0].Events) != 1 || runs[0].Events[0].StartMS == nil || *runs[0].Events[0].StartMS != 0 {
		t.Fatalf("unexpected trace: %+v %v", runs, err)
	}
}

func TestCanceledAdmissionReleasesConnection(t *testing.T) {
	s := replicas(t)
	tx, err := s[0].DB.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	if _, err := tx.Exec(t.Context(), "SELECT pg_advisory_xact_lock(2026120601)"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	if _, err = s[1].Start(ctx, 1, "compose", ""); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("canceled admission: %v", err)
	}
	if err = tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err = s[1].Start(t.Context(), 1, "compose", ""); err != nil {
		t.Fatalf("lost quota or lock: %v", err)
	}
}
