package drivers

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/juanji0369/digital-twin-platform/gateway/internal/collection"
	"github.com/juanji0369/digital-twin-platform/internal/model"

	"github.com/gopcua/opcua"
	"github.com/gopcua/opcua/ua"
)

type opcuaDriver struct {
	pointSet
	ctx     context.Context
	cancel  context.CancelFunc
	cb      Callbacks
	options model.OPCUAConnectionOptions
	client  atomic.Pointer[opcua.Client]
	wake    chan struct{}
	wg      sync.WaitGroup
}

func OPCUA(ctx context.Context, o model.ConnectionOptions, points []collection.Point, cb Callbacks) (Driver, error) {
	ctx, cancel := context.WithCancel(ctx)
	d := &opcuaDriver{ctx: ctx, cancel: cancel, cb: cb, options: *o.OPCUA, wake: make(chan struct{}, 1)}
	// 后台协程负责建立会话和维护订阅。主动轮询在调度器的任务中执行。
	d.pointSet.Update(points)
	d.wg.Go(d.run)
	return d, nil
}

func (d *opcuaDriver) signal() {
	// 使用容量为一的通道合并唤醒，后台循环按最新状态检查订阅。
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

func (d *opcuaDriver) Update(points []collection.Point) {
	// 先替换采集配置，再唤醒后台增删订阅。
	d.pointSet.Update(points)
	d.signal()
}

func (d *opcuaDriver) Close() {
	// 通知连接循环和各订阅退出，等会话清理完成后再返回。
	d.cancel()
	d.wg.Wait()
}

func (d *opcuaDriver) PollRequest(ctx context.Context, _ model.RequestOptions, points []collection.Point) {
	nodes := make([]*ua.ReadValueID, 0, len(points))
	positions := make([]int, 0, len(points))
	codes := make([]string, len(points))
	values := make([]float64, len(points))
	for i, p := range points {
		id, err := ua.ParseNodeID(p.Options.OPCUA.NodeID)
		if err != nil {
			codes[i] = "DECODE_ERROR"
			continue
		}
		nodes = append(nodes, &ua.ReadValueID{NodeID: id, AttributeID: ua.AttributeIDValue})
		positions = append(positions, i)
	}
	if len(nodes) > 0 {
		results, code := d.readNodes(ctx, nodes)
		for j, i := range positions {
			codes[i] = code
			if code == "" {
				values[i], codes[i] = opcValue(points[i].Options.OPCUA.NodeID, results[j])
			}
		}
	}
	if ctx.Err() != nil {
		return
	}
	at := model.Now()
	batch := make([]collection.Result, len(points))
	for i, p := range points {
		batch[i] = p.Result(at, values[i], codes[i])
	}
	d.cb.Batch(ctx, batch)
}

func (d *opcuaDriver) readNodes(ctx context.Context, nodes []*ua.ReadValueID) ([]*ua.DataValue, string) {
	c := d.client.Load()
	if c == nil || c.State() != opcua.Connected {
		return nil, "CONNECTION_ERROR"
	}
	ctx, cancel := context.WithTimeout(ctx, ms(d.options.Timeout))
	defer cancel()
	resp, err := c.Read(ctx, &ua.ReadRequest{TimestampsToReturn: ua.TimestampsToReturnBoth, NodesToRead: nodes})
	if err != nil {
		slog.Warn("OPC UA 读取失败", "endpoint", d.options.Endpoint, "error", err)
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ua.StatusBadTimeout) {
			return nil, "TIMEOUT"
		}
		if c.State() != opcua.Connected {
			return nil, "CONNECTION_ERROR"
		}
		return nil, "PROTOCOL_ERROR"
	}
	if resp == nil || len(resp.Results) != len(nodes) {
		return nil, "PROTOCOL_ERROR"
	}
	return resp.Results, ""
}

func opcValue(node string, value *ua.DataValue) (float64, string) {
	// 只接收 Good 质量，Uncertain 和 Bad 都以质量异常上报。
	if value == nil {
		return 0, "PROTOCOL_QUALITY_BAD"
	}
	if uint32(value.Status)&0xc0000000 != 0 {
		slog.Warn("OPC UA 节点质量异常", "node", node, "statusCode", uint32(value.Status), "status", value.Status.Error())
		return 0, "PROTOCOL_QUALITY_BAD"
	}
	if value.Value == nil {
		return 0, "DECODE_ERROR"
	}
	// 解开 OPC UA 数据值。布尔量映射为 0 或 1，数值类型统一转成 float64。
	data := value.Value.Value()
	if boolean, ok := data.(bool); ok {
		if boolean {
			return 1, ""
		}
		return 0, ""
	}
	if n, ok := number(data); ok {
		return n, ""
	}
	return 0, "DECODE_ERROR"
}

func (d *opcuaDriver) run() {
	for d.ctx.Err() == nil {
		c, err := d.connect()
		if err != nil {
			if d.ctx.Err() != nil {
				return
			}
			slog.Warn("OPC UA 建立会话失败", "endpoint", d.options.Endpoint, "error", err)
			d.cb.State("CONNECTION_ERROR")
			if !wait(d.ctx, time.Second) {
				return
			}
			continue
		}
		// 连接成功后才向轮询任务发布客户端。订阅维护结束后先撤下客户端，再关闭会话。
		d.client.Store(c)
		d.reconcile(c)
		d.client.Store(nil)
		d.closeClient(c)
	}
}
