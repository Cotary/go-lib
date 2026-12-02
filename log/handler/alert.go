package handler

import (
	"context"
	"log/slog"
	"time"
)

// Alert 是投递给 Alerter 的一条告警。
//
// Attrs 是日志里的结构化字段（若置于 NewRedact 之后，敏感字段已完成脱敏）。
type Alert struct {
	Title string
	Msg   string
	Level slog.Level
	Time  time.Time
	Attrs []slog.Attr
}

// Fingerprint 返回稳定的去重键：同一条消息在不同时间/不同请求里算同一类告警。
func (a Alert) Fingerprint() string { return a.Title + "|" + a.Msg }

// Alerter 是告警出口。返回 error 时由 alertHandler 通过 next 记一条错误日志，不重试。
type Alerter interface {
	Send(ctx context.Context, a Alert) error
}

// alertHandler 仅在 r.Level >= slog.LevelError 时把记录转给 Alerter。
type alertHandler struct {
	next    slog.Handler
	alerter Alerter
	attrs   []slog.Attr
}

func (h *alertHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.next.Enabled(ctx, l)
}

func (h *alertHandler) Handle(ctx context.Context, r slog.Record) error {
	if r.Level >= slog.LevelError && h.alerter != nil {
		if err := h.alerter.Send(ctx, h.toAlert(r)); err != nil {
			// 用 next 记错误，绕过 alertHandler 避免递归触发告警。
			slog.New(h.next).ErrorContext(ctx, "alert send failed", "err", err)
		}
	}
	return h.next.Handle(ctx, r)
}

func (h *alertHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	merged := make([]slog.Attr, 0, len(h.attrs)+len(attrs))
	merged = append(merged, h.attrs...)
	merged = append(merged, attrs...)

	return &alertHandler{
		next:    h.next.WithAttrs(attrs),
		alerter: h.alerter,
		attrs:   merged,
	}
}

func (h *alertHandler) WithGroup(name string) slog.Handler {
	return &alertHandler{
		next:    h.next.WithGroup(name),
		alerter: h.alerter,
		attrs:   h.attrs,
	}
}

func (h *alertHandler) toAlert(r slog.Record) Alert {
	attrs := make([]slog.Attr, 0, len(h.attrs)+r.NumAttrs())
	attrs = append(attrs, h.attrs...)
	r.Attrs(func(a slog.Attr) bool {
		attrs = append(attrs, a)
		return true
	})
	return Alert{
		Title: r.Message,
		Msg:   r.Message,
		Level: r.Level,
		Time:  r.Time,
		Attrs: attrs,
	}
}

// NewAlert 创建告警中间件：严格仅当日志级别 >= slog.LevelError 时转发给 alerter。
//
// 不挂载此中间件时不启用进程内告警；alerter 为 nil 时返回 identity。
func NewAlert(alerter Alerter) Middleware {
	return func(next slog.Handler) slog.Handler {
		if alerter == nil {
			return next
		}
		return &alertHandler{next: next, alerter: alerter}
	}
}
