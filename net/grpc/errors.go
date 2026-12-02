package grpc

import (
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	e "github.com/Cotary/go-lib/err"
)

// ============================================================================
// 还原
// ============================================================================

// ToBusinessError 从 gRPC 错误里还原业务错误实例（基于 ErrorInfo.reason 与 status.message）。
//
// 只在对端明确携带了 ErrorInfo.reason 时返回非 nil：
//
//	if bizErr, ok := ToBusinessError(rawErr); ok {
//	    if errors.Is(bizErr, defined.OrderNotFound) { ... }
//	}
//
// 找不到返回 nil, false —— 不编造。对端是第三方服务、或返回的是纯协议错误
// （Unavailable / DeadlineExceeded）时都属此类，调用方应继续按 status code 判断。
func ToBusinessError(err error) (*e.BusinessErr, bool) {
	if err == nil {
		return nil, false
	}
	st, ok := status.FromError(err)
	if !ok {
		return nil, false
	}
	return businessErrFromStatus(st)
}

// businessErrFromStatus 从 status 的 ErrorInfo.reason 与附加详情还原 BusinessErr；没有 reason 时返回 nil, false。
func businessErrFromStatus(st *status.Status) (*e.BusinessErr, bool) {
	reason, meta := parseErrorInfo(st)
	if reason == "" {
		return nil, false
	}

	class := classOf(st.Code())
	bizErr := e.NewBusinessErr(e.NewCodeErr(0, class, reason, e.InfoLevel), nil)
	if violations := fieldViolationsFromStatus(st); len(violations) > 0 {
		bizErr.SetData(violations)
	} else if len(meta) > 0 {
		bizErr.SetData(meta)
	}
	return bizErr, true
}

// ToGRPCStatus 尝试把错误还原成 gRPC status。
func ToGRPCStatus(err error) (*status.Status, bool) {
	if err == nil {
		return nil, false
	}
	st, ok := status.FromError(err)
	if !ok {
		return nil, false
	}
	return st, true
}

// Reason 取出 ErrorInfo.reason（UPPER_SNAKE_CASE 稳定错误标识，如 ORDER_NOT_FOUND）。
func Reason(err error) string {
	st, ok := ToGRPCStatus(err)
	if !ok {
		return ""
	}
	reason, _ := parseErrorInfo(st)
	return reason
}

// Domain 取出错误来源的服务名。
func Domain(err error) string {
	st, ok := ToGRPCStatus(err)
	if !ok {
		return ""
	}
	for _, detail := range st.Details() {
		if info, ok := detail.(*errdetails.ErrorInfo); ok {
			return info.Domain
		}
	}
	return ""
}

// FieldViolations 取出字段级校验错误。
func FieldViolations(err error) []e.FieldViolation {
	st, ok := ToGRPCStatus(err)
	if !ok {
		return nil
	}
	return fieldViolationsFromStatus(st)
}

func fieldViolationsFromStatus(st *status.Status) []e.FieldViolation {
	for _, detail := range st.Details() {
		bad, ok := detail.(*errdetails.BadRequest)
		if !ok {
			continue
		}
		out := make([]e.FieldViolation, 0, len(bad.FieldViolations))
		for _, fv := range bad.FieldViolations {
			out = append(out, e.FieldViolation{Field: fv.Field, Description: fv.Description})
		}
		return out
	}
	return nil
}

// parseErrorInfo 从 details 里取出 ErrorInfo 的 Reason 和 Metadata。
func parseErrorInfo(st *status.Status) (string, map[string]string) {
	meta := map[string]string{}
	for _, detail := range st.Details() {
		info, ok := detail.(*errdetails.ErrorInfo)
		if !ok {
			continue
		}
		for k, v := range info.Metadata {
			meta[k] = v
		}
		return info.Reason, meta
	}
	return "", meta
}

// classOf 把 status code 反向映射成错误类别。
func classOf(c codes.Code) e.Class {
	if c > codes.Unauthenticated {
		return e.ClassUnknown
	}
	return e.Class(c)
}
