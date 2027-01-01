package event

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/plugin/kotel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// Consumer は、Kafka からイベントを直接受け取り、Handler に渡す。
type Consumer struct {
	client  *kgo.Client
	handler *Handler
	tracer  *kotel.Tracer
	logger  *slog.Logger
}

// NewConsumer は Consumer を作る。Kafka への接続は Run で始まるので、Kafka がまだ起動していなくても失敗しない。
func NewConsumer(brokers []string, topic, group string, handler *Handler, logger *slog.Logger) (*Consumer, error) {
	// メッセージのヘッダーの traceparent を読み、送ったサービスのトレースに続ける(設定は telemetry.Setup)
	tracer := kotel.NewTracer(kotel.ConsumerGroup(group))
	client, err := kgo.NewClient(
		kgo.WithHooks(kotel.NewKotel(kotel.WithTracer(tracer)).Hooks()...),
		kgo.SeedBrokers(brokers...),
		kgo.ConsumeTopics(topic),
		kgo.ConsumerGroup(group),
		// 初めて起動したときは、トピックの先頭から読む
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
	)
	if err != nil {
		return nil, fmt.Errorf("create kafka client: %w", err)
	}
	return &Consumer{client: client, handler: handler, tracer: tracer, logger: logger}, nil
}

// Run は、ctx が終わるまでイベントを受け取り続ける。
func (c *Consumer) Run(ctx context.Context) {
	defer c.client.Close()
	for {
		fetches := c.client.PollFetches(ctx)
		if ctx.Err() != nil || fetches.IsClientClosed() {
			return
		}
		fetches.EachError(func(topic string, partition int32, err error) {
			c.logger.Error("failed to fetch events", "topic", topic, "partition", partition, "error", err)
		})
		fetches.EachRecord(func(r *kgo.Record) {
			c.process(ctx, r)
		})
	}
}

// process は、1 件のメッセージを処理する。処理の時間と結果を、トレースに記録する。
func (c *Consumer) process(ctx context.Context, r *kgo.Record) {
	// r.Context は、受け取ったときに kotel がトレースの情報を入れたもの。終了の合図は ctx から受け取る
	r.Context = trace.ContextWithSpanContext(ctx, trace.SpanContextFromContext(r.Context))
	spanCtx, span := c.tracer.WithProcessSpan(r)
	defer span.End()

	e := fromRecord(r)
	// 1 件の失敗で受信が止まらないように、記録だけして次に進む
	if err := c.handler.Handle(spanCtx, e); err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "failed to handle event")
		c.logger.Error("failed to handle event", "id", e.ID, "type", e.Type, "error", err)
	}
}

// fromRecord は、CloudEvents の Kafka 用の binary モード(属性がヘッダーに入っている)のメッセージを読む。
func fromRecord(r *kgo.Record) Event {
	e := Event{Data: r.Value}
	for _, h := range r.Headers {
		switch h.Key {
		case "ce_id":
			e.ID = string(h.Value)
		case "ce_type":
			e.Type = string(h.Value)
		}
	}
	return e
}
