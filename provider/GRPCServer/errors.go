package grpcserver

import (
	"context"
	"encoding/json"
	"log/slog"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/Cotary/go-lib/common/appctx"
	"github.com/Cotary/go-lib/common/defined"
	e "github.com/Cotary/go-lib/err"
)

// ============================================================================
// 错误收口
// ============================================================================

// GRPCErrHandler 是 gRPC 侧的错误收口点：
//
//  1. 归一化错误 → 业务错误
//  2. 按级别输出 slog（Level <= WarnLevel 时输出 Error 及完整堆栈）
//  3. 映射成标准 status（code=Class, message=msg, details=ErrorInfo(reason, domain)+BadRequest）
//
// 业务层只声明错误语义，不碰这里。
func GRPCErrHandler(ctx context.Context, err error) *status.Status {
	bizErr := e.AsBusinessErr(err)
	if bizErr == nil {
		bizErr = e.NewBusinessErr(e.FailedErr, nil)
	}

	// ★ 告警级别日志只在这里输出，和 HTTP 侧同一套逻辑、同一套阈值。
	if bizErr.Level <= e.WarnLevel {
		slog.Default().ErrorContext(ctx, "gRPC business error",
			"reason", bizErr.EffectiveReason(),
			"class", bizErr.Class.String(),
			"msg", bizErr.Error(),
			defined.LogKeyStack, e.GetErrMessage(err, false),
		)
	}

	code := codeOf(bizErr)
	msg := bizErr.Error()
	// 测试环境把底层错误拼进 message，方便排查。
	if appctx.OrDefault(ctx).Env == defined.TEST && bizErr.Err != nil && bizErr.Err.Error() != "" {
		msg = bizErr.Err.Error()
	}

	st := status.New(code, msg)
	return attachDetails(ctx, st, bizErr)
}

// codeOf 决定 status code：只看 Class，不看 bizErr.Err。
func codeOf(bizErr *e.BusinessErr) codes.Code {
	if bizErr.Class > e.ClassUnauthenticated {
		return codes.Internal
	}
	return codes.Code(bizErr.Class)
}

// attachDetails 挂载标准错误详情：ErrorInfo（必带，reason + domain）+ BadRequest（字段级校验，可选）。
func attachDetails(ctx context.Context, st *status.Status, bizErr *e.BusinessErr) *status.Status {
	var (
		meta       map[string]string
		violations *errdetails.BadRequest
	)

	switch data := bizErr.Data.(type) {
	case []e.FieldViolation:
		if len(data) > 0 {
			violations = &errdetails.BadRequest{}
			for _, fv := range data {
				violations.FieldViolations = append(violations.FieldViolations,
					&errdetails.BadRequest_FieldViolation{
						Field:       fv.Field,
						Description: fv.Description,
					})
			}
		}
	case map[string]string:
		if len(data) > 0 {
			meta = make(map[string]string, len(data))
			for k, v := range data {
				meta[k] = v
			}
		}
	case string:
		if data != "" {
			meta = map[string]string{defined.MDData: data}
		}
	case nil:
		// 无附加数据
	default:
		if raw, err := json.Marshal(data); err == nil {
			meta = map[string]string{defined.MDData: string(raw)}
		}
	}

	info := &errdetails.ErrorInfo{
		Reason:   bizErr.EffectiveReason(),
		Domain:   domainOf(ctx),
		Metadata: meta,
	}
	if newSt, err := st.WithDetails(info); err == nil {
		st = newSt
	}

	if violations != nil {
		if newSt, err := st.WithDetails(violations); err == nil {
			st = newSt
		}
	}

	return st
}

// domainOf 返回 error 的 domain，即服务名。
func domainOf(ctx context.Context) string {
	if name := appctx.OrDefault(ctx).Service; name != "" {
		return name
	}
	return defined.UnknownGRPCDomain
}

// FromError 把业务错误转成可直接返回给 gRPC 的 error。
func FromError(ctx context.Context, err error) error {
	return GRPCErrHandler(ctx, err).Err()
}
