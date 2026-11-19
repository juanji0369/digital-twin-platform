package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/drivers"
	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/scheduler"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

func loadConfig(db *sql.DB, id string) (model.Configuration, uint64, error) {
	c := model.Configuration{GatewayID: id, ReportInterval: 1000, Devices: []model.Device{}}
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS gateway_config (
 gateway_id TEXT PRIMARY KEY NOT NULL,version INTEGER NOT NULL CHECK(version>=0),config_json TEXT NOT NULL CHECK(json_valid(config_json)))`)
	if err != nil {
		return c, 0, err
	}
	var version uint64
	var raw string
	err = db.QueryRow("SELECT version,config_json FROM gateway_config WHERE gateway_id=?", id).Scan(&version, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return c, 0, nil
	}
	if err != nil {
		return c, 0, err
	}
	if err = json.Unmarshal([]byte(raw), &c); err != nil {
		return c, 0, err
	}
	if c.GatewayID != id || c.ReportInterval == 0 {
		return c, 0, fmt.Errorf("本地网关配置不完整")
	}
	return c, version, nil
}

func (g *Gateway) saveConfig(ctx context.Context, c model.Configuration, version uint64) error {
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	tx, err := g.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `INSERT INTO gateway_config VALUES(?,?,?) ON CONFLICT (gateway_id)
 DO UPDATE SET version=excluded.version,config_json=excluded.config_json`, g.id, version, string(raw))
	if err != nil {
		return err
	}
	return tx.Commit()
}

type connectionPlan struct {
	config  model.Communication
	device  string
	options model.ConnectionOptions
	points  []drivers.Point
}

func prepare(c model.Configuration) (map[string]connectionPlan, error) {
	plans := map[string]connectionPlan{}
	for _, device := range c.Devices {
		for _, comm := range device.Communication {
			o, err := model.DecodeOptions[model.ConnectionOptions](comm.Config)
			if err != nil {
				return nil, err
			}
			p := connectionPlan{config: comm, device: device.ID, options: o}
			for _, property := range comm.Properties {
				point, err := model.DecodeOptions[model.PointOptions](property.Config)
				if err != nil {
					return nil, err
				}
				p.points = append(p.points, drivers.Point{Device: device.ID, Property: property, Options: point})
			}
			plans[comm.ID] = p
		}
	}
	return plans, nil
}

type connection struct {
	plan   connectionPlan
	driver drivers.Driver
	ctx    context.Context
	cancel context.CancelFunc
}

func taskID(p drivers.Point) string {
	raw, _ := json.Marshal([2]string{p.Device, p.Property.ID})
	return "poll:" + string(raw)
}

func poll(p drivers.Point, c connectionPlan) bool {
	return c.config.Protocol == "MODBUS_TCP" || c.config.Protocol == "OPC_UA" && p.Options.Mode == "poll"
}

// apply 按连接差异停用受影响的任务，保留同连接上的在途轮询及其启动参数。
func (g *Gateway) apply(c model.Configuration, version uint64, plans map[string]connectionPlan) {
	g.configMu.Lock()
	defer g.configMu.Unlock()
	g.mu.Lock()
	g.beforeApply = g.snapshotLocked()
	g.applying = true
	g.mu.Unlock()
	var waits []<-chan struct{}
	for id, old := range g.connections {
		p, ok := plans[id]
		if !ok || p.device != old.plan.device || !model.SameConnection(old.plan.config, p.config) || old.driver == nil {
			old.cancel()
			delete(g.connections, id)
			g.mu.Lock()
			delete(g.active, id)
			delete(g.issues, id)
			g.mu.Unlock()
			for _, point := range old.plan.points {
				if poll(point, old.plan) {
					if done := g.scheduler.Remove(taskID(point)); done != nil {
						waits = append(waits, done)
					}
				}
			}
			if old.driver != nil {
				old.driver.Close()
			}
			continue
		}
		current := map[string]drivers.Point{}
		for _, point := range p.points {
			current[point.Property.ID] = point
		}
		for _, point := range old.plan.points {
			if next, ok := current[point.Property.ID]; poll(point, old.plan) && (!ok || !poll(next, p)) {
				if done := g.scheduler.Remove(taskID(point)); done != nil {
					waits = append(waits, done)
				}
			}
		}
	}
	for _, done := range waits {
		<-done
	}
	var total uint32
	for id, p := range plans {
		co := g.connections[id]
		previous := map[string]drivers.Point{}
		if co == nil {
			ctx, cancel := context.WithCancel(g.deviceCtx)
			co = &connection{ctx: ctx, cancel: cancel, plan: p}
			g.connections[id] = co
			g.mu.Lock()
			g.active[id] = co
			g.issues[id] = model.Issue{DeviceID: p.device, CommunicationID: id, State: model.State{Status: "UNKNOWN", Timestamp: model.Now()}}
			g.mu.Unlock()
			g.openConnection(id, co, p)
		} else {
			for _, point := range co.plan.points {
				previous[point.Property.ID] = point
			}
			co.plan = p
		}
		if co.driver != nil {
			co.driver.Update(p.points)
		}
		for _, point := range p.points {
			total++
			if !poll(point, p) || co.driver == nil {
				continue
			}
			if before, ok := previous[point.Property.ID]; ok && poll(before, p) && model.SameProperty(before.Property, point.Property) {
				continue
			}
			g.schedulePoll(id, co, point)
		}
	}
	g.mu.Lock()
	change := g.version != version || g.connectionTotal != uint32(len(plans)) || g.propertyTotal != total || g.deviceTotal != uint32(len(c.Devices))
	g.version = version
	g.config = c
	g.connectionTotal = uint32(len(plans))
	g.propertyTotal = total
	g.deviceTotal = uint32(len(c.Devices))
	g.applying = false
	if g.streamSnapshot {
		g.debounce = false
		g.scheduler.Remove("state.debounce")
		g.takeSnapshotLocked()
	} else if change || g.dirty {
		g.changedLocked()
	}
	g.mu.Unlock()
	g.updateInterval(c.ReportInterval)
}

func (g *Gateway) openConnection(id string, co *connection, p connectionPlan) {
	build := g.drivers[p.config.Protocol]
	if build == nil {
		g.setConnection(id, co, p.device, "CONNECTION_ERROR")
		return
	}
	driver, err := build(co.ctx, p.options, drivers.Callbacks{
		State: func(code string) { g.setConnection(id, co, p.device, code) },
		Batch: g.accept,
	})
	if err != nil {
		slog.Warn("设备连接初始化失败", "communication", id, "protocol", p.config.Protocol)
		g.setConnection(id, co, p.device, "CONNECTION_ERROR")
		return
	}
	co.driver = driver
}

func (g *Gateway) schedulePoll(id string, co *connection, point drivers.Point) {
	interval := time.Duration(*point.Property.SamplingInterval) * time.Millisecond
	driver := co.driver
	g.scheduler.Schedule(scheduler.Task{ID: taskID(point), Connection: id, Interval: interval, Run: func(ctx context.Context) {
		value, code := driver.Poll(ctx, point)
		if ctx.Err() == nil {
			g.accept(ctx, []drivers.Result{point.Result(model.Now(), value, code)})
		}
	}}, interval)
}

func (g *Gateway) retryConnections(ctx context.Context) {
	ticker := time.NewTicker(g.retry)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		g.configMu.Lock()
		if ctx.Err() == nil {
			for id, co := range g.connections {
				if co.driver != nil {
					continue
				}
				g.openConnection(id, co, co.plan)
				if co.driver == nil {
					continue
				}
				co.driver.Update(co.plan.points)
				for _, point := range co.plan.points {
					if poll(point, co.plan) {
						g.schedulePoll(id, co, point)
					}
				}
			}
		}
		g.configMu.Unlock()
	}
}
