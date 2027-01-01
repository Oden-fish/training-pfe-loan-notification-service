// Package telemetry は、トレース(OpenTelemetry)の設定をまとめる。
//
// 送り先は環境変数 OTEL_EXPORTER_OTLP_ENDPOINT、サービスの名前は OTEL_SERVICE_NAME で決まる(OpenTelemetry の SDK が読む)。
// クラスターでは、OpenTelemetry Operator が Pod にこれらの環境変数を入れる。
// 送り先が無いとき(ローカルで起動したときなど)は、トレースを記録しない。
package telemetry

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// Setup は、トレースの送信を始める。戻り値の関数は、終了のときに呼ぶ(まだ送っていないトレースを送る)。
//
// 送信は裏で行うので、送り先がまだ起動していなくても失敗しない。
func Setup(ctx context.Context, logger *slog.Logger) (shutdown func(context.Context) error, err error) {
	// ほかのサービスから受け取った traceparent を読み、次のサービスに渡す
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))

	endpoint := os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")
	if endpoint == "" {
		logger.Info("tracing: OTEL_EXPORTER_OTLP_ENDPOINT is not set, tracing is off")
		return func(context.Context) error { return nil }, nil
	}
	exporter, err := otlptracehttp.New(ctx)
	if err != nil {
		return nil, fmt.Errorf("create otlp exporter: %w", err)
	}
	// サービスの名前などの属性(resource)と、記録する割合(sampler)は、環境変数から読む
	provider := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exporter))
	otel.SetTracerProvider(provider)
	logger.Info("tracing: sending traces", "endpoint", endpoint)
	return provider.Shutdown, nil
}
