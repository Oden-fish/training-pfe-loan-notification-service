// Package event は、Kafka からイベントを受け取る処理をまとめる。
package event

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/twmb/franz-go/pkg/kgo"
)

// TypeHello は、Hello World のイベントの種類(CloudEvents の type)。
const TypeHello = "loan.hello.v1"

// Event は、受け取ったイベント(CloudEvents)のうち、このサービスで使う部分。
type Event struct {
	ID   string
	Type string
	Data []byte
}

// Hello は、Hello World のイベントのデータ。
type Hello struct {
	Message string `json:"message"`
}

// Notifier は、申込者への通知を送る。
type Notifier interface {
	Notify(ctx context.Context, subject, body string) error
}

// Consumer は、Kafka のイベントを受け取り、通知を送る。
type Consumer struct {
	client   *kgo.Client
	notifier Notifier
	logger   *slog.Logger
}

// NewConsumer は Consumer を作る。Kafka への接続は Run で始まるので、Kafka がまだ起動していなくても失敗しない。
func NewConsumer(brokers []string, topic, group string, notifier Notifier, logger *slog.Logger) (*Consumer, error) {
	client, err := kgo.NewClient(
		kgo.SeedBrokers(brokers...),
		kgo.ConsumeTopics(topic),
		kgo.ConsumerGroup(group),
		// 初めて起動したときは、トピックの先頭から読む
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
	)
	if err != nil {
		return nil, fmt.Errorf("create kafka client: %w", err)
	}
	return &Consumer{client: client, notifier: notifier, logger: logger}, nil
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
			e := fromRecord(r)
			// 1 件の失敗で受信が止まらないように、記録だけして次に進む
			if err := c.handle(ctx, e); err != nil {
				c.logger.Error("failed to handle event", "id", e.ID, "type", e.Type, "error", err)
			}
		})
	}
}

func (c *Consumer) handle(ctx context.Context, e Event) error {
	if e.Type != TypeHello {
		return nil // ほかの種類のイベントは扱わない
	}
	var hello Hello
	if err := json.Unmarshal(e.Data, &hello); err != nil {
		return fmt.Errorf("decode data: %w", err)
	}
	if hello.Message == "" {
		return errors.New("message is empty")
	}
	if err := c.notifier.Notify(ctx, "与信審査アプリからのお知らせ", hello.Message); err != nil {
		return fmt.Errorf("notify: %w", err)
	}
	c.logger.Info("notification sent", "id", e.ID)
	return nil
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
