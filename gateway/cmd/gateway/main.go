package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/runtime"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := runtime.Run(ctx); err != nil {
		slog.Error("Gateway 退出", "error", err)
		os.Exit(1)
	}
}
