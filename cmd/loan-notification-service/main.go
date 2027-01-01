// Command loan-notification-service は、審査結果を申込者に通知するサービス。
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	daprhttp "github.com/dapr/go-sdk/service/http"
	"github.com/go-chi/chi/v5"

	"training-pfe/loan-notification-service/internal/event"
	"training-pfe/loan-notification-service/internal/feature"
	"training-pfe/loan-notification-service/internal/mail"
	"training-pfe/loan-notification-service/internal/server"
	"training-pfe/loan-notification-service/internal/telemetry"
)

const serviceName = "loan-notification-service"

// env は環境変数の値を返す。空のときは既定値(ローカルの依存サービス。compose.yaml)を返す。
func env(key, defaultValue string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return defaultValue
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("server stopped with error", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	shutdownTracing, err := telemetry.Setup(context.Background(), logger)
	if err != nil {
		return err
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := shutdownTracing(ctx); err != nil {
			logger.Warn("failed to send remaining traces", "error", err)
		}
	}()

	shutdownFlags, err := feature.Setup(logger)
	if err != nil {
		return err
	}
	defer shutdownFlags()

	handler := event.NewHandler(
		mail.Sender{
			Addr: env("SMTP_ADDR", "localhost:1025"),
			From: env("MAIL_FROM", "loan-screening@example.com"),
			To:   env("MAIL_TO", "applicant@example.com"),
		},
		feature.NewFlags(serviceName),
		logger,
	)
	addr := ":" + env("PORT", "8083")
	topic := env("LOAN_EVENTS_TOPIC", "loan-application-events")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// イベントの受け取り方。kafka(既定): Kafka から直接受け取る。dapr: Dapr の pub/sub から HTTP で受け取る
	switch mode := env("LOAN_MESSAGING", "kafka"); mode {
	case "kafka":
		return runWithKafka(ctx, logger, addr, topic, handler)
	case "dapr":
		return runWithDapr(ctx, logger, addr, topic, handler)
	default:
		return fmt.Errorf("unknown LOAN_MESSAGING %q (kafka or dapr)", mode)
	}
}

// runWithKafka は、HTTP のサーバーと Kafka の consumer を動かす。
func runWithKafka(ctx context.Context, logger *slog.Logger, addr, topic string, handler *event.Handler) error {
	consumer, err := event.NewConsumer(
		strings.Split(env("KAFKA_BOOTSTRAP_SERVERS", "localhost:9092"), ","),
		topic, serviceName, handler, logger,
	)
	if err != nil {
		return err
	}

	srv := &http.Server{
		Addr:              addr,
		Handler:           server.WithTracing(server.NewHandler(serviceName)),
		ReadHeaderTimeout: 5 * time.Second,
	}

	consumerDone := make(chan struct{})
	go func() {
		defer close(consumerDone)
		consumer.Run(ctx)
	}()

	errCh := make(chan error, 1)
	go func() {
		logger.Info("listening", "service", serviceName, "addr", addr, "messaging", "kafka")
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		logger.Info("shutting down")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err = srv.Shutdown(shutdownCtx)
	select {
	case <-consumerDone:
	case <-shutdownCtx.Done():
	}
	return err
}

// runWithDapr は、Dapr の Go SDK の HTTP サーバーを動かす。
// サイドカーが GET /dapr/subscribe で購読の定義を読み、イベントを POST /dapr/events/hello に届ける。
func runWithDapr(ctx context.Context, logger *slog.Logger, addr, topic string, handler *event.Handler) error {
	router := chi.NewRouter()
	// サイドカーがリクエストのヘッダーで渡す traceparent を読み、送ったサービスのトレースに続ける
	router.Use(server.WithTracing)
	router.Mount("/", server.NewHandler(serviceName))

	srv := daprhttp.NewServiceWithMux(addr, router)
	sub := event.DaprSubscription(env("DAPR_PUBSUB_NAME", "loan-pubsub"), topic)
	if err := srv.AddTopicEventHandler(sub, event.DaprTopicEventHandler(handler, logger)); err != nil {
		return fmt.Errorf("add topic event handler: %w", err)
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("listening", "service", serviceName, "addr", addr, "messaging", "dapr",
			"pubsub", sub.PubsubName, "topic", sub.Topic)
		errCh <- srv.Start()
	}()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		logger.Info("shutting down")
	}
	return srv.GracefulStop()
}
