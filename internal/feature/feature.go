// Package feature は、機能フラグ(OpenFeature)の評価をまとめる。
//
// フラグの値は flagd が返す。環境変数 FLAGD_HOST が無いとき(ローカルで flagd を起動していないときなど)は
// flagd に接続せず、すべてのフラグがコードに書いた既定値になる。
package feature

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	flagd "github.com/open-feature/go-sdk-contrib/providers/flagd/pkg"
	"github.com/open-feature/go-sdk/openfeature"
)

// フラグの名前。flagd のフラグの定義(training-pfe-helm-loan-screening-application の values.yaml)と合わせる。
const (
	// NotificationsEnabled が off のときは、通知のメールを送らない。
	NotificationsEnabled = "notificationsEnabled"
)

// Setup は、flagd をフラグの提供元(provider)に設定する。戻り値の関数は、終了のときに呼ぶ。
//
// flagd の接続先は、flagd のプロバイダーが環境変数(FLAGD_HOST、FLAGD_PORT など)から読む。
// 接続は裏で行うので、flagd がまだ起動していなくても失敗しない(つながるまではフラグの既定値を使う)。
func Setup(logger *slog.Logger) (shutdown func(), err error) {
	host := os.Getenv("FLAGD_HOST")
	if host == "" {
		logger.Info("feature flags: FLAGD_HOST is not set, using default values")
		return func() {}, nil
	}
	provider, err := flagd.NewProvider()
	if err != nil {
		return nil, fmt.Errorf("create flagd provider: %w", err)
	}
	if err := openfeature.SetProvider(provider); err != nil {
		return nil, fmt.Errorf("set flagd provider: %w", err)
	}
	logger.Info("feature flags: using flagd", "host", host)
	return openfeature.Shutdown, nil
}

// Flags は、このサービスで使うフラグを評価する。
type Flags struct {
	client *openfeature.Client
}

// NewFlags は Flags を作る。name は OpenFeature のクライアントの名前(サービスの名前)。
func NewFlags(name string) *Flags {
	return &Flags{client: openfeature.NewClient(name)}
}

// NotificationsEnabled は、通知のメールを送るかどうかを返す。評価できないとき(flagd に接続できないなど)は true。
func (f *Flags) NotificationsEnabled(ctx context.Context) bool {
	return f.client.Boolean(ctx, NotificationsEnabled, true, openfeature.EvaluationContext{})
}
