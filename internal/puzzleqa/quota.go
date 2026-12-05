package puzzleqa

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const globalDailyLimit = 60
const accountDailyLimit = 8

var errDailyQuota = errors.New("今日审题额度已用完")

// chargeDaily 先占全站额度，再占个人额度，任一失败则一起回滚。
// 账号 0 是共享额度行。各实例用相同加锁顺序，占满也不会继续调用模型。
func chargeDaily(ctx context.Context, db *pgxpool.Pool, user int64) error {
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := chargeDailyTx(ctx, tx, user); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func chargeDailyTx(ctx context.Context, tx pgx.Tx, user int64) error {
	const take = `INSERT INTO ai_qa_daily_usage(usage_day,user_id,calls)
		VALUES(CURRENT_DATE,$1,1)
		ON CONFLICT(usage_day,user_id) DO UPDATE SET calls=ai_qa_daily_usage.calls+1
		WHERE ai_qa_daily_usage.calls < $2`
	global, err := tx.Exec(ctx, take, int64(0), globalDailyLimit)
	if err != nil {
		return err
	}
	if global.RowsAffected() != 1 {
		return errDailyQuota
	}
	account, err := tx.Exec(ctx, take, user, accountDailyLimit)
	if err != nil {
		return err
	}
	if account.RowsAffected() != 1 {
		return errDailyQuota
	}
	return nil
}
