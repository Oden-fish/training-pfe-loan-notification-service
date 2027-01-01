// Package event は、イベントを受け取って通知を送る処理をまとめる。
//
// イベントの受け取り方は 2 通りある。どちらも同じ Handler を呼ぶ。
//   - Kafka から直接受け取る(Consumer。既定)
//   - Dapr の pub/sub から HTTP で受け取る(DaprSubscription。Ch7)
package event

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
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

// Flags は、機能フラグ(OpenFeature)を評価する。
type Flags interface {
	// NotificationsEnabled は、通知のメールを送るかどうかを返す。
	NotificationsEnabled(ctx context.Context) bool
}

// ErrInvalidEvent は、読めないイベントを受け取ったことを表す。送り直しても読めないので、再試行しない。
var ErrInvalidEvent = errors.New("invalid event")

// Handler は、イベントを受け取って通知を送る。
type Handler struct {
	notifier Notifier
	flags    Flags
	logger   *slog.Logger
}

// NewHandler は Handler を作る。
func NewHandler(notifier Notifier, flags Flags, logger *slog.Logger) *Handler {
	return &Handler{notifier: notifier, flags: flags, logger: logger}
}

// Handle は、1 件のイベントを処理する。ほかの種類のイベントは無視する。
func (h *Handler) Handle(ctx context.Context, e Event) error {
	if e.Type != TypeHello {
		return nil // ほかの種類のイベントは扱わない
	}
	var hello Hello
	if err := json.Unmarshal(e.Data, &hello); err != nil {
		return fmt.Errorf("%w: decode data: %w", ErrInvalidEvent, err)
	}
	if hello.Message == "" {
		return fmt.Errorf("%w: message is empty", ErrInvalidEvent)
	}
	if !h.flags.NotificationsEnabled(ctx) {
		// 機能フラグ notificationsEnabled が off のときは、メールを送らずに受け取ったことだけを記録する
		h.logger.Info("notification skipped (feature flag notificationsEnabled is off)", "id", e.ID)
		return nil
	}
	if err := h.notify(ctx, hello.Message); err != nil {
		return fmt.Errorf("notify: %w", err)
	}
	h.logger.Info("notification sent", "id", e.ID)
	return nil
}

// notify は、通知を送る。かかった時間を、トレースに 1 つの区間(span)として記録する。
func (h *Handler) notify(ctx context.Context, body string) error {
	ctx, span := otel.Tracer("training-pfe/loan-notification-service").Start(ctx, "send notification")
	defer span.End()
	if err := h.notifier.Notify(ctx, "与信審査アプリからのお知らせ", body); err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "failed to send notification")
		return err
	}
	return nil
}
