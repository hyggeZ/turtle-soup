package forum

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"

	"turtle-soup/internal/telemetry"
)

const (
	publicFeedLimit = 20
	feedCacheTTL    = 30 * time.Second
	feedCacheBudget = 25 * time.Millisecond
	feedCachePrefix = "turtle:public-feed:v1:"
	maxFeedPayload  = 256 << 10
)

var errInvalidFeedCache = errors.New("题目首屏缓存格式无效")

// EnablePublicFeedCache 应在注册路由前调用。传入空客户端时，只关闭当前实例的缓存。
func (s *Store) EnablePublicFeedCache(ctx context.Context, client redis.UniversalClient) error {
	if client != nil {
		if err := s.enableFeedVersion(ctx); err != nil {
			return err
		}
	}
	s.feedCache = client
	return nil
}

func (s *Store) enableFeedVersion(ctx context.Context) error {
	var enabled bool
	err := s.db.QueryRow(ctx, `SELECT enabled FROM public_feed_version WHERE singleton`).Scan(&enabled)
	if err != nil || enabled {
		return err
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// 首次开启时先等待旧写入提交，再启用版本追踪，避免漏掉仍在途中的写入。
	if _, err := tx.Exec(ctx, `LOCK TABLE soups, soup_likes, soup_bookmarks, comments IN SHARE MODE`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE public_feed_version SET enabled=TRUE, generation=gen_random_uuid()
		WHERE singleton AND NOT enabled`); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) publicFeed(ctx context.Context) ([]Soup, error) {
	filter := ListFilter{Horror: -1}
	if s.feedCache == nil {
		return s.ListAfter(ctx, 0, filter, publicFeedLimit, nil)
	}

	// 内容更新和版本更新同时提交。旧请求即使晚回填，也只能写入它读到的旧版本。
	var generation string
	err := s.db.QueryRow(ctx, `SELECT generation::text FROM public_feed_version WHERE singleton`).Scan(&generation)
	if err != nil {
		telemetry.BeginResult(ctx, "cache.feed.fallback")(err)
		return s.ListAfter(ctx, 0, filter, publicFeedLimit, nil)
	}
	key := feedCachePrefix + generation
	items, err := s.readFeedCache(ctx, key)
	switch {
	case err == nil:
		telemetry.Begin(ctx, "cache.feed.hit")()
		return items, nil
	case errors.Is(err, redis.Nil):
		telemetry.Begin(ctx, "cache.feed.miss")()
	case errors.Is(err, errInvalidFeedCache):
		telemetry.BeginResult(ctx, "cache.feed.fallback")(err)
	default:
		telemetry.BeginResult(ctx, "cache.feed.fallback")(err)
		return s.ListAfter(ctx, 0, filter, publicFeedLimit, nil)
	}

	items, err = s.ListAfter(ctx, 0, filter, publicFeedLimit, nil)
	if err == nil {
		s.fillFeedCache(ctx, key, items)
	}
	return items, err
}

func (s *Store) readFeedCache(ctx context.Context, key string) ([]Soup, error) {
	stage, end := telemetry.StartStage(ctx, "cache.redis.get")
	request, cancel := context.WithTimeout(stage, feedCacheBudget)
	defer cancel()
	raw, err := s.feedCache.Get(request, key).Bytes()
	if errors.Is(err, redis.Nil) {
		end(nil)
		return nil, redis.Nil
	}
	if err != nil {
		end(err)
		return nil, err
	}
	var items []Soup
	if len(raw) > maxFeedPayload || json.Unmarshal(raw, &items) != nil || !validPublicFeed(items) {
		end(errInvalidFeedCache)
		return nil, errInvalidFeedCache
	}
	end(nil)
	return items, nil
}

func (s *Store) fillFeedCache(ctx context.Context, key string, items []Soup) {
	if !validPublicFeed(items) {
		return
	}
	raw, err := json.Marshal(items)
	if err != nil || len(raw) > maxFeedPayload {
		return
	}
	stage, end := telemetry.StartStage(ctx, "cache.redis.set")
	request, cancel := context.WithTimeout(stage, feedCacheBudget)
	defer cancel()
	end(s.feedCache.Set(request, key, raw, feedCacheTTL).Err())
}

func validPublicFeed(items []Soup) bool {
	if items == nil || len(items) > publicFeedLimit {
		return false
	}
	for _, item := range items {
		if item.ID <= 0 || item.Hidden || item.Answer != "" || item.Truth != nil ||
			item.Version != 0 || item.Liked || item.Bookmarked {
			return false
		}
	}
	return true
}
