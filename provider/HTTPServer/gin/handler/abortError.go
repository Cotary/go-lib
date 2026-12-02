package handler

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/Cotary/go-lib/common/defined"
	e "github.com/Cotary/go-lib/err"
	"github.com/Cotary/go-lib/provider/HTTPServer/response"
	"github.com/gin-gonic/gin"
)

// AbortWithError 是 HTTP 侧的错误收口点。
//
// 它是全项目唯一的错误出口：日志记录（含 Error 级别告警触发）、响应体组装只在这里发生。
// 业务层只声明错误语义（e.NewBusinessErr / e.Err），不碰日志和告警。
func AbortWithError(c *gin.Context, err error) {
	ctx := c.Request.Context()
	c.JSON(http.StatusOK, response.ErrorContext(ctx, HTTPErrHandler(ctx, err)))
	c.Abort()
}

// HTTPErrHandler 归一化错误并按级别写入 slog。
//
// Level <= WarnLevel 的服务端异常以 slog.ErrorContext 输出并携带第一现场堆栈；
// InfoLevel 业务正常分支（如参数错误、数据不存在）仅以 Info 留痕。
func HTTPErrHandler(ctx context.Context, err error) *e.BusinessErr {
	bizErr := e.AsBusinessErr(err)
	if bizErr == nil {
		bizErr = e.NewBusinessErr(e.FailedErr, err)
	}
	if bizErr.Level <= e.WarnLevel {
		slog.Default().ErrorContext(ctx, "http business error",
			"code", bizErr.Code,
			"reason", bizErr.EffectiveReason(),
			"class", bizErr.Class.String(),
			"msg", bizErr.Error(),
			defined.LogKeyStack, e.GetErrMessage(err, false),
		)
	} else {
		attrs := []any{
			"code", bizErr.Code,
			"reason", bizErr.EffectiveReason(),
			"class", bizErr.Class.String(),
			"msg", bizErr.Error(),
		}
		if bizErr.Err != nil {
			attrs = append(attrs, defined.LogKeyError, bizErr.Err.Error())
		}
		slog.Default().InfoContext(ctx, "http business error", attrs...)
	}
	return bizErr
}
