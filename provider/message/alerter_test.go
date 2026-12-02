package message

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"

	"github.com/Cotary/go-lib/common/appctx"
	"github.com/Cotary/go-lib/common/defined"
	"github.com/Cotary/go-lib/common/utils"
	"github.com/Cotary/go-lib/log"
	"github.com/Cotary/go-lib/log/handler"
)

type mockSender struct {
	mu     sync.Mutex
	titles []string
	maps   []*utils.OrderedMap[string, string]
}

func (m *mockSender) Send(_ context.Context, title string, zMap *utils.OrderedMap[string, string]) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.titles = append(m.titles, title)
	m.maps = append(m.maps, zMap)
	return nil
}

func TestNewAlerterWithSlogChain(t *testing.T) {
	sender := &mockSender{}
	base := log.JSON(io.Discard, slog.LevelDebug)()
	h := handler.Chain(
		base,
		handler.NewContext(handler.ContextField{Key: defined.RequestID, Name: "request_id"}),
		handler.NewRedact("token"),
		handler.NewAlert(NewAlerter(sender)),
	)
	lg, err := log.New(func() slog.Handler { return h })
	if err != nil {
		t.Fatalf("log.New: %v", err)
	}

	ctx := appctx.Identity{Service: "order-api", Env: "prod"}.WithContext(context.Background())
	ctx = context.WithValue(ctx, defined.RequestID, "req-1001")

	// Warn 不应触发 Sender
	lg.WarnContext(ctx, "ordinary warn", "token", "raw-secret")
	if len(sender.titles) != 0 {
		t.Fatalf("expected 0 alerts on LevelWarn, got %d", len(sender.titles))
	}

	// >= LevelError 触发 Sender，且自动带上 request_id 并完成 token 脱敏
	lg.ErrorContext(ctx, "http business error", "token", "raw-secret", "code", 10002)
	if len(sender.titles) != 1 {
		t.Fatalf("expected 1 alert on LevelError, got %d", len(sender.titles))
	}
	if sender.titles[0] != "http business error" {
		t.Fatalf("unexpected title: %q", sender.titles[0])
	}
	got := sender.maps[0]
	if v, _ := got.Get("service"); v != "order-api" {
		t.Fatalf("expected service=order-api, got %q", v)
	}
	if v, _ := got.Get("request_id"); v != "req-1001" {
		t.Fatalf("expected request_id=req-1001, got %q", v)
	}
	if v, _ := got.Get("token"); v != "***" {
		t.Fatalf("expected redacted token=***, got %q", v)
	}
}
