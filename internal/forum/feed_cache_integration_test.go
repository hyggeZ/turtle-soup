package forum_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"

	"turtle-soup/internal/account"
	"turtle-soup/internal/admin"
	"turtle-soup/internal/forum"
	"turtle-soup/internal/telemetry"
)

func TestEnablePublicFeedWaitsForExistingWrite(t *testing.T) {
	f := newCommentFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	version := func() string {
		t.Helper()
		var value string
		if err := f.db.QueryRow(ctx, `SELECT generation::text FROM public_feed_version WHERE singleton`).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	before := version()
	tx, err := f.db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	if _, err := tx.Exec(ctx, `INSERT INTO soups(author_id,title,surface,answer,genre,difficulty,horror)
		VALUES($1,'先写入的题','测试激活的旧写入','测试使用的汤底','本格',2,0)`, f.users[commentAuthor]); err != nil {
		t.Fatal(err)
	}
	var during string
	if err := tx.QueryRow(ctx, `SELECT generation::text FROM public_feed_version WHERE singleton`).Scan(&during); err != nil {
		t.Fatal(err)
	}
	if before != during {
		t.Fatal("首次启用前的写入不应修改缓存版本")
	}

	// 开关只操作 PostgreSQL，不需要连接实际的 Redis。
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379"})
	t.Cleanup(func() { _ = client.Close() })
	store := forum.NewStore(f.db)
	done := make(chan error, 1)
	go func() { done <- store.EnablePublicFeedCache(ctx, client) }()
	for {
		var waiting bool
		if err := f.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_locks
			WHERE relation='soups'::regclass AND mode='ShareLock' AND NOT granted)`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("缓存激活没有等待写入提交：%v", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if after := version(); after == before {
		t.Fatal("激活应分配新的缓存版本")
	}
}

func TestPublicFeedRedisCoherence(t *testing.T) {
	rawAddr := os.Getenv("TEST_REDIS_ADDR")
	if rawAddr == "" {
		t.Skip("需要本机隔离 Redis 的 TEST_REDIS_ADDR")
	}
	addr, err := netip.ParseAddrPort(rawAddr)
	if err != nil || !addr.Addr().IsLoopback() || addr.Port() == 0 {
		t.Fatal("TEST_REDIS_ADDR 必须为数字环回地址和有效端口")
	}
	f := newCommentFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	client := redis.NewClient(&redis.Options{
		Addr: rawAddr, MaxRetries: -1, ReadTimeout: time.Second,
		WriteTimeout: time.Second, ContextTimeoutEnabled: true,
	})
	t.Cleanup(func() { _ = client.Close() })
	if err := client.Ping(ctx).Err(); err != nil {
		t.Fatal(err)
	}
	monitor, err := telemetry.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = monitor.Close() })
	if _, err := f.db.Exec(ctx, `UPDATE users SET role='admin' WHERE id=$1`, f.users[commentReader]); err != nil {
		t.Fatal(err)
	}

	store := forum.NewStore(f.db)
	enable := func(cache redis.UniversalClient) {
		t.Helper()
		if err := store.EnablePublicFeedCache(ctx, cache); err != nil {
			t.Fatal(err)
		}
	}
	enable(client)
	f.router = gin.New()
	f.router.Use(monitor.Middleware())
	auth := account.NewHandler(account.NewPGStore(f.db), false)
	forum.NewHandler(store, auth).Register(f.router)
	admin.NewHandler(f.db, auth, monitor).Register(f.router)

	call := func(status int, method, path string, who int, body any) *httptest.ResponseRecorder {
		t.Helper()
		res := f.call(method, path, who, body)
		if res.Code != status {
			t.Fatalf("%s %s 返回 %d，预期 %d：%s", method, path, res.Code, status, res.Body.String())
		}
		return res
	}
	feed := func(path string, who int, wantPhase string) []forum.Soup {
		t.Helper()
		res := call(http.StatusOK, http.MethodGet, path, who, nil)
		var rows []forum.Soup
		if err := json.Unmarshal(res.Body.Bytes(), &rows); err != nil || rows == nil {
			t.Fatalf("题目列表无效：%s", res.Body.String())
		}
		phase := ""
		for _, span := range monitor.Snapshot().Recent[0].Spans {
			if strings.HasPrefix(span.Name, "cache.feed.") {
				phase = span.Name
			}
		}
		if phase != wantPhase {
			t.Fatalf("缓存阶段为 %q，预期 %q", phase, wantPhase)
		}
		return rows
	}
	key := func() string {
		t.Helper()
		var generation string
		if err := f.db.QueryRow(ctx, `SELECT generation::text FROM public_feed_version WHERE singleton`).Scan(&generation); err != nil {
			t.Fatal(err)
		}
		return "turtle:public-feed:v1:" + generation
	}
	const list = "/api/soups"
	const hit = "cache.feed.hit"
	const miss = "cache.feed.miss"
	const fallback = "cache.feed.fallback"
	empty := feed(list, -1, miss)
	if len(empty) != 0 {
		t.Fatalf("初始首屏应为空：%v", empty)
	}
	draft := map[string]any{
		"title": "缓存测试题目", "surface": "这是用来测试缓存的汤面", "answer": "这里是不得共享的汤底", "genre": "本格", "difficulty": 2, "horror": 0,
	}
	res := call(http.StatusCreated, http.MethodPost, list, commentAuthor, draft)
	var item forum.Soup
	if err := json.Unmarshal(res.Body.Bytes(), &item); err != nil || item.ID < 1 {
		t.Fatalf("发布题目结果无效：%s", res.Body.String())
	}
	path := fmt.Sprintf("%s/%d", list, item.ID)
	rows := feed(list, -1, miss)
	if len(rows) != 1 || rows[0].ID != item.ID || rows[0].Answer != "" {
		t.Fatalf("缓存首屏内容无效：%v", rows)
	}
	_ = feed(list, -1, hit)
	draft["title"], draft["version"] = "修改后的缓存题目", 1
	call(http.StatusOK, http.MethodPatch, path, commentAuthor, draft)
	if rows := feed(list, -1, miss); len(rows) != 1 || rows[0].Title != draft["title"] {
		t.Fatalf("编辑后首屏仍旧：%v", rows)
	}

	for _, op := range []string{"like", "bookmark"} {
		call(http.StatusNoContent, http.MethodPut, path+"/"+op, commentPlayer, nil)
	}
	call(http.StatusCreated, http.MethodPost, path+"/comments", commentPlayer, map[string]any{"body": "测试缓存评论", "spoiler": false})
	rows = feed(list, -1, miss)
	if len(rows) != 1 || rows[0].Likes != 1 || rows[0].Bookmarks != 1 || rows[0].Comments != 1 || rows[0].Liked || rows[0].Bookmarked {
		t.Fatalf("互动计数或匿名项无效：%v", rows)
	}
	rows = feed(list, commentPlayer, "")
	if len(rows) != 1 || !rows[0].Liked || !rows[0].Bookmarked {
		t.Fatalf("登录列表未保留互动状态：%v", rows)
	}
	_ = feed(list+"?genre=本格", -1, "")
	oldKey := key()
	old, err := client.Get(ctx, oldKey).Bytes()
	if err != nil || strings.Contains(string(old), draft["answer"].(string)) {
		t.Fatalf("缓存数据携带汤底或无法读回：%v", err)
	}

	adminPath := fmt.Sprintf("/api/admin/soups/%d", item.ID)
	closed := redis.NewClient(&redis.Options{Addr: rawAddr})
	_ = closed.Close()
	enable(closed)
	call(http.StatusOK, http.MethodPatch, adminPath, commentReader, map[string]bool{"hidden": true})
	if rows := feed(list, -1, fallback); len(rows) != 0 {
		t.Fatalf("Redis 无法使用时出现隐藏题：%v", rows)
	}
	enable(client)
	// 模拟隐藏已提交后，其他进程仍把此前读取的公开列表回填到旧键。
	if err := client.Set(ctx, oldKey, old, time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	if rows := feed(list, -1, miss); len(rows) != 0 {
		t.Fatalf("回填的旧缓存复活了隐藏题：%v", rows)
	}
	call(http.StatusOK, http.MethodPatch, adminPath, commentReader, map[string]bool{"hidden": false})
	if rows := feed(list, -1, miss); len(rows) != 1 {
		t.Fatalf("恢复后首屏未更新：%v", rows)
	}
	if err := client.Set(ctx, key(), `[{"id":1,"answer":"破损快照的私有数据"}]`, time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	if rows := feed(list, -1, fallback); len(rows) != 1 || rows[0].Answer != "" {
		t.Fatalf("破损缓存未回源修复：%v", rows)
	}
	call(http.StatusNoContent, http.MethodDelete, path, commentAuthor, nil)
	if rows := feed(list, -1, miss); len(rows) != 0 {
		t.Fatalf("删除后首屏未更新：%v", rows)
	}
}
