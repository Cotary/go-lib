//go:build ignore

// 本文件为使用示例，仅供参考，不可直接编译运行

package defined

import (
	e "go-lib/err"
)

// 业务错误码从 20001 开始，与 go-lib 内置错误码（10001+）区分。
// go-lib 内置：e.ParamErr(10003)、e.DataNotExist(10004)、e.AuthErr(10006) 等可直接使用。
const (
	OrderNotFoundCode = iota + 20001
	OrderAlreadyPaidCode
	InsufficientBalanceCode
	AccountDisabledCode
	payGatewayErrCode
)

// 业务错误实例。
//
// 【四个维度】
//   - Code   HTTP 侧数字业务码（服务内唯一）
//   - Class  错误类别（gRPC status.code）
//   - Reason 稳定错误标识（UPPER_SNAKE_CASE，gRPC ErrorInfo.reason 与 errors.Is 判定依据；未传 Msg 时默认作为对外文案）
//   - Level  日志与告警级别（<= WarnLevel 在收口点打 Error）
var (
	OrderNotFound = e.NewCodeErr(OrderNotFoundCode, e.ClassNotFound,
		"ORDER_NOT_FOUND", e.InfoLevel)
	OrderAlreadyPaid = e.NewCodeErr(OrderAlreadyPaidCode, e.ClassFailedPrecondition,
		"ORDER_ALREADY_PAID", e.InfoLevel)
	InsufficientBalance = e.NewCodeErr(InsufficientBalanceCode, e.ClassFailedPrecondition,
		"INSUFFICIENT_BALANCE", e.InfoLevel)
	AccountDisabled = e.NewCodeErr(AccountDisabledCode, e.ClassPermissionDenied,
		"ACCOUNT_DISABLED", e.InfoLevel)
	payGatewayErr = e.NewCodeErr(payGatewayErrCode, e.ClassUnavailable,
		"PAY_GATEWAY_ERROR", e.ErrorLevel)
)

// ===== 使用方式 =====
//
// 1. 普通业务错误（对外 msg 恒为 Reason）：
//   return nil, e.NewBusinessErr(defined.OrderNotFound, nil)
//
// 2. 带动态业务参数（HTTP 进 data，gRPC 自动展平进 ErrorInfo.metadata）：
//   return nil, e.NewBusinessErr(defined.InsufficientBalance, nil).
//       SetData(map[string]string{"current": cur, "required": need})
//
// 3. 携带底层错误信息（底层错误只进服务端 slog.Error + 堆栈，不暴露给客户端）：
//   return nil, e.NewBusinessErr(defined.payGatewayErr, err)
//
// 4. 包装底层错误（保留堆栈，向上传播）：
//   return nil, e.Err(err)
//
// 5. 字段级校验错误（HTTP 进 data，gRPC 转成 google.rpc.BadRequest）：
//   return nil, e.NewBusinessErr(e.ParamErr, err).
//       SetData([]e.FieldViolation{
//           {Field: "amount", Description: "amount is required"},
//       })
