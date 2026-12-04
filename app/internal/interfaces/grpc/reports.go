package grpcapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"

	pb "github.com/juanji0369/digital-twin-platform/api/gatewayrpc"
	"github.com/juanji0369/digital-twin-platform/app/internal/connectivity"
	"github.com/juanji0369/digital-twin-platform/app/internal/gatewayview"
	"github.com/juanji0369/digital-twin-platform/app/internal/gatewayview/domain"
	"github.com/juanji0369/digital-twin-platform/internal/model"
	"github.com/juanji0369/digital-twin-platform/internal/wire"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

func (s *Server) reporting(raw grpc.ServerStream, m connectivity.Method, run func(*connectivity.Stream) error) (err error) {
	st, err := s.open(raw, m)
	if err != nil {
		return err
	}
	defer func() {
		s.sessions.CloseStream(st)
		s.sessions.Record("gRPC.Disconnect", st.Gateway, "", map[string]any{"streamId": st.ID, "rpc": m, "code": connectivity.ErrorCode(err).String()})
	}()
	return serveStream(st, func() error { return run(st) })
}
func consume[T any](s *Server, raw grpc.ClientStreamingServer[T, emptypb.Empty], method connectivity.Method, process func(*connectivity.Stream, *T) error) error {
	return s.reporting(raw, method, func(st *connectivity.Stream) error {
		for {
			v, err := raw.Recv()
			if errors.Is(err, io.EOF) {
				return raw.SendAndClose(&emptypb.Empty{})
			}
			if err != nil {
				return err
			}
			if err = process(st, v); err != nil {
				return err
			}
		}
	})
}
func (s *Server) acceptSamples(st *connectivity.Stream, r *pb.CollectionReportReq, historical bool, ack func() error) error {
	var items []model.Sample
	seen := map[string]bool{}
	for _, g := range r.GetDevices() {
		id := g.GetDeviceId()
		if id == "" || seen[id] || len(g.GetSamples()) == 0 {
			return status.Error(codes.InvalidArgument, "设备采集组非法")
		}
		seen[id] = true
		for _, p := range g.Samples {
			item := model.Sample{DeviceID: id, PropertyID: p.GetPropertyId(), Timestamp: r.Timestamp}
			if p != nil && p.Timestamp != nil {
				item.Timestamp = *p.Timestamp
			}
			switch v := p.GetResult().(type) {
			case *pb.ReportSample_Code:
				item.Code = v.Code
			case *pb.ReportSample_Value:
				n := float64(v.Value)
				item.Value = &n
			case *pb.ReportSample_ValueFloat64:
				item.Value = &v.ValueFloat64
				item.TransformType = "float64"
			}
			items = append(items, item)
		}
	}
	if !domain.ValidBatch(st.Gateway, r.GetTimestamp(), items) {
		return status.Error(codes.InvalidArgument, "采集批次非法")
	}
	b := gatewayview.SampleBatch{Gateway: st.View, Version: r.Version, Timestamp: r.Timestamp, Samples: items}
	accepted := s.sessions.WithCurrent(st, func() {
		s.sessions.Record("gRPC.CollectionReportReq", st.Gateway, "", map[string]any{"timestamp": r.Timestamp, "version": r.Version, "sampleCount": len(items)})
		if historical {
			s.sessions.Events.HistoricalSamples.Publish(b)
		} else {
			s.sessions.Events.Samples.Publish(b)
		}
	})
	if !accepted {
		return status.Error(codes.Canceled, "流已结束")
	}
	// 回执可能等待网络发送。在流登记锁外发送，其他网关仍可接入和上报。
	if ack != nil {
		return ack()
	}
	return nil
}
func (s *Server) consumeSamples(raw grpc.ClientStreamingServer[pb.CollectionReportReq, emptypb.Empty], method connectivity.Method) error {
	return consume(s, raw, method, func(st *connectivity.Stream, r *pb.CollectionReportReq) error {
		err := s.acceptSamples(st, r, method == connectivity.HistoricalSamples, nil)
		if status.Code(err) == codes.InvalidArgument {
			slog.Warn("丢弃格式错误的采集批次", "gatewayId", st.Gateway, "rpc", method, "timestamp", r.GetTimestamp(), "version", r.GetVersion(), "error", err)
			return nil
		}
		return err
	})
}
func (s *Server) ReportSamples(raw grpc.ClientStreamingServer[pb.CollectionReportReq, emptypb.Empty]) error {
	return s.consumeSamples(raw, connectivity.Samples)
}
func (s *Server) ReportHistoricalSamples(raw grpc.ClientStreamingServer[pb.CollectionReportReq, emptypb.Empty]) error {
	return s.consumeSamples(raw, connectivity.HistoricalSamples)
}
func (s *Server) ReportPrioritySamples(raw grpc.BidiStreamingServer[pb.PrioritySampleReport, pb.PrioritySampleReceipt]) error {
	return s.reporting(raw, connectivity.PrioritySamples, func(st *connectivity.Stream) error {
		for {
			m, err := raw.Recv()
			if err != nil {
				return err
			}
			if m.BatchId == "" {
				return status.Error(codes.InvalidArgument, "缺少批次标识")
			}
			if err = s.acceptSamples(st, m.Report, false, func() error { return raw.Send(&pb.PrioritySampleReceipt{BatchId: m.BatchId}) }); err != nil {
				return err
			}
		}
	})
}
func (s *Server) snapshots(raw grpc.ClientStreamingServer[pb.StatusReportReq, emptypb.Empty], historical bool) error {
	method := connectivity.Snapshots
	if historical {
		method = connectivity.HistoricalSnapshots
	}
	return consume(s, raw, method, func(st *connectivity.Stream, r *pb.StatusReportReq) error {
		if r.GatewayId != st.Gateway {
			return status.Error(codes.PermissionDenied, "网关归属错误")
		}
		snapshot := model.Snapshot{Timestamp: r.Timestamp, Version: r.Version, Status: wire.RuntimeModel(r.Status)}
		var err error
		accepted := s.sessions.WithCurrent(st, func() {
			err = s.receiver.Snapshot(st.View, snapshot, historical)
		})
		if !accepted {
			return status.Error(codes.Canceled, "流已结束")
		}
		if err != nil {
			return status.Error(codes.InvalidArgument, err.Error())
		}
		return nil
	})
}
func (s *Server) ReportStatusSnapshots(raw grpc.ClientStreamingServer[pb.StatusReportReq, emptypb.Empty]) error {
	return s.snapshots(raw, false)
}
func (s *Server) ReportHistoricalStatusSnapshots(raw grpc.ClientStreamingServer[pb.StatusReportReq, emptypb.Empty]) error {
	return s.snapshots(raw, true)
}
func (s *Server) ReportDiagnosticLogs(raw grpc.ClientStreamingServer[pb.DiagnosticLog, emptypb.Empty]) error {
	return consume(s, raw, connectivity.Diagnostics, func(st *connectivity.Stream, r *pb.DiagnosticLog) error {
		line := strings.TrimSpace(r.JsonLine)
		if r.Timestamp == 0 || strings.ContainsAny(line, "\r\n") || !json.Valid([]byte(line)) {
			return status.Error(codes.InvalidArgument, "日志格式非法")
		}
		s.sessions.WithCurrent(st, func() {
			s.sessions.Events.Diagnostics.Publish(gatewayview.DiagnosticLog{Gateway: st.Gateway, Timestamp: r.Timestamp, Line: line})
		})
		return nil
	})
}
