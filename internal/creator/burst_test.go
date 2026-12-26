package creator

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"
)

func TestAdmissionBurst(t *testing.T) {
	s := replicas(t)
	const clients = 256
	if _, err := s[0].DB.Exec(t.Context(), "INSERT INTO users(username,password_hash) SELECT 'extra_'||i,'x' FROM generate_series(41,256) i"); err != nil {
		t.Fatal(err)
	}
	for round := 0; round <= 5; round++ {
		if _, err := s[0].DB.Exec(t.Context(), "DELETE FROM creator_runs"); err != nil {
			t.Fatal(err)
		}
		acquisitions := func() int64 { return s[0].DB.Stat().AcquireCount() + s[1].DB.Stat().AcquireCount() }
		before := acquisitions()
		type result struct {
			err     error
			elapsed time.Duration
		}
		results := make(chan result, clients)
		trigger := make(chan struct{})
		var begin time.Time
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		for i := range clients {
			go func() {
				<-trigger
				_, err := s[i%2].Start(ctx, int64(i+1), "review", "burst")
				results <- result{err, time.Since(begin)}
			}()
		}
		begin = time.Now()
		close(trigger)
		times := make([]time.Duration, 0, clients)
		accepted := 0
		for range clients {
			r := <-results
			times = append(times, r.elapsed)
			if r.err == nil {
				accepted++
			} else if r.err != errBusy {
				t.Error(r.err)
			}
		}
		cancel()
		if accepted != 6 {
			t.Fatalf("accepted %d", accepted)
		}
		sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
		t.Logf("burst=%d accepted=%d acquired=%d p95us=%d totalus=%d", round, accepted, acquisitions()-before, times[243].Microseconds(), times[255].Microseconds())
	}
}

func TestAdmissionQueueBoundAndCancellation(t *testing.T) {
	s := replicas(t)
	db := s[1].DB
	tx, err := s[0].DB.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	if _, err := tx.Exec(t.Context(), "SELECT pg_advisory_xact_lock(2026120601)"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	results := make(chan error, maxPending+1)
	submit := func(ctx context.Context) { _, err := s[1].Start(ctx, 1, "review", "queued"); results <- err }
	go submit(ctx)
	until := time.Now().Add(2 * time.Second)
	waitFor := func(ready func() bool) {
		for !ready() {
			if time.Now().After(until) {
				t.Fatal("queue not ready")
			}
			time.Sleep(time.Millisecond)
		}
	}
	waitFor(func() bool { return db.Stat().AcquiredConns() == 1 })
	for range maxPending {
		go submit(ctx)
	}
	q := s[1].queue
	waitFor(func() bool { q.mu.Lock(); defer q.mu.Unlock(); return len(q.pending) == maxPending })
	if _, err := s[1].Start(t.Context(), 2, "review", "full"); err != errBusy {
		t.Fatalf("overload %v", err)
	}
	if n := db.Stat().AcquiredConns(); n != 1 {
		t.Fatalf("blocked sessions %d", n)
	}
	cancel()
	for range maxPending + 1 {
		if !errors.Is(<-results, context.Canceled) {
			t.Fatal("unexpected reservation")
		}
	}
	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitFor(func() bool { q.mu.Lock(); defer q.mu.Unlock(); return !q.running })
	if _, err := s[1].Start(t.Context(), 2, "review", "recovered"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(t.Context(), "SELECT count(*) FROM creator_runs WHERE owner_id=1").Scan(&n); err != nil || n != 0 {
		t.Fatalf("canceled quota %d %v", n, err)
	}
}

func TestAdmissionBatchMapping(t *testing.T) {
	s := replicas(t)[0]
	ctx := t.Context()
	canceled, stop := context.WithCancel(ctx)
	stop()
	items := []*reservation{{ctx: canceled, owner: 1}, {ctx: ctx, owner: 1, trace: "first"}, {ctx: ctx, owner: 1, trace: "duplicate"}, {ctx: ctx, owner: 2, trace: "last"}}
	if err := s.reserve(ctx, items); err != nil {
		t.Fatal(err)
	}
	if items[0].err != context.Canceled || items[2].err != errBusy || items[2].id != 0 {
		t.Fatal("unexpected rejection mapping")
	}
	for _, i := range []int{1, 3} {
		var owner int64
		var trace string
		if err := s.DB.QueryRow(ctx, "SELECT owner_id,trace_id FROM creator_runs WHERE id=$1", items[i].id).Scan(&owner, &trace); err != nil || trace != items[i].trace || owner != items[i].owner {
			t.Fatalf("mapped owner=%d trace=%s err=%v", owner, trace, err)
		}
	}
}
