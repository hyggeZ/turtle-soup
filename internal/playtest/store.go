package playtest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrNotFound = errors.New("试玩任务不存在")
var ErrConflict = errors.New("任务状态已变更，请刷新")
var ErrLimit = errors.New("当前试玩任务较多或今日额度已用完")

type Job struct {
	ID         int64      `json:"id"`
	Title      string     `json:"title"`
	Status     string     `json:"status"`
	Checkpoint Checkpoint `json:"checkpoint"`
	ErrorCode  string     `json:"errorCode,omitempty"`
	Resumes    int        `json:"resumes"`
	CreatedAt  time.Time  `json:"createdAt"`
	UpdatedAt  time.Time  `json:"updatedAt"`
}

type Summary struct {
	ID        int64     `json:"id"`
	Status    string    `json:"status"`
	Steps     int       `json:"steps"`
	Resumes   int       `json:"resumes"`
	ErrorCode string    `json:"errorCode,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type Claim struct {
	ID         int64
	Fence      int64
	Attempts   int
	Draft      Draft
	Checkpoint Checkpoint
}

type Store struct{ DB *pgxpool.Pool }

const jobColumns = "id,title,status,checkpoint,error_code,resumes,created_at,updated_at"

func scanJob(row pgx.Row) (Job, error) {
	var job Job
	err := row.Scan(&job.ID, &job.Title, &job.Status, &job.Checkpoint, &job.ErrorCode, &job.Resumes, &job.CreatedAt, &job.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return job, err
}

func (s Store) Create(ctx context.Context, owner int64, key string, draft Draft) (Job, error) {
	raw, err := json.Marshal(draft)
	if err != nil {
		return Job{}, err
	}
	sum := sha256.Sum256(raw)
	fingerprint := hex.EncodeToString(sum[:])
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return Job{}, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(2026120701)`); err != nil {
		return Job{}, err
	}
	var oldFingerprint string
	err = tx.QueryRow(ctx, `SELECT fingerprint FROM creator_playtests WHERE owner_id=$1 AND request_key=$2`, owner, key).Scan(&oldFingerprint)
	if err == nil {
		if oldFingerprint != fingerprint {
			return Job{}, ErrConflict
		}
		return scanJob(tx.QueryRow(ctx, `SELECT `+jobColumns+` FROM creator_playtests WHERE owner_id=$1 AND request_key=$2`, owner, key))
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Job{}, err
	}
	var total, personal, active int
	err = tx.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE owner_id=$1),
		count(*) FILTER (WHERE status IN ('queued','running'))
		FROM creator_playtests WHERE created_at>=date_trunc('day',now(),'Asia/Shanghai')
		OR status IN ('queued','running')`, owner).Scan(&total, &personal, &active)
	if err != nil {
		return Job{}, err
	}
	if total >= 36 || personal >= 4 || active >= 8 {
		return Job{}, ErrLimit
	}
	job, err := scanJob(tx.QueryRow(ctx, `INSERT INTO creator_playtests(owner_id,request_key,fingerprint,title,draft,status)
		VALUES($1,$2,$3,$4,$5,'queued') RETURNING `+jobColumns, owner, key, fingerprint, draft.Title, raw))
	if err != nil {
		return Job{}, err
	}
	return job, tx.Commit(ctx)
}

func (s Store) Get(ctx context.Context, owner, id int64) (Job, error) {
	return scanJob(s.DB.QueryRow(ctx, `SELECT `+jobColumns+` FROM creator_playtests
		WHERE owner_id=$1 AND id=$2 AND created_at>=now()-interval '7 days'`, owner, id))
}

func (s Store) List(ctx context.Context, owner int64) ([]Job, error) {
	rows, err := s.DB.Query(ctx, `SELECT id,title,status,'{}'::jsonb,error_code,resumes,created_at,updated_at
		FROM creator_playtests WHERE owner_id=$1 AND created_at>=now()-interval '7 days' ORDER BY id DESC LIMIT 20`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]Job, 0)
	for rows.Next() {
		job, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, job)
	}
	return items, rows.Err()
}

func (s Store) Recent(ctx context.Context) ([]Summary, error) {
	rows, err := s.DB.Query(ctx, `SELECT id,status,jsonb_array_length(COALESCE(checkpoint->'events','[]'::jsonb)),resumes,
		error_code,created_at,updated_at FROM creator_playtests WHERE created_at>=now()-interval '7 days' ORDER BY id DESC LIMIT 50`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]Summary, 0)
	for rows.Next() {
		var a Summary
		if err := rows.Scan(&a.ID, &a.Status, &a.Steps, &a.Resumes, &a.ErrorCode, &a.CreatedAt, &a.UpdatedAt); err != nil {
			return nil, err
		}
		items = append(items, a)
	}
	return items, rows.Err()
}

func (s Store) Action(ctx context.Context, owner, id int64, action string) (Job, error) {
	var clause string
	switch action {
	case "cancel":
		clause = "status='canceled', draft='{}', checkpoint=checkpoint - 'plan' - 'answers' - 'restore' - 'review' - 'reviewError'"
	case "resume":
		clause = "status='queued', attempts=0, resumes=resumes+1, error_code=''"
	case "accept":
		clause = "status='completed'"
	default:
		return Job{}, ErrConflict
	}
	job, err := scanJob(s.DB.QueryRow(ctx, `UPDATE creator_playtests SET `+clause+`, updated_at=now(), lease_until=NULL,fence=fence+1
		WHERE owner_id=$1 AND id=$2 AND created_at>=now()-interval '7 days' AND (
		($3='cancel' AND status IN ('queued','running','failed','review'))
		OR ($3='resume' AND status='failed' AND resumes<2)
		OR ($3='accept' AND status='review')) RETURNING `+jobColumns, owner, id, action))
	if errors.Is(err, ErrNotFound) {
		if _, getErr := s.Get(ctx, owner, id); getErr != nil {
			return Job{}, getErr
		}
		return Job{}, ErrConflict
	}
	return job, err
}

func (s Store) Claim(ctx context.Context) (Claim, error) {
	if _, err := s.DB.Exec(ctx, `UPDATE creator_playtests SET status='failed',error_code='interrupted',lease_until=NULL,updated_at=now()
		WHERE status='running' AND lease_until<=now() AND attempts>=3`); err != nil {
		return Claim{}, err
	}
	var claim Claim
	err := s.DB.QueryRow(ctx, `WITH next AS (
		SELECT id FROM creator_playtests WHERE created_at>now()-interval '7 days' AND (
		(status='queued' AND (lease_until IS NULL OR lease_until<=now())) OR (status='running' AND lease_until<=now()))
		ORDER BY updated_at,id FOR UPDATE SKIP LOCKED LIMIT 1)
		UPDATE creator_playtests j SET status='running', lease_until=now()+interval '40 seconds',
		attempts=attempts+1, fence=fence+1,updated_at=now() FROM next WHERE j.id=next.id
		RETURNING j.id,j.fence,j.attempts,j.draft,j.checkpoint`).Scan(&claim.ID, &claim.Fence, &claim.Attempts, &claim.Draft, &claim.Checkpoint)
	return claim, err
}

func (s Store) Advance(ctx context.Context, claim Claim, saved Checkpoint, complete bool) (bool, error) {
	status := "queued"
	if complete {
		status = "review"
	}
	raw, err := json.Marshal(saved)
	if err != nil {
		return false, err
	}
	tag, err := s.DB.Exec(ctx, `UPDATE creator_playtests SET status=$3,checkpoint=$4,attempts=0,lease_until=NULL,updated_at=now(),
		error_code='',draft=CASE WHEN $3='review' THEN '{}'::jsonb ELSE draft END
		WHERE id=$1 AND fence=$2 AND status='running'`, claim.ID, claim.Fence, status, raw)
	return tag.RowsAffected() == 1, err
}

func (s Store) Fail(ctx context.Context, claim Claim, code string, retry bool) error {
	status := "failed"
	if retry && claim.Attempts < 3 {
		status = "queued"
	}
	_, err := s.DB.Exec(ctx, `UPDATE creator_playtests SET status=$3,error_code=$4,updated_at=now(),
		lease_until=CASE WHEN $3='queued' THEN now()+interval '3 seconds' ELSE NULL END
		WHERE id=$1 AND fence=$2 AND status='running'`, claim.ID, claim.Fence, status, code)
	return err
}
