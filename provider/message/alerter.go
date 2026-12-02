package message

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/Cotary/go-lib/common/appctx"
	"github.com/Cotary/go-lib/common/utils"
	"github.com/Cotary/go-lib/log/handler"
)

// senderAlerter 将显式注入的 message.Sender 适配为 log/handler.Alerter。
type senderAlerter struct {
	sender Sender
}

// NewAlerter 将 message.Sender（如 AsyncSender / LarkSender / TgSender）适配为 slog 告警出口。
//
// 仅在需要进程内直推告警（如单机部署）时，在 main 组装 slog.Handler 时挂载：
//
//	handler.NewAlert(message.NewAlerter(asyncSender))
func NewAlerter(sender Sender) handler.Alerter {
	if sender == nil {
		return nil
	}
	return &senderAlerter{sender: sender}
}

func (a *senderAlerter) Send(ctx context.Context, alert handler.Alert) error {
	zMap := utils.NewOrderedMap[string, string]()

	id := appctx.OrDefault(ctx)
	if id.Service != "" {
		zMap.Set("service", id.Service)
	}
	if id.Env != "" {
		zMap.Set("env", id.Env)
	}
	if !alert.Time.IsZero() {
		zMap.Set("time", alert.Time.Format(time.RFC3339))
	}
	for _, attr := range alert.Attrs {
		appendAttr(zMap, "", attr)
	}

	title := alert.Title
	if title == "" {
		title = "Application Alert"
	}
	return a.sender.Send(ctx, title, zMap)
}

func appendAttr(zMap *utils.OrderedMap[string, string], prefix string, attr slog.Attr) {
	val := attr.Value.Resolve()
	key := attr.Key
	if prefix != "" && key != "" {
		key = prefix + "." + key
	} else if prefix != "" {
		key = prefix
	}

	if val.Kind() == slog.KindGroup {
		for _, child := range val.Group() {
			appendAttr(zMap, key, child)
		}
		return
	}
	if key == "" {
		return
	}
	zMap.Set(key, fmt.Sprint(val.Any()))
}
