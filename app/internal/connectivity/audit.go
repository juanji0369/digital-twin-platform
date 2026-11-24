package connectivity

import (
	"context"
	"errors"
	"io"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type PublishEvent func(kind, gateway, device string, details any)

type proxyTrace struct {
	message, device, file string
	request, result       map[string]any
	bytes                 uint64
}

func traceRequest(req ProxyRequest) proxyTrace {
	// 按请求类型提取审计需要的字段。请求和响应共用一个请求 ID，便于配对查询。
	t := proxyTrace{request: map[string]any{"requestId": req.ID}, result: map[string]any{"requestId": req.ID}}
	switch m := req.Body.(type) {
	case *pb.StatusReq:
		t.message = "Status"
	case *pb.AppHistoryMessage:
		if q := m.GetHistoryReq(); q != nil {
			t.message = "History"
			t.device = q.DeviceId
			t.request["propertyIds"] = append([]string{}, q.PropertyIds...)
			t.rangeFields(q.From, q.To, q.Page, q.PageSize)
		} else if q := m.GetStatusHistoryReq(); q != nil {
			t.message = "StatusHistory"
			t.rangeFields(q.From, q.To, q.Page, q.PageSize)
		}
	case *pb.AppLogMessage:
		if q := m.GetLogFileReq(); q != nil {
			t.message = "LogFile"
			t.file = q.FileName
			if t.file == "" {
				t.file = "gateway.jsonl"
			}
			t.request["fileName"] = t.file
		} else {
			t.message = "ListLogFiles"
		}
	}
	return t
}
func (t *proxyTrace) rangeFields(from, to uint64, page, size uint32) {
	t.request["from"], t.request["to"], t.request["page"], t.request["pageSize"] = from, to, page, size
}
func (t *proxyTrace) page(page, size uint32, total uint64, count int) {
	t.result["page"], t.result["pageSize"], t.result["total"], t.result["recordCount"] = page, size, total, count
}
func (t *proxyTrace) received(body any) {
	switch m := body.(type) {
	case *pb.StatusResp:
		t.result["version"] = m.GetVersion()
	case *pb.GatewayHistoryMessage:
		if p := m.GetHistoryResp(); p != nil {
			t.page(p.Page, p.PageSize, p.Total, len(p.List))
		}
		if p := m.GetStatusHistoryResp(); p != nil {
			t.page(p.Page, p.PageSize, p.Total, len(p.List))
		}
	case *pb.GatewayLogMessage:
		if f := m.GetListLogFilesResp(); f != nil {
			t.result["fileCount"] = len(f.List)
		}
		// 一次下载会收到多块数据，逐块累加实际收到的字节数，供结束时记录审计。
		t.bytes += uint64(len(m.GetLogFileResp().GetChunk()))
	}
}
func ErrorCode(err error) codes.Code {
	switch {
	case err == nil, errors.Is(err, io.EOF):
		return codes.OK
	case errors.Is(err, ErrGatewayOffline):
		return codes.Unavailable
	case errors.Is(err, context.Canceled):
		return codes.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return codes.DeadlineExceeded
	default:
		return status.Code(err)
	}
}
func (s *Service) Record(kind, gateway, device string, details any) {
	if s.publish != nil {
		s.publish(kind, gateway, device, details)
	}
}

func (r ProxyRequest) MessageType() string { return traceRequest(r).message + "Req" }
