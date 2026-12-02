package e

import (
	"context"
	"errors"
)

// BusinessErr 是协议无关的业务错误：一个固定错误声明 + 内部真实错误 + 对外结构化附加数据。
//
// 职责正交、零重叠：
//   - CodeErr：固定身份（Code / Class / Reason / Level），对外主文案恒为 Reason；
//   - Err：对内真实错误链与堆栈，仅进服务端 slog，不发给生产客户端；
//   - Data：对外可变上下文（[]FieldViolation、map[string]string 或业务结构）。
type BusinessErr struct {
	*CodeErr
	// Err 真实错误。内部用（日志、堆栈），不发给客户端。
	Err error `json:"-"`
	// Data 附加数据。HTTP 渲染进 body.data；gRPC 中 []FieldViolation 转 BadRequest，
	// map[string]string 直接展平进 ErrorInfo.metadata。
	Data interface{} `json:"data"`
}

// NewBusinessErr 构造业务错误。errs 可选，传底层错误。
func NewBusinessErr(codeErr *CodeErr, errs ...error) *BusinessErr {
	var err error
	if len(errs) > 0 {
		err = errs[0]
	}
	return &BusinessErr{
		CodeErr: codeErr,
		Err:     Err(err, codeErr.EffectiveReason()),
	}
}

// Error 返回固定错误标识（CodeErr.Reason）。
func (t *BusinessErr) Error() string {
	if t == nil || t.CodeErr == nil {
		return ""
	}
	return t.CodeErr.Error()
}

// Unwrap 交出真实错误，让 errors.Is / errors.As 能继续往里穿透。
func (t *BusinessErr) Unwrap() error {
	return t.Err
}

// SetData 附加对外上下文数据，返回自身以便链式调用。
func (t *BusinessErr) SetData(data interface{}) *BusinessErr {
	t.Data = data
	return t
}

// AsBusinessErr 把任意 error 归一化成 BusinessErr。
//
// 它是全项目唯一的错误提取入口，所有传输层的收口点都走它：
//
//	裸 error     → FailedErr（ClassInternal）
//	*CodeErr     → 包装成 BusinessErr
//	*BusinessErr → 原样返回
//	context 错误  → Canceled / TimeoutErr
func AsBusinessErr(err error) *BusinessErr {
	if err == nil {
		return nil
	}

	var asBusiness *BusinessErr
	if errors.As(err, &asBusiness) {
		return asBusiness
	}

	var asCode *CodeErr
	if errors.As(err, &asCode) {
		return NewBusinessErr(asCode, nil)
	}

	// context 错误归一化：让 HTTP 和 gRPC 对「超时」「取消」的判定一致。
	if errors.Is(err, context.Canceled) {
		return NewBusinessErr(Canceled, err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return NewBusinessErr(TimeoutErr, err)
	}

	return NewBusinessErr(FailedErr, err)
}

// ============================================================================
// 字段级校验错误
// ============================================================================

// FieldViolation 是字段级校验错误。
//
// gRPC 传输层会把它转成 google.rpc.BadRequest，
// HTTP 传输层直接放进 body 的 data 字段。
type FieldViolation struct {
	Field       string `json:"field"`
	Description string `json:"description"`
}
