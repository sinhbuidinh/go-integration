package worker

import (
	"context"
	"encoding/json"
	"errors"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"integration-hub/internal/obs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	amqp "github.com/rabbitmq/amqp091-go"
	"golang.org/x/sync/errgroup"
)

const (
	exchange = "hub.events"
	queue    = "hub.process"
	route    = "event.received"
)

func topology(ch *amqp.Channel) error {
	if err := ch.ExchangeDeclare(exchange, "direct", true, false, false, false, nil); err != nil {
		return err
	}
	// Infrastructure redeliveries must not exhaust a broker-side delivery limit.
	if _, err := ch.QueueDeclare(queue, true, false, false, false, amqp.Table{"x-queue-type": "quorum", "x-delivery-limit": int32(-1)}); err != nil {
		return err
	}
	return ch.QueueBind(queue, route, exchange, false, nil)
}

func publisher(ch *amqp.Channel) (publishFunc, error) {
	if err := ch.Confirm(false); err != nil {
		return nil, err
	}
	returns := ch.NotifyReturn(make(chan amqp.Return, 1))
	// One in flight. RabbitMQ returns unroutable mandatory messages before
	// confirming them, so check the buffered return after every confirmation.
	return func(ctx context.Context, m message) error {
		body, err := json.Marshal(m)
		if err != nil {
			return err
		}
		confirmation, err := ch.PublishWithDeferredConfirmWithContext(ctx, exchange, route, true, false, amqp.Publishing{
			CorrelationId: obs.ID(ctx), Headers: amqp.Table{"traceparent": obs.Parent(ctx)}, Timestamp: time.Now(),
			DeliveryMode: amqp.Persistent, ContentType: "application/json", Body: body})
		if err != nil {
			return err
		}
		ok, err := confirmation.WaitContext(ctx)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("negative publisher confirmation")
		}
		select {
		case <-returns:
			return errors.New("routing failed or channel closed")
		default:
			return nil
		}
	}, nil
}

func relay(ready *atomic.Pointer[amqp.Channel], ctx context.Context, db database, ch *amqp.Channel) error {
	publish, err := publisher(ch)
	if err != nil {
		return err
	}
	ready.Store(ch)
	defer ready.Store(nil)
	closed := ch.NotifyClose(make(chan *amqp.Error, 1))
	for ctx.Err() == nil {
		op, cancel := context.WithTimeout(ctx, 5*time.Second)
		sent, err := publishNext(op, db, publish)
		cancel()
		if err != nil {
			return err
		}
		if !sent {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-closed:
				return amqp.ErrClosed
			case <-time.After(250 * time.Millisecond):
			}
		}
	}
	return ctx.Err()
}

func handle(ctx context.Context, db database, log *slog.Logger, timeout time.Duration, d amqp.Delivery) error {
	var m message
	if json.Unmarshal(d.Body, &m) != nil || m.EventID <= 0 || m.Attempt < 1 || m.Attempt > maxAttempts {
		log.Warn("rejecting malformed delivery")
		return d.Reject(false)
	}
	parent, _ := d.Headers["traceparent"].(string)
	ctx, span := obs.Start(ctx, d.CorrelationId, parent, "event.process", trace.SpanKindConsumer)
	defer span.End()
	log = obs.Logger(ctx, log)
	start := time.Now()
	obs.Active.Inc()
	defer obs.Active.Dec()
	outcome, err := dispatch(ctx, db, log, timeout, m)
	if err != nil {
		outcome = "error"
	}
	obs.Jobs.WithLabelValues(outcome).Observe(time.Since(start).Seconds())
	if err != nil || outcome == "failed" {
		span.SetStatus(codes.Error, "processing failed")
	}
	if err != nil {
		log.Warn("processing interrupted", "event_id", m.EventID, "attempt", m.Attempt)
		return err
	}
	log.Info("event outcome", "event_id", m.EventID, "attempt", m.Attempt, "outcome", outcome)
	return d.Ack(false)
}

func consume(ready *atomic.Pointer[amqp.Channel], ctx context.Context, db database, ch *amqp.Channel, log *slog.Logger, count int, timeout time.Duration) error {
	if err := ch.Qos(count, 0, false); err != nil {
		return err
	}
	deliveries, err := ch.Consume(queue, "", false, false, false, false, nil)
	if err != nil {
		return err
	}
	ready.Store(ch)
	defer ready.Store(nil)
	group, ctx := errgroup.WithContext(ctx)
	for range count {
		group.Go(func() error {
			for {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case d, ok := <-deliveries:
					if !ok {
						return amqp.ErrClosed
					}
					if ctx.Err() != nil {
						return ctx.Err()
					}
					if err := handle(ctx, db, log, timeout, d); err != nil {
						return err
					}
				}
			}
		})
	}
	return group.Wait()
}

type channelTask func(context.Context, *amqp.Channel) error

func session(ctx context.Context, url string, run channelTask) error {
	var stop func() bool
	conn, err := amqp.DialConfig(url, amqp.Config{Heartbeat: 10 * time.Second, Dial: func(network, address string) (net.Conn, error) {
		dialer := net.Dialer{Timeout: 3 * time.Second}
		socket, err := dialer.DialContext(ctx, network, address)
		if err == nil {
			stop = context.AfterFunc(ctx, func() { socket.Close() })
			err = socket.SetDeadline(time.Now().Add(5 * time.Second))
			if err != nil {
				socket.Close()
			}
		}
		return socket, err
	}})
	if stop != nil {
		defer stop()
	}
	if err != nil {
		return err
	}
	defer func() { conn.CloseDeadline(time.Now().Add(time.Second)) }()
	ch, err := conn.Channel()
	if err != nil {
		return err
	}
	if err = topology(ch); err != nil {
		return err
	}
	return run(ctx, ch)
}

type Health struct {
	publisher, consumer atomic.Pointer[amqp.Channel]
}

func (h *Health) Probes(root context.Context, db *pgxpool.Pool) http.Handler {
	mux := http.NewServeMux()
	live := func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }
	mux.HandleFunc("GET /health/startup", live)
	mux.HandleFunc("GET /health/live", live)
	mux.HandleFunc("GET /health/ready", func(w http.ResponseWriter, r *http.Request) {
		p, c := h.publisher.Load(), h.consumer.Load()
		if root.Err() != nil || p == nil || c == nil || p.IsClosed() || c.IsClosed() {
			w.WriteHeader(503)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if _, err := db.Exec(ctx, obs.SchemaProbe); err != nil || root.Err() != nil {
			w.WriteHeader(503)
			return
		}
		live(w, r)
	})
	return mux
}

func (h *Health) Serve(ctx context.Context, db database, log *slog.Logger, count int, timeout time.Duration) error {
	url := os.Getenv("AMQP_URL")
	if url == "" {
		return errors.New("AMQP_URL is required")
	}
	var group errgroup.Group
	for role, run := range map[string]channelTask{
		"publisher": func(ctx context.Context, ch *amqp.Channel) error { return relay(&h.publisher, ctx, db, ch) },
		"consumer": func(ctx context.Context, ch *amqp.Channel) error {
			return consume(&h.consumer, ctx, db, ch, log, count, timeout)
		},
	} {
		group.Go(func() error {
			for attempt := 1; ctx.Err() == nil; attempt = min(attempt+1, 5) {
				started := time.Now()
				err := session(ctx, url, run)
				if ctx.Err() != nil {
					break
				}
				if time.Since(started) > 30*time.Second {
					attempt = 1
				}
				delay := backoff(attempt)
				log.Warn("worker session interrupted", "role", role, "retry_in", delay, "error_type", errorKind(err))
				select {
				case <-ctx.Done():
					return nil
				case <-time.After(delay):
				}
			}
			return nil
		})
	}
	return group.Wait()
}

// Never log the connection URL or raw database details.
func errorKind(err error) string {
	var broker *amqp.Error
	var network net.Error
	switch {
	case errors.As(err, &broker):
		return "broker"
	case errors.As(err, &network):
		return "network"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	default:
		return "check database, migrations and broker configuration"
	}
}
