package feature_test

import (
	"log/slog"
	"testing"

	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"

	"training-pfe/loan-notification-service/internal/feature"
)

func TestNotificationsEnabled(t *testing.T) {
	// プロバイダーを設定していないときは、既定値(true)になる
	flags := feature.NewFlags("test-default")
	if !flags.NotificationsEnabled(t.Context()) {
		t.Error("NotificationsEnabled() = false without a provider, want true")
	}

	// flagd の代わりに、メモリ上のプロバイダーで off にする
	provider := memprovider.NewInMemoryProvider(map[string]memprovider.InMemoryFlag{
		feature.NotificationsEnabled: {
			Key:            feature.NotificationsEnabled,
			State:          memprovider.Enabled,
			DefaultVariant: "off",
			Variants:       map[string]any{"on": true, "off": false},
		},
	})
	if err := openfeature.SetNamedProviderAndWait("test-memory", provider); err != nil {
		t.Fatalf("set provider: %v", err)
	}
	t.Cleanup(openfeature.Shutdown)

	if feature.NewFlags("test-memory").NotificationsEnabled(t.Context()) {
		t.Error("NotificationsEnabled() = true, want false")
	}
}

func TestSetupWithoutFlagd(t *testing.T) {
	t.Setenv("FLAGD_HOST", "")
	shutdown, err := feature.Setup(slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}
	shutdown()
}
