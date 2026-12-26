CREATE TABLE room_live_nodes (
    id TEXT PRIMARY KEY,
    expires_at TIMESTAMPTZ NOT NULL,
    drained BOOLEAN NOT NULL DEFAULT FALSE
);
CREATE INDEX room_live_nodes_expiry ON room_live_nodes(expires_at);

CREATE TABLE room_live_connections (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    node_id TEXT NOT NULL REFERENCES room_live_nodes(id) ON DELETE CASCADE,
    room_id BIGINT NOT NULL REFERENCES rooms(id) ON DELETE CASCADE,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    active BOOLEAN NOT NULL DEFAULT FALSE
);
CREATE INDEX room_live_connections_node ON room_live_connections(node_id);
CREATE INDEX room_live_connections_room_user ON room_live_connections(room_id, user_id);
CREATE INDEX room_live_connections_user ON room_live_connections(user_id);

CREATE TABLE room_live_pause_checks (
    room_id BIGINT PRIMARY KEY REFERENCES rooms(id) ON DELETE CASCADE,
    due_at TIMESTAMPTZ NOT NULL,
    recover_round BOOLEAN NOT NULL DEFAULT FALSE
);
CREATE INDEX room_live_pause_due ON room_live_pause_checks(due_at, room_id);

-- 升级时旧进程的连接无法登记，给当时进行中的房间一次重连机会。
INSERT INTO room_live_pause_checks(room_id, due_at, recover_round)
SELECT id, NOW() + INTERVAL '15 seconds', TRUE FROM rooms WHERE status = 'active';

-- 每个应用 schema 有自己的通知频道。通知只包含房间 ID 和刷新类型。
CREATE FUNCTION room_live_channel() RETURNS TEXT LANGUAGE SQL STABLE AS $$
    SELECT 'turtle_room_' || md5(current_schema());
$$;

CREATE FUNCTION room_live_changed() RETURNS TRIGGER LANGUAGE plpgsql AS $$
DECLARE
    payload TEXT;
BEGIN
    IF TG_TABLE_NAME = 'rooms' THEN
        payload := CASE WHEN OLD.host_id IS DISTINCT FROM NEW.host_id THEN 'host:' ELSE '' END || NEW.id;
    ELSIF TG_OP = 'DELETE' THEN
        payload := OLD.room_id::TEXT;
    ELSE
        payload := NEW.room_id::TEXT;
    END IF;
    PERFORM pg_notify(room_live_channel(), payload);
    RETURN NULL;
END;
$$;

CREATE TRIGGER room_live_room_changed AFTER UPDATE ON rooms
FOR EACH ROW WHEN (OLD IS DISTINCT FROM NEW) EXECUTE FUNCTION room_live_changed();
CREATE TRIGGER room_live_members_changed AFTER INSERT OR UPDATE OR DELETE ON room_members
FOR EACH ROW EXECUTE FUNCTION room_live_changed();
CREATE TRIGGER room_live_events_changed AFTER INSERT OR UPDATE OR DELETE ON room_events
FOR EACH ROW EXECUTE FUNCTION room_live_changed();
