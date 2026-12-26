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

type RunStore struct {
	DB    *pgxpool.Pool
	queue *admissionQueue
}

func NewRunStore(db *pgxpool.Pool) RunStore {
	return RunStore{DB: db, queue: &admissionQueue{}}
}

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
