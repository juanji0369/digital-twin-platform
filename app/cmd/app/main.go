package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/juanji0369/digital-twin-platform/app/internal/bootstrap"
)

func main() {
	// 收到 Ctrl+C 或进程终止信号时取消上下文，由 App 按顺序关闭服务。
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := bootstrap.Run(ctx); err != nil {
		slog.Error("App 退出", "error", err)
		os.Exit(1)
	}
}
