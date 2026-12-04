package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/juanji0369/digital-twin-platform/gateway/internal/bootstrap"
)

func main() {
	// 把 Ctrl+C 和 SIGTERM 交给同一套停机流程。
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	// Run 会一直运行到收到停机信号或服务失败。启动或运行出错时用退出码 1 通知调用方。
	if err := bootstrap.Run(ctx); err != nil {
		// 超时时文件日志可能正在等待磁盘，退出原因直接写到标准错误。
		fmt.Fprintln(os.Stderr, "Gateway 退出", err)
		os.Exit(1)
	}
}
