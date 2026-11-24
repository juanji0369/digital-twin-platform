package diagnostics

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"

	"github.com/DeRuina/timberjack"
)

type diagnosticWriter struct {
	file  *timberjack.Logger
	state atomic.Value
	wake  chan struct{}
}

func (w *diagnosticWriter) Write(data []byte) (int, error) {
	n, err := w.file.Write(data)
	code := "OK"
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		code = FileErrorCode(err, "FILE_WRITE_ERROR")
	}
	// 只通知写入状态的变化，合并重复错误，避免每条日志都触发运行时更新。
	if w.state.Swap(code) != code {
		select {
		case w.wake <- struct{}{}:
		default:
		}
	}
	return n, err
}

func StartLogging(ctx context.Context, dir string, onWrite func(string)) func() {
	// 日志按 JSON 行写入，由日志库按大小和午夜时间点轮转，保留最近的归档。
	file := &timberjack.Logger{Filename: filepath.Join(dir, "gateway.jsonl"), MaxSize: 8, MaxBackups: 3, RotateAt: []string{"00:00"}, FileMode: 0600}
	writer := &diagnosticWriter{file: file, wake: make(chan struct{}, 1)}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(writer, nil)))
	// slog 可在持有状态锁时写入，异步处理文件状态以避免递归加锁。
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				return
			case <-writer.wake:
				// 唤醒信号可能合并，回调读取当前最新的写入状态。
				code := writer.state.Load().(string)
				onWrite(code)
			}
		}
	}()
	return func() {
		// 先恢复原日志出口，再通知后台协程退出。退出后才关闭文件。
		slog.SetDefault(previous)
		cancel()
		<-done
		file.Close()
	}
}
