package event_test

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	daprhttp "github.com/dapr/go-sdk/service/http"
	"github.com/go-chi/chi/v5"

	"training-pfe/loan-notification-service/internal/event"
)

// Dapr のサイドカーの代わりに、structured モードの CloudEvents を POST して、通知が送られることを確認する。
func TestDaprTopicEventHandler(t *testing.T) {
	notifier := &fakeNotifier{bodies: make(chan string, 10)}
	logger := slog.New(slog.DiscardHandler)
	handler := event.NewHandler(notifier, fakeFlags{notifications: true}, logger)

	router := chi.NewRouter()
	svc := daprhttp.NewServiceWithMux(":0", router)
	if err := svc.AddTopicEventHandler(event.DaprSubscription("loan-pubsub", "loan-application-events"),
		event.DaprTopicEventHandler(handler, logger)); err != nil {
		t.Fatalf("AddTopicEventHandler: %v", err)
	}
	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)

	tests := []struct {
		name       string
		data       string
		wantStatus string // Dapr に返す処理の結果
		wantBody   string // 空のときは、通知を送らない
	}{
		{name: "success", data: `{"message":"from dapr"}`, wantStatus: "SUCCESS", wantBody: "from dapr"},
		{name: "invalid event is dropped", data: `{"message":""}`, wantStatus: "DROP"},
		{name: "notify failure is retried", data: `{"message":"fail"}`, wantStatus: "RETRY"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ce := `{"specversion":"1.0","id":"evt-dapr","type":"` + event.TypeHello + `","source":"/test",` +
				`"datacontenttype":"application/json","topic":"loan-application-events","pubsubname":"loan-pubsub",` +
				`"data":` + tt.data + `}`
			res, err := http.Post(srv.URL+event.DaprRoute, "application/cloudevents+json", strings.NewReader(ce))
			if err != nil {
				t.Fatalf("POST: %v", err)
			}
			t.Cleanup(func() { _ = res.Body.Close() })

			var body struct {
				Status string `json:"status"`
			}
			if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if body.Status != tt.wantStatus {
				t.Errorf("status = %q, want %q", body.Status, tt.wantStatus)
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

func TestDaprSubscription(t *testing.T) {
	sub := event.DaprSubscription("loan-pubsub", "loan-application-events")
	if sub.Route != event.DaprRoute {
		t.Errorf("Route = %q, want %q", sub.Route, event.DaprRoute)
	}
	if want := `event.type == "loan.hello.v1"`; sub.Match != want {
		t.Errorf("Match = %q, want %q", sub.Match, want)
	}
}
