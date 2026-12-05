package main

import (
	"errors"
	"net"
	"net/netip"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// openRedis 创建可选的短超时连接池。业务读请求在 Redis 故障时直接回源。
func openRedis(raw string) (*redis.Client, error) {
	endpoint := strings.TrimSpace(raw)
	if endpoint == "" {
		return nil, nil
	}
	local := strings.HasPrefix(endpoint, "redis://")
	if !local && !strings.HasPrefix(endpoint, "rediss://") {
		return nil, errors.New("REDIS_URL 必须使用 redis:// 或 rediss://")
	}
	options, err := redis.ParseURL(endpoint)
	if err != nil {
		return nil, errors.New("REDIS_URL 无效")
	}
	if local {
		host, _, _ := net.SplitHostPort(options.Addr)
		ip, err := netip.ParseAddr(host)
		if err != nil || !ip.IsLoopback() {
			return nil, errors.New("redis:// 必须使用数字环回地址，远程请使用 rediss://")
		}
	}
	options.MaxRetries = -1
	options.DialTimeout = 50 * time.Millisecond
	options.ReadTimeout = 50 * time.Millisecond
	options.WriteTimeout = 50 * time.Millisecond
	options.PoolTimeout = 50 * time.Millisecond
	options.ContextTimeoutEnabled = true
	options.DisableIdentity = true
	return redis.NewClient(options), nil
}
