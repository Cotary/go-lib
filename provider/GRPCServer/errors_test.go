package grpcserver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/Cotary/go-lib/common/appctx"
	"github.com/Cotary/go-lib/common/defined"
	e "github.com/Cotary/go-lib/err"
	grpcx "github.com/Cotary/go-lib/net/grpc"
)

// ===== 错误码 → status code 映射 =====

// TestCodeOf_BuiltinErrors: 每个内置错误的 Class 映射到正确的 codes.Code
func TestCodeOf_BuiltinErrors(t *testing.T) {
	cases := []struct {
		name string
		err  *e.CodeErr
		want codes.Code
	}{
		{"Param", e.ParamErr, codes.InvalidArgument},
		{"Timeout", e.TimeoutErr, codes.DeadlineExceeded},
		{"DataNotExist", e.DataNotExist, codes.NotFound},
		{"DataExist", e.DataExist, codes.AlreadyExists},
		{"Auth", e.AuthErr, codes.Unauthenticated},
		{"MissingCredentials", e.MissingCredentialsErr, codes.Unauthenticated},
		{"Verify", e.VerifyErr, codes.PermissionDenied},
		{"Permission", e.PermissionErr, codes.PermissionDenied},
		{"ServiceBusy", e.ServiceBusy, codes.ResourceExhausted},
		{"Limit", e.RequestLimitExceeded, codes.ResourceExhausted},
		{"Config", e.ConfigErr, codes.FailedPrecondition},
		{"Failed", e.FailedErr, codes.Internal},
		{"System", e.SystemErr, codes.Internal},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bizErr := e.NewBusinessErr(c.err, nil)
			if got := codeOf(bizErr); got != c.want {
				t.Errorf("codeOf = %v; want %v", got, c.want)
			}
		})
	}
}

// TestGRPCErrHandler_ClassToStatusCode: 收口点把 Class 映射成 status code
func TestGRPCErrHandler_ClassToStatusCode(t *testing.T) {
	st := GRPCErrHandler(context.Background(), e.NewBusinessErr(e.DataNotExist, nil))
	if st.Code() != codes.NotFound {
		t.Errorf("Code = %v; want %v", st.Code(), codes.NotFound)
	}
}

// ===== gRPC 走标准 ErrorInfo.reason + status.message，不再传 biz_code =====

// TestGRPCErrHandler_ReasonAndMetadata: reason 进 ErrorInfo.Reason，map[string]string 展平进 Metadata，无 biz_code，且客户端可还原匹配
func TestGRPCErrHandler_ReasonAndMetadata(t *testing.T) {
	insufficient := e.NewCodeErr(20003, e.ClassFailedPrecondition, "INSUFFICIENT_BALANCE", e.InfoLevel)

	st := GRPCErrHandler(context.Background(), e.NewBusinessErr(insufficient, nil).SetData(map[string]string{
		"current":  "10.50",
		"required": "99.00",
	}))

	if int(st.Code()) != int(e.ClassFailedPrecondition) {
		t.Errorf("status code = %v; want %v (class value)", st.Code(), e.ClassFailedPrecondition)
	}
	if st.Message() != "INSUFFICIENT_BALANCE" {
		t.Errorf("status message = %q; want %q", st.Message(), "INSUFFICIENT_BALANCE")
	}

	info := errorInfoOf(t, st)
	if info.Reason != "INSUFFICIENT_BALANCE" {
		t.Errorf("Reason = %q; want %q", info.Reason, "INSUFFICIENT_BALANCE")
	}
	if _, has := info.Metadata["biz_code"]; has {
		t.Errorf("metadata should not contain biz_code, got %v", info.Metadata)
	}
	if info.Metadata["current"] != "10.50" || info.Metadata["required"] != "99.00" {
		t.Errorf("metadata = %v; want current=10.50 required=99.00", info.Metadata)
	}

	// 客户端通过 ToBusinessError 还原后，errors.Is 按 Reason 精准匹配，且还原 Metadata
	recovered, ok := grpcx.ToBusinessError(st.Err())
	if !ok {
		t.Fatal("expected ToBusinessError to succeed")
	}
	if !errors.Is(recovered, insufficient) {
		t.Errorf("errors.Is(recovered, insufficient) = false; recovered=%+v", recovered)
	}
	gotMeta, _ := recovered.Data.(map[string]string)
	if gotMeta["current"] != "10.50" || gotMeta["required"] != "99.00" {
		t.Errorf("recovered.Data = %#v; want map with current/required", recovered.Data)
	}
}

// TestGRPCErrHandler_DefaultMessageFallsBackToReason: 未设置 Msg 时，status.message 默认使用 Reason
func TestGRPCErrHandler_DefaultMessageFallsBackToReason(t *testing.T) {
	st := GRPCErrHandler(context.Background(), e.NewBusinessErr(e.DataNotExist, nil))

	info := errorInfoOf(t, st)
	if info.Reason != e.DataNotExist.Reason {
		t.Errorf("Reason = %q; want %q", info.Reason, e.DataNotExist.Reason)
	}
	if st.Message() != e.DataNotExist.Reason {
		t.Errorf("Message = %q; want fallback to Reason %q", st.Message(), e.DataNotExist.Reason)
	}
}

// TestGRPCErrHandler_ReasonDistinguishes: 同类别的不同错误，reason 不同。
func TestGRPCErrHandler_ReasonDistinguishes(t *testing.T) {
	missing := GRPCErrHandler(context.Background(), e.NewBusinessErr(e.MissingCredentialsErr, nil))
	signExpired := GRPCErrHandler(context.Background(), e.NewBusinessErr(e.SignTimeErr, nil))

	if missing.Code() != signExpired.Code() {
		t.Fatalf("expected same status code; got %v vs %v", missing.Code(), signExpired.Code())
	}
	if r1, r2 := errorInfoOf(t, missing).Reason, errorInfoOf(t, signExpired).Reason; r1 == r2 {
		t.Errorf("expected different reason; both %q", r1)
	}
}

// ===== message 的来源 =====

// TestGRPCErrHandler_MessageShieldsInnerErr: 底层错误不会出现在面向客户端的 message 里
func TestGRPCErrHandler_MessageShieldsInnerErr(t *testing.T) {
	inner := errors.New("db connection refused at 10.0.0.5:5432 password=hunter2")
	st := GRPCErrHandler(context.Background(), e.NewBusinessErr(e.FailedErr, inner))

	if st.Code() != codes.Internal {
		t.Errorf("Code = %v; want %v", st.Code(), codes.Internal)
	}
	if msg := st.Message(); msg != e.FailedErr.Error() {
		t.Errorf("Message = %q; want %q", msg, e.FailedErr.Error())
	}
}

// TestGRPCErrHandler_TestEnvShowsDetail: TEST 环境把底层错误拼进 message。
func TestGRPCErrHandler_TestEnvShowsDetail(t *testing.T) {
	ctx := appctx.Identity{Service: "svc", Env: defined.TEST}.WithContext(context.Background())
	inner := errors.New("db connection refused at 10.0.0.5:5432")
	st := GRPCErrHandler(ctx, e.NewBusinessErr(e.FailedErr, inner))

	if msg := st.Message(); !strings.Contains(msg, "db connection refused") {
		t.Errorf("TEST 环境 Message = %q; 应包含底层错误", msg)
	}
}

// ===== code 只由 Class 决定 =====

// TestCodeOf_IgnoresUnderlyingStatus 底层包着 status 也不影响 code。
//
// 【为什么要有这条】曾经 codeOf 会从 bizErr.Err 里透传 status code，
// 导致 code 来自底层 status、reason/message/biz_code 来自 CodeErr，
// 四个字段分成两个来源，线上产物自相矛盾：
//
//	code=NotFound  reason="INTERNAL"  message="Operation failed"
//
// 现在统一以 Class 为准，Err 只用于日志和告警。
func TestCodeOf_IgnoresUnderlyingStatus(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		wantCode codes.Code
		wantMsg  string
	}{
		{
			name:     "裸 status",
			err:      status.Error(codes.NotFound, "order 123 not found"),
			wantCode: codes.Internal,
			wantMsg:  e.FailedErr.Error(),
		},
		{
			name:     "fmt.Errorf 包装 status",
			err:      fmt.Errorf("查订单失败: %w", status.Error(codes.NotFound, "order 123 not found")),
			wantCode: codes.Internal,
			wantMsg:  e.FailedErr.Error(),
		},
		{
			name:     "显式声明 DataNotExist，底层是 Unavailable",
			err:      e.NewBusinessErr(e.DataNotExist, status.Error(codes.Unavailable, "db down")),
			wantCode: codes.NotFound,
			wantMsg:  e.DataNotExist.Error(),
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st := GRPCErrHandler(context.Background(), c.err)
			info := errorInfoOf(t, st)

			if st.Code() != c.wantCode {
				t.Errorf("code = %v; want %v", st.Code(), c.wantCode)
			}
			if st.Message() != c.wantMsg {
				t.Errorf("message = %q; want %q", st.Message(), c.wantMsg)
			}
			// reason 是业务文案，与 code 无关；code 只由 Class 决定。
			if info.Reason != c.wantMsg {
				t.Errorf("reason = %q; want %q", info.Reason, c.wantMsg)
			}
		})
	}
}

// TestCodeOf_ExplicitStatusStillPassesThrough 业务直接返回 status 时，
// ErrorUnaryInterceptor 会原样放行 —— 透传的出口还在，只是不在 codeOf 里。
func TestCodeOf_ExplicitStatusStillPassesThrough(t *testing.T) {
	downstream := status.Error(codes.NotFound, "order 123 not found")

	_, err := ErrorUnaryInterceptor()(context.Background(), nil, nil,
		func(context.Context, any) (any, error) { return nil, downstream })

	if status.Code(err) != codes.NotFound {
		t.Errorf("code = %v; want NotFound（直接返回 status 应原样透传）", status.Code(err))
	}
	if got := status.Convert(err).Message(); got != "order 123 not found" {
		t.Errorf("message = %q; want 原文透传", got)
	}
}

// ===== domain =====

// TestDomainOf_FromContext 身份从 ctx 取，优先于全局默认值。
//
// 【为什么】多实例/多租户下同一进程可能持有不同身份，读全局会串。
func TestDomainOf_FromContext(t *testing.T) {
	prev := appctx.Default()
	appctx.SetDefault(appctx.Identity{Service: "global-service"})
	t.Cleanup(func() { appctx.SetDefault(prev) })

	ctx := appctx.Identity{Service: "ctx-service", Env: "prod"}.WithContext(context.Background())
	if got := domainOf(ctx); got != "ctx-service" {
		t.Errorf("domainOf(ctx) = %q; want %q（必须优先于全局默认值）", got, "ctx-service")
	}
}

// TestDomainOf_UnknownWhenMissing 服务名缺失时返回 "unknown"，不拿库名充数。
//
// 【为什么】domain 是 (reason, domain) 唯一性的一半。填 "go-lib" 等于
// 谎称错误来自一个叫 go-lib 的服务；客户端会据此做出错误判断。
func TestDomainOf_UnknownWhenMissing(t *testing.T) {
	prev := appctx.Default()
	appctx.SetDefault(appctx.Identity{})
	t.Cleanup(func() { appctx.SetDefault(prev) })

	if got := domainOf(context.Background()); got != defined.UnknownGRPCDomain {
		t.Errorf("domainOf() = %q; want %q", got, defined.UnknownGRPCDomain)
	}
}

// ===== 字段级校验错误 =====

// TestGRPCErrHandler_FieldViolations: 字段校验错误转成 BadRequest
func TestGRPCErrHandler_FieldViolations(t *testing.T) {
	violations := []e.FieldViolation{
		{Field: "amount", Description: "amount is required"},
		{Field: "currency", Description: "currency must be CNY"},
	}
	bizErr := e.NewBusinessErr(e.ParamErr, nil).SetData(violations)

	st := GRPCErrHandler(context.Background(), bizErr)

	var bad *errdetails.BadRequest
	for _, detail := range st.Details() {
		if b, ok := detail.(*errdetails.BadRequest); ok {
			bad = b
			break
		}
	}
	if bad == nil {
		t.Fatal("expected BadRequest in details")
	}
	if len(bad.FieldViolations) != 2 {
		t.Fatalf("got %d violations; want 2", len(bad.FieldViolations))
	}
	if bad.FieldViolations[0].Field != "amount" {
		t.Errorf("Field = %q; want %q", bad.FieldViolations[0].Field, "amount")
	}
}

// ===== details 是数组 =====

// TestGRPCErrHandler_DetailsIsArray: details 是数组，可挂多种标准 detail
func TestGRPCErrHandler_DetailsIsArray(t *testing.T) {
	violations := []e.FieldViolation{{Field: "amount", Description: "required"}}
	bizErr := e.NewBusinessErr(e.ParamErr, nil).SetData(violations)

	st := GRPCErrHandler(context.Background(), bizErr)

	details := st.Details()
	if len(details) != 2 {
		t.Fatalf("got %d details; want 2 (ErrorInfo + BadRequest)", len(details))
	}
	if _, ok := details[0].(*errdetails.ErrorInfo); !ok {
		t.Errorf("details[0] = %T; want *errdetails.ErrorInfo", details[0])
	}
	if _, ok := details[1].(*errdetails.BadRequest); !ok {
		t.Errorf("details[1] = %T; want *errdetails.BadRequest", details[1])
	}
}

// ===== helper =====

// errorInfoOf 从 status 的 details 里取出 ErrorInfo。
func errorInfoOf(t *testing.T, st *status.Status) *errdetails.ErrorInfo {
	t.Helper()
	for _, detail := range st.Details() {
		if info, ok := detail.(*errdetails.ErrorInfo); ok {
			return info
		}
	}
	t.Fatal("no ErrorInfo in details")
	return nil
}
