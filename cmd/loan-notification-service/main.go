// Command loan-notification-service は、審査結果を申込者に通知するサービス。
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"training-pfe/loan-notification-service/internal/event"
	"training-pfe/loan-notification-service/internal/mail"
	"training-pfe/loan-notification-service/internal/server"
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
	consumer, err := event.NewConsumer(
		strings.Split(env("KAFKA_BOOTSTRAP_SERVERS", "localhost:9092"), ","),
		env("LOAN_EVENTS_TOPIC", "loan-application-events"),
		serviceName,
		mail.Sender{
			Addr: env("SMTP_ADDR", "localhost:1025"),
			From: env("MAIL_FROM", "loan-screening@example.com"),
			To:   env("MAIL_TO", "applicant@example.com"),
		},
		logger,
	)
	if err != nil {
		return err
	}

	srv := &http.Server{
		Addr:              ":" + env("PORT", "8083"),
		Handler:           server.NewHandler(serviceName),
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	consumerDone := make(chan struct{})
	go func() {
		defer close(consumerDone)
		consumer.Run(ctx)
	}()

	errCh := make(chan error, 1)
	go func() {
		logger.Info("listening", "service", serviceName, "addr", srv.Addr)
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
