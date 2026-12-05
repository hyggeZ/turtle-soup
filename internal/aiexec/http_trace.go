package aiexec

import (
	"context"
	"crypto/tls"
	"net/http/httptrace"
	"sync"
	"time"

	"turtle-soup/internal/observability"
)

const maxNetworkPhases = 24

type networkPhase struct {
	name    string
	attempt string
}

type networkSample struct {
	name       string
	start, end time.Time
	failed     bool
}

type networkTiming struct {
	mu      sync.Mutex
	closed  bool
	pending map[networkPhase]time.Time
	samples []networkSample
}

// watchProviderHTTP 从标准库的网络回调获取阶段边界，复用连接时只记录实际发生的步骤。
func watchProviderHTTP(ctx context.Context) (context.Context, func(error)) {
	if !observability.TracksPhases(ctx) {
		return ctx, func(error) {}
	}
	timing := networkTiming{pending: make(map[networkPhase]time.Time)}
	connection := networkPhase{name: "llm.connection"}
	dns := networkPhase{name: "llm.dns"}
	tlsHandshake := networkPhase{name: "llm.tls"}
	write := networkPhase{name: "llm.write"}
	firstByte := networkPhase{name: "llm.first_byte"}
	hooks := &httptrace.ClientTrace{
		GetConn: func(string) { timing.start(connection) },
		GotConn: func(httptrace.GotConnInfo) {
			timing.end(connection, false)
			timing.start(write)
		},
		DNSStart: func(httptrace.DNSStartInfo) { timing.start(dns) },
		DNSDone:  func(info httptrace.DNSDoneInfo) { timing.end(dns, info.Err != nil) },
		ConnectStart: func(network, addr string) {
			timing.start(networkPhase{name: "llm.connect", attempt: network + " " + addr})
		},
		ConnectDone: func(network, addr string, err error) {
			timing.end(networkPhase{name: "llm.connect", attempt: network + " " + addr}, err != nil)
		},
		TLSHandshakeStart: func() { timing.start(tlsHandshake) },
		TLSHandshakeDone:  func(_ tls.ConnectionState, err error) { timing.end(tlsHandshake, err != nil) },
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			timing.end(write, info.Err != nil)
			if info.Err == nil {
				timing.start(firstByte)
			}
		},
		GotFirstResponseByte: func() { timing.end(firstByte, false) },
	}
	return httptrace.WithClientTrace(ctx, hooks), func(err error) {
		for _, sample := range timing.finish(err != nil) {
			observability.RecordPhase(ctx, sample.name, sample.start, sample.end, sample.failed)
		}
	}
}

func (t *networkTiming) start(phase networkPhase) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.closed && len(t.pending)+len(t.samples) < maxNetworkPhases {
		t.pending[phase] = time.Now()
	}
}

func (t *networkTiming) end(phase networkPhase, failed bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if start, tracked := t.pending[phase]; tracked && !t.closed {
		t.samples = append(t.samples, networkSample{phase.name, start, time.Now(), failed})
		delete(t.pending, phase)
	}
}

func (t *networkTiming) finish(failed bool) []networkSample {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil
	}
	t.closed = true
	if failed {
		end := time.Now()
		for phase, start := range t.pending {
			t.samples = append(t.samples, networkSample{phase.name, start, end, true})
		}
	}
	t.pending = nil
	return t.samples
}
