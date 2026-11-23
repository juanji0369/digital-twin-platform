package httpapi

import (
	"io"
	"mime"
	"net/http"
	"strconv"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/connectivity"
)

func (a *API) logFiles(w http.ResponseWriter, r *http.Request, _ *session, id string) {
	type info struct {
		Name string `json:"fileName"`
		Size uint64 `json:"size"`
	}
	list := []info{}
	err := a.gatewaysService.Proxy(r.Context(), id, connectivity.Logs, &pb.AppLogMessage{Body: &pb.AppLogMessage_ListLogFilesReq{ListLogFilesReq: &pb.ListLogFilesReq{}}}, func(body any) (bool, error) {
		resp := body.(*pb.GatewayLogMessage).GetListLogFilesResp()
		if resp == nil {
			return true, io.ErrUnexpectedEOF
		}
		for _, item := range resp.List {
			list = append(list, info{item.FileName, item.Size})
		}
		return true, nil
	})
	result(w, map[string]any{"list": list}, err)
}
func (a *API) downloadLog(w http.ResponseWriter, r *http.Request, _ *session, id string) {
	started := false
	var remaining uint64
	name := r.URL.Query().Get("fileName")
	err := a.gatewaysService.Proxy(r.Context(), id, connectivity.Logs, &pb.AppLogMessage{Body: &pb.AppLogMessage_LogFileReq{LogFileReq: &pb.LogFileReq{FileName: name}}}, func(body any) (bool, error) {
		resp := body.(*pb.GatewayLogMessage).GetLogFileResp()
		if !started {
			f := resp.GetFile()
			if f == nil {
				return true, io.ErrUnexpectedEOF
			}
			remaining = f.Size
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": f.FileName}))
			w.Header().Set("Content-Length", strconv.FormatUint(f.Size, 10))
			w.WriteHeader(200)
			started = true
			return remaining == 0, nil
		}
		chunk := resp.GetChunk()
		if len(chunk) == 0 || len(chunk) > 65536 || uint64(len(chunk)) > remaining {
			return true, io.ErrUnexpectedEOF
		}
		n, err := w.Write(chunk)
		remaining -= uint64(n)
		return remaining == 0, err
	})
	if err != nil {
		if started {
			panic(http.ErrAbortHandler)
		}
		result(w, nil, err)
	}
}
