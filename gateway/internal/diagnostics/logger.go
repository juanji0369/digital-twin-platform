package diagnostics

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/DeRuina/timberjack"
)

type diagnosticWriter struct {
	file   *timberjack.Logger
	report func(string)
}

func (w *diagnosticWriter) Write(data []byte) (int, error) {
	n, err := w.file.Write(data)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	w.report(strings.TrimSpace(string(data)))
	return n, err
}
func StartLogging(dir string, report func(string)) func() {
	// 日志按 JSON 行写入，由日志库按大小和午夜时间点轮转，保留最近的归档。
	file := &timberjack.Logger{Filename: filepath.Join(dir, "gateway.jsonl"), MaxSize: 8, MaxBackups: 3, RotateAt: []string{"00:00"}, FileMode: 0600}
	writer := &diagnosticWriter{file: file, report: report}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(writer, nil)))
	return func() { slog.SetDefault(previous); file.Close() }
}
