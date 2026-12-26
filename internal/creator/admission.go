package creator

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

const (
	maxPending = 256
	maxBatch   = 64
)

type admissionQueue struct {
	mu      sync.Mutex
	running bool
	pending []*reservation
}

type reservation struct {
	ctx          context.Context
	owner        int64
	skill, trace string
	claimed      atomic.Bool
	done         chan struct{}
	id           int64
	err          error
}

// Start coalesces only actual contention. Copies of a RunStore share a single
// short-lived drain, so requests waiting for the advisory lock use one session.
func (s RunStore) Start(ctx context.Context, owner int64, skill, trace string) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	r := &reservation{ctx: ctx, owner: owner, skill: skill, trace: trace, done: make(chan struct{})}
	q := s.queue
	q.mu.Lock()
	if len(q.pending) >= maxPending {
		q.mu.Unlock()
		return 0, errBusy
	}
	q.pending = append(q.pending, r)
	if !q.running {
		q.running = true
		go s.drain()
	}
	q.mu.Unlock()
	select {
	case <-r.done:
	case <-ctx.Done():
		// Cancellation wins until the transaction takes responsibility for this
		// request. After that the caller must receive any committed ID for Finish.
		if r.claimed.CompareAndSwap(false, true) {
			return 0, ctx.Err()
		}
		<-r.done
	}
	return r.id, r.err
}

func (s RunStore) drain() {
	q := s.queue
	for {
		q.mu.Lock()
		if len(q.pending) == 0 {
			q.running = false
			q.pending = nil
			q.mu.Unlock()
			return
		}
		n := min(len(q.pending), maxBatch)
		batch := q.pending[:n:n]
		q.pending = q.pending[n:]
		q.mu.Unlock()
		parent := context.Background()
		if len(batch) == 1 {
			parent = batch[0].ctx
		}
		ctx, cancel := context.WithTimeout(parent, 3*time.Second)
		err := s.reserve(ctx, batch)
		cancel()
		for _, r := range batch {
			if err != nil {
				r.id, r.err = 0, err
			}
			close(r.done)
		}
	}
}

// Lock and snapshot are separate statements under READ COMMITTED, including
// while old replicas continue to reserve one task per transaction.
func (s RunStore) reserve(ctx context.Context, batch []*reservation) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(2026120601)"); err != nil {
		return err
	}
	owners := make([]int64, 0, len(batch))
	skills, traces := make([]string, 0, len(batch)), make([]string, 0, len(batch))
	active := make([]*reservation, 0, len(batch))
	for _, r := range batch {
		if !r.claimed.CompareAndSwap(false, true) {
			continue
		}
		if err := r.ctx.Err(); err != nil {
			r.err = err
			continue
		}
		owners = append(owners, r.owner)
		skills = append(skills, r.skill)
		traces = append(traces, r.trace)
		active = append(active, r)
	}
	if len(active) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, reserveRuns, owners, skills, traces)
	if err != nil {
		return err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var quota bool
		if count >= len(active) {
			return errClosed
		}
		r := active[count]
		if err := rows.Scan(&r.id, &quota); err != nil {
			return err
		}
		if r.id == 0 {
			r.err = errBusy
			if quota {
				r.err = errQuota
			}
		}
		count++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if count != len(active) {
		return errClosed
	}
	return tx.Commit(ctx)
}

// Rank only the first eligible request of each author. One result per input,
// even if the author appears several times or wins the last slot of the day.
const reserveRuns = `
WITH bounds AS (
 SELECT date_trunc('day',statement_timestamp(),'Asia/Shanghai') AS today,
        statement_timestamp()-interval '1 minute' AS cutoff
), usage AS (
 SELECT owner_id, count(*) FILTER (WHERE created_at>=today) AS daily,
        count(*) FILTER (WHERE status='running' AND created_at>cutoff) AS running
 FROM creator_runs CROSS JOIN bounds WHERE created_at>=least(today,cutoff)
 GROUP BY owner_id
), room AS (
 SELECT 100-coalesce(sum(daily),0) AS daily_left, 6-coalesce(sum(running),0) AS slots FROM usage
), requests AS (
 SELECT i.*,coalesce(u.daily,0) AS daily,coalesce(u.running,0) AS running,
        row_number() OVER (PARTITION BY i.owner_id ORDER BY ord) AS turn
 FROM unnest($1::bigint[],$2::text[],$3::text[]) WITH ORDINALITY i(owner_id,skill,trace,ord)
 LEFT JOIN usage u USING(owner_id)
), ranked AS (
 SELECT *, count(*) FILTER (WHERE daily<8 AND running=0 AND turn=1) OVER (ORDER BY ord) AS position
 FROM requests CROSS JOIN room
), reserved AS (
 INSERT INTO creator_runs(owner_id,skill,trace_id,status,created_at)
 SELECT owner_id,skill,trace,'running',statement_timestamp() FROM ranked
 WHERE daily<8 AND running=0 AND turn=1 AND position<=least(daily_left,slots)
 ORDER BY ord RETURNING id,owner_id
), expired AS (
 DELETE FROM creator_runs WHERE id IN (
   SELECT id FROM creator_runs WHERE created_at<statement_timestamp()-interval '30 days'
   AND EXISTS(SELECT FROM reserved) ORDER BY created_at,id LIMIT 100
 )
)
SELECT coalesce(r.id,0), q.daily>=8 OR q.daily_left<=0 OR (q.position>q.daily_left AND q.daily_left<=q.slots)
FROM ranked q LEFT JOIN reserved r ON q.owner_id=r.owner_id AND q.turn=1 ORDER BY q.ord`
