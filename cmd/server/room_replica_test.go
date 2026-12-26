package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5/pgxpool"
	"turtle-soup/internal/testfixture"
)

type roomReplica struct {
	base  string
	cmd   *exec.Cmd
	stdin io.WriteCloser
	done  chan struct{}
	log   bytes.Buffer
	err   error
}

// 在独立进程中走生产入口。关闭标准输入相当于收到停机信号。
func TestRoomReplicaProcess(t *testing.T) {
	if os.Getenv("ROOM_REPLICA_TEST_CHILD") != "1" {
		t.Skip("used by TestRoomReplicasWithPostgres")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		_, _ = os.Stdin.Read(make([]byte, 1))
		cancel()
	}()
	runServer(ctx)
}

func TestRoomReplicasWithPostgres(t *testing.T) {
	db := testfixture.Postgres(t)
	ctx := t.Context()
	fixtures := seedRoomReplay(t, db, "replicas", 4)
	stable, shared, rejoin, offline := fixtures[0], fixtures[1], fixtures[2], fixtures[3]
	mustReadLoadExec(t, ctx, db, `UPDATE rooms SET mode='competitive',turn_deadline=NOW()+INTERVAL '3 minutes'
		WHERE id IN ($1,$2)`, stable.id, offline.id)
	mustReadLoadExec(t, ctx, db, `UPDATE rooms SET status='waiting' WHERE id=$1`, shared.id)
	var stableDeadline time.Time
	if err := db.QueryRow(ctx, `SELECT turn_deadline FROM rooms WHERE id=$1`, stable.id).Scan(&stableDeadline); err != nil {
		t.Fatal(err)
	}

	b := startRoomReplica(t, db)
	openReplicaSocket(t, b, stable.id, stable.host)
	awaitReplicaConnections(t, db, stable.id, 1)
	a := startRoomReplica(t, db)
	assertReplicaDeadline(t, db, stable.id, stableDeadline)
	openReplicaSocket(t, a, shared.id, shared.host)
	awaitReplicaConnections(t, db, shared.id, 1)
	client := newReadLoadClient(2)
	t.Cleanup(client.CloseIdleConnections)
	assertReplicaAction(t, client, b, shared, shared.host, roomReplayAction{Type: "start", OperationID: "replica-start"})
	player := openReplicaSocket(t, b, shared.id, shared.player)
	requireReplicaNotification(t, player)
	before := replicaSnapshot(t, client, b, shared, 0)
	assertReplicaAction(t, client, a, shared, shared.player, roomReplayAction{
		Type: "question", Body: roomReplayQuestion, OperationID: "replica-question",
	})
	requireReplicaNotification(t, player)
	assertReplicaQuestion(t, replicaSnapshot(t, client, b, shared, before.Cursor))

	openReplicaSocket(t, b, shared.id, shared.host)
	openReplicaSocket(t, a, shared.id, shared.host)
	awaitReplicaConnections(t, db, shared.id, 4)
	conn, response, err := dialReplicaSocket(t, b, shared.id, shared.host)
	if conn != nil {
		_ = conn.CloseNow()
	}
	if err == nil || response == nil || response.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("多个实例合计应限制同一用户每房三条连接: %v, %v", response, err)
	}
	_ = response.Body.Close()

	_ = a.stdin.Close()
	awaitReplicaExit(t, a, true)
	awaitReplicaConnections(t, db, shared.id, 2)
	assertReplicaDeadline(t, db, stable.id, stableDeadline)
	if view := replicaSnapshot(t, client, b, shared, 0); view.Status != "active" {
		t.Fatalf("主站滚动退出后房间状态: %s", view.Status)
	}

	a = startRoomReplica(t, db)
	openReplicaSocket(t, a, rejoin.id, rejoin.host)
	openReplicaSocket(t, a, offline.id, offline.host)
	awaitReplicaConnections(t, db, rejoin.id, 1)
	awaitReplicaConnections(t, db, offline.id, 1)
	if err := a.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	awaitReplicaExit(t, a, false)
	assertReplicaAction(t, client, b, rejoin, rejoin.player, roomReplayAction{
		Type: "question", Body: roomReplayQuestion, OperationID: "rejoin-question",
	})
	openReplicaSocket(t, b, rejoin.id, rejoin.host)
	openReplicaSocket(t, b, rejoin.id, rejoin.player)
	waitReplica(t, 30*time.Second, "only the disconnected room pauses", func() bool {
		var status string
		err := db.QueryRow(ctx, `SELECT status FROM rooms WHERE id=$1`, offline.id).Scan(&status)
		return err == nil && status == "paused"
	})
	assertReplicaDeadline(t, db, stable.id, stableDeadline)
	if view := replicaSnapshot(t, client, b, rejoin, 0); view.Status != "active" {
		t.Fatalf("已从另一实例重连的房间不应暂停: %s", view.Status)
	} else {
		assertReplicaQuestion(t, view)
		if delta := replicaSnapshot(t, client, b, rejoin, view.Cursor); len(delta.Events) != 0 {
			t.Fatalf("相同游标之后不应补发同一问题: %+v", delta.Events)
		}
	}
	openReplicaSocket(t, b, offline.id, offline.host)
	awaitReplicaConnections(t, db, offline.id, 1)
	var restored time.Time
	if err := db.QueryRow(ctx, `SELECT turn_deadline FROM rooms WHERE id=$1`, offline.id).Scan(&restored); err != nil {
		t.Fatal(err)
	}
	openReplicaSocket(t, b, offline.id, offline.host)
	awaitReplicaConnections(t, db, offline.id, 2)
	assertReplicaDeadline(t, db, offline.id, restored)
}

func startRoomReplica(t *testing.T, db *pgxpool.Pool) *roomReplica {
	t.Helper()
	config := db.Config()
	dsn := config.ConnString()
	schema := config.ConnConfig.RuntimeParams["search_path"]
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		endpoint, err := url.Parse(dsn)
		if err != nil {
			t.Fatal("invalid replica test database URL")
		}
		query := endpoint.Query()
		query.Set("search_path", schema)
		endpoint.RawQuery = query.Encode()
		dsn = endpoint.String()
	} else {
		dsn += " search_path=" + schema
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_ = listener.Close()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(executable, "-test.run=^TestRoomReplicaProcess$")
	cmd.Env = append(os.Environ(), "ROOM_REPLICA_TEST_CHILD=1", "DATABASE_URL="+dsn,
		"SERVER_ADDR="+address, "LOG_DIR="+t.TempDir(), "GIN_MODE=release", "COOKIE_SECURE=false",
		"METRICS_ADDR=", "PPROF_ADDR=", "REDIS_URL=", "RABBITMQ_URL=", "AI_RUNTIME_ADDR=", "DASHSCOPE_API_KEY=",
		"CREATOR_ENABLED=false", "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	replica := &roomReplica{base: "http://" + address, cmd: cmd, stdin: stdin, done: make(chan struct{})}
	cmd.Stdout, cmd.Stderr = &replica.log, &replica.log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		replica.err = cmd.Wait()
		close(replica.done)
	}()
	t.Cleanup(func() {
		_ = stdin.Close()
		select {
		case <-replica.done:
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			<-replica.done
		}
	})
	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	waitReplica(t, 12*time.Second, "replica readiness", func() bool {
		select {
		case <-replica.done:
			t.Fatalf("replica failed to start: %v\n%s", replica.err, &replica.log)
		default:
		}
		response, err := client.Get(replica.base + "/ready")
		if err != nil {
			return false
		}
		_ = response.Body.Close()
		return response.StatusCode == http.StatusOK
	})
	return replica
}

func awaitReplicaExit(t *testing.T, replica *roomReplica, clean bool) {
	t.Helper()
	select {
	case <-replica.done:
		if clean && replica.err != nil {
			t.Fatalf("replica shutdown failed: %v\n%s", replica.err, &replica.log)
		}
	case <-time.After(12 * time.Second):
		t.Fatal("replica shutdown timed out")
	}
}

func waitReplica(t *testing.T, timeout time.Duration, condition string, check func() bool) {
	t.Helper()
	for deadline := time.Now().Add(timeout); time.Now().Before(deadline); time.Sleep(40 * time.Millisecond) {
		if check() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", condition)
}

func awaitReplicaConnections(t *testing.T, db *pgxpool.Pool, room int64, want int) {
	t.Helper()
	waitReplica(t, 5*time.Second, fmt.Sprintf("room %d to have %d connections", room, want), func() bool {
		var count int
		err := db.QueryRow(t.Context(), `SELECT count(*) FROM room_live_connections c JOIN room_live_nodes n ON n.id=c.node_id
			WHERE room_id=$1 AND c.active AND n.expires_at>NOW()`, room).Scan(&count)
		return err == nil && count == want
	})
}

func dialReplicaSocket(t *testing.T, replica *roomReplica, room int64, token string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	opts := &websocket.DialOptions{HTTPHeader: http.Header{
		"Cookie": {"turtle_session=" + token}, "Origin": {replica.base},
	}}
	return websocket.Dial(ctx, fmt.Sprintf("ws%s/api/rooms/%d/ws", strings.TrimPrefix(replica.base, "http"), room), opts)
}

func openReplicaSocket(t *testing.T, replica *roomReplica, room int64, token string) *websocket.Conn {
	t.Helper()
	conn, response, err := dialReplicaSocket(t, replica, room, token)
	if err != nil {
		if response != nil {
			_ = response.Body.Close()
			t.Fatalf("room socket HTTP %d: %v", response.StatusCode, err)
		}
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	return conn
}

func requireReplicaNotification(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	_, message, err := conn.Read(ctx)
	if err != nil || string(message) != `{"type":"changed"}` {
		t.Fatalf("cross-replica notification %q: %v", message, err)
	}
}

func replicaSnapshot(t *testing.T, client *http.Client, replica *roomReplica, room roomReplayCase, cursor int64) roomReplayView {
	t.Helper()
	url := fmt.Sprintf("%s/api/rooms/%d?history=2&after=%d", replica.base, room.id, cursor)
	view, sample := callRoomReplay(t.Context(), client, url, room.player, nil)
	if sample.status != http.StatusOK || sample.failure != "" {
		t.Fatalf("room snapshot: HTTP %d, %s", sample.status, sample.failure)
	}
	return view
}

func assertReplicaAction(t *testing.T, client *http.Client, replica *roomReplica, room roomReplayCase, token string, action roomReplayAction) {
	t.Helper()
	url := fmt.Sprintf("%s/api/rooms/%d/actions", replica.base, room.id)
	view, sample := callRoomReplay(t.Context(), client, url, token, &action)
	if sample.status != http.StatusOK || !roomReplayNewAction(view) {
		t.Fatalf("%s across replicas: HTTP %d, %s", action.Type, sample.status, sample.failure)
	}
}

func assertReplicaQuestion(t *testing.T, view roomReplayView) {
	t.Helper()
	if view.Answer != "" || len(view.Events) != 1 || view.Events[0].Body != roomReplayQuestion {
		t.Fatalf("unexpected room delta: cursor=%d, events=%+v", view.Cursor, view.Events)
	}
}

func assertReplicaDeadline(t *testing.T, db *pgxpool.Pool, room int64, expected time.Time) {
	t.Helper()
	var status string
	var deadline time.Time
	err := db.QueryRow(t.Context(), `SELECT status,turn_deadline FROM rooms WHERE id=$1`, room).Scan(&status, &deadline)
	if err != nil || status != "active" || !deadline.Equal(expected) {
		t.Fatalf("room %d deadline changed: %v, %s, %v, want %v", room, err, status, deadline, expected)
	}
}
