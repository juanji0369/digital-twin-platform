package runtime

import (
	"context"
	"errors"

	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"time"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/internal/wire"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/types/known/emptypb"
)

func (g *Gateway) runStreams(ctx context.Context, c pb.GatewayServiceClient, token string) {
	ctx = metadata.AppendToOutgoingContext(ctx, "gateway-id", g.id, "gateway-token", token)
	syncNow := make(chan struct{}, 1)
	wake := func() {
		select {
		case syncNow <- struct{}{}:
		default:
		}
	}
	wake()
	g.scheduler.Schedule(scheduler.Task{ID: "config.sync", Interval: 30 * time.Second, Run: func(context.Context) { wake() }}, 30*time.Second)
	defer g.scheduler.Remove("config.sync")
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-syncNow:
				g.mu.Lock()
				cfg, v := g.config, g.version
				g.mu.Unlock()
				attempt, cancel := context.WithTimeout(ctx, g.timeout)
				r, err := c.GetConfigDelta(attempt, &pb.ConfigReq{GatewayId: g.id, Version: v, Timestamp: model.Now()})
				cancel()
				if err == nil && r.BaseVersion != v {
					err = errors.New("配置响应基础版本不匹配")
				}
				if err == nil && r.Version != v {
					var next model.Configuration
					next, err = wire.ApplyConfig(cfg, v, r)
					if err == nil {
						var plans map[string]connectionPlan
						plans, err = prepare(next)
						if err == nil && ctx.Err() == nil {
							g.apply(next, r.Version, plans)
							g.persistCurrent()
						}
					}
				}
				if err != nil && ctx.Err() == nil {
					slog.Warn("配置同步失败", "error", err)
				}
			}
		}
	})
	reconnect := func(open func(context.Context) error) {
		wg.Go(func() {
			for ctx.Err() == nil {
				child, cancel := context.WithCancel(ctx)
				err := open(child)
				cancel()
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					slog.Warn("网关业务流结束", "error", err)
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(g.retry):
				}
			}
		})
	}
	reconnect(func(ctx context.Context) error {
		stream, err := c.WatchConfigVersion(ctx, &emptypb.Empty{})
		if err != nil {
			return err
		}
		if _, err = stream.Header(); err != nil {
			return err
		}
		wake()
		for {
			r, err := stream.Recv()
			if err != nil {
				return err
			}
			g.mu.Lock()
			newer := r.Version > g.version
			g.mu.Unlock()
			if newer {
				wake()
			}
		}
	})
	reconnect(func(ctx context.Context) error {
		st, err := c.ReportSamples(ctx)
		if err != nil {
			return err
		}
		if _, err = st.Header(); err != nil {
			return err
		}
		g.latestMu.Lock()
		clear(g.latest)
		ch := make(chan *pb.CollectionReportReq)
		g.sampleReports = ch
		g.latestMu.Unlock()
		defer func() { g.latestMu.Lock(); g.sampleReports = nil; clear(g.latest); g.latestMu.Unlock() }()
		// 客户端流的服务端可在没有新采集时撤销凭据。
		done := make(chan error, 1)
		go func() { done <- st.RecvMsg(new(emptypb.Empty)) }()
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case err := <-done:
				return err
			case r := <-ch:
				if err := st.Send(r); err != nil {
					return err
				}
			}
		}
	})
	reconnect(func(ctx context.Context) error {
		st, err := c.SyncStatus(ctx)
		if err != nil {
			return err
		}
		if _, err = st.Header(); err != nil {
			return err
		}
		updates := make(chan model.Snapshot, g.stateCapacity)
		g.mu.Lock()
		g.statusReports = updates
		s := g.snapshotLocked()
		if g.latestSnapshot.Timestamp != 0 {
			s = g.latestSnapshot
		}
		g.mu.Unlock()
		defer func() { g.mu.Lock(); g.statusReports = nil; g.mu.Unlock() }()
		send := func(s model.Snapshot) error {
			return st.Send(&pb.GatewayStatusMessage{Body: &pb.GatewayStatusMessage_StatusReportReq{StatusReportReq: &pb.StatusReportReq{GatewayId: g.id, Timestamp: s.Timestamp, Version: s.Version, Status: wire.Runtime(s.Status)}}})
		}
		if err = send(s); err != nil {
			return err
		}
		requests, errs := receive(ctx, st.Recv)
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case err := <-errs:
				return err
			case s := <-updates:
				if err := send(s); err != nil {
					return err
				}
			case q := <-requests:
				s := g.snapshot()
				if err = st.Send(&pb.GatewayStatusMessage{RequestId: q.RequestId, Body: &pb.GatewayStatusMessage_StatusResp{StatusResp: &pb.StatusResp{GatewayId: g.id, Timestamp: s.Timestamp, Version: s.Version, Status: wire.Runtime(s.Status)}}}); err != nil {
					return err
				}
			}
		}
	})
	reconnect(func(ctx context.Context) error {
		st, err := c.QueryHistory(ctx)
		if err != nil {
			return err
		}
		for {
			q, err := st.Recv()
			if err != nil {
				return err
			}
			in := &pb.AppMessage{RequestId: q.RequestId}
			switch b := q.Body.(type) {
			case *pb.AppHistoryMessage_HistoryReq:
				in.Body = &pb.AppMessage_HistoryReq{HistoryReq: b.HistoryReq}
			case *pb.AppHistoryMessage_StatusHistoryReq:
				in.Body = &pb.AppMessage_StatusHistoryReq{StatusHistoryReq: b.StatusHistoryReq}
			}
			r := g.query(ctx, in)
			out := &pb.GatewayHistoryMessage{RequestId: q.RequestId, Code: r.Code}
			switch b := r.Body.(type) {
			case *pb.GatewayMessage_HistoryResp:
				out.Body = &pb.GatewayHistoryMessage_HistoryResp{HistoryResp: b.HistoryResp}
			case *pb.GatewayMessage_StatusHistoryResp:
				out.Body = &pb.GatewayHistoryMessage_StatusHistoryResp{StatusHistoryResp: b.StatusHistoryResp}
			}
			if err = st.Send(out); err != nil {
				return err
			}
		}
	})
	reconnect(func(ctx context.Context) error {
		st, err := c.AccessLogFiles(ctx)
		if err != nil {
			return err
		}
		for {
			req, err := st.Recv()
			if err != nil {
				return err
			}
			if err = g.logRequest(req, st); err != nil {
				return err
			}
		}
	})
	wg.Wait()
}

func receive[T any](ctx context.Context, recv func() (T, error)) (<-chan T, <-chan error) {
	messages := make(chan T)
	errs := make(chan error, 1)
	go func() {
		for {
			m, err := recv()
			if err != nil {
				errs <- err
				return
			}
			select {
			case messages <- m:
			case <-ctx.Done():
				return
			}
		}
	}()
	return messages, errs
}

var logName = regexp.MustCompile(`^gateway(?:-[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}-[0-9]{2}-[0-9]{2}\.[0-9]{3}-(?:size|time)(?:-[0-9]+)?)?\.jsonl$`)

func (g *Gateway) logRequest(req *pb.AppLogMessage, st grpc.BidiStreamingClient[pb.GatewayLogMessage, pb.AppLogMessage]) error {
	out := &pb.GatewayLogMessage{RequestId: req.RequestId}
	failure := func(code codes.Code) error { out.Body = nil; out.Code = uint32(code); return st.Send(out) }
	if req.GetListLogFilesReq() != nil {
		entries, err := os.ReadDir(g.logDir)
		if err != nil {
			return failure(codes.Internal)
		}
		list := &pb.ListLogFilesResp{}
		for _, entry := range entries {
			if !entry.Type().IsRegular() || !logName.MatchString(entry.Name()) {
				continue
			}
			info, err := entry.Info()
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return failure(codes.Internal)
			}
			list.List = append(list.List, &pb.LogFileInfo{FileName: entry.Name(), Size: uint64(info.Size())})
		}
		sort.Slice(list.List, func(i, j int) bool { return list.List[i].FileName > list.List[j].FileName })
		out.Body = &pb.GatewayLogMessage_ListLogFilesResp{ListLogFilesResp: list}
		return st.Send(out)
	}
	if req.GetLogFileReq() == nil {
		return failure(codes.InvalidArgument)
	}
	name := req.GetLogFileReq().FileName
	if name == "" {
		name = "gateway.jsonl"
	}
	if !logName.MatchString(name) {
		return failure(codes.InvalidArgument)
	}
	path := filepath.Join(g.logDir, name)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return failure(codes.NotFound)
	}
	if err != nil || !info.Mode().IsRegular() {
		return failure(codes.InvalidArgument)
	}
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return failure(codes.NotFound)
	}
	if err != nil {
		return failure(codes.Internal)
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil {
		return failure(codes.Internal)
	}
	out.Body = &pb.GatewayLogMessage_LogFileResp{LogFileResp: &pb.LogFileResp{Data: &pb.LogFileResp_File{File: &pb.LogFileInfo{FileName: name, Size: uint64(info.Size())}}}}
	if err = st.Send(out); err != nil {
		return err
	}
	for left := info.Size(); left > 0; {
		chunk := make([]byte, min(left, 65536))
		if _, err = io.ReadFull(file, chunk); err != nil {
			return failure(codes.Internal)
		}
		out.Body = &pb.GatewayLogMessage_LogFileResp{LogFileResp: &pb.LogFileResp{Data: &pb.LogFileResp_Chunk{Chunk: chunk}}}
		if err = st.Send(out); err != nil {
			return err
		}
		left -= int64(len(chunk))
	}
	return nil
}
