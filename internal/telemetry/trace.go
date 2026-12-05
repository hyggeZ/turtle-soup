// Package telemetry 记录请求链路、阶段耗时和有大小上限的结构化日志。
package telemetry

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"turtle-soup/internal/observability"
)

const maxFileBytes = 10 << 20
const maxRecords = 300

type Span struct {
	Name       string  `json:"name"`
	StartMS    float64 `json:"startMs"`
	DurationMS float64 `json:"durationMs"`
	Failed     bool    `json:"failed,omitempty"`
}

type Record struct {
	TraceID    string    `json:"traceId"`
	Time       time.Time `json:"time"`
	Method     string    `json:"method"`
	Route      string    `json:"route"`
	Status     int       `json:"status"`
	DurationMS float64   `json:"durationMs"`
	AuthMS     float64   `json:"authMs"`
	DBMS       float64   `json:"dbMs"`
	DBCount    int       `json:"dbCount"`
	Spans      []Span    `json:"spans"`
}

type requestTrace struct {
	mu     sync.Mutex
	record Record
}

type contextKey struct{}
type queryKey struct{}
type acquireKey struct{}

// Store 同时充当 Gin 中间件和 pgx 数据库追踪器。
type Store struct {
	mu         sync.Mutex
	dir        string
	file       *os.File
	records    []Record
	writeError string
	metrics    *Metrics
	tracer     trace.Tracer
}

func NewStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(dir, "requests.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	store := &Store{dir: dir, file: file, records: make([]Record, 0, maxRecords)}
	store.loadRecent()
	return store, nil
}

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.file.Close()
}

// SetMetrics 在注册路由前设置可选的聚合指标。
func (s *Store) SetMetrics(metrics *Metrics) { s.metrics = metrics }

// SetTracer 在注册路由前设置可选的 OpenTelemetry 追踪器。
func (s *Store) SetTracer(tracer trace.Tracer) { s.tracer = tracer }

func newID() string {
	data := make([]byte, 16)
	if _, err := rand.Read(data); err != nil {
		return ""
	}
	return hex.EncodeToString(data)
}

func (s *Store) Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		started := time.Now()
		ctx, root := s.startRequest(c, started)
		id := ""
		if root != nil {
			id = root.SpanContext().TraceID().String()
		} else {
			id = newID()
		}
		current := &requestTrace{record: Record{TraceID: id, Time: started, Method: c.Request.Method, Spans: []Span{}}}
		ctx = context.WithValue(ctx, contextKey{}, current)
		ctx = observability.WithPhaseSink(ctx, func(name string, start, end time.Time, failed bool) {
			addSpan(current, name, start, end, failed)
		})
		c.Request = c.Request.WithContext(ctx)
		c.Header("X-Trace-ID", id)
		c.Next()
		ended := time.Now()
		elapsed := ended.Sub(started)
		current.mu.Lock()
		current.record.Route = c.FullPath()
		current.record.Status = c.Writer.Status()
		current.record.DurationMS = ms(elapsed)
		record := current.record
		current.mu.Unlock()
		if root != nil {
			root.SetAttributes(attribute.Int("http.response.status_code", record.Status))
			observability.Finish(root, record.Status >= http.StatusInternalServerError, trace.WithTimestamp(ended))
		}
		if record.Route == "" {
			record.Route = "unmatched"
		}
		s.observeRequest(record, elapsed)
		s.append(record)
	}
}

// 复用请求和 AI 判定的现有计时，指标标签不取自请求内容。
func (s *Store) observeRequest(record Record, elapsed time.Duration) {
	if s.metrics == nil {
		return
	}
	if record.Status != 101 {
		s.metrics.observeStages(record.Spans)
	}
	if strings.HasPrefix(record.Route, "/api/") {
		s.metrics.observeAPI(record.Status, record.DBCount)
	}
	if record.Method != "POST" {
		return
	}
	switch record.Route {
	case "/api/login":
		s.metrics.login.observe(record.Status, elapsed)
	case "/api/rooms/join":
		s.metrics.ObserveRoomJoin(record.Status, elapsed)
	case "/api/ai/solo/:id/actions":
		for _, span := range record.Spans {
			if span.Name == "ai.decision" {
				s.metrics.ObserveDecision(span.Failed, time.Duration(span.DurationMS*float64(time.Millisecond)))
				return
			}
		}
	}
}

func ms(duration time.Duration) float64 {
	return float64(duration) / float64(time.Millisecond)
}

func startMS(trace *requestTrace, start time.Time) float64 {
	return max(0, ms(start.Sub(trace.record.Time)))
}

func addSpan(trace *requestTrace, name string, start, end time.Time, failed bool) {
	duration := ms(end.Sub(start))
	trace.mu.Lock()
	trace.record.Spans = append(trace.record.Spans, Span{
		Name: name, StartMS: startMS(trace, start), DurationMS: duration, Failed: failed,
	})
	if name == "auth.session" {
		trace.record.AuthMS += duration
	}
	trace.mu.Unlock()
}

// Begin 记录业务阶段；结束函数必须在该阶段返回时调用。
func Begin(ctx context.Context, name string) func() {
	_, end := StartStage(ctx, name)
	return func() { end(nil) }
}

// BeginResult 除耗时外，还标记业务阶段是否失败；错误内容不会写入日志。
func BeginResult(ctx context.Context, name string) func(error) {
	_, end := StartStage(ctx, name)
	return end
}

// 取连接阶段包括池内等待与连接检查，单独记录，避免混入 SQL 耗时。
func (s *Store) TraceAcquireStart(ctx context.Context, _ *pgxpool.Pool, _ pgxpool.TraceAcquireStartData) context.Context {
	if ctx.Value(contextKey{}) == nil {
		return ctx
	}
	ctx, stage := startTimer(ctx, "db.acquire")
	return context.WithValue(ctx, acquireKey{}, stage)
}

func (s *Store) TraceAcquireEnd(ctx context.Context, _ *pgxpool.Pool, data pgxpool.TraceAcquireEndData) {
	trace, _ := ctx.Value(contextKey{}).(*requestTrace)
	stage, ok := ctx.Value(acquireKey{}).(stageTimer)
	if trace == nil || !ok {
		return
	}
	end := stage.end(data.Err != nil)
	addSpan(trace, "db.acquire", stage.start, end, data.Err != nil)
}

// 数据库追踪只记录耗时和错误标记，不记录 SQL、参数或用户资料。
func (s *Store) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	if ctx.Value(contextKey{}) == nil {
		return ctx
	}
	ctx, stage := startTimer(ctx, "db.query")
	return context.WithValue(ctx, queryKey{}, stage)
}

func (s *Store) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	trace, _ := ctx.Value(contextKey{}).(*requestTrace)
	stage, ok := ctx.Value(queryKey{}).(stageTimer)
	if trace == nil || !ok {
		return
	}
	name := "db.query"
	if data.Err != nil {
		name = "db.error"
	}
	end := stage.end(data.Err != nil)
	duration := ms(end.Sub(stage.start))
	trace.mu.Lock()
	trace.record.DBCount++
	trace.record.DBMS += duration
	trace.record.Spans = append(trace.record.Spans, Span{
		Name: name, StartMS: startMS(trace, stage.start), DurationMS: duration, Failed: data.Err != nil,
	})
	trace.mu.Unlock()
}

func (s *Store) append(record Record) {
	data, err := json.Marshal(record)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records = append(s.records, record)
	if len(s.records) > maxRecords {
		s.records = s.records[len(s.records)-maxRecords:]
	}
	info, err := s.file.Stat()
	if err == nil && info.Size()+int64(len(data)+1) > maxFileBytes {
		if err = s.rotate(); err != nil {
			s.writeError = err.Error()
			return
		}
	}
	if _, err = s.file.Write(append(data, '\n')); err != nil {
		s.writeError = err.Error()
	}
}

func (s *Store) rotate() error {
	if err := s.file.Close(); err != nil {
		return err
	}
	current := filepath.Join(s.dir, "requests.jsonl")
	old := filepath.Join(s.dir, "requests.previous.jsonl")
	_ = os.Remove(old)
	if err := os.Rename(current, old); err != nil {
		return err
	}
	file, err := os.OpenFile(current, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	s.file = file
	return nil
}
