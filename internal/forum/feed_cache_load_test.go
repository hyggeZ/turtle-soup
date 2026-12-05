package forum_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"turtle-soup/internal/account"
	"turtle-soup/internal/forum"
	"turtle-soup/internal/telemetry"
)

// TestPublicFeedRedisLoad 对照同一真实 HTTP 首屏的索引查询与 Redis 热命中。
func TestPublicFeedRedisLoad(t *testing.T) {
	if os.Getenv("PUBLIC_FEED_HTTP_LOAD") != "1" {
		t.Skip("设置 PUBLIC_FEED_HTTP_LOAD=1 运行隔离压测")
	}
	raw := os.Getenv("TEST_REDIS_ADDR")
	addr, err := netip.ParseAddrPort(raw)
	if err != nil || !addr.Addr().IsLoopback() || addr.Port() == 0 {
		t.Fatal("TEST_REDIS_ADDR 必须为数字环回地址和有效端口")
	}
	config, err := pgxpool.ParseConfig(os.Getenv("TEST_DATABASE_URL"))
	if err != nil || config == nil {
		t.Fatal("需要隔离 PostgreSQL 的 TEST_DATABASE_URL")
	}
	ip, err := netip.ParseAddr(config.ConnConfig.Host)
	if err != nil || !ip.IsLoopback() || len(config.ConnConfig.Fallbacks) != 0 {
		t.Fatal("TEST_DATABASE_URL 必须连接单个本地数字环回 PostgreSQL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	f := newCommentFixture(t)
	seedFeedLoad(t, ctx, f.db, f.users[commentAuthor])

	redisClient := redis.NewClient(&redis.Options{
		Addr: raw, MaxRetries: -1, DialTimeout: 25 * time.Millisecond,
		ReadTimeout: 25 * time.Millisecond, WriteTimeout: 25 * time.Millisecond,
		PoolTimeout: 25 * time.Millisecond, ContextTimeoutEnabled: true,
	})
	t.Cleanup(func() { _ = redisClient.Close() })
	if err := redisClient.Ping(ctx).Err(); err != nil {
		t.Fatal(err)
	}
	monitor, err := telemetry.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = monitor.Close() })
	tracer := &feedLoadTracer{Store: monitor}
	config = f.db.Config()
	config.ConnConfig.Tracer = tracer
	config.MaxConns = 16
	db, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)

	router := gin.New()
	router.Use(monitor.Middleware())
	plain, cached := forum.NewStore(db), forum.NewStore(db)
	if err := cached.EnablePublicFeedCache(ctx, redisClient); err != nil {
		t.Fatal(err)
	}
	auth := account.NewHandler(account.NewPGStore(db), false)
	forum.NewHandler(plain, auth).Register(router)
	cacheRouter := gin.New()
	cacheRouter.Use(monitor.Middleware())
	forum.NewHandler(cached, auth).Register(cacheRouter)
	baseServer, cacheServer := httptest.NewServer(router), httptest.NewServer(cacheRouter)
	t.Cleanup(baseServer.Close)
	t.Cleanup(cacheServer.Close)
	base, cache := baseServer.URL+"/api/soups", cacheServer.URL+"/api/soups"
	client := &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 32}}
	t.Cleanup(client.CloseIdleConnections)
	checkFeedLoadResponses(t, client, base, cache)
	t.Logf("FEED_LOAD_ENV {\"go\":%q,\"host\":%q,\"cpu\":%d,\"soups\":500,\"options\":\"each of 20 has 128 likes, 128 bookmarks and 128 comments\",\"rounds\":3,\"requestsPerBatch\":300}", runtime.Version(), runtime.GOOS, runtime.NumCPU())
	for _, workers := range []int{1, 4, 16} {
		for round := 1; round <= 3; round++ {
			modes := []string{"postgres", "redis"}
			if round%2 == 0 {
				slices.Reverse(modes)
			}
			for _, mode := range modes {
				target := base
				if mode == "redis" {
					target = cache
				}
				batchFeedLoad(t, ctx, client, target, workers, workers*5)
				lists, versions := tracer.lists.Load(), tracer.versions.Load()
				last := batchFeedLoad(t, ctx, client, target, workers, 300)
				last.ListQueries, last.VersionQueries = tracer.lists.Load()-lists, tracer.versions.Load()-versions
				last.Mode, last.Workers, last.Round = mode, workers, round
				data, err := json.Marshal(last)
				if err != nil {
					t.Fatal(err)
				}
				t.Log("FEED_LOAD_RESULT " + string(data))
			}
		}
	}
}

func seedFeedLoad(t *testing.T, ctx context.Context, db *pgxpool.Pool, author int64) {
	t.Helper()
	steps := []struct {
		query string
		args  []any
	}{
		{`INSERT INTO users(username,password_hash) SELECT 'load_voter_'||n,'test' FROM generate_series(1,128) n`, nil},
		{`INSERT INTO soups(author_id,title,surface,answer,genre,difficulty,horror,created_at)
			SELECT $1,'负载题目 '||n,repeat('样例汤面内容',30),'仅用于压测的汤底','本格',2,0,NOW()-n*INTERVAL '1 minute'
			FROM generate_series(1,500) n`, []any{author}},
		{`INSERT INTO soup_likes(user_id,soup_id) SELECT u.id,s.id FROM users u CROSS JOIN
			(SELECT id FROM soups ORDER BY created_at DESC,id DESC LIMIT 20) s WHERE u.username LIKE 'load_voter_%'`, nil},
		{`INSERT INTO soup_bookmarks(user_id,soup_id) SELECT user_id,soup_id FROM soup_likes`, nil},
		{`INSERT INTO comments(soup_id,author_id,body) SELECT soup_id,user_id,'用来测量公开计数的评论' FROM soup_likes`, nil},
	}
	for _, step := range steps {
		if _, err := db.Exec(ctx, step.query, step.args...); err != nil {
			t.Fatal(err)
		}
	}
}

func checkFeedLoadResponses(t *testing.T, client *http.Client, base, cache string) {
	t.Helper()
	read := func(target string) string {
		res, err := client.Get(target)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, err := io.ReadAll(res.Body)
		var items []forum.Soup
		if err != nil || res.StatusCode != http.StatusOK || json.Unmarshal(raw, &items) != nil || len(items) != 20 {
			t.Fatalf("压测首屏无效：HTTP %d err=%v", res.StatusCode, err)
		}
		return string(raw)
	}
	if plain := read(base); plain != read(cache) || plain != read(cache) {
		t.Fatal("两组配置的题目数据不同")
	}
}

type feedLoadTracer struct {
	*telemetry.Store
	lists    atomic.Int64
	versions atomic.Int64
}

func (p *feedLoadTracer) TraceQueryStart(ctx context.Context, conn *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	switch {
	case strings.Contains(data.SQL, "FROM soups s JOIN users"):
		p.lists.Add(1)
	case strings.Contains(data.SQL, "FROM public_feed_version"):
		p.versions.Add(1)
	}
	return p.Store.TraceQueryStart(ctx, conn, data)
}

type feedLoadResult struct {
	Mode           string  `json:"mode"`
	Workers        int     `json:"workers"`
	Round          int     `json:"round"`
	Requests       int     `json:"requests"`
	RPS            float64 `json:"rps"`
	P50MS          float64 `json:"p50Ms"`
	P95MS          float64 `json:"p95Ms"`
	P99MS          float64 `json:"p99Ms"`
	ListQueries    int64   `json:"listQueries"`
	VersionQueries int64   `json:"versionQueries"`
}

func batchFeedLoad(t *testing.T, ctx context.Context, client *http.Client, target string, workers, count int) feedLoadResult {
	t.Helper()
	var next atomic.Int64
	var group sync.WaitGroup
	durations := make([]time.Duration, count)
	errors := make([]error, count)
	started := time.Now()
	for range workers {
		group.Go(func() {
			for i := int(next.Add(1)) - 1; i < count; i = int(next.Add(1)) - 1 {
				now := time.Now()
				errors[i] = readFeedLoad(ctx, client, target)
				durations[i] = time.Since(now)
			}
		})
	}
	group.Wait()
	elapsed := time.Since(started)
	for _, err := range errors {
		if err != nil {
			t.Fatal(err)
		}
	}
	slices.Sort(durations)
	percentile := func(percent int) float64 {
		i := (percent*len(durations)+99)/100 - 1
		return float64(durations[i]) / float64(time.Millisecond)
	}
	return feedLoadResult{Requests: count, RPS: float64(count) / elapsed.Seconds(), P50MS: percentile(50), P95MS: percentile(95), P99MS: percentile(99)}
}

func readFeedLoad(ctx context.Context, client *http.Client, target string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("压测请求返回 HTTP %d", res.StatusCode)
	}
	_, err = io.Copy(io.Discard, res.Body)
	return err
}
