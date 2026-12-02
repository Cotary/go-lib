//go:build ignore

// 本文件为使用示例，仅供参考，不可直接编译运行

package middleware

import (
	"errors"

	"myproject/common/defined"
	"myproject/dao"

	e "go-lib/err"
	"go-lib/provider/HTTPServer/gin/handler"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

// Auth Token 鉴权中间件。
// 所有失败分支统一走 handler.AbortWithError 收口：
//   - 凭证缺失/无效（InfoLevel）-> 仅记 Info 日志，不触发告警
//   - Redis 基础设施故障（包装为 FailedErr，ErrorLevel）-> 自动输出 Error 日志 + 第一现场堆栈
func Auth() gin.HandlerFunc {
	return func(c *gin.Context) {
		token := c.GetHeader(defined.HeaderToken)
		if token == "" {
			handler.AbortWithError(c, e.MissingCredentialsErr)
			return
		}

		ctx := c.Request.Context()
		userID, err := dao.Redis.Get(ctx, dao.Redis.Key(defined.RedisKeyUserToken+token)).Result()
		if err != nil {
			if errors.Is(err, redis.Nil) {
				handler.AbortWithError(c, e.AuthErr)
				return
			}
			handler.AbortWithError(c, e.Err(err, "query auth token from redis"))
			return
		}
		if userID == "" {
			handler.AbortWithError(c, e.AuthErr)
			return
		}

		c.Set("user_id", userID)
		c.Next()
	}
}
