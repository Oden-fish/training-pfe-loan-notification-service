package event_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"

	"training-pfe/loan-notification-service/internal/event"
)

const topic = "loan-application-events"

// fakeNotifier は、送られた通知の本文を記録する。"fail" という本文のときは失敗する。
type fakeNotifier struct {
	bodies chan string
}

func (f *fakeNotifier) Notify(_ context.Context, _, body string) error {
	if body == "fail" {
		return errors.New("smtp is down")
	}
	f.bodies <- body
	return nil
}

// kfake(メモリ上で動く Kafka の模擬)にイベントを送り、通知が送られることを確認する。
func TestConsumerSendsNotifications(t *testing.T) {
	cluster, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.SeedTopics(1, topic))
	if err != nil {
		t.Fatalf("start kfake: %v", err)
	}
	t.Cleanup(cluster.Close)

	notifier := &fakeNotifier{bodies: make(chan string, 10)}
	consumer, err := event.NewConsumer(cluster.ListenAddrs(), topic, "test", notifier, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("NewConsumer: %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		consumer.Run(ctx)
	}()

	produce(t, cluster.ListenAddrs(),
		record(event.TypeHello, `{"message":"first"}`),
		record(event.TypeHello, `not json`),            // 読めないイベントは飛ばす
		record(event.TypeHello, `{"message":"fail"}`),  // 通知に失敗しても止まらない
		record("loan.other.v1", `{"message":"other"}`), // ほかの種類は無視する
		record(event.TypeHello, `{"message":"last"}`),
	)

	for _, want := range []string{"first", "last"} {
		select {
		case got := <-notifier.bodies:
			if got != want {
				t.Errorf("body = %q, want %q", got, want)
			}
		case <-time.After(30 * time.Second):
			t.Fatalf("notification %q was not sent", want)
		}
	}

	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after the context was canceled")
	}
}

func record(eventType, data string) *kgo.Record {
	return &kgo.Record{
		Topic: topic,
		Value: []byte(data),
		Headers: []kgo.RecordHeader{
			{Key: "ce_specversion", Value: []byte("1.0")},
			{Key: "ce_type", Value: []byte(eventType)},
			{Key: "ce_source", Value: []byte("/test")},
			{Key: "ce_id", Value: []byte("evt-test")},
			{Key: "content-type", Value: []byte("application/json")},
		},
	}
}

func produce(t *testing.T, brokers []string, records ...*kgo.Record) {
	t.Helper()
	client, err := kgo.NewClient(kgo.SeedBrokers(brokers...))
	if err != nil {
		t.Fatalf("create producer: %v", err)
	}
	defer client.Close()
	if err := client.ProduceSync(t.Context(), records...).FirstErr(); err != nil {
		t.Fatalf("produce: %v", err)
	}
}
