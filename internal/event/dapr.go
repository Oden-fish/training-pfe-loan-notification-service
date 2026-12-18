package event

import (
	"context"
	"errors"
	"log/slog"

	"github.com/dapr/go-sdk/service/common"
)

// DaprRoute は、Dapr のサイドカーがイベントを届けるパス。
const DaprRoute = "/dapr/events/hello"

// DaprSubscription は、Dapr の pub/sub の購読の定義を返す。
//
// Go SDK は、この定義を GET /dapr/subscribe で Dapr のサイドカーに返す(プログラムによる購読)。
// Match(CEL の式)に合うイベントだけが届くので、ほかの種類のイベントはサイドカーが捨てる。
func DaprSubscription(pubsubName, topic string) *common.Subscription {
	return &common.Subscription{
		PubsubName: pubsubName,
		Topic:      topic,
		Route:      DaprRoute,
		Match:      `event.type == "` + TypeHello + `"`,
	}
}

// DaprTopicEventHandler は、Dapr から届いたイベント(CloudEvents の structured モード)を Handler に渡す。
func DaprTopicEventHandler(h *Handler, logger *slog.Logger) common.TopicEventHandler {
	return func(ctx context.Context, te *common.TopicEvent) (retry bool, err error) {
		e := Event{ID: te.ID, Type: te.Type, Data: te.RawData}
		if err := h.Handle(ctx, e); err != nil {
			logger.Error("failed to handle event", "id", e.ID, "type", e.Type, "error", err)
			// 読めないイベントは捨てる(DROP)。メールを送れなかったときは、サイドカーに送り直してもらう(RETRY)
			return !errors.Is(err, ErrInvalidEvent), err
		}
		return false, nil
	}
}
