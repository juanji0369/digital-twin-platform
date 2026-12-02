package statushttp

import (
	"encoding/json"
	"net/http"

	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
)

func Handler(id string, snapshot func() model.Snapshot) http.Handler {
	mux := http.NewServeMux()
	// 本地状态接口每次收到 GET 请求都读取一次快照，再序列化为 JSON。
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, _ *http.Request) {
		s := snapshot()
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 200, "data": records.SnapshotRecord(id, s)})
	})
	return mux
}
