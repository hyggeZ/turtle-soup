package puzzleqa

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	"github.com/jackc/pgx/v5"
)

const maxJobAttempts = 3

type JobClaim struct {
	ID        int64
	Attempt   int
	Draft     Draft
	CreatedAt time.Time
}

// Due 包含尚未投递的任务，也包含投递后无人领取或执行租约已失效的任务。
func (j *Jobs) Due(ctx context.Context, limit int) ([]int64, error) {
	rows, err := j.db.Query(ctx, `SELECT id FROM qa_jobs
		WHERE run_before>NOW() AND run_at<=NOW() AND publish_at<=NOW() AND attempt<$1
		AND (status='queued' OR (status='running' AND lease_until<=NOW()))
		ORDER BY publish_at,id LIMIT $2`, maxJobAttempts, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// MarkPublished 只推迟下一次补投。消费者仍需从数据库成功领取后才能执行。
func (j *Jobs) MarkPublished(ctx context.Context, id int64) error {
	_, err := j.db.Exec(ctx, `UPDATE qa_jobs SET publish_at=NOW()+INTERVAL '10 seconds'
		WHERE id=$1 AND run_at<=NOW() AND publish_at<=NOW() AND status IN ('queued','running')`, id)
	return err
}

// Claim 通过更新时的行锁授予执行权。递增的 attempt 负责拒绝旧尝试回写。
func (j *Jobs) Claim(ctx context.Context, id int64) (JobClaim, bool, error) {
	tx, err := j.db.Begin(ctx)
	if err != nil {
		return JobClaim{}, false, err
	}
	defer tx.Rollback(ctx)
	claim := JobClaim{ID: id}
	var owner int64
	var raw []byte
	err = tx.QueryRow(ctx, `UPDATE qa_jobs SET status='running', attempt=attempt+1, lease_until=NOW()+INTERVAL '25 seconds'
		WHERE id=$1 AND run_before>NOW() AND run_at<=NOW() AND attempt<$2
		AND (status='queued' OR (status='running' AND lease_until<=NOW()))
		RETURNING owner_id,draft,attempt,created_at`, id, maxJobAttempts).Scan(&owner, &raw, &claim.Attempt, &claim.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return JobClaim{}, false, nil
	}
	if err != nil {
		return JobClaim{}, false, err
	}
	if err := json.Unmarshal(raw, &claim.Draft); err != nil {
		return JobClaim{}, false, err
	}
	if claim.Attempt > 1 {
		ok, err := chargeRetry(ctx, tx, owner, id)
		if err != nil {
			return JobClaim{}, false, err
		}
		if !ok {
			return JobClaim{}, false, tx.Commit(ctx)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return JobClaim{}, false, err
	}
	return claim, true, nil
}

// 首次执行的额度已与提交同事务预留。每次再次调用模型都占用相同的日额度。
func chargeRetry(ctx context.Context, tx pgx.Tx, owner, id int64) (bool, error) {
	savepoint, err := tx.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer savepoint.Rollback(ctx)
	if err := chargeDailyTx(ctx, savepoint, owner); err != nil {
		if !errors.Is(err, errDailyQuota) {
			return false, err
		}
		if err := savepoint.Rollback(ctx); err != nil {
			return false, err
		}
		_, err = tx.Exec(ctx, `UPDATE qa_jobs SET status='failed',error_code='quota',draft=NULL,lease_until=NULL WHERE id=$1`, id)
		return false, err
	}
	return true, savepoint.Commit(ctx)
}

// Finish 只有在租约仍有效且尝试编号对应时才会落库。成功或终态均清除草稿。
func (j *Jobs) Finish(ctx context.Context, claim JobClaim, report Report, reviewErr error) (bool, error) {
	if reviewErr == nil {
		reviewErr = report.normalize()
	}
	if reviewErr == nil {
		data, err := json.Marshal(report)
		if err != nil {
			return false, err
		}
		rows, err := j.db.Exec(ctx, `UPDATE qa_jobs SET status='succeeded',report=$3,draft=NULL,lease_until=NULL`+ownedAttempt,
			claim.ID, claim.Attempt, data)
		return rows.RowsAffected() == 1, err
	}
	if !errors.Is(reviewErr, errInvalidReport) && claim.Attempt < maxJobAttempts {
		delay := 2 * claim.Attempt
		rows, err := j.db.Exec(ctx, `UPDATE qa_jobs SET status='queued',lease_until=NULL,
			run_at=NOW()+make_interval(secs=>$3::int),publish_at=NOW()+make_interval(secs=>$3::int)`+ownedAttempt,
			claim.ID, claim.Attempt, delay)
		return rows.RowsAffected() == 1, err
	}
	code := "unavailable"
	if errors.Is(reviewErr, errInvalidReport) {
		code = "invalid"
	}
	rows, err := j.db.Exec(ctx, `UPDATE qa_jobs SET status='failed',error_code=$3,draft=NULL,lease_until=NULL`+ownedAttempt,
		claim.ID, claim.Attempt, code)
	return rows.RowsAffected() == 1, err
}

const ownedAttempt = ` WHERE id=$1 AND attempt=$2 AND status='running' AND lease_until>NOW() AND run_before>NOW()`

// Cleanup 回收已经失去执行资格的草稿，并删除留存期结束的报告。
func (j *Jobs) Cleanup(ctx context.Context) error {
	_, err := j.db.Exec(ctx, `UPDATE qa_jobs SET status='failed',error_code=CASE WHEN run_before<=NOW() THEN 'expired' ELSE 'unavailable' END,
		draft=NULL,lease_until=NULL WHERE status IN ('queued','running')
		AND (run_before<=NOW() OR (status='running' AND attempt>=$1 AND lease_until<=NOW()))`, maxJobAttempts)
	if err != nil {
		return err
	}
	_, err = j.db.Exec(ctx, `DELETE FROM qa_jobs WHERE expires_at<=NOW()`)
	return err
}

// StartCleanup 独立于消息代理运行，关闭异步功能后仍能清理历史草稿和报告。
func (j *Jobs) StartCleanup(parent context.Context) func() {
	ctx, stop := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for ctx.Err() == nil {
			clean, cancel := context.WithTimeout(ctx, 2*time.Second)
			err := j.Cleanup(clean)
			cancel()
			if err != nil && ctx.Err() == nil {
				log.Print("清理过期审题任务失败")
			}
			select {
			case <-ticker.C:
			case <-ctx.Done():
				return
			}
		}
	}()
	return func() {
		stop()
		<-done
	}
}
