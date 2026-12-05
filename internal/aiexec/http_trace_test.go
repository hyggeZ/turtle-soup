package aiexec

import (
	"context"
	"errors"
	"net/http/httptrace"
	"testing"
	"time"

	"turtle-soup/internal/observability"
)

func TestProviderNetworkPhasesReusedConnection(t *testing.T) {
	seen := map[string]bool{}
	ctx := observability.WithPhaseSink(context.Background(), func(name string, start, end time.Time, failed bool) {
		if failed || start.After(end) || seen[name] {
			t.Fatalf("阶段状态无效 %q", name)
		}
		seen[name] = true
	})
	ctx, finish := watchProviderHTTP(ctx)
	hooks := httptrace.ContextClientTrace(ctx)
	hooks.GetConn("private.example:443")
	hooks.GotConn(httptrace.GotConnInfo{Reused: true})
	hooks.WroteRequest(httptrace.WroteRequestInfo{})
	hooks.GotFirstResponseByte()
	finish(nil)
	finish(nil)
	if len(seen) != 3 || !seen["llm.connection"] || !seen["llm.write"] || !seen["llm.first_byte"] {
		t.Fatalf("复用连接的阶段不符 %v", seen)
	}
}

func TestProviderNetworkPhasesFailWhenNoFirstByte(t *testing.T) {
	seen := map[string]bool{}
	ctx := observability.WithPhaseSink(context.Background(), func(name string, _, _ time.Time, failed bool) {
		seen[name] = failed
	})
	ctx, finish := watchProviderHTTP(ctx)
	hooks := httptrace.ContextClientTrace(ctx)
	hooks.GetConn("private.example:443")
	hooks.GotConn(httptrace.GotConnInfo{})
	hooks.WroteRequest(httptrace.WroteRequestInfo{})
	finish(errors.New("原始上游错误"))
	hooks.GotFirstResponseByte()
	if len(seen) != 3 || !seen["llm.first_byte"] || seen["llm.connection"] || seen["llm.write"] {
		t.Fatalf("超时时的阶段状态不符 %v", seen)
	}
}
