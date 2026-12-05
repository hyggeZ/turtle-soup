package qaqueue

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"turtle-soup/internal/observability"
)

const (
	connectTimeout = 4 * time.Second
	confirmTimeout = 2 * time.Second
)

func validateEndpoint(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u == nil || u.Hostname() == "" || u.Fragment != "" || u.RawQuery != "" || u.ForceQuery {
		return errors.New("审题队列地址必须是有效的 AMQP URL")
	}
	broker, err := amqp.ParseURI(raw)
	if err != nil || broker.Port < 1 || broker.Port > 65535 {
		return errors.New("审题队列地址必须是有效的 AMQP URL")
	}
	if broker.Scheme == "amqp" {
		ip, local := netip.ParseAddr(u.Hostname())
		if local != nil || ip.Zone() != "" || !ip.Unmap().IsLoopback() {
			return errors.New("非环回 RabbitMQ 地址必须使用 AMQPS")
		}
	}
	return nil
}

type brokerSocket struct {
	net.Conn
	active atomic.Bool
}

// AMQP 0.9.1 客户端的发布调用不读取上下文。已连接的 socket 仍需限制单次写等待。
func (s *brokerSocket) Write(data []byte) (int, error) {
	if s.active.Load() {
		if err := s.Conn.SetWriteDeadline(time.Now().Add(confirmTimeout)); err != nil {
			return 0, err
		}
	}
	return s.Conn.Write(data)
}

func connect(ctx context.Context, endpoint string) (*amqp.Connection, *brokerSocket, error) {
	var socket *brokerSocket
	opt := amqp.Config{
		Heartbeat:       10 * time.Second,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		Dial: func(network, addr string) (net.Conn, error) {
			dialer := net.Dialer{Timeout: connectTimeout}
			raw, err := dialer.DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			if err := raw.SetDeadline(time.Now().Add(connectTimeout)); err != nil {
				_ = raw.Close()
				return nil, err
			}
			socket = &brokerSocket{Conn: raw}
			return socket, nil
		},
	}
	conn, err := amqp.DialConfig(endpoint, opt)
	if err != nil {
		if socket != nil {
			_ = socket.Close()
		}
		return nil, nil, errors.New("连接 RabbitMQ 失败")
	}
	return conn, socket, nil
}

type broker struct {
	publish    *amqp.Channel
	returned   <-chan amqp.Return
	deliveries <-chan amqp.Delivery
}

func openChannels(conn *amqp.Connection) (broker, error) {
	pub, err := conn.Channel()
	if err != nil {
		return broker{}, err
	}
	// 队列容量有上限。被拒绝的消息仍留在数据库里供下轮投递。
	if _, err := pub.QueueDeclare(queueName, true, false, false, false,
		amqp.Table{
			"x-message-ttl": int32(3 * time.Minute / time.Millisecond),
			"x-max-length":  int32(128),
			"x-overflow":    "reject-publish",
		}); err != nil {
		return broker{}, err
	}
	if err := pub.Confirm(false); err != nil {
		return broker{}, err
	}
	sub, err := conn.Channel()
	if err != nil {
		return broker{}, err
	}
	if err := sub.Qos(workerCount, 0, false); err != nil {
		return broker{}, err
	}
	deliveries, err := sub.Consume(queueName, "", false, false, false, false, nil)
	if err != nil {
		return broker{}, err
	}
	return broker{publish: pub, returned: pub.NotifyReturn(make(chan amqp.Return, 1)), deliveries: deliveries}, nil
}

func (w worker) session(ctx context.Context, endpoint string) error {
	conn, socket, err := connect(ctx, endpoint)
	if err != nil {
		return err
	}
	defer socket.Close()
	stop := context.AfterFunc(ctx, func() { _ = socket.Close() })
	defer stop()
	if err := socket.SetDeadline(time.Now().Add(connectTimeout)); err != nil {
		return errors.New("设置 RabbitMQ 连接时限失败")
	}
	b, err := openChannels(conn)
	if err != nil {
		return errors.New("启动 RabbitMQ 审题通道失败")
	}
	if err := socket.SetDeadline(time.Time{}); err != nil {
		return errors.New("设置 RabbitMQ 连接时限失败")
	}
	socket.active.Store(true)
	connectionClosed := conn.NotifyClose(make(chan *amqp.Error, 1))
	work, cancel := context.WithCancel(ctx)
	var group sync.WaitGroup
	errs := make(chan error, workerCount+1)
	group.Go(func() { errs <- w.relay(work, b) })
	for range workerCount {
		group.Go(func() { errs <- w.consume(work, b.deliveries) })
	}
	select {
	case <-ctx.Done():
		err = ctx.Err()
	case <-connectionClosed:
		err = errors.New("RabbitMQ 连接已断开")
	case err = <-errs:
	}
	cancel()
	_ = socket.Close()
	group.Wait()
	return err
}

func (w worker) relay(ctx context.Context, b broker) error {
	if w.observe != nil {
		ctx = observability.WithPhaseSink(ctx, w.observe)
	}
	tick := time.NewTicker(relayInterval)
	defer tick.Stop()
	wake := w.wake
	for {
		if err := w.dispatch(ctx, b); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case _, open := <-wake:
			if !open {
				wake = nil
			}
		case <-tick.C:
		}
	}
}

func (w worker) dispatch(ctx context.Context, b broker) error {
	query, cancel := context.WithTimeout(ctx, dbTimeout)
	ids, err := w.store.Due(query, batchLimit)
	cancel()
	if err != nil {
		return errors.New("查询待投递审题任务失败")
	}
	for _, id := range ids {
		pub, cancel := context.WithTimeout(ctx, confirmTimeout)
		pub, end := phase(pub, "ai.qa.publish")
		err := b.send(pub, id)
		end(err)
		cancel()
		if err != nil {
			return err
		}
		saved, cancel := context.WithTimeout(ctx, dbTimeout)
		err = w.store.MarkPublished(saved, id)
		cancel()
		if err != nil {
			return errors.New("记录审题投递结果失败")
		}
	}
	return nil
}

func (b broker) send(ctx context.Context, id int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// 只投递内部任务编号；私有草稿、结果和认证信息仍留在数据库中。
	confirm, err := b.publish.PublishWithDeferredConfirm("", queueName, true, false, amqp.Publishing{
		ContentType:  "text/plain",
		DeliveryMode: amqp.Persistent,
		Body:         strconv.AppendInt(nil, id, 10),
	})
	if err != nil || confirm == nil {
		return errors.New("投递审题消息失败")
	}
	if ok, err := confirm.WaitContext(ctx); !ok || err != nil {
		return errors.New("审题消息未获 RabbitMQ 确认")
	}
	// mandatory 消息无可用路由时，RabbitMQ 会先返回消息再发送确认。
	select {
	case <-b.returned:
		return errors.New("审题消息没有可用队列")
	default:
		return nil
	}
}

func (w worker) consume(ctx context.Context, deliveries <-chan amqp.Delivery) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case message, ok := <-deliveries:
			if !ok {
				return errors.New("RabbitMQ 消费通道已关闭")
			}
			if err := w.handle(ctx, message.Body); err != nil {
				// 关闭该会话后 Broker 会投递未确认消息，数据库同时检查租约和尝试次数。
				return err
			}
			if err := message.Ack(false); err != nil {
				return errors.New("确认审题消息失败")
			}
		}
	}
}
