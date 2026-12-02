//go:build ignore

// 本文件为使用示例，仅供参考，不可直接编译运行

package cmd

import (
	"context"
	"log/slog"
	"time"

	"myproject/model"

	"go-lib/cron"
	"go-lib/dao/gormDB"
	e "go-lib/err"
)

// StartScheduler 创建并启动定时任务调度器
func StartScheduler() *cron.Scheduler {
	scheduler, err := cron.NewScheduler()
	if err != nil {
		panic(err)
	}
	// 注册任务（同名 id 幂等，不会重复注册）
	if err := scheduler.AddJob("order-timeout-check", &OrderTimeoutJob{}); err != nil {
		panic(err)
	}
	scheduler.Start()
	return scheduler
}

// OrderTimeoutJob 订单超时检查任务。
// 实现 cron.Handler 接口：Spec + MaxExecuteTime + Do
type OrderTimeoutJob struct{}

func (j *OrderTimeoutJob) Spec() string {
	return "0 */5 * * * *"
}

// MaxExecuteTime 任务最大预期执行时间，超过后调度器根边界自动输出 Error 日志
func (j *OrderTimeoutJob) MaxExecuteTime() time.Duration {
	return 2 * time.Minute
}

// Do 任务执行逻辑：
//   - 整批失败直接 return e.Err(err)，由 cron 根边界统一输出 Error 日志 + 堆栈
//   - 单条子项更新失败不中断批次，使用 slog.WarnContext 留痕（不触发 >= Error 告警）
func (j *OrderTimeoutJob) Do(ctx context.Context) error {
	expireTime := time.Now().Add(-30 * time.Minute).Unix()

	orders, err := model.NewOrder().List(ctx,
		gormDB.WhereAlways("status", gormDB.OpEq, model.OrderStatusPending),
		gormDB.WhereRaw("created_at < ?", expireTime),
	)
	if err != nil {
		return e.Err(err, "list expired orders")
	}

	for _, order := range orders {
		o := &model.Order{Status: model.OrderStatusFailed}
		if updateErr := o.Update(ctx, []string{"status"}, gormDB.ID(order.ID)); updateErr != nil {
			slog.WarnContext(ctx, "update timeout order failed",
				"order_id", order.ID,
				"err", updateErr.Error(),
			)
		}
	}

	slog.InfoContext(ctx, "order timeout check completed", "count", len(orders))
	return nil
}
