package aiexec

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"math"
	"net"
	"net/netip"
	"strconv"
	"time"

	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"turtle-soup/internal/aiexec/wire"
)

const (
	maxRPCMessage  = MaxInputBytes + MaxPromptBytes + 1024
	maxRPCTime     = 20 * time.Second
	rpcTokenHeader = "x-turtle-ai-token"
)

// ValidateAddress 将本次明文 gRPC 试验限制在本机数字环回地址。
func ValidateAddress(address string) error {
	host, rawPort, err := net.SplitHostPort(address)
	ip, ipErr := netip.ParseAddr(host)
	port, portErr := strconv.Atoi(rawPort)
	if err != nil || ipErr != nil || !ip.Unmap().IsLoopback() || ip.Zone() != "" ||
		portErr != nil || port < 1 || port > 65535 {
		return errors.New("AI 执行地址必须是环回 IP 和有效端口，例如 127.0.0.1:18086")
	}
	return nil
}

// Remote 复用到执行进程的一个 gRPC 连接。
type Remote struct {
	conn   *grpc.ClientConn
	client wire.ModelRuntimeClient
	token  string
}

func Dial(address, token string) (*Remote, error) {
	if err := ValidateAddress(address); err != nil {
		return nil, err
	}
	if len(token) < 32 {
		return nil, errors.New("AI_RUNTIME_TOKEN 至少需要 32 字节")
	}
	conn, err := grpc.NewClient("passthrough:///"+address,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithNoProxy(),
		grpc.WithDisableRetry(),
		grpc.WithDefaultCallOptions(grpc.MaxCallSendMsgSize(maxRPCMessage), grpc.MaxCallRecvMsgSize(maxRPCMessage)),
	)
	if err != nil {
		return nil, fmt.Errorf("初始化 AI 执行连接: %w", err)
	}
	return &Remote{conn: conn, client: wire.NewModelRuntimeClient(conn), token: token}, nil
}

// Ready 检查传输是否已配置。实际可用性由每次有截止时间的调用判断。
func (r *Remote) Ready() bool {
	return r != nil && r.conn != nil && r.conn.GetState() != connectivity.Shutdown
}

func (r *Remote) Close() error {
	if r == nil || r.conn == nil {
		return nil
	}
	return r.conn.Close()
}

// Check 通过同一令牌核对服务端的就绪状态，不执行模型推理。
func (r *Remote) Check(ctx context.Context) error {
	if !r.Ready() {
		return ErrUnavailable
	}
	ctx = metadata.AppendToOutgoingContext(ctx, rpcTokenHeader, r.token)
	reply, err := healthpb.NewHealthClient(r.conn).Check(ctx, &healthpb.HealthCheckRequest{
		Service: wire.ModelRuntime_ServiceDesc.ServiceName,
	}, grpc.WaitForReady(true))
	if status.Code(err) == codes.Unauthenticated {
		return status.Error(codes.Unauthenticated, "AI 执行凭据无效")
	}
	if err != nil {
		return remoteError(err)
	}
	if reply.GetStatus() != healthpb.HealthCheckResponse_SERVING {
		return ErrUnavailable
	}
	return nil
}

func (r *Remote) Complete(ctx context.Context, in Request) (Result, error) {
	if !r.Ready() {
		return Result{}, ErrUnavailable
	}
	if !ValidateRequest(in) {
		return Result{}, ErrInvalidRequest
	}
	callCtx, cancel := context.WithTimeout(ctx, maxRPCTime)
	defer cancel()
	callCtx, span := startRPCClient(callCtx)
	callCtx = metadata.AppendToOutgoingContext(callCtx, rpcTokenHeader, r.token)
	reply, err := r.client.Complete(callCtx, &wire.CompleteRequest{
		Prompt: in.Prompt, InputJson: in.Input, MaxTokens: uint32(in.MaxTokens),
	})
	if err != nil {
		finishRPC(span, status.Code(err), true)
		return Result{}, remoteError(err)
	}
	out, err := readRPCResult(reply)
	finishRPC(span, codes.OK, err != nil)
	return out, err
}

func readRPCResult(reply *wire.CompleteResponse) (Result, error) {
	if reply == nil || reply.GetPromptTokens() > math.MaxInt32 || reply.GetCompletionTokens() > math.MaxInt32 {
		return Result{}, ErrInvalidOutput
	}
	out := Result{
		Content: reply.GetContent(), Model: reply.GetModel(), PromptTokens: int(reply.GetPromptTokens()),
		CompletionTokens: int(reply.GetCompletionTokens()), LatencyMS: reply.GetLatencyMs(),
	}
	if !validRPCResult(out) {
		return Result{}, ErrInvalidOutput
	}
	return out, nil
}

func validRPCResult(out Result) bool {
	return len(out.Content)+len(out.Model) <= MaxResponseBytes &&
		out.PromptTokens >= 0 && out.PromptTokens <= math.MaxInt32 &&
		out.CompletionTokens >= 0 && out.CompletionTokens <= math.MaxInt32 &&
		out.LatencyMS >= 0 && !math.IsInf(out.LatencyMS, 0)
}

// remoteError 保留主站已有的错误分类，避免把上游内容放到 HTTP 错误中。
func remoteError(err error) error {
	switch status.Code(err) {
	case codes.Canceled:
		return fmt.Errorf("%w: %w", ErrUnavailable, context.Canceled)
	case codes.DeadlineExceeded:
		return fmt.Errorf("%w: %w", ErrUnavailable, context.DeadlineExceeded)
	case codes.InvalidArgument:
		return ErrInvalidRequest
	case codes.DataLoss:
		return ErrInvalidOutput
	default:
		return ErrUnavailable
	}
}

type runtimeRPC struct {
	wire.UnimplementedModelRuntimeServer
	provider Executor
	token    [sha256.Size]byte
	tokenOK  bool
	tracer   trace.Tracer
}

// NewRPCServer 暴露固定大小的模型调用和标准健康探测，两者使用相同服务凭据。
func NewRPCServer(provider Executor, token string, tracer trace.Tracer) *grpc.Server {
	service := &runtimeRPC{
		provider: provider,
		token:    sha256.Sum256([]byte(token)), tokenOK: len(token) >= 32,
		tracer: tracer,
	}
	server := grpc.NewServer(grpc.MaxRecvMsgSize(maxRPCMessage), grpc.MaxSendMsgSize(maxRPCMessage),
		grpc.UnaryInterceptor(service.authorizeUnary), grpc.StreamInterceptor(service.authorizeStream))
	wire.RegisterModelRuntimeServer(server, service)
	reporter := health.NewServer()
	serviceStatus := healthpb.HealthCheckResponse_SERVING
	if !service.tokenOK || provider == nil || !provider.Ready() {
		serviceStatus = healthpb.HealthCheckResponse_NOT_SERVING
	}
	reporter.SetServingStatus("", serviceStatus)
	reporter.SetServingStatus(wire.ModelRuntime_ServiceDesc.ServiceName, serviceStatus)
	healthpb.RegisterHealthServer(server, reporter)
	return server
}

// 本机进程均能连接环回端口，模型和健康接口都要验证服务凭据。
func (r *runtimeRPC) authorize(ctx context.Context) error {
	tokens := metadata.ValueFromIncomingContext(ctx, rpcTokenHeader)
	if !r.tokenOK || len(tokens) != 1 {
		return status.Error(codes.Unauthenticated, "AI 执行凭据无效")
	}
	digest := sha256.Sum256([]byte(tokens[0]))
	if subtle.ConstantTimeCompare(digest[:], r.token[:]) != 1 {
		return status.Error(codes.Unauthenticated, "AI 执行凭据无效")
	}
	return nil
}

func (r *runtimeRPC) authorizeUnary(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handle grpc.UnaryHandler) (any, error) {
	if err := r.authorize(ctx); err != nil {
		return nil, err
	}
	return handle(ctx, req)
}

func (r *runtimeRPC) authorizeStream(server any, stream grpc.ServerStream, _ *grpc.StreamServerInfo, handle grpc.StreamHandler) error {
	if err := r.authorize(stream.Context()); err != nil {
		return err
	}
	return handle(server, stream)
}

func (r *runtimeRPC) Complete(ctx context.Context, req *wire.CompleteRequest) (_ *wire.CompleteResponse, err error) {
	if r.tracer != nil {
		var span trace.Span
		ctx, span = startRPCServer(ctx, r.tracer)
		defer func() { finishRPC(span, status.Code(err), err != nil) }()
	}
	if req.GetMaxTokens() > MaxOutputTokens {
		return nil, status.Error(codes.InvalidArgument, "AI 执行请求无效")
	}
	in := Request{Prompt: req.GetPrompt(), Input: req.GetInputJson(), MaxTokens: int(req.GetMaxTokens())}
	if !ValidateRequest(in) {
		return nil, status.Error(codes.InvalidArgument, "AI 执行请求无效")
	}
	if r.provider == nil || !r.provider.Ready() {
		return nil, status.Error(codes.Unavailable, "AI 执行服务不可用")
	}
	ctx, cancel := context.WithTimeout(ctx, maxRPCTime)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, status.FromContextError(err).Err()
	}
	out, err := r.provider.Complete(ctx, in)
	if ctx.Err() != nil {
		return nil, status.FromContextError(ctx.Err()).Err()
	}
	if errors.Is(err, context.Canceled) {
		return nil, status.FromContextError(context.Canceled).Err()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, status.FromContextError(context.DeadlineExceeded).Err()
	}
	if errors.Is(err, ErrInvalidRequest) {
		return nil, status.Error(codes.InvalidArgument, "AI 执行请求无效")
	}
	if errors.Is(err, ErrInvalidOutput) || err == nil && !validRPCResult(out) {
		return nil, status.Error(codes.DataLoss, "AI 执行响应无效")
	}
	if err != nil {
		return nil, status.Error(codes.Unavailable, "AI 执行服务不可用")
	}
	return &wire.CompleteResponse{
		Content: out.Content, Model: out.Model, PromptTokens: uint32(out.PromptTokens),
		CompletionTokens: uint32(out.CompletionTokens), LatencyMs: out.LatencyMS,
	}, nil
}
