package grpcapi

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"

	pb "github.com/yuzhiyi520/digital-twin-platform/api/gatewayrpc"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/application"
	"github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/domain"
	cfg "github.com/yuzhiyi520/digital-twin-platform/app/internal/configuration/infrastructure"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/testpostgres"
	"github.com/yuzhiyi520/digital-twin-platform/internal/wire"
)

func TestPublishedDeltaPreservesFunctionIdentity(t *testing.T) {
	ctx := t.Context()
	repo, err := testRepo(t, "g", "other")
	if err != nil {
		t.Fatal(err)
	}

	queries := application.NewQueries(repo)
	makeComm := func(id string, port uint16, point string) model.Communication {
		config := map[string]any{"deviceIp": "127.0.0.1",
			"framing": map[string]any{"mode": "fixedLength", "frameLength": 4, "maxFrameLength": 5}}
		if port != 0 {
			config["devicePort"] = port
		}
		raw, _ := json.Marshal(config)
		return model.Communication{ID: id, Protocol: "TCP", Config: raw, Subscriptions: []model.Property{
			{ID: point, Config: json.RawMessage(`{"byteFrom":0,"byteTo":4,"dataType":"text","encoding":"utf-8"}`)},
		}}
	}
	template := model.Configuration{Name: "主网关", GatewayID: "g", ReportInterval: 1000, Devices: []model.Device{
		{ID: "d", GatewayID: "g", Communication: []model.Communication{makeComm("a", 0, "point"), makeComm("b", 9102, "same")}},
		{ID: "ignored", GatewayID: "g", Communication: []model.Communication{makeComm("c", 9103, "q")}},
	}}
	if _, err = repo.SaveDraft(ctx, "g", template); err != nil {
		t.Fatal(err)
	}
	v1, changed, versionChanged, err := repo.Publish(ctx, "g")
	if err != nil || !changed || !versionChanged || v1.Version != 1 {
		t.Fatalf("unexpected publish %+v, %t, %t, %v", v1, changed, versionChanged, err)
	}
	full, err := queries.GatewayDelta(ctx, "g", 0)
	if err != nil {
		t.Fatal(err)
	}
	gateway, err := wire.ApplyConfig(model.Configuration{GatewayID: "g"}, 0, configResponse(full))
	if err != nil || len(gateway.Devices) != 2 {
		t.Fatalf("initial full configuration %+v: %v", gateway, err)
	}

	// 同网关允许同一 IP 配置默认设备和固定来源端口，完整下发保留两种标识。
	channelsAtV1 := domain.CollectConfigurationObjectsByID(gateway).Communications
	for _, id := range []string{"TCP:127.0.0.1", "TCP:127.0.0.1:9102"} {
		if _, exists := channelsAtV1[id]; !exists {
			t.Fatalf("完整配置缺少通信标识 %q", id)
		}
	}

	// 仅修改显示字段，版本与采集对象均保持。
	template.Devices[0].Remark = "new name"
	if _, err = repo.SaveDraft(ctx, "g", template); err != nil {
		t.Fatal(err)
	}
	v, changed, versionChanged, err := repo.Publish(ctx, "g")
	if err != nil || !changed || versionChanged || v.Version != 1 {
		t.Fatalf("display-only publish %+v, %t, %t, %v", v, changed, versionChanged, err)
	}
	if _, _, _, err = repo.Publish(ctx, "g"); !errors.Is(err, domain.ErrNoDraft) {
		t.Fatalf("repeat publish: %v", err)
	}

	// 移迁同一个功能并移除空通信组，设备内另一功能通过 ignore 保留。
	device := &template.Devices[0]
	device.Communication[1].Subscriptions = append(device.Communication[1].Subscriptions, device.Communication[0].Subscriptions[0])
	device.Communication[0].Subscriptions = nil
	if _, err = repo.SaveDraft(ctx, "g", template); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err = repo.Publish(ctx, "g"); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("empty group should fail, got %v", err)
	}
	device.Communication = device.Communication[1:]
	if _, err = repo.SaveDraft(ctx, "g", template); err != nil {
		t.Fatal(err)
	}
	v2, changed, versionChanged, err := repo.Publish(ctx, "g")
	if err != nil || !changed || !versionChanged || v2.Version != 2 {
		t.Fatalf("migration %+v: %v", v2, err)
	}
	update, err := queries.GatewayDelta(ctx, "g", 1)
	if err != nil {
		t.Fatal(err)
	}
	delta := configResponse(update)
	if len(delta.Devices) != 1 || len(delta.Ignore) != 1 || delta.Ignore[0] != "ignored" ||
		len(delta.Devices[0].Communication[0].IgnoreSubscriptionIds) != 1 || delta.Devices[0].Communication[0].IgnoreSubscriptionIds[0] != "same" {
		t.Fatalf("unexpected delta: %v", delta)
	}
	merged, err := wire.ApplyConfig(gateway, 1, delta)
	if err != nil || len(merged.Devices[0].Communication) != 1 || len(merged.Devices[0].Communication[0].Subscriptions) != 2 ||
		merged.Devices[0].Communication[0].ID != "TCP:127.0.0.1:9102" || merged.Devices[0].Communication[0].Subscriptions[0].ID != "point" {
		t.Fatalf("migrated configuration %+v: %v", merged, err)
	}
	same, err := queries.GatewayDelta(ctx, "g", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(same.Devices) != 0 || len(same.Ignore) != 2 {
		t.Fatalf("same version result %v", same)
	}
	ahead, err := queries.GatewayDelta(ctx, "g", 8)
	if err != nil {
		t.Fatal(err)
	}
	if len(ahead.Ignore) != 0 || len(ahead.Devices) != 2 {
		t.Fatalf("gateway-ahead result %v", ahead)
	}
	// 两个网关可使用相同端点。一个网关修改端口后，只迁移自身功能。
	second := model.Configuration{Name: "备用", GatewayID: "other", Devices: []model.Device{{ID: "other-device", Communication: []model.Communication{makeComm("", 9102, "point")}}}}
	if _, err := repo.SaveDraft(ctx, "other", second); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := repo.Publish(ctx, "other"); err != nil {
		t.Fatal(err)
	}
	device.Communication[0].Config = makeComm("", 9500, "").Config
	if _, err := repo.SaveDraft(ctx, "g", template); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := repo.Publish(ctx, "g"); err != nil {
		t.Fatal(err)
	}
	replacement, err := queries.GatewayDelta(ctx, "g", 2)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := wire.ApplyConfig(merged, 2, configResponse(replacement))
	if err != nil {
		t.Fatal(err)
	}
	channels := updated.Devices[0].Communication
	if len(channels) != 1 || channels[0].ID != "TCP:127.0.0.1:9500" || len(channels[0].Subscriptions) != 2 || channels[0].Subscriptions[0].ID != "point" || channels[0].Subscriptions[1].ID != "same" {
		t.Fatalf("unexpected replacement: %+v", channels)
	}
	other, _, err := repo.Current(ctx, "other")
	if err != nil || other.Config.Devices[0].Communication[0].ID != "TCP:127.0.0.1:9102" {
		t.Fatalf("other gateway changed: %+v, %v", other, err)
	}

}

func TestTCPClientPublishedRequestDelta(t *testing.T) {
	ctx := t.Context()
	repo, err := testRepo(t, "g")
	if err != nil {
		t.Fatal(err)
	}

	queries := application.NewQueries(repo)
	comm := model.Communication{Protocol: "TCP_CLIENT", Requests: []model.CollectionRequest{{ID: "read", SamplingInterval: 250, Properties: []model.Property{{ID: "p", Config: json.RawMessage(`{"byteFrom":0,"byteTo":2,"dataType":"text"}`)}}}}}
	draft := model.Configuration{Name: "测试网关", GatewayID: "g", ReportInterval: 1000, Devices: []model.Device{{ID: "d", GatewayID: "g", Communication: []model.Communication{comm}}}}
	local := model.Configuration{GatewayID: "g"}
	for base, command := range []string{"01", "02"} {
		raw := json.RawMessage(`{"host":"2001:db8::1","port":5000,"timeout":1000}`)
		req := json.RawMessage(`{"requestHex":"` + command + `","framing":{"mode":"fixedLength","frameLength":2,"maxFrameLength":2}}`)
		draft.Devices[0].Communication[0].Config = raw
		draft.Devices[0].Communication[0].Requests[0].Config = req
		if _, err = repo.SaveDraft(ctx, "g", draft); err != nil {
			t.Fatal(err)
		}
		published, _, _, err := repo.Publish(ctx, "g")
		if err != nil || published.Version != uint64(base+1) {
			t.Fatalf("publish %d: %v", published.Version, err)
		}
		delta, err := queries.GatewayDelta(ctx, "g", uint64(base))
		if err != nil {
			t.Fatal(err)
		}
		local, err = wire.ApplyConfig(local, uint64(base), configResponse(delta))
		if err != nil {
			t.Fatal(err)
		}
		got := local.Devices[0].Communication[0]
		if got.ID != "TCP_CLIENT:[2001:db8::1]:5000" || got.Protocol != "TCP_CLIENT" || len(got.Requests) != 1 || len(got.Requests[0].Properties) != 1 || !model.JSONEqual(got.Requests[0].Config, req) || !model.JSONEqual(got.Config, raw) {
			t.Fatalf("unexpected v%d communication: %+v", published.Version, got)
		}
	}
}

func TestMixedOPCDeltaMovesPropertyBetweenRequestAndSubscription(t *testing.T) {
	ctx := t.Context()
	repo, err := testRepo(t, "g")
	if err != nil {
		t.Fatal(err)
	}

	queries := application.NewQueries(repo)
	point := func(id string) model.Property {
		return model.Property{ID: id, Config: json.RawMessage(`{"nodeId":"ns=1;s=` + id + `"}`)}
	}
	request := func(id string, points ...model.Property) model.CollectionRequest {
		return model.CollectionRequest{ID: id, SamplingInterval: 1000, Config: json.RawMessage("{}"), Properties: points}
	}
	config := model.Configuration{Name: "测试", GatewayID: "g", Devices: []model.Device{{ID: "d", Communication: []model.Communication{{
		Protocol: "OPC_UA", Config: json.RawMessage(`{"endpoint":"opc.tcp://device:4840","timeout":1000,"sessionTimeout":30000}`),
		Requests: []model.CollectionRequest{request("a", point("move"), point("keep")), request("b", point("other"))}, Subscriptions: []model.Property{point("sample")}}}}}}
	publish := func() {
		t.Helper()
		if _, e := repo.SaveDraft(ctx, "g", config); e != nil {
			t.Fatal(e)
		}
		if _, _, _, e := repo.Publish(ctx, "g"); e != nil {
			t.Fatal(e)
		}
	}
	delta := func(v uint64) *pb.ConfigResp {
		t.Helper()
		d, e := queries.GatewayDelta(ctx, "g", v)
		if e != nil {
			t.Fatal(e)
		}
		return configResponse(d)
	}
	publish()
	local, err := wire.ApplyConfig(model.Configuration{GatewayID: "g"}, 0, delta(0))
	if err != nil {
		t.Fatal(err)
	}
	comm := &config.Devices[0].Communication[0]
	comm.Requests[0].Properties = comm.Requests[0].Properties[1:]
	comm.Subscriptions = append(comm.Subscriptions, point("move"))
	publish()
	update := delta(1)
	u := update.Devices[0].Communication[0]
	if len(u.Requests) != 1 || u.Requests[0].Id != "a" || len(u.Requests[0].Properties) != 1 || u.Requests[0].Properties[0].Id != "keep" ||
		!slices.Equal(u.IgnoreRequestIds, []string{"b"}) || !slices.Equal(u.IgnoreSubscriptionIds, []string{"sample"}) || len(u.Subscriptions) != 1 || u.Subscriptions[0].Id != "move" {
		t.Fatalf("unexpected move: %v", u)
	}
	merged, err := wire.ApplyConfig(local, 1, update)
	if err != nil {
		t.Fatal(err)
	}
	comm.Requests = comm.Requests[:1]
	comm.Subscriptions = comm.Subscriptions[1:]
	publish()
	fromV1, err := wire.ApplyConfig(local, 1, delta(1))
	if err != nil {
		t.Fatal(err)
	}
	fromV2, err := wire.ApplyConfig(merged, 2, delta(2))
	if err != nil {
		t.Fatal(err)
	}
	full, err := wire.ApplyConfig(model.Configuration{GatewayID: "g"}, 0, delta(0))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fromV1, full) || !reflect.DeepEqual(fromV2, full) {
		t.Fatalf("跨版本删除后与全量不同: %+v / %+v / %+v", fromV1, fromV2, full)
	}
}

func testRepo(t *testing.T, ids ...string) (*cfg.Repository, error) {
	r, err := cfg.New(testpostgres.DB(t, testpostgres.URL(t)))
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if _, err = r.Register(t.Context(), domain.Registration{ID: id, Name: id}); err != nil {
			return nil, err
		}
	}
	return r, nil
}
