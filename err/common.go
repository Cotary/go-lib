package e

// ============================================================================
// 业务错误码
// ============================================================================

// 业务码分三段：
//
//	10001+   go-lib 基础设施类错误（系统异常、操作失败、取消、自定义）
//	10101+   go-lib 业务语义类错误（凭证、参数、数据、限流等）
//	20001+   业务自定义错误（见 example/common/defined/errors.go）
//
// 都避开 0~16（gRPC 状态码）和 0（HTTP 成功码），客户端还原时不会撞车。
//
// 业务码用于 HTTP 响应体的 code 字段；
// gRPC 侧统一使用 ErrorInfo.reason（UPPER_SNAKE_CASE 常量）标识错误，不再透传数字 biz_code。

const (
	SystemErrCode = iota + 10001
	FailedErrCode
	CanceledErrCode
)
const (
	MissingCredentialsErrCode = iota + 10101
	ParamErrCode
	DataNotExistCode
	DataExistCode
	AuthErrCode
	SignTimeErrCode
	SignErrCode
	SignReplayErrCode
	VerifyErrCode
	PermissionErrCode
	TimeoutErrCode
	ServiceBusyErrCode
	LimitExceedCode
	ConfigErrCode
)

// ============================================================================
// 内置业务错误
// ============================================================================

// Level 决定告警级别，传输层收口点按 `Level <= WarnLevel` 判断是否告警：
//
//	InfoLevel  业务正常分支（数据不存在、参数不合法）→ 只记日志，不告警
//	WarnLevel  边缘情况 → 告警
//	ErrorLevel 需要人关注 → 告警
//	PanicLevel 严重故障 → 立即告警
//
// Class 决定协议层的错误表达（gRPC 的 status code）。
var (
	Canceled = NewCodeErr(CanceledErrCode, ClassCanceled, "REQUEST_CANCELED", InfoLevel)

	SystemErr             = NewCodeErr(SystemErrCode, ClassInternal, "SYSTEM_ERROR", PanicLevel)
	FailedErr             = NewCodeErr(FailedErrCode, ClassInternal, "OPERATION_FAILED", ErrorLevel)
	ParamErr              = NewCodeErr(ParamErrCode, ClassInvalidArgument, "INVALID_PARAM", InfoLevel)
	MissingCredentialsErr = NewCodeErr(MissingCredentialsErrCode, ClassUnauthenticated, "MISSING_CREDENTIALS", InfoLevel)
	DataNotExist          = NewCodeErr(DataNotExistCode, ClassNotFound, "DATA_NOT_EXIST", InfoLevel)
	DataExist             = NewCodeErr(DataExistCode, ClassAlreadyExists, "DATA_EXIST", InfoLevel)
	AuthErr               = NewCodeErr(AuthErrCode, ClassUnauthenticated, "AUTH_FAILED", InfoLevel)
	SignTimeErr           = NewCodeErr(SignTimeErrCode, ClassUnauthenticated, "SIGN_TIME_EXPIRED", InfoLevel)
	SignErr               = NewCodeErr(SignErrCode, ClassUnauthenticated, "INVALID_SIGN", InfoLevel)
	SignReplayErr         = NewCodeErr(SignReplayErrCode, ClassUnauthenticated, "SIGN_REPLAY", InfoLevel)
	VerifyErr             = NewCodeErr(VerifyErrCode, ClassPermissionDenied, "VERIFY_FAILED", InfoLevel)
	PermissionErr         = NewCodeErr(PermissionErrCode, ClassPermissionDenied, "PERMISSION_DENIED", InfoLevel)
	TimeoutErr            = NewCodeErr(TimeoutErrCode, ClassDeadlineExceeded, "REQUEST_TIMEOUT", InfoLevel)
	ServiceBusy           = NewCodeErr(ServiceBusyErrCode, ClassResourceExhausted, "SERVICE_BUSY", InfoLevel)
	RequestLimitExceeded  = NewCodeErr(LimitExceedCode, ClassResourceExhausted, "RATE_LIMIT_EXCEEDED", InfoLevel)
	ConfigErr             = NewCodeErr(ConfigErrCode, ClassFailedPrecondition, "CONFIG_ERROR", InfoLevel)
)

// ============================================================================
// 取消
// ============================================================================

// Canceled 表示请求被客户端取消。
//
// 它由 AsBusinessErr 在遇到 context.Canceled 时自动归一化产生，
// 业务层不需要（也不应该）主动使用。
// 业务码不能是 0：0 是成功码（HTTP 侧 response.Success 用的就是 0），
// 用 0 会让「请求被取消」在客户端被当成成功处理。
