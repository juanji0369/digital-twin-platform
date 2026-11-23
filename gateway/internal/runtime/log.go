package runtime

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"

	"github.com/DeRuina/timberjack"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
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
		code = fileErrorCode(err, "FILE_WRITE_ERROR")
	}
	if w.state.Swap(code) != code {
		select {
		case w.wake <- struct{}{}:
		default:
		}
	}
	return n, err
}
func (g *Gateway) startLogging(ctx context.Context) func() {
	file := &timberjack.Logger{Filename: filepath.Join(g.logDir, "gateway.jsonl"), MaxSize: 8, MaxBackups: 3, RotateAt: []string{"00:00"}, FileMode: 0600}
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
				g.setLogState(false, code)
			}
		}
	}()
	return func() { slog.SetDefault(previous); cancel(); <-done; file.Close() }
}

func (g *Gateway) setLogState(read bool, code string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if read {
		g.logRead = code
	} else {
		g.logWrite = code
	}
	// 成功写日志不能清除读故障，只有对应操作恢复后才更新为正常。
	if g.logWrite != "" && g.logWrite != "OK" {
		code = g.logWrite
	} else if g.logRead != "" && g.logRead != "OK" {
		code = g.logRead
	}
	if g.storage.Log.Status != code {
		g.storage.Log = model.State{Status: code, Timestamp: model.Now()}
		g.changedLocked()
	}
}
