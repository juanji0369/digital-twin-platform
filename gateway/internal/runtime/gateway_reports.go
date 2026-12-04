package runtime

import (
	"context"
	"errors"
	"log/slog"

	pb "github.com/juanji0369/digital-twin-platform/api/gatewayrpc"
	"github.com/juanji0369/digital-twin-platform/gateway/internal/spool"
	"github.com/juanji0369/digital-twin-platform/internal/model"
	"github.com/juanji0369/digital-twin-platform/internal/wire"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type ReportSender interface {
	SendSamples(context.Context, *pb.CollectionReportReq) error
	FinishSamples(context.Context, []*pb.CollectionReportReq) error
	SendPriority(context.Context, *pb.CollectionReportReq) error
	SendSnapshot(context.Context, *pb.StatusReportReq) error
}

func (g *Gateway) cacheWriteResult(q spool.Queue, count int, err error) {
	kind := "普通采集批次"
	if q == spool.Snapshots {
		kind = "状态快照"
	}
	if errors.Is(err, spool.ErrNotOpen) {
		slog.Warn("补传缓存尚未打开，丢弃新条目", "type", kind, "count", count)
		return
	}
	if errors.Is(err, spool.ErrCapacity) {
		slog.Warn("补传缓存已满，丢弃新条目", "type", kind, "count", count)
		return
	}
	if err != nil {
		slog.Error("补传批量写入失败，丢弃本批条目", "type", kind, "count", count, "error", err)
	}
	g.updateCacheStatus("write."+kind, err)
}

func (g *Gateway) CacheResult(operation string, err error) {
	if err != nil {
		slog.Error("补传缓存操作失败", "operation", operation, "error", err)
	}
	g.updateCacheStatus(operation, err)
}

func (g *Gateway) updateCacheStatus(operation string, err error) {
	fallback := "COLLECTION_DB_WRITE_ERROR"
	if operation == "open" {
		fallback = "COLLECTION_DB_OPEN_ERROR"
	}
	g.status.Cache(operation, spool.ErrorCode(err, fallback))
}

func (g *Gateway) reportState(parent context.Context, s model.Snapshot) {
	m := &pb.StatusReportReq{GatewayId: g.id, Timestamp: s.Timestamp, Version: s.Version, Status: wire.Runtime(s.Status)}
	if err := g.Reports.SendSnapshot(parent, m); err != nil {
		if status.Code(err) == codes.InvalidArgument {
			slog.Error("丢弃格式错误的状态快照", "error", err)
			return
		}
		g.Cache.Enqueue(spool.Snapshots, m)
	}
}
