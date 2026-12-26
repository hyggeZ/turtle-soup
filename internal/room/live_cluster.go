package room

import (
	"context"
	"crypto/rand"
	"errors"
	"log"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	liveLeaseTime     = 15 * time.Second
	liveRenewInterval = 3 * time.Second
	liveSweepInterval = time.Second
	liveQueryTimeout  = 2 * time.Second
	livePauseBatch    = 128
	liveReleaseBatch  = 32
)

type liveNode struct{ id string }

type liveCluster struct {
	db      *pgxpool.Pool
	handler *Handler
	node    atomic.Pointer[liveNode]
	stop    context.CancelFunc
	workers sync.WaitGroup

	releaseMu sync.Mutex
	releases  map[int64]int64
}

// StartLiveCoordination 必须在 HTTP 服务接收请求之前调用。
func (h *Handler) StartLiveCoordination(ctx context.Context) (func(), error) {
	l := &liveCluster{db: h.db, handler: h, releases: make(map[int64]int64)}
	if err := l.registerNode(ctx); err != nil {
		return nil, err
	}
	conn, err := l.listen(ctx)
	if err != nil {
		l.retireNode()
		return nil, err
	}
	workerCtx, cancel := context.WithCancel(context.Background())
	l.stop = cancel
	h.cluster = l
	l.workers.Go(func() { l.maintain(workerCtx) })
	l.workers.Go(func() { l.receive(workerCtx, conn) })
	return func() {
		h.DrainLive()
		l.stop()
		l.workers.Wait()
		l.retireNode()
	}, nil
}

// DrainLive 拒绝新的实时连接，并关闭本实例上的 WebSocket 来触发客户端重连。
func (h *Handler) DrainLive() { h.liveHub.disconnect(true) }

func (h *Handler) LiveReadiness(ctx context.Context) error {
	if h.liveHub.isDraining() || h.cluster == nil {
		return errors.New("房间实时服务未就绪")
	}
	node := h.cluster.node.Load()
	if node == nil {
		return errors.New("房间实时服务未取得实例租约")
	}
	var active bool
	if err := h.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM room_live_nodes WHERE id=$1 AND expires_at>statement_timestamp())`, node.id).Scan(&active); err != nil {
		return err
	}
	if !active {
		return errors.New("房间实时服务的实例租约已过期")
	}
	return nil
}

func (l *liveCluster) registerNode(ctx context.Context) error {
	node := &liveNode{id: rand.Text()}
	if _, err := l.db.Exec(ctx, `INSERT INTO room_live_nodes(id,expires_at) VALUES($1,statement_timestamp()+$2::interval)`, node.id, liveLeaseTime); err != nil {
		return err
	}
	l.node.Store(node)
	return nil
}

func (l *liveCluster) renew(ctx context.Context) error {
	node := l.node.Load()
	if node != nil {
		tag, err := l.db.Exec(ctx, `UPDATE room_live_nodes SET expires_at=clock_timestamp()+$2::interval
			WHERE id=$1 AND expires_at>clock_timestamp()`, node.id, liveLeaseTime)
		if err != nil || tag.RowsAffected() != 0 {
			return err
		}
		// 租约过期后将旧连接全部断开，新租约使用新实例 ID。
		l.node.Store(nil)
		l.handler.liveHub.disconnect(false)
	}
	return l.registerNode(ctx)
}

func (l *liveCluster) retireNode() {
	node := l.node.Swap(nil)
	if node == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), liveQueryTimeout)
	defer cancel()
	if _, err := l.db.Exec(ctx, `UPDATE room_live_nodes SET expires_at=statement_timestamp(),drained=TRUE WHERE id=$1`, node.id); err != nil {
		log.Print("退役房间连接租约失败，等待租约过期: ", err)
	}
}

func (l *liveCluster) maintain(ctx context.Context) {
	heartbeat := time.NewTicker(liveRenewInterval)
	defer heartbeat.Stop()
	sweep := time.NewTicker(liveSweepInterval)
	defer sweep.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-heartbeat.C:
			work, cancel := context.WithTimeout(ctx, liveQueryTimeout)
			err := l.renew(work)
			cancel()
			if err != nil && ctx.Err() == nil {
				log.Print("续期房间连接租约失败: ", err)
			}
		case <-sweep.C:
			work, cancel := context.WithTimeout(ctx, liveQueryTimeout)
			err := l.sweep(work)
			cancel()
			if err != nil && ctx.Err() == nil {
				log.Print("整理到期房间连接失败: ", err)
			}
		}
	}
}

func (l *liveCluster) sweep(ctx context.Context) error {
	if err := l.reapNode(ctx); err != nil {
		return err
	}
	if _, err := l.pauseDue(ctx, livePauseBatch); err != nil {
		return err
	}
	return l.retryReleases(ctx)
}

// 退役或过期的实例只影响它登记过的房间。连接清理和待检查记录在同一事务写入。
func (l *liveCluster) reapNode(ctx context.Context) error {
	tx, err := l.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var node string
	var drained bool
	err = tx.QueryRow(ctx, `SELECT id,drained FROM room_live_nodes WHERE expires_at<=statement_timestamp()
		ORDER BY expires_at LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&node, &drained)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var rooms, hosted []int64
	if err := tx.QueryRow(ctx, `SELECT
		ARRAY(SELECT DISTINCT c.room_id FROM room_live_connections c WHERE c.node_id=$1 AND c.active AND NOT EXISTS (
			SELECT 1 FROM room_live_connections peer JOIN room_live_nodes n ON n.id=peer.node_id
			WHERE peer.room_id=c.room_id AND peer.user_id=c.user_id AND peer.active AND n.expires_at>statement_timestamp()
		)),
		ARRAY(SELECT DISTINCT c.room_id FROM room_live_connections c JOIN rooms r ON r.id=c.room_id
			WHERE c.node_id=$1 AND c.active AND c.user_id=r.host_id)`, node).Scan(&rooms, &hosted); err != nil {
		return err
	}
	// 先释放连接记录，再写检查队列，与 WebSocket 断连时的锁顺序一致。
	if _, err := tx.Exec(ctx, `DELETE FROM room_live_nodes WHERE id=$1`, node); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO room_live_pause_checks(room_id,due_at,recover_round)
		SELECT r.id,statement_timestamp()+$2::interval,$3::boolean FROM rooms r
		WHERE r.id=ANY($1::bigint[]) AND r.status='active'
		AND NOT EXISTS (`+liveHostExists+`)
		ON CONFLICT DO NOTHING`, hosted, hostReconnectGrace, !drained); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `SELECT pg_notify(room_live_channel(),id::text) FROM unnest($1::bigint[]) AS ids(id)`, rooms); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (l *liveCluster) releaseConnection(room, id int64) {
	ctx, cancel := context.WithTimeout(context.Background(), liveQueryTimeout)
	defer cancel()
	if err := l.release(ctx, room, id); err != nil {
		l.releaseMu.Lock()
		l.releases[id] = room
		l.releaseMu.Unlock()
	}
}

func (l *liveCluster) retryReleases(ctx context.Context) error {
	batch := make(map[int64]int64)
	l.releaseMu.Lock()
	for id, room := range l.releases {
		batch[id] = room
		if len(batch) >= liveReleaseBatch {
			break
		}
	}
	l.releaseMu.Unlock()
	for id, room := range batch {
		if err := l.release(ctx, room, id); err != nil {
			return err
		}
		l.releaseMu.Lock()
		delete(l.releases, id)
		l.releaseMu.Unlock()
	}
	return nil
}

// LISTEN 连接独立于请求连接池，也不会带着打开的事务等待通知。
func (l *liveCluster) listen(ctx context.Context) (*pgx.Conn, error) {
	conn, err := pgx.ConnectConfig(ctx, l.db.Config().ConnConfig)
	if err != nil {
		return nil, err
	}
	var channel string
	err = conn.QueryRow(ctx, `SELECT room_live_channel()`).Scan(&channel)
	if err == nil {
		_, err = conn.Exec(ctx, "LISTEN "+pgx.Identifier{channel}.Sanitize())
	}
	if err != nil {
		closeLiveListener(conn)
		return nil, err
	}
	return conn, nil
}

func (l *liveCluster) receive(ctx context.Context, conn *pgx.Conn) {
	for ctx.Err() == nil {
		if conn == nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
			listenCtx, cancel := context.WithTimeout(ctx, liveQueryTimeout)
			conn, _ = l.listen(listenCtx)
			cancel()
			if conn == nil {
				continue
			}
			// 先建立订阅，再让本机客户端用已有游标补拉断线期间的变化。
			refresh, stop := context.WithTimeout(ctx, liveQueryTimeout)
			for _, room := range l.handler.liveHub.roomIDs() {
				_ = l.handler.refreshLiveHost(refresh, room)
				l.handler.liveHub.notify(room)
			}
			stop()
		}
		notice, err := conn.WaitForNotification(ctx)
		if err != nil {
			closeLiveListener(conn)
			conn = nil
			continue
		}
		payload, hostChanged := strings.CutPrefix(notice.Payload, "host:")
		room, err := strconv.ParseInt(payload, 10, 64)
		if err == nil && room > 0 && l.handler.liveHub.hasRoom(room) {
			if hostChanged {
				refresh, stop := context.WithTimeout(ctx, liveQueryTimeout)
				_ = l.handler.refreshLiveHost(refresh, room)
				stop()
			}
			l.handler.liveHub.notify(room)
		}
	}
	if conn != nil {
		closeLiveListener(conn)
	}
}

func closeLiveListener(conn *pgx.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), liveQueryTimeout)
	defer cancel()
	_ = conn.Close(ctx)
}
