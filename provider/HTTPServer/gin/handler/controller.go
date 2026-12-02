package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	e "github.com/Cotary/go-lib/err"
	"github.com/Cotary/go-lib/provider/HTTPServer/gin/exporter"
	"github.com/Cotary/go-lib/provider/HTTPServer/gin/handler/controllerHook"
	"github.com/Cotary/go-lib/provider/HTTPServer/gin/utils"
	"github.com/Cotary/go-lib/provider/HTTPServer/response"
	"github.com/gin-gonic/gin"
	"github.com/go-playground/validator/v10"
)

type HandlerFuncWrapper func(c *gin.Context) (any, error)

func C(wrapper HandlerFuncWrapper) gin.HandlerFunc {
	return func(c *gin.Context) {
		resp, err := wrapper(c)
		if err != nil {
			AbortWithError(c, err)
			return
		}
		// 如果 wrapper 内部已自行写入响应，则不再重复输出
		if c.Writer.Written() {
			return
		}
		// 检查是否为导出请求
		if exporter.IsDownload(c) {
			if exportErr := exporter.Export(c, resp); exportErr != nil {
				AbortWithError(c, exportErr)
				return
			}
			return
		}
		c.JSON(http.StatusOK, response.Success(resp))
	}
}

type ServiceFuncWrapper[T any, R any] func(c *gin.Context, req T) (resp R, err error)

func CD[T any, R any](wrapper ServiceFuncWrapper[T, R], hooks ...controllerHook.Hook) gin.HandlerFunc {
	return C(func(c *gin.Context) (any, error) {
		req := new(T)

		bodyBytes, err := utils.GetRequestBody(c)
		if err != nil {
			return nil, e.Err(err)
		}

		if err = c.ShouldBind(req); err != nil {
			return nil, bindErrorToBusinessErr(err)
		}
		c.Request.Body = io.NopCloser(bytes.NewBuffer(bodyBytes))

		// 构建 Hook 链：AutoBind → Validate → 用户 hooks → handler
		allHooks := make([]controllerHook.Hook, 0, 2+len(hooks))
		allHooks = append(allHooks, controllerHook.AutoBindHook)
		allHooks = append(allHooks, controllerHook.ValidateHook)
		allHooks = append(allHooks, hooks...)

		chain := func() (any, error) {
			return wrapper(c, *req)
		}
		for i := len(allHooks) - 1; i >= 0; i-- {
			hook := allHooks[i]
			innerNext := chain
			chain = func() (any, error) {
				return hook(c, req, innerNext)
			}
		}
		return chain()
	})
}

// bindErrorToBusinessErr 将参数绑定/校验错误转换为安全的结构化 Data（[]FieldViolation 或安全提示），
// msg 保持为固定 Reason（INVALID_PARAM），避免与 Data 职责重叠，也不暴露 Go 内部结构体名。
func bindErrorToBusinessErr(err error) *e.BusinessErr {
	var valErrs validator.ValidationErrors
	if errors.As(err, &valErrs) && len(valErrs) > 0 {
		violations := make([]e.FieldViolation, 0, len(valErrs))
		for _, fe := range valErrs {
			violations = append(violations, e.FieldViolation{
				Field:       fe.Field(),
				Description: formatValidationError(fe),
			})
		}
		return e.NewBusinessErr(e.ParamErr, err).SetData(violations)
	}

	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		desc := fmt.Sprintf("field %q expects %s", typeErr.Field, typeErr.Type.String())
		if typeErr.Field == "" {
			desc = "invalid request body type"
		}
		return e.NewBusinessErr(e.ParamErr, err).
			SetData([]e.FieldViolation{{Field: typeErr.Field, Description: desc}})
	}

	var syntaxErr *json.SyntaxError
	if errors.As(err, &syntaxErr) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return e.NewBusinessErr(e.ParamErr, err).SetData("invalid request body")
	}

	return e.NewBusinessErr(e.ParamErr, err).SetData("invalid request parameters")
}

func formatValidationError(fe validator.FieldError) string {
	field := fe.Field()
	switch fe.Tag() {
	case "required":
		return fmt.Sprintf("%s is required", field)
	case "email":
		return fmt.Sprintf("%s must be a valid email", field)
	case "min":
		return fmt.Sprintf("%s must be at least %s", field, fe.Param())
	case "max":
		return fmt.Sprintf("%s must be at most %s", field, fe.Param())
	case "gt":
		return fmt.Sprintf("%s must be greater than %s", field, fe.Param())
	case "gte":
		return fmt.Sprintf("%s must be greater than or equal to %s", field, fe.Param())
	case "lt":
		return fmt.Sprintf("%s must be less than %s", field, fe.Param())
	case "lte":
		return fmt.Sprintf("%s must be less than or equal to %s", field, fe.Param())
	case "oneof":
		return fmt.Sprintf("%s must be one of [%s]", field, fe.Param())
	default:
		return fmt.Sprintf("%s failed validation (%s)", field, fe.Tag())
	}
}
