// ai-runtime 在单独进程中执行模型请求。对局、配额和业务判词仍由主站管理。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"turtle-soup/internal/aiexec"
	"turtle-soup/internal/observability"
	"turtle-soup/internal/profiling"
	"turtle-soup/internal/telemetry"
)

const (
	defaultAddress = "127.0.0.1:18086"
	checkTimeout   = 5 * time.Second
)

func main() {
	check := flag.Bool("check", false, "检查 AI 执行服务是否就绪")
	flag.Parse()
	if flag.NArg() != 0 {
		log.Fatal("只接受 -check 选项")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, *check); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, check bool) error {
	addr := strings.TrimSpace(os.Getenv("AI_RUNTIME_ADDR"))
	if addr == "" {
		addr = defaultAddress
	}
	if err := aiexec.ValidateAddress(addr); err != nil {
		return err
	}
	token := strings.TrimSpace(os.Getenv("AI_RUNTIME_TOKEN"))
	if len(token) < 32 {
		return errors.New("AI_RUNTIME_TOKEN 至少需要 32 个字节")
	}
	if check {
		return checkRuntime(ctx, addr, token)
	}
	profile, err := profiling.Start("AI_RUNTIME_PPROF_ADDR", os.Getenv("AI_RUNTIME_PPROF_ADDR"))
	if err != nil {
		return err
	}
	if profile != nil {
		defer profile.Close()
	}
	provider := aiexec.NewProviderFromEnv()
	provider.BaseURL = aiexec.SecureEndpoint(provider.BaseURL)
	if !provider.Ready() {
		return errors.New("请配置百炼密钥和有效的模型地址")
	}
	var model aiexec.Executor = provider
	metrics, metricsServer, err := telemetry.StartMetrics("AI_RUNTIME_METRICS_ADDR", os.Getenv("AI_RUNTIME_METRICS_ADDR"))
	if err != nil {
		return err
	}
	if metricsServer != nil {
		defer metricsServer.Close()
		model = measuredModel{Executor: model, metrics: metrics}
	}
	tracer, shutdownTrace, err := observability.OpenTracer("turtle-soup-ai-runtime")
	if err != nil {
		return fmt.Errorf("初始化链路追踪失败: %w", err)
	}
	defer func() {
		flushCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := shutdownTrace(flushCtx); err != nil {
			log.Print("停止链路追踪失败: ", err)
		}
	}()
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("无法监听 AI 执行端口: %w", err)
	}
	defer listener.Close()
	server := aiexec.NewRPCServer(model, token, tracer)
	go func() {
		<-ctx.Done()
		// 执行器没有业务状态，退出时直接取消仍在等待的上游调用。
		server.Stop()
	}()
	log.Printf("AI 执行服务监听 %s", listener.Addr())
	if err := server.Serve(listener); err != nil && ctx.Err() == nil {
		return fmt.Errorf("AI 执行服务退出: %w", err)
	}
	return nil
}

// 独立执行器没有主站请求日志，用自己的 Prometheus 端口记录模型调用细节。
type measuredModel struct {
	aiexec.Executor
	metrics *telemetry.Metrics
}

func (m measuredModel) Complete(ctx context.Context, req aiexec.Request) (aiexec.Result, error) {
	return m.Executor.Complete(observability.WithPhaseSink(ctx, m.metrics.ObservePhase), req)
}

// 部署探测只需要环回地址和服务令牌，由执行端确认模型配置。
func checkRuntime(ctx context.Context, addr, token string) error {
	remote, err := aiexec.Dial(addr, token)
	if err != nil {
		return err
	}
	defer remote.Close()
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	if err := remote.Check(ctx); err != nil {
		return fmt.Errorf("AI 执行就绪探测失败: %w", err)
	}
	return nil
}
