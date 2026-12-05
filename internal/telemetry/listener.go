package telemetry

import (
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

// StartMetrics 只在独立环回端口提供抓取接口。
func StartMetrics(env, raw string) (*Metrics, *http.Server, error) {
	addr := strings.TrimSpace(raw)
	if addr == "" {
		return nil, nil, nil
	}
	local, err := netip.ParseAddrPort(addr)
	if err != nil || !local.Addr().IsLoopback() {
		return nil, nil, fmt.Errorf("%s 必须是回环 IP 和端口", env)
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, nil, err
	}
	metrics := newMetrics(true)
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", metrics.Handler())
	server := &http.Server{
		Addr: listener.Addr().String(), Handler: mux,
		ReadHeaderTimeout: 3 * time.Second, WriteTimeout: 5 * time.Second,
		MaxHeaderBytes: 8 << 10,
	}
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Print("监控监听出错: ", err)
		}
	}()
	return metrics, server, nil
}
