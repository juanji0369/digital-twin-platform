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
	if w.state.Swap(code) != code {
		select {
		case w.wake <- struct{}{}:
		default:
		}
	}
	return n, err
}

func StartLogging(ctx context.Context, dir string, onWrite func(string)) func() {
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
				code := writer.state.Load().(string)
				onWrite(code)
			}
		}
	}()
	return func() { slog.SetDefault(previous); cancel(); <-done; file.Close() }
}
