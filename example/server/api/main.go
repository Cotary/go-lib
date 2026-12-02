//go:build ignore

// 本文件为使用示例，仅供参考，不可直接编译运行

package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"myproject/config"
	"myproject/dao"
	"myproject/model"
	"myproject/server/api/cmd"
	"myproject/server/api/router"

	lib "go-lib"
	"go-lib/common/appctx"
	"go-lib/common/coroutines"
	"go-lib/common/defined"
	log2 "go-lib/log"
	"go-lib/log/handler"
	ginhandler "go-lib/provider/HTTPServer/gin/handler"

	"github.com/gin-gonic/gin"
)

func main() {
	// 1. 初始化服务身份（供日志与错误 domain 读取）
	appctx.SetDefault(appctx.Identity{
		Service: config.Config.ServerName,
		Env:     config.Config.ENV,
	})

	// 2. 最早期注册进程级 fatal crash 捕获（在启动任何后台 goroutine 之前）
	flush := lib.BootstrapCrashCapture()

	// 3. 装配全局 slog：JSON 轮转 + Context 注入 + 敏感字段脱敏
	//    - K8s 环境（默认）：只输出结构化日志，交由 OTel Sidecar -> Kibana / Grafana 告警
	//    - 单机环境（可选）：在 Chain 末尾追加 handler.NewAlert(message.NewAlerter(asyncSender))，
	//      仅当日志级别 >= slog.LevelError 时才触发通知
	logWriter := log2.NewWriter(log2.RotateConfig{Path: "./logs", FileName: "app"})
	defer logWriter.Close()

	middlewares := []handler.Middleware{
		handler.NewContext(
			handler.ContextField{Key: defined.RequestID, Name: "request_id"},
			handler.ContextField{Key: defined.RequestURI, Name: "request_uri"},
		),
		handler.NewRedact("password", "token", "secret"),
		// 单机直推告警按需开启（K8s 下无需开启）：
		// lark := larkMessage.NewLarkSender(robotPath, secret, nil)
		// async := asyncSender.NewAsyncSender(lark, 256)
		// handler.NewAlert(message.NewAlerter(async)),
	}

	baseHandler := log2.JSON(logWriter, log2.ParseLevel(config.Config.Logging.Level))()
	logger, err := log2.New(func() slog.Handler {
		return handler.Chain(baseHandler, middlewares...)
	})
	if err != nil {
		panic(err)
	}
	slog.SetDefault(logger)

	// 4. 日志就绪后补报上次崩溃留下的 crash dump（默认以 slog.ErrorContext 输出）
	flush(coroutines.NewContext("crash-report", appctx.Default()))

	// 5. 初始化数据源
	dao.InitRedis()
	model.Init()

	// 6. 创建 Gin 引擎并挂载标准中间件链（RequestID 放最外层，保证 panic 恢复日志也带 request_id）
	r := gin.New()
	r.Use(ginhandler.RequestIDMiddleware())                 // 注入 RequestID 到 context
	r.Use(gin.CustomRecovery(ginhandler.RecoveryHandler())) // panic 恢复（输出 Error 日志 + 堆栈）
	r.Use(ginhandler.CorsMiddleware())                      // CORS 跨域
	r.Use(ginhandler.RequestLogMiddleware())                // 请求/响应日志

	// 注册路由与定时任务
	router.RegisterRouter(r)
	sched := cmd.StartScheduler()
	defer func() { _ = sched.Stop() }()

	// 启动 HTTP 服务
	srv := &http.Server{
		Addr:    config.Config.ServerPort,
		Handler: r,
	}
	coroutines.SafeGo(coroutines.NewContext("http-server", appctx.Default()), func(ctx context.Context) {
		if listenErr := srv.ListenAndServe(); listenErr != nil && listenErr != http.ErrServerClosed {
			slog.ErrorContext(ctx, "http server listen failed", "err", listenErr)
		}
	})

	// 优雅退出
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	if err := srv.Shutdown(context.Background()); err != nil {
		slog.ErrorContext(context.Background(), "server shutdown error", "err", err)
	}
}
