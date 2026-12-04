package runtime

import (
	"encoding/json"
	"testing"

	pb "github.com/juanji0369/digital-twin-platform/api/gatewayrpc"
	"github.com/juanji0369/digital-twin-platform/internal/model"
)

func TestPrepareMQTTBytePoint(t *testing.T) {
	property := model.Property{
		ID: "temperature", TransformType: "float64", PriorityReport: true, ReportAllSamples: true,
		Config: json.RawMessage(`{"topic":"sensor/temp","qos":1,"payloadType":"bytes","byteFrom":0,"byteTo":5,"dataType":"text","validRange":{"max":2}}`),
	}
	comm := model.Communication{
		ID: "mqtt", Protocol: "MQTT", Config: json.RawMessage(`{"broker":"tcp://broker:1883","clientId":"gateway","timeout":1000}`),
		Subscriptions: []model.Property{property},
	}
	cfg := model.Configuration{Devices: []model.Device{{ID: "d", Communication: []model.Communication{comm}}}}
	g := new(Gateway)
	plans, err := g.prepareConnections(cfg, 7, nil)
	if err != nil {
		t.Fatal(err)
	}
	plan := plans[comm.ID]
	point := plan.Subscriptions[0]
	mqtt := point.Options.MQTT
	if plan.Protocol != comm.Protocol || mqtt == nil || mqtt.Topic != "sensor/temp" || mqtt.QOS != 1 || mqtt.PayloadType != "bytes" {
		t.Fatalf("订阅参数有误: %+v", mqtt)
	}
	r := point.Result(1, 1.001, "")
	if r.Sample.PropertyID != property.ID || r.Sample.Value == nil || *r.Sample.Value != 1.001 || r.Sample.TransformType != "float64" || r.Version != 7 || r.CommunicationID != comm.ID || r.RequestID != "" || !r.PriorityReport || !r.ReportAllSamples {
		t.Fatalf("样点或上报策略有误: %+v", r)
	}
	if r := point.Result(1, 3, ""); r.Sample.Code != "OUT_OF_RANGE" {
		t.Fatalf("超出有效范围的样点: %+v", r)
	}
	t.Run("保留订阅使用运行定义并绑定新版本", func(t *testing.T) {
		g.connections = plans
		comm.Subscriptions[0].PriorityReport = false
		update := &pb.ConfigResp{BaseVersion: 7, Version: 8, Devices: []*pb.DeviceConfig{{
			Id: "d", Communication: []*pb.CommunicationConfig{{Id: comm.ID, IgnoreSubscriptionIds: []string{property.ID}}},
		}}}
		next, err := g.prepareConnections(cfg, 8, update)
		if err != nil {
			t.Fatal(err)
		}
		got := next[comm.ID].Subscriptions
		if len(got) != 1 || got[0].Version != 8 || !got[0].PriorityReport || plan.Subscriptions[0].Version != 7 {
			t.Fatalf("保留订阅应继承运行中的上报策略并绑定版本 8，旧版本应继续为 7，得到新订阅 %+v，旧订阅 %+v", got, plan.Subscriptions)
		}
	})
}

func TestRetainedRequestUsesLiveDefinitionAndBindsNewVersion(t *testing.T) {
	cfg := model.Configuration{Devices: []model.Device{{ID: "d", Communication: []model.Communication{{
		ID: "modbus", Protocol: "MODBUS_TCP", Config: json.RawMessage(`{"host":"localhost","port":502,"timeout":1000}`),
		Requests: []model.CollectionRequest{{ID: "read", SamplingInterval: 10, Config: json.RawMessage(`{"slaveId":1,"functionCode":3,"startAddress":1,"quantity":1}`), Properties: []model.Property{{ID: "p", Config: json.RawMessage(`{"offset":0,"dataType":"int16","byteOrder":"AB"}`)}}}},
	}}}}}
	g := new(Gateway)
	current, err := g.prepareConnections(cfg, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	g.connections = current
	old := current["modbus"].Requests["read"]
	cfg.Devices[0].Communication[0].Requests[0].SamplingInterval = 20
	update := &pb.ConfigResp{BaseVersion: 1, Version: 2, Devices: []*pb.DeviceConfig{{Id: "d", Communication: []*pb.CommunicationConfig{{Id: "modbus", IgnoreRequestIds: []string{"read"}}}}}}
	next, err := g.prepareConnections(cfg, 2, update)
	if err != nil {
		t.Fatal(err)
	}
	got := next["modbus"].Requests["read"]
	if got.Options.SamplingInterval != 10 || got.Points[0].Version != 2 || old.Points[0].Version != 1 {
		t.Fatal(old, got)
	}
}
