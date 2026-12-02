package e

import (
	"context"
	"errors"
	"testing"

	pkgerrors "github.com/pkg/errors"
)

// ===== AsBusinessErr 归一化 =====

// TestAsBusinessErr_Nil: nil 输入返回 nil
func TestAsBusinessErr_Nil(t *testing.T) {
	if got := AsBusinessErr(nil); got != nil {
		t.Fatalf("AsBusinessErr(nil) = %v; want nil", got)
	}
}

// TestAsBusinessErr_BareError: 裸 error 兜底成 FailedErr（ClassInternal）
func TestAsBusinessErr_BareError(t *testing.T) {
	got := AsBusinessErr(errors.New("boom"))
	if got == nil {
		t.Fatal("expected non-nil")
	}
	if got.Code != FailedErr.Code {
		t.Errorf("Code = %d; want %d", got.Code, FailedErr.Code)
	}
	if got.Class != ClassInternal {
		t.Errorf("Class = %v; want %v", got.Class, ClassInternal)
	}
	if got.Err == nil {
		t.Error("expected underlying error to be captured")
	}
}

// TestAsBusinessErr_CodeErr: *CodeErr 被包装成 BusinessErr，保留全部字段
func TestAsBusinessErr_CodeErr(t *testing.T) {
	got := AsBusinessErr(ParamErr)
	if got == nil {
		t.Fatal("expected non-nil")
	}
	if got.Code != ParamErr.Code {
		t.Errorf("Code = %d; want %d", got.Code, ParamErr.Code)
	}
	if got.Class != ParamErr.Class {
		t.Errorf("Class = %v; want %v", got.Class, ParamErr.Class)
	}
	if got.Level != ParamErr.Level {
		t.Errorf("Level = %v; want %v", got.Level, ParamErr.Level)
	}
	if got.Reason != ParamErr.Reason {
		t.Errorf("Reason = %q; want %q", got.Reason, ParamErr.Reason)
	}
}

// TestAsBusinessErr_AlreadyBusiness: 已是 BusinessErr 时原样返回
func TestAsBusinessErr_AlreadyBusiness(t *testing.T) {
	orig := NewBusinessErr(ParamErr, errors.New("inner"))
	got := AsBusinessErr(orig)
	if got != orig {
		t.Error("expected same instance")
	}
}

// TestAsBusinessErr_Wrapped: 被包装后仍能提取
func TestAsBusinessErr_Wrapped(t *testing.T) {
	wrapped := pkgerrors.WithMessage(NewBusinessErr(DataNotExist, nil), "ctx")
	got := AsBusinessErr(wrapped)
	if got == nil {
		t.Fatal("expected non-nil")
	}
	if got.Code != DataNotExist.Code {
		t.Errorf("Code = %d; want %d", got.Code, DataNotExist.Code)
	}
}

// TestAsBusinessErr_ContextCanceled: context.Canceled 归一化成 Canceled
func TestAsBusinessErr_ContextCanceled(t *testing.T) {
	got := AsBusinessErr(context.Canceled)
	if got.Class != ClassCanceled {
		t.Errorf("Class = %v; want %v", got.Class, ClassCanceled)
	}
	if got.Code != Canceled.Code {
		t.Errorf("Code = %d; want %d", got.Code, Canceled.Code)
	}
	// 业务码不能是 0：HTTP 侧 0 是成功码，混用会让「请求被取消」被当成成功。
	if got.Code == 0 {
		t.Error("Canceled 的业务码不能是 0")
	}
}

// TestAsBusinessErr_ContextDeadline: context.DeadlineExceeded 归一化成 TimeoutErr
func TestAsBusinessErr_ContextDeadline(t *testing.T) {
	got := AsBusinessErr(context.DeadlineExceeded)
	if got.Class != ClassDeadlineExceeded {
		t.Errorf("Class = %v; want %v", got.Class, ClassDeadlineExceeded)
	}
	if got.Code != TimeoutErr.Code {
		t.Errorf("Code = %d; want %d", got.Code, TimeoutErr.Code)
	}
}

// ===== CodeErr.Is =====

// TestCodeErr_Is_SameReason: Reason 相同即匹配（即便 Code 为 0，如 gRPC 客户端还原场景）
func TestCodeErr_Is_SameReason(t *testing.T) {
	if !errors.Is(ParamErr, ParamErr) {
		t.Error("expected match")
	}
	// 模拟 gRPC 客户端仅凭 ErrorInfo.Reason 还原出来的 CodeErr（Code=0）
	fromGRPC := NewCodeErr(0, ClassInternal, ParamErr.Reason, ErrorLevel)
	if !errors.Is(fromGRPC, ParamErr) {
		t.Error("expected match by reason even with Code=0")
	}
}

// TestCodeErr_Is_DiffCode: 业务码与 Reason 不同不匹配
func TestCodeErr_Is_DiffCode(t *testing.T) {
	if errors.Is(ParamErr, DataNotExist) {
		t.Error("expected no match")
	}
}

// TestCodeErr_Is_IgnoresClass: 类别不参与判定
func TestCodeErr_Is_IgnoresClass(t *testing.T) {
	differentClass := NewCodeErr(ParamErr.Code, ClassInternal, ParamErr.Reason, InfoLevel)
	if !errors.Is(differentClass, ParamErr) {
		t.Error("expected match: class must not affect Is")
	}
}

// TestCodeErr_Is_NonCodeErr: 目标不是 CodeErr 时不匹配
func TestCodeErr_Is_NonCodeErr(t *testing.T) {
	if errors.Is(ParamErr, errors.New("x")) {
		t.Error("expected no match")
	}
}

// TestCodeErr_Is_InBusinessErr: 包在 BusinessErr 里也能匹配
func TestCodeErr_Is_InBusinessErr(t *testing.T) {
	err := NewBusinessErr(DataNotExist, nil)
	if !errors.Is(err, DataNotExist) {
		t.Error("expected match through BusinessErr")
	}
}

// ===== Class.Reason =====

// TestClassReason_MatchesGoogleRPC: 类别的 reason 常量必须符合 google.rpc 规范
//
// 【规范】google.rpc.ErrorInfo.reason 要求 UPPER_SNAKE_CASE，
// 且枚举名与 google.rpc.Code 完全一致。
func TestClassReason_MatchesGoogleRPC(t *testing.T) {
	cases := []struct {
		class Class
		want  string
	}{
		{ClassOK, "OK"},
		{ClassCanceled, "CANCELLED"},
		{ClassUnknown, "UNKNOWN"},
		{ClassInvalidArgument, "INVALID_ARGUMENT"},
		{ClassDeadlineExceeded, "DEADLINE_EXCEEDED"},
		{ClassNotFound, "NOT_FOUND"},
		{ClassAlreadyExists, "ALREADY_EXISTS"},
		{ClassPermissionDenied, "PERMISSION_DENIED"},
		{ClassResourceExhausted, "RESOURCE_EXHAUSTED"},
		{ClassFailedPrecondition, "FAILED_PRECONDITION"},
		{ClassAborted, "ABORTED"},
		{ClassOutOfRange, "OUT_OF_RANGE"},
		{ClassUnimplemented, "UNIMPLEMENTED"},
		{ClassInternal, "INTERNAL"},
		{ClassUnavailable, "UNAVAILABLE"},
		{ClassDataLoss, "DATA_LOSS"},
		{ClassUnauthenticated, "UNAUTHENTICATED"},
	}
	for _, c := range cases {
		if got := c.class.Reason(); got != c.want {
			t.Errorf("Class(%d).Reason() = %q; want %q", c.class, got, c.want)
		}
	}
}

// TestClassReason_Format: reason 必须符合 UPPER_SNAKE_CASE 规范
func TestClassReason_Format(t *testing.T) {
	for _, c := range []Class{
		ClassOK, ClassCanceled, ClassUnknown, ClassInvalidArgument,
		ClassDeadlineExceeded, ClassNotFound, ClassAlreadyExists,
		ClassPermissionDenied, ClassResourceExhausted, ClassFailedPrecondition,
		ClassAborted, ClassOutOfRange, ClassUnimplemented, ClassInternal,
		ClassUnavailable, ClassDataLoss, ClassUnauthenticated,
	} {
		r := c.Reason()
		if r == "" {
			t.Errorf("Class(%d) has empty reason", c)
			continue
		}
		if len(r) > 63 {
			t.Errorf("reason %q too long", r)
		}
		if r[0] < 'A' || r[0] > 'Z' {
			t.Errorf("reason %q must start with uppercase letter", r)
		}
		for _, ch := range r {
			if !(ch >= 'A' && ch <= 'Z') && ch != '_' {
				t.Errorf("reason %q contains invalid char %q", r, ch)
			}
		}
	}
}

// ===== 内置错误的基本不变量 =====

// TestBuiltinErrors_ClassValid: 所有内置错误的 Class 必须是已知值
func TestBuiltinErrors_ClassValid(t *testing.T) {
	all := []*CodeErr{
		MissingCredentialsErr, SystemErr, FailedErr, ParamErr, DataNotExist,
		DataExist, AuthErr, SignTimeErr, SignErr, SignReplayErr, VerifyErr,
		PermissionErr, TimeoutErr, ServiceBusy, RequestLimitExceeded, ConfigErr,
		Canceled,
	}
	for _, ce := range all {
		if ce.Class > ClassUnauthenticated {
			t.Errorf("%s: unknown class %v", ce.Reason, ce.Class)
		}
	}
}

// TestBuiltinErrors_CodeAndReasonUnique: 内置错误的 Code 与 Reason 均唯一且默认 Error() 返回 Reason
func TestBuiltinErrors_CodeAndReasonUnique(t *testing.T) {
	all := []*CodeErr{
		MissingCredentialsErr, SystemErr, FailedErr, ParamErr, DataNotExist,
		DataExist, AuthErr, SignTimeErr, SignErr, SignReplayErr, VerifyErr,
		PermissionErr, TimeoutErr, ServiceBusy, RequestLimitExceeded, ConfigErr, Canceled,
	}
	seenCode := map[int]string{}
	seenReason := map[string]int{}
	for _, ce := range all {
		if prev, ok := seenCode[ce.Code]; ok {
			t.Errorf("duplicate code %d: %s and %s", ce.Code, prev, ce.Reason)
		}
		seenCode[ce.Code] = ce.Reason
		if prev, ok := seenReason[ce.Reason]; ok {
			t.Errorf("duplicate reason %q: code %d and %d", ce.Reason, prev, ce.Code)
		}
		seenReason[ce.Reason] = ce.Code
		if ce.Error() != ce.Reason {
			t.Errorf("default Error() = %q; want Reason %q", ce.Error(), ce.Reason)
		}
	}
}

// TestBusinessErr_ErrorIsAlwaysReason: BusinessErr.Error() 恒为 Reason，附加信息走 Data
func TestBusinessErr_ErrorIsAlwaysReason(t *testing.T) {
	biz := NewBusinessErr(ParamErr, errors.New("internal raw")).SetData(map[string]string{"field": "amount"})
	if biz.Error() != ParamErr.Reason {
		t.Errorf("biz.Error() = %q; want %q", biz.Error(), ParamErr.Reason)
	}
	if !errors.Is(biz, ParamErr) {
		t.Error("errors.Is(biz, ParamErr) should be true")
	}
}
