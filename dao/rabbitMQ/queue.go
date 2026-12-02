package rabbitMQ

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/Cotary/go-lib/common/defined"
	"github.com/Cotary/go-lib/common/utils"
	e "github.com/Cotary/go-lib/err"
	"github.com/google/uuid"
	"github.com/rabbitmq/amqp091-go"
)

//RabbitMQ 的 TTL 是基于队列头部消息来检查的。如果队列前面有过期时间很长的消息，后面过期时间短的消息，那么短消息的 TTL 可能不会立即生效。这是因为 RabbitMQ 只有在队头消息过期后，才会检查下一个。

// QueueConfig 包含交换机和队列配置
type QueueConfig struct {
	ExchangeName string
	ExchangeType string // 添加交换机类型
	RouteKey     string
	QueueName    string
	QueueType    string
	Prefetch     int // 消费者预取数量，默认 1

	// 延迟队列相关配置（可选）
	MaxDelay time.Duration
}

const (
	MaxDelayMs         = (1 << 32) - 1   // 2的32次方-1 ,最大延迟时间(毫秒)
	DelayField         = "x-delay"       // 延迟字段
	RetryCountField    = "x-retry-count" // 重试次数字段
	DelayedTypeField   = "x-delayed-type"
	DelayedTypeMessage = "x-delayed-message"
	QueueTypeField     = "x-queue-type"
	QueueTypeQuorum    = "quorum"
)

var DefaultMaxDelay = time.Duration(MaxDelayMs) * time.Millisecond

type ConsumeHandler func(ctx context.Context, msg *Delivery) error

// NewQueue 创建工作模式通道，使用通道池获取通道
func NewQueue(conn *Connect, config QueueConfig) (*Queue, error) {
	ch, err := conn.GetCh()
	if err != nil {
		return nil, e.Err(err)
	}
	defer ch.Close()

	// 默认交换机类型
	if config.ExchangeType == "" {
		config.ExchangeType = amqp091.ExchangeDirect
	}
	// 默认队列类型
	if config.QueueType == "" {
		config.QueueType = QueueTypeQuorum
	}

	// 声明业务交换机
	exchangeType := config.ExchangeType
	exchangeArgs := amqp091.Table{}
	if config.MaxDelay > 0 {
		exchangeType = DelayedTypeMessage
		exchangeArgs[DelayedTypeField] = config.ExchangeType //延迟插件中，这个来标识实际的类型
	}
	err = ch.ExchangeDeclare(
		config.ExchangeName,
		exchangeType,
		true,  // durable
		false, // autoDelete
		false, // internal
		false, // noWait
		exchangeArgs,
	)
	if err != nil {
		return nil, e.Err(err)
	}

	// 声明业务队列
	queueArgs := amqp091.Table{QueueTypeField: config.QueueType}
	_, err = ch.QueueDeclare(
		config.QueueName,
		true,  // durable
		false, // autoDelete
		false, // exclusive
		false, // noWait
		queueArgs,
	)
	if err != nil {
		return nil, e.Err(err)
	}

	// 绑定业务队列到业务交换机
	err = ch.QueueBind(
		config.QueueName,
		config.RouteKey,
		config.ExchangeName,
		false,
		nil,
	)
	if err != nil {
		return nil, e.Err(err)
	}

	return &Queue{
		QueueConfig: config,
		Connect:     conn,
	}, nil
}

// Queue 表示工作通道结构体
type Queue struct {
	QueueConfig
	*Connect
}

// SendMessages 发送消息到队列并返回未成功的消息列表
func (c *Queue) SendMessages(ctx context.Context, messages []amqp091.Publishing) ([]amqp091.Publishing, error) {
	ch, err := c.GetCh()
	if err != nil {
		return messages, e.Err(err)
	}
	defer func() {
		_ = ch.Close()
	}()

	// 开启确认模式
	err = ch.Confirm(false)
	if err != nil {
		return messages, e.Err(err)
	}

	// 确认通道
	//returns := ch.NotifyReturn(make(chan amqp091.Return, len(messages)))
	confirms := ch.NotifyPublish(make(chan amqp091.Confirmation, len(messages)))

	// 批量发送消息
	for i := range messages {
		//if messages[i].Headers == nil {
		// messages[i].Headers = amqp091.Table{}
		//}
		//messages[i].Headers["__idx"] = i
		messages[i].DeliveryMode = amqp091.Persistent //消息持久化

		err = ch.Publish(
			c.ExchangeName, // 交换机
			c.RouteKey,     // 路由键（队列名称）
			false,          //mandatory 是否强制发送,配合returns
			false,          //immediate 是否立即发送
			messages[i],
		)
		if err != nil {
			return messages, e.Err(err)
		}
	}

	timeout := 5 * time.Second
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	// 等待确认
	var failed []amqp091.Publishing
	for i := 0; i < len(messages); i++ {
		select {
		//case ret := <-returns:
		//	if rawIdx, ok := ret.Headers["__idx"]; ok {
		//		failed = append(failed, messages[int(utils.AnyToInt(rawIdx))])
		//	} else {
		//		failed = append(failed, returnToPublishing(ret))
		//	}
		case confirm, ok := <-confirms:
			if !ok {
				// confirms 通道被关闭：把剩余都算失败
				for j := i; j < len(messages); j++ {
					failed = append(failed, messages[j])
				}
				return failed, fmt.Errorf("confirm channel closed unexpectedly")
			}
			if !confirm.Ack {
				// ack=false，也算失败
				idx := int(confirm.DeliveryTag - 1) //必须使用新的channel: DeliveryTag 并不是从 1 开始严格对应你这批消息的下标，而是 channel 级别的全局递增序号。
				failed = append(failed, messages[idx])
			}
		case <-timer.C:
			// 超时：剩余所有未确认的都当失败
			//可以放心这么写，因为 AMQP 的 Publisher‐Confirm 本身就是「严格按发送顺序」来回送 Ack/Nack 的。底层有这么几个保证：
			//1.每次 ch.Publish 之后，ch.NextPublishSeqNo 单调自增，从 1 开始。
			//2.服务器端收到消息后，会生成一个对应的 Confirmation，并且「按序」推回客户端。
			//3.Go 客户端的 NotifyPublish chan 就是把这些按序的 Confirmation 发给你。
			for j := i; j < len(messages); j++ {
				failed = append(failed, messages[j])
			}
			return failed, fmt.Errorf("publish confirm timeout after %s", timeout)
		case <-ctx.Done():
			return messages, e.Err(ctx.Err())
		}
	}

	if len(failed) > 0 {
		return failed, fmt.Errorf("some messages failed to deliver")
	}

	return nil, nil
}

// SendMessagesTx 使用事务模式发送消息到队列
// 事务模式保证所有消息要么全部成功，要么全部失败（原子性）
// 注意：事务模式性能较低，建议仅在需要严格原子性的场景使用
func (c *Queue) SendMessagesTx(ctx context.Context, messages []amqp091.Publishing) error {
	ch, err := c.GetCh()
	if err != nil {
		return e.Err(err)
	}
	defer func() {
		_ = ch.Close()
	}()

	// 开启事务模式
	err = ch.Tx()
	if err != nil {
		return e.Err(err)
	}

	// 批量发送消息
	for i := range messages {
		messages[i].DeliveryMode = amqp091.Persistent //消息持久化

		err = ch.Publish(
			c.ExchangeName, // 交换机
			c.RouteKey,     // 路由键（队列名称）
			false,          //mandatory 是否强制发送
			false,          //immediate 是否立即发送
			messages[i],
		)
		if err != nil {
			// 发送失败，回滚事务
			_ = ch.TxRollback()
			return e.Err(err)
		}
	}

	// 提交事务
	err = ch.TxCommit()
	if err != nil {
		// 提交失败，尝试回滚
		_ = ch.TxRollback()
		return e.Err(err)
	}

	return nil
}

// SendMessagesEvery 持续发送消息，直到消息发送成功为止
// useTransaction: 是否使用事务模式发送（默认 false，使用 Publisher Confirms 模式）
// 事务模式保证原子性但性能较低，Publisher Confirms 模式性能较高但不保证原子性
func (c *Queue) SendMessagesEvery(ctx context.Context, messages []amqp091.Publishing, useTransaction ...bool) error {
	useTx := false
	if len(useTransaction) > 0 {
		useTx = useTransaction[0]
	}

	pending := messages
	attempt := 0
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		var err error
		if useTx {
			// 使用事务模式发送
			err = c.SendMessagesTx(ctx, pending)
			if err == nil {
				return nil
			}
		} else {
			// 使用 Publisher Confirms 模式发送
			failed, sendErr := c.SendMessages(ctx, pending)
			err = sendErr
			if err == nil && len(failed) == 0 {
				return nil
			}
			if err == nil {
				// 部分消息失败，只重试失败的消息
				pending = failed
			} else {
				// 发送出错，重试所有消息
				pending = messages
			}
		}

		if err != nil {
			slog.Default().ErrorContext(ctx, "rabbitmq publish failed",
				"queue", c.QueueName,
				"attempt", attempt,
				defined.LogKeyError, err.Error(),
				defined.LogKeyStack, e.GetErrMessage(e.Err(err), false),
			)
		}
		select {
		case <-time.After(backoff(attempt)):
		case <-ctx.Done():
			return ctx.Err()
		}
		attempt++
	}
}

var channelClosedErr = errors.New("deliveries channel closed") // 通道关闭的error

// ConsumeMessagesEvery 持续消费消息并处理，可选传入延迟重试时间
func (c *Queue) ConsumeMessagesEvery(ctx context.Context, consumer ConsumeHandler) error {
	attempt := 0
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		err := c.ConsumeMessages(ctx, consumer)
		if err == nil {
			continue
		}
		if errors.Is(err, channelClosedErr) {
			attempt = 0
		} else {
			slog.Default().ErrorContext(ctx, "rabbitmq consume loop error",
				"queue", c.QueueName,
				"attempt", attempt,
				defined.LogKeyError, err.Error(),
				defined.LogKeyStack, e.GetErrMessage(e.Err(err), false),
			)
		}
		select {
		case <-time.After(backoff(attempt)):
		case <-ctx.Done():
			return ctx.Err()
		}
		attempt++
	}
}

func (c *Queue) ConsumeMessages(ctx context.Context, consumer ConsumeHandler) error {
	ch, err := c.GetCh()
	if err != nil {
		return e.Err(err)
	}
	tag := uuid.New().String()
	defer func() {
		ch.Cancel(tag, false)
		ch.Close() // 关闭通道,没有确认的会重新入队
	}()

	prefetch := c.Prefetch
	if prefetch <= 0 {
		prefetch = 1
	}
	err = ch.Qos(prefetch, 0, false)
	if err != nil {
		return e.Err(err)
	}
	deliveries, err := ch.Consume(
		c.QueueName,
		tag,
		false,
		false,
		false,
		false,
		nil,
	)
	if err != nil {
		return e.Err(err)
	}

	for {
		select {
		case <-ctx.Done():
			return e.Err(ctx.Err()) // 上下文取消，退出循环
		case amqpMsg, ok := <-deliveries:
			if !ok {
				return channelClosedErr
			}
			d := c.NewDelivery(amqpMsg)
			panicked := false
			localErr := func() (err error) {
				defer func() {
					if r := recover(); r != nil {
						panicked = true
						stack := string(debug.Stack())
						err = fmt.Errorf("handler panic: %v", r)
						slog.Default().ErrorContext(ctx, "rabbitmq consumer panic recovered",
							"queue", c.QueueName,
							defined.LogKeyPanic, r,
							defined.LogKeyStack, stack,
						)
					}
				}()
				return consumer(ctx, d)
			}()

			if localErr != nil {
				if !panicked {
					slog.Default().ErrorContext(ctx, "rabbitmq consume error",
						"queue", c.QueueName,
						defined.LogKeyError, localErr.Error(),
						defined.LogKeyStack, e.GetErrMessage(e.Err(localErr, "mq consume error"), false),
					)
				}
				d.RetryLater(d.MaxDelay)
			} else {
				d.Ack()
			}
			if d.Err != nil {
				return d.Err
			}
		}
	}
}

type Delivery struct {
	*Queue
	amqp091.Delivery
	Acked  bool
	Nacked bool
	Err    error
}

func (c *Queue) NewDelivery(d amqp091.Delivery) *Delivery {
	return &Delivery{Queue: c, Delivery: d}
}

// Ack 确认消费（multiple=false）
func (d *Delivery) Ack() {
	if d.Acked || d.Nacked {
		return
	}
	err := d.Delivery.Ack(false)
	if err != nil {
		d.Err = err
	}
	d.Acked = true
	return
}

// Nack 重回队列（multiple=false, requeue=true）
func (d *Delivery) Nack() {
	if d.Acked || d.Nacked {
		return
	}
	err := d.Delivery.Nack(false, true)
	if err != nil {
		d.Err = err
	}
	d.Nacked = true
	return
}

func (d *Delivery) GetRetryNum() int64 {
	var currentRetryCount int64
	if count, ok := d.Headers[RetryCountField]; ok {
		currentRetryCount = utils.AnyToInt(count)
	}
	return currentRetryCount
}

// RetryLater 将当前消息以指定延迟重新投递到延迟交换机，然后 Ack 掉原消息
func (d *Delivery) RetryLater(delay time.Duration) {
	q := d.Queue
	if q.MaxDelay == 0 {
		d.Nack()
		return
	}
	if d.Acked || d.Nacked {
		return
	}
	if delay < 0 || delay > q.MaxDelay {
		delay = q.MaxDelay
	}

	// 复制必要属性，确保幂等/追踪
	props := amqp091.Publishing{
		DeliveryMode:    amqp091.Persistent,
		ContentType:     d.ContentType,
		ContentEncoding: d.ContentEncoding,
		Headers:         d.Headers,
		CorrelationId:   d.CorrelationId,
		MessageId:       d.MessageId,
		Type:            d.Type,
		AppId:           d.AppId,
		Body:            d.Body,
		Timestamp:       d.Timestamp,
		UserId:          d.UserId,
		Priority:        d.Priority,
		ReplyTo:         d.ReplyTo,
		Expiration:      d.Expiration,
	}

	if props.Headers == nil {
		props.Headers = amqp091.Table{}
	}
	props.Headers[DelayField] = delay.Milliseconds()

	currentRetryCount := d.GetRetryNum()
	props.Headers[RetryCountField] = currentRetryCount + 1
	_, err := d.SendMessages(context.Background(), []amqp091.Publishing{props})
	if err != nil {
		d.Err = err
		return
	}

	d.Ack()
}
