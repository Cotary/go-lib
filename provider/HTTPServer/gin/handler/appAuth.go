package handler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/Cotary/go-lib/cache"
	"github.com/Cotary/go-lib/common/defined"
	"github.com/Cotary/go-lib/common/utils"
	e "github.com/Cotary/go-lib/err"
	"github.com/gin-gonic/gin"
)

type AuthConf struct {
	Cache         cache.Cache[int64]
	Expire        time.Duration
	SignType      string
	SecretGetter  SecretGetter
	SignatureFunc SignatureFunc
}
type SecretGetter func(ctx context.Context, appID string) string
type SignatureFunc func(c *gin.Context, signTime int64, secret, signType, nonce string) (string, error)

func AuthMiddleware(conf AuthConf) gin.HandlerFunc {
	return func(c *gin.Context) {
		if conf.SecretGetter == nil {
			AbortWithError(c, e.ConfigErr)
			return
		}
		ctx := c.Request.Context()
		appID := c.Request.Header.Get(defined.AppidHeader)
		signature := c.Request.Header.Get(defined.SignHeader)
		signatureType := c.Request.Header.Get(defined.SignTypeHeader)
		nonce := c.Request.Header.Get(defined.NonceHeader)
		timestamp := c.Request.Header.Get(defined.SignTimestampHeader) //ms
		signTime := utils.AnyToInt(timestamp)

		if signature == "" || timestamp == "" {
			AbortWithError(c, e.SignErr)
			return
		}
		if conf.SignType != "" && conf.SignType != signatureType {
			AbortWithError(c, e.SignErr)
			return
		}
		if conf.Cache != nil {
			_, err := conf.Cache.Get(ctx, signature)
			if err == nil {
				AbortWithError(c, e.SignReplayErr)
				return
			}
			if !errors.Is(err, cache.ErrNotFound) {
				slog.Default().WarnContext(ctx, "auth sign cache get failed",
					defined.LogKeyError, err.Error(),
					defined.LogKeyStack, e.GetErrMessage(e.Err(err), false),
				)
			}
		}

		// 这里应该使用你的方法来获取appID对应的secret
		secret := conf.SecretGetter(ctx, appID)
		if secret == "" {
			AbortWithError(c, e.SignErr)
			return
		}

		// 验证时间戳
		if !validateTimestamp(signTime, conf.Expire) {
			AbortWithError(c, e.SignTimeErr)
			return
		}
		// 计算签名
		var validateFunc SignatureFunc = defaultValidateFunc
		if conf.SignatureFunc != nil {
			validateFunc = conf.SignatureFunc
		}
		signatureCalculated, err := validateFunc(c, signTime, secret, signatureType, nonce)
		if err != nil {
			AbortWithError(c, e.SignErr)
			return
		}

		// 验证签名
		if signature != signatureCalculated {
			AbortWithError(c, e.SignErr)
			return
		}

		if conf.Cache != nil {
			if err := conf.Cache.Set(ctx, signature, signTime); err != nil {
				slog.Default().WarnContext(ctx, "auth sign cache set failed",
					defined.LogKeyError, err.Error(),
					defined.LogKeyStack, e.GetErrMessage(e.Err(err), false),
				)
			}
		}
		c.Next()
	}
}

func defaultValidateFunc(c *gin.Context, signTime int64, secret, signType, nonce string) (string, error) {
	data := fmt.Sprintf("%d%s%s%s", signTime, secret, signType, nonce)
	hash := utils.MD5Sum(data)
	return hash, nil
}

func validateTimestamp(timestamp int64, expire time.Duration) bool {
	now := time.Now().UnixMilli()
	diff := now - timestamp
	if diff < 0 {
		diff = -diff
	}
	return diff <= expire.Milliseconds()
}
