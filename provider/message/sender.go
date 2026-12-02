package message

import (
	"context"

	"github.com/Cotary/go-lib/common/utils"
)

// Sender 是显式注入的消息发送接口（如飞书、Telegram、AsyncSender）。
type Sender interface {
	Send(ctx context.Context, title string, zMap *utils.OrderedMap[string, string]) error
}
