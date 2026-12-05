package puzzleqa

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"turtle-soup/migrations"
)

func TestReviewDailyQuotaWithPostgres(t *testing.T) {
	ctx, db := qaTestDB(t)
	_, err := db.Exec(ctx, `INSERT INTO ai_qa_daily_usage(usage_day,user_id,calls) VALUES
		(CURRENT_DATE,0,$1),(CURRENT_DATE,1,$2),(CURRENT_DATE-1,0,$3)`, globalDailyLimit-1, accountDailyLimit, globalDailyLimit)
	if err != nil {
		t.Fatal(err)
	}
	if err := chargeDaily(ctx, db, 1); !errors.Is(err, errDailyQuota) {
		t.Fatalf("账号超额结果错误: %v", err)
	}

	// 两个操作争最后一个全站名额；个人额度不足的上一次事务必须已经回滚。
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, user := range []int64{2, 3} {
		go func() {
			<-start
			results <- chargeDaily(ctx, db, user)
		}()
	}
	close(start)
	pass := 0
	for range 2 {
		err := <-results
		if err == nil {
			pass++
		} else if !errors.Is(err, errDailyQuota) {
			t.Fatal(err)
		}
	}
	var global, individual int
	err = db.QueryRow(ctx, `SELECT
		(SELECT calls FROM ai_qa_daily_usage WHERE usage_day=CURRENT_DATE AND user_id=0),
		(SELECT sum(calls) FROM ai_qa_daily_usage WHERE usage_day=CURRENT_DATE AND user_id>0)`).
		Scan(&global, &individual)
	if err != nil || pass != 1 || global != globalDailyLimit || individual != accountDailyLimit+1 {
		t.Fatalf("并发占额或回滚错误: pass=%d global=%d individual=%d err=%v", pass, global, individual, err)
	}
}

func qaTestDB(t *testing.T) (context.Context, *pgxpool.Pool) {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("需要隔离 PostgreSQL 的 TEST_DATABASE_URL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := pgxpool.NewWithConfig(ctx, config.Copy())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	schema := fmt.Sprintf("qa_quota_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		clean, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if _, err := admin.Exec(clean, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	config.ConnConfig.RuntimeParams["search_path"] = schema
	db, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := migrations.Apply(ctx, db); err != nil {
		t.Fatal(err)
	}
	return ctx, db
}
