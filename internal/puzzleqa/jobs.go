package puzzleqa

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const maxQueuedJobs = 24

var errJobConflict = errors.New("该操作已经用于不同的草稿")
var errQueueFull = errors.New("待检查的草稿过多，请稍后再试")
var errJobNotFound = errors.New("检查任务不存在")

// Jobs 将草稿、处理状态和待投递记录放在同一个 PostgreSQL 行内。
type Jobs struct{ db *pgxpool.Pool }

func NewJobs(db *pgxpool.Pool) *Jobs { return &Jobs{db: db} }

type Job struct {
	ID     int64   `json:"id"`
	Status string  `json:"status"`
	Report *Report `json:"report,omitempty"`
	Error  string  `json:"error,omitempty"`
}

// Enqueue 只给第一次提交扣额度。重复操作读取既有任务，内容变化则报冲突。
func (j *Jobs) Enqueue(ctx context.Context, owner int64, key string, draft Draft, allow func() bool) (Job, error) {
	body, err := json.Marshal(draft)
	if err != nil {
		return Job{}, err
	}
	hash := sha256.Sum256(body)
	tx, err := j.db.Begin(ctx)
	if err != nil {
		return Job{}, err
	}
	defer tx.Rollback(ctx)
	var job Job
	err = tx.QueryRow(ctx, `INSERT INTO qa_jobs(owner_id,operation_id,draft_hash,draft)
		VALUES($1,$2,$3,$4) ON CONFLICT(owner_id,operation_id) DO NOTHING RETURNING id,status`,
		owner, key, hash[:], body).Scan(&job.ID, &job.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return replayJob(ctx, tx, owner, key, hash)
	}
	if err != nil {
		return Job{}, err
	}
	if allow != nil && !allow() {
		return Job{}, errQueueFull
	}
	if err := chargeDailyTx(ctx, tx, owner); err != nil {
		return Job{}, err
	}
	// 全站额度行使新提交串行通过此检查，计数包含当前事务自己的记录。
	var queued int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM qa_jobs WHERE status IN ('queued','running') AND run_before > NOW()`).Scan(&queued); err != nil {
		return Job{}, err
	}
	if queued > maxQueuedJobs {
		return Job{}, errQueueFull
	}
	return job, tx.Commit(ctx)
}

const jobView = `id,
	CASE WHEN status IN ('queued','running') AND run_before <= NOW() THEN 'failed' ELSE status END,
	report,
	CASE WHEN status IN ('queued','running') AND run_before <= NOW() THEN 'expired' ELSE error_code END,
	draft_hash`

func replayJob(ctx context.Context, tx pgx.Tx, owner int64, key string, hash [32]byte) (Job, error) {
	job, prior, err := scanJob(tx.QueryRow(ctx, `SELECT `+jobView+` FROM qa_jobs WHERE owner_id=$1 AND operation_id=$2 AND expires_at>NOW()`, owner, key))
	if err != nil {
		return Job{}, err
	}
	if !bytes.Equal(hash[:], prior) {
		return Job{}, errJobConflict
	}
	return job, nil
}

func (j *Jobs) Get(ctx context.Context, owner, id int64) (Job, error) {
	job, _, err := scanJob(j.db.QueryRow(ctx, `SELECT `+jobView+` FROM qa_jobs WHERE owner_id=$1 AND id=$2 AND expires_at>NOW()`, owner, id))
	return job, err
}

func scanJob(row pgx.Row) (Job, []byte, error) {
	var job Job
	var raw, hash []byte
	var code string
	if err := row.Scan(&job.ID, &job.Status, &raw, &code, &hash); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Job{}, nil, errJobNotFound
		}
		return Job{}, nil, err
	}
	if len(raw) != 0 {
		job.Report = new(Report)
		if err := json.Unmarshal(raw, job.Report); err != nil {
			return Job{}, nil, err
		}
	}
	switch code {
	case "quota":
		job.Error = "今日审题次数已达上限，请明天再试"
	case "expired":
		job.Error = "检查任务已过期，请重新提交"
	case "invalid":
		job.Error = "审题结果不符合格式，请重试"
	case "unavailable":
		job.Error = "审题服务暂不可用，请稍后再试"
	}
	return job, hash, nil
}
