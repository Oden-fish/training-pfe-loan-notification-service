package event_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"training-pfe/loan-notification-service/internal/event"
)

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

// fakeFlags は、機能フラグの値を固定で返す。
type fakeFlags struct {
	notifications bool
}

func (f fakeFlags) NotificationsEnabled(context.Context) bool { return f.notifications }

func TestHandler(t *testing.T) {
	tests := []struct {
		name          string
		notifications bool
		event         event.Event
		wantBody      string // 空のときは、通知を送らない
		wantInvalid   bool   // 読めないイベントのエラー(ErrInvalidEvent)になる
		wantErr       bool
	}{
		{name: "sends", notifications: true, event: hello(`{"message":"hi"}`), wantBody: "hi"},
		{name: "skips when the flag is off", notifications: false, event: hello(`{"message":"hi"}`)},
		{name: "ignores other types", notifications: true, event: event.Event{ID: "e", Type: "loan.other.v1", Data: []byte(`{}`)}},
		{name: "invalid json", notifications: true, event: hello(`not json`), wantInvalid: true, wantErr: true},
		{name: "empty message", notifications: true, event: hello(`{"message":""}`), wantInvalid: true, wantErr: true},
		{name: "notify fails", notifications: true, event: hello(`{"message":"fail"}`), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			notifier := &fakeNotifier{bodies: make(chan string, 1)}
			h := event.NewHandler(notifier, fakeFlags{notifications: tt.notifications}, slog.New(slog.DiscardHandler))

			err := h.Handle(t.Context(), tt.event)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if got := errors.Is(err, event.ErrInvalidEvent); got != tt.wantInvalid {
				t.Errorf("errors.Is(err, ErrInvalidEvent) = %v, want %v", got, tt.wantInvalid)
			}
			select {
			case got := <-notifier.bodies:
				if got != tt.wantBody {
					t.Errorf("body = %q, want %q", got, tt.wantBody)
				}
			default:
				if tt.wantBody != "" {
					t.Errorf("notification %q was not sent", tt.wantBody)
				}
			}
		})
	}
}

func hello(data string) event.Event {
	return event.Event{ID: "evt-test", Type: event.TypeHello, Data: []byte(data)}
}
