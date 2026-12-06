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
	// Reserve quota atomically across application instances.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(2026120601)`); err != nil {
		return 0, err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM creator_runs WHERE created_at < now()-interval '30 days'`); err != nil {
		return 0, err
	}
	var total, personal int
	err = tx.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE owner_id=$1)
		FROM creator_runs WHERE created_at >= date_trunc('day',now(),'Asia/Shanghai')`, owner).Scan(&total, &personal)
	if err != nil {
		return 0, err
	}
	if total >= 100 || personal >= 8 {
		return 0, errQuota
	}
	err = tx.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE owner_id=$1)
		FROM creator_runs WHERE status='running' AND created_at>=now()-interval '1 minute'`, owner).Scan(&total, &personal)
	if err != nil {
		return 0, err
	}
	if total >= 6 || personal != 0 {
		return 0, errBusy
	}
	var id int64
	err = tx.QueryRow(ctx, `INSERT INTO creator_runs(owner_id,skill,status,trace_id) VALUES($1,$2,'running',$3) RETURNING id`,
		owner, skill, traceID).Scan(&id)
	if err != nil {
		return 0, err
	}
	return id, tx.Commit(ctx)
}

func (s RunStore) Append(ctx context.Context, id int64, event harness.Event) error {
	raw, err := json.Marshal([]harness.Event{event})
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(ctx, `UPDATE creator_runs SET events=events || $2::jsonb WHERE id=$1 AND status='running'`, id, string(raw))
	return err
}

func (s RunStore) Finish(ctx context.Context, id int64, status, reason string) error {
	_, err := s.DB.Exec(ctx, `UPDATE creator_runs SET status=$2,error_code=$3,finished_at=now() WHERE id=$1 AND status='running'`, id, status, reason)
	return err
}

func (s RunStore) Recent(ctx context.Context) ([]Run, error) {
	rows, err := s.DB.Query(ctx, `SELECT id,skill,status,trace_id,events,error_code,created_at,finished_at
		FROM creator_runs WHERE created_at >= now()-interval '30 days' ORDER BY created_at DESC,id DESC LIMIT 50`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	runs := make([]Run, 0)
	for rows.Next() {
		var run Run
		if err := rows.Scan(&run.ID, &run.Skill, &run.Status, &run.TraceID, &run.Events, &run.ErrorCode, &run.CreatedAt, &run.FinishedAt); err != nil {
			return nil, err
		}
		if run.Status == "running" && time.Since(run.CreatedAt) > time.Minute {
			run.Status, run.ErrorCode = "failed", "interrupted"
		}
		runs = append(runs, run)
	}
	return runs, rows.Err()
}
