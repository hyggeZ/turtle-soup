package aiexec

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"turtle-soup/internal/aiexec/wire"
)

const fixtureRPCToken = "fixture-rpc-token-for-local-tests-only"

type rpcFake func(context.Context, Request) (Result, error)

func (f rpcFake) Ready() bool { return true }
func (f rpcFake) Complete(ctx context.Context, req Request) (Result, error) {
	return f(ctx, req)
}

var fixtureRPCRequest = Request{
	Prompt: "只返回 JSON", Input: json.RawMessage(`{"question":"故事中的门开了吗？"}`), MaxTokens: 80,
}

var fixtureRPCResult = Result{
	Content: `{"result":"是"}`, Model: "fixture", PromptTokens: 30, CompletionTokens: 10, LatencyMS: .125,
}

// startRPC 运行真实回环连接，模型端使用测试替身。
func startRPC(t testing.TB, provider Executor) (*Remote, *grpc.Server) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := NewRPCServer(provider, fixtureRPCToken, nil)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	t.Cleanup(func() { _ = listener.Close() })
	remote, err := Dial(listener.Addr().String(), fixtureRPCToken)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = remote.Close() })
	return remote, server
}

func TestRemoteRoundTripAndUnavailable(t *testing.T) {
	remote, server := startRPC(t, rpcFake(func(_ context.Context, req Request) (Result, error) {
		if req.Prompt != fixtureRPCRequest.Prompt || req.MaxTokens != fixtureRPCRequest.MaxTokens ||
			string(req.Input) != string(fixtureRPCRequest.Input) {
			return Result{}, ErrInvalidRequest
		}
		return fixtureRPCResult, nil
	}))
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := remote.Check(ctx); err != nil {
		t.Fatalf("健康检查失败: %v", err)
	}
	got, err := remote.Complete(ctx, fixtureRPCRequest)
	if err != nil || got != fixtureRPCResult {
		t.Fatalf("判定回传 %+v，错误 %v", got, err)
	}
	server.Stop()
	if _, err := remote.Complete(ctx, fixtureRPCRequest); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("服务停止后的错误 %v", err)
	}
}

func TestRemoteAuthorizationAndInvalidRequest(t *testing.T) {
	var invoked atomic.Int32
	remote, _ := startRPC(t, rpcFake(func(context.Context, Request) (Result, error) {
		invoked.Add(1)
		return fixtureRPCResult, nil
	}))
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	client := wire.NewModelRuntimeClient(remote.conn)
	health := healthpb.NewHealthClient(remote.conn)
	check := &healthpb.HealthCheckRequest{Service: wire.ModelRuntime_ServiceDesc.ServiceName}
	message := &wire.CompleteRequest{Prompt: "只返回 JSON", InputJson: []byte(`{}`), MaxTokens: 80}
	for _, tokens := range [][]string{nil, {"invalid"}, {fixtureRPCToken, fixtureRPCToken}} {
		meta := metadata.MD{rpcTokenHeader: tokens}
		callCtx := metadata.NewOutgoingContext(ctx, meta)
		if _, err := client.Complete(callCtx, message); status.Code(err) != codes.Unauthenticated {
			t.Fatalf("无效凭据返回 %v", err)
		}
		if _, err := health.Check(callCtx, check); status.Code(err) != codes.Unauthenticated {
			t.Fatalf("无效探测凭据返回 %v", err)
		}
	}
	stream, err := health.Watch(ctx, check)
	if err == nil {
		_, err = stream.Recv()
	}
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("无凭据订阅返回 %v", err)
	}
	bad := &Remote{conn: remote.conn, token: strings.Repeat("x", 32)}
	if err := bad.Check(ctx); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("客户端未区分错误凭据: %v", err)
	}
	message.InputJson = []byte(`{坏内容}`)
	callCtx := metadata.AppendToOutgoingContext(ctx, rpcTokenHeader, fixtureRPCToken)
	if _, err := client.Complete(callCtx, message); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("无效输入返回 %v", err)
	}
	if invoked.Load() != 0 {
		t.Fatal("未授权或无效调用触发了执行")
	}
}

func TestRemoteCheckWaitsForStartupWithoutModelCall(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	remote, err := Dial(listener.Addr().String(), fixtureRPCToken)
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := remote.Check(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("服务尚未启动时应等待到探测截止时间: %v", err)
	}
	var calls atomic.Int32
	server := NewRPCServer(rpcFake(func(context.Context, Request) (Result, error) {
		calls.Add(1)
		return fixtureRPCResult, nil
	}), fixtureRPCToken, nil)
	defer server.Stop()
	go func() { _ = server.Serve(listener) }()
	readyCtx, readyCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer readyCancel()
	if err := remote.Check(readyCtx); err != nil {
		t.Fatalf("服务启动后未能探测: %v", err)
	}
	if calls.Load() != 0 {
		t.Fatal("就绪探测不应调用模型")
	}
}

func TestRemoteCheckRejectsUnconfiguredProvider(t *testing.T) {
	remote, _ := startRPC(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := remote.Check(ctx); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("服务端缺少模型配置时应未就绪: %v", err)
	}
}

func TestRemoteCancellationReachesProvider(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan error, 1)
	remote, _ := startRPC(t, rpcFake(func(ctx context.Context, _ Request) (Result, error) {
		close(started)
		<-ctx.Done()
		stopped <- ctx.Err()
		return Result{}, ctx.Err()
	}))
	ctx, timeout := context.WithTimeout(context.Background(), 3*time.Second)
	defer timeout()
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := remote.Complete(callCtx, fixtureRPCRequest); done <- err }()
	select {
	case <-started:
		cancel()
	case <-ctx.Done():
		t.Fatal("等待上游开始超时")
	}
	select {
	case err := <-stopped:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("执行端取消返回 %v", err)
		}
	case <-ctx.Done():
		t.Fatal("取消未传到执行端")
	}
	if err := <-done; !errors.Is(err, context.Canceled) || !errors.Is(err, ErrUnavailable) {
		t.Fatalf("主站取消返回 %v", err)
	}
}

func TestValidateAddress(t *testing.T) {
	for _, valid := range []string{"127.0.0.1:18081", "[::1]:18081"} {
		if err := ValidateAddress(valid); err != nil {
			t.Fatalf("%s: %v", valid, err)
		}
	}
	for _, invalid := range []string{"0.0.0.0:18081", "localhost:18081", "127.0.0.1:0", "[::]:18081", "8.8.8.8:80", "127.0.0.1"} {
		if err := ValidateAddress(invalid); err == nil {
			t.Fatalf("接受了非环回地址或无效端口 %s", invalid)
		}
	}
	if _, err := Dial("127.0.0.1:18081", strings.Repeat("x", 31)); err == nil {
		t.Fatal("接受了无效服务凭据")
	}
}

// BenchmarkModelRuntimeTransport 用相同替身核对跨进程协议的传输开销，不计模型。
func BenchmarkModelRuntimeTransport(b *testing.B) {
	var calls atomic.Uint64
	fake := rpcFake(func(context.Context, Request) (Result, error) {
		calls.Add(1)
		return fixtureRPCResult, nil
	})
	remote, _ := startRPC(b, fake)
	ctx := context.Background()
	if _, err := remote.Complete(ctx, fixtureRPCRequest); err != nil {
		b.Fatal(err)
	}
	for _, mode := range []struct {
		name     string
		executor Executor
	}{{"in_process", fake}, {"grpc_loopback", remote}} {
		b.Run(mode.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := mode.executor.Complete(ctx, fixtureRPCRequest); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
