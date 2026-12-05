// Package profiling 为主站和执行器提供独立的本机 Go 性能诊断端口。
package profiling

import (
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/pprof"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

const maxSampleSeconds = 30

// Start 启动可选的诊断端口。服务器只绑定数字环回地址，且使用独立路由。
func Start(env, raw string) (*http.Server, error) {
	addr := strings.TrimSpace(raw)
	if addr == "" {
		return nil, nil
	}
	local, err := netip.ParseAddrPort(addr)
	if err != nil || !local.Addr().IsLoopback() {
		return nil, fmt.Errorf("%s 必须是环回 IP 和端口", env)
	}
	listener, err := net.Listen("tcp", local.String())
	if err != nil {
		return nil, fmt.Errorf("%s 监听失败: %w", env, err)
	}
	server := &http.Server{
		Addr:              listener.Addr().String(),
		Handler:           routes(),
		ReadHeaderTimeout: 3 * time.Second,
		WriteTimeout:      (maxSampleSeconds + 10) * time.Second,
		IdleTimeout:       15 * time.Second,
		MaxHeaderBytes:    8 << 10,
	}
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("%s 监听出错: %v", env, err)
		}
	}()
	return server, nil
}

func routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("GET /debug/pprof/trace", pprof.Trace)
	for _, name := range []string{"heap", "allocs", "goroutine", "threadcreate", "block", "mutex"} {
		mux.Handle("GET /debug/pprof/"+name, pprof.Handler(name))
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if raw := r.URL.Query().Get("seconds"); raw != "" {
			seconds, err := strconv.ParseFloat(raw, 64)
			if err != nil || !(seconds > 0 && seconds <= maxSampleSeconds) {
				http.Error(w, "采样时长必须在 0 到 30 秒之间", http.StatusBadRequest)
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}
