package creator

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"turtle-soup/internal/harness"
)

var errQuota = errors.New("创作助手今日次数已用完")
var errBusy = errors.New("创作任务正在运行，请稍后再试")
var errClosed = errors.New("创作任务已结束或过期")

type Run struct {
	ID         int64           `json:"id"`
	Skill      string          `json:"skill"`
	Status     string          `json:"status"`
	TraceID    string          `json:"traceId"`
	ErrorCode  string          `json:"errorCode,omitempty"`
	Events     []harness.Event `json:"events"`
	CreatedAt  time.Time       `json:"createdAt"`
	FinishedAt *time.Time      `json:"finishedAt,omitempty"`
}

type RunStore struct{ DB *pgxpool.Pool }

func (s RunStore) Start(ctx context.Context, owner int64, skill, traceID string) (int64, error) {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	// Use the same lock as older replicas. The count must see a fresh snapshot
	// after acquiring the lock, including reservations committed while we waited.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(2026120601)`); err != nil {
		return 0, err
	}
	var id int64
	var quota, busy bool
	err = tx.QueryRow(ctx, reserveRun, owner, skill, traceID).Scan(&id, &quota, &busy)
	if err != nil {
		return 0, err
	}
	if quota {
		return 0, errQuota
	}
	if busy {
		return 0, errBusy
	}
	return id, tx.Commit(ctx)
}

// Keep admission and bounded retention in one round trip. At midnight, the
// last minute can contain running tasks from the preceding billing day.
const reserveRun = `
WITH limits AS (
    SELECT date_trunc('day',statement_timestamp(),'Asia/Shanghai') AS today,
           statement_timestamp() - interval '1 minute' AS cutoff
), usage AS (
    SELECT count(*) FILTER (WHERE created_at >= today) >= 100 OR
           count(*) FILTER (WHERE created_at >= today AND owner_id=$1) >= 8 AS quota,
           count(*) FILTER (WHERE status='running' AND created_at > cutoff) >= 6 OR
           count(*) FILTER (WHERE status='running' AND created_at > cutoff AND owner_id=$1) > 0 AS busy
    FROM creator_runs CROSS JOIN limits
    WHERE created_at >= least(today, cutoff)
), reserved AS (
    INSERT INTO creator_runs(owner_id,skill,trace_id,status,created_at)
    SELECT $1,$2,$3,'running',statement_timestamp() FROM usage WHERE NOT (quota OR busy)
    RETURNING id
), expired AS (
    DELETE FROM creator_runs WHERE id IN (
        SELECT id FROM creator_runs WHERE created_at < statement_timestamp()-interval '30 days'
        AND EXISTS (SELECT FROM reserved) ORDER BY created_at, id LIMIT 100
    )
)
SELECT coalesce((SELECT id FROM reserved),0),quota,busy FROM usage`

func (s RunStore) Append(ctx context.Context, id int64, event harness.Event) error {
	raw, err := json.Marshal([]harness.Event{event})
	if err != nil {
		return err
	}
	tag, err := s.DB.Exec(ctx, `UPDATE creator_runs SET events=events || $2::jsonb
		WHERE id=$1 AND status='running' AND created_at > statement_timestamp()-interval '1 minute'`, id, string(raw))
	if err == nil && tag.RowsAffected() == 0 {
		return errClosed
	}
	return err
}

func (s RunStore) Finish(ctx context.Context, id int64, status, reason string) error {
	tag, err := s.DB.Exec(ctx, `UPDATE creator_runs SET status=$2,error_code=$3,finished_at=statement_timestamp()
		WHERE id=$1 AND status='running' AND created_at > statement_timestamp()-interval '1 minute'`, id, status, reason)
	if err == nil && tag.RowsAffected() == 0 {
		return errClosed
	}
	return err
}

func (s RunStore) Recent(ctx context.Context) ([]Run, error) {
	rows, err := s.DB.Query(ctx, `SELECT id,skill,status,trace_id,events,error_code,created_at,finished_at,
		status='running' AND created_at <= statement_timestamp()-interval '1 minute'
		FROM creator_runs WHERE created_at >= statement_timestamp()-interval '30 days' ORDER BY created_at DESC,id DESC LIMIT 50`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	runs := make([]Run, 0)
	for rows.Next() {
		var run Run
		var interrupted bool
		if err := rows.Scan(&run.ID, &run.Skill, &run.Status, &run.TraceID, &run.Events, &run.ErrorCode, &run.CreatedAt, &run.FinishedAt, &interrupted); err != nil {
			return nil, err
		}
		if interrupted {
			run.Status, run.ErrorCode = "failed", "interrupted"
		}
		runs = append(runs, run)
	}
	return runs, rows.Err()
}
