package room

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

const hostReconnectGrace = 5 * time.Second

// 需要调用方先锁定房间。共享预留覆盖仍在握手的连接，在线查询只读取已激活的连接。
func (l *liveCluster) reserve(ctx context.Context, tx pgx.Tx, room, user int64, kind liveKind) (int64, liveLimit, error) {
	// 同一用户可以同时进入不同房间，单凭房间锁不能保护用户的全局名额。
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('room-live-user:' || $1::bigint::text, 0))`, user); err != nil {
		return 0, liveAllowed, err
	}
	var total, own, nonHosts, spectators, roomUser int
	if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE c.room_id=$1),
		count(*) FILTER (WHERE c.user_id=$2),
		count(*) FILTER (WHERE c.room_id=$1 AND c.user_id IS DISTINCT FROM r.host_id),
		count(*) FILTER (WHERE c.room_id=$1 AND c.user_id IS DISTINCT FROM r.host_id AND m.role='spectator'),
		count(*) FILTER (WHERE c.room_id=$1 AND c.user_id=$2)
		FROM room_live_connections c JOIN room_live_nodes n ON n.id=c.node_id
		JOIN rooms r ON r.id=c.room_id JOIN room_members m ON m.room_id=c.room_id AND m.user_id=c.user_id
		WHERE (c.room_id=$1 OR c.user_id=$2) AND n.expires_at>statement_timestamp()`, room, user).
		Scan(&total, &own, &nonHosts, &spectators, &roomUser); err != nil {
		return 0, liveAllowed, err
	}
	switch {
	case roomUser >= maxRoomConnections || own >= maxUserConnections:
		return 0, liveUserLimit, nil
	case total >= maxLiveRoom, kind != liveHost && nonHosts >= maxLiveRoomNonHost,
		kind == liveSpectator && spectators >= maxLiveRoomSpectators:
		return 0, liveRoomLimit, nil
	}
	node := l.node.Load()
	if node == nil {
		return 0, liveProcessLimit, nil
	}
	var id int64
	err := tx.QueryRow(ctx, `INSERT INTO room_live_connections(node_id,room_id,user_id)
		SELECT id,$2,$3 FROM room_live_nodes WHERE id=$1 AND expires_at>statement_timestamp() RETURNING id`, node.id, room, user).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, liveProcessLimit, nil
	}
	return id, liveAllowed, err
}

const liveHostExists = `SELECT 1 FROM room_live_connections c JOIN room_live_nodes n ON n.id=c.node_id
	WHERE c.room_id=r.id AND c.user_id=r.host_id AND c.active AND n.expires_at>statement_timestamp()`

func (l *liveCluster) activate(ctx context.Context, room, id int64) (bool, error) {
	tx, err := l.db.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	var status string
	if err := tx.QueryRow(ctx, `SELECT status FROM rooms WHERE id=$1 FOR NO KEY UPDATE`, room).Scan(&status); err != nil {
		return false, err
	}
	if status == "closed" {
		return false, nil
	}
	var user int64
	err = tx.QueryRow(ctx, `UPDATE room_live_connections c SET active=TRUE FROM room_live_nodes n
		WHERE c.id=$1 AND c.room_id=$2 AND c.node_id=n.id AND n.expires_at>statement_timestamp()
		AND EXISTS (SELECT 1 FROM room_members m WHERE m.room_id=c.room_id AND m.user_id=c.user_id)
		RETURNING c.user_id`, id, room).Scan(&user)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE rooms SET status='active',turn_deadline=turn_deadline+(statement_timestamp()-paused_at),paused_at=NULL
		WHERE id=$1 AND host_id=$2 AND status='paused' AND paused_at IS NOT NULL`, room, user); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM room_live_pause_checks q USING rooms r
		WHERE q.room_id=r.id AND r.id=$1 AND r.host_id=$2`, room, user); err != nil {
		return false, err
	}
	if err := notifyPresenceTransition(ctx, tx, room, user, id); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

func (l *liveCluster) release(ctx context.Context, room, id int64) error {
	tx, err := l.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var locked int64
	err = tx.QueryRow(ctx, `SELECT id FROM rooms WHERE id=$1 FOR NO KEY UPDATE`, room).Scan(&locked)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var user int64
	var active bool
	err = tx.QueryRow(ctx, `DELETE FROM room_live_connections WHERE id=$1 AND room_id=$2 RETURNING user_id,active`, id, room).Scan(&user, &active)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if active {
		if _, err := tx.Exec(ctx, `INSERT INTO room_live_pause_checks(room_id,due_at)
			SELECT r.id,statement_timestamp()+$3::interval FROM rooms r
			WHERE r.id=$1 AND r.host_id=$2 AND r.status='active' AND NOT EXISTS (`+liveHostExists+`)
			ON CONFLICT(room_id) DO UPDATE SET due_at=EXCLUDED.due_at,recover_round=FALSE`, room, user, hostReconnectGrace); err != nil {
			return err
		}
		if err := notifyPresenceTransition(ctx, tx, room, user, id); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func notifyPresenceTransition(ctx context.Context, tx pgx.Tx, room, user, connection int64) error {
	_, err := tx.Exec(ctx, `SELECT pg_notify(room_live_channel(),$1::bigint::text) WHERE NOT EXISTS (
		SELECT 1 FROM room_live_connections c JOIN room_live_nodes n ON n.id=c.node_id
		WHERE c.room_id=$1 AND c.user_id=$2 AND c.id<>$3 AND c.active AND n.expires_at>statement_timestamp()
	)`, room, user, connection)
	return err
}

func (l *liveCluster) pauseDue(ctx context.Context, limit int) (int, error) {
	tx, err := l.db.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `SELECT r.id FROM room_live_pause_checks q JOIN rooms r ON r.id=q.room_id
		WHERE q.due_at<=statement_timestamp() ORDER BY q.due_at,q.room_id LIMIT $1 FOR NO KEY UPDATE OF r SKIP LOCKED`, limit)
	if err != nil {
		return 0, err
	}
	rooms, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil || len(rooms) == 0 {
		return 0, err
	}
	// 在拿到房间锁之后读取新的快照，避免把刚提交的主持重连判为离线。
	_, err = tx.Exec(ctx, `WITH due AS (
		DELETE FROM room_live_pause_checks WHERE room_id=ANY($1::bigint[]) AND due_at<=statement_timestamp()
		RETURNING room_id,recover_round
	)
	UPDATE rooms r SET status='paused',paused_at=statement_timestamp(),
		turn_deadline=CASE WHEN due.recover_round AND mode='competitive' AND turn_deadline IS NOT NULL
			THEN GREATEST(turn_deadline,statement_timestamp()+INTERVAL '60 seconds') ELSE turn_deadline END
		FROM due WHERE r.id=due.room_id AND r.status='active' AND NOT EXISTS (`+liveHostExists+`)`, rooms)
	if err != nil {
		return 0, err
	}
	return len(rooms), tx.Commit(ctx)
}

func (l *liveCluster) onlineUsers(ctx context.Context, tx pgx.Tx, room int64) (map[int64]int, error) {
	rows, err := tx.Query(ctx, `SELECT c.user_id,count(*) FROM room_live_connections c
		JOIN room_live_nodes n ON n.id=c.node_id WHERE c.room_id=$1 AND c.active AND n.expires_at>statement_timestamp()
		GROUP BY c.user_id`, room)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	online := make(map[int64]int)
	for rows.Next() {
		var user int64
		var count int
		if err := rows.Scan(&user, &count); err != nil {
			return nil, err
		}
		online[user] = count
	}
	return online, rows.Err()
}
