package configuration

import (
	"encoding/json"
	"testing"

	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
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
	plans, err := Prepare(model.Configuration{Devices: []model.Device{{ID: "d", Communication: []model.Communication{comm}}}}, 7)
	if err != nil {
		t.Fatal(err)
	}
	plan := plans[comm.ID]
	point := plan.Subscriptions[0]
	mqtt := point.Options.MQTT
	if plan.Protocol != comm.Protocol || mqtt == nil || mqtt.Topic != "sensor/temp" || mqtt.QOS != 1 || mqtt.PayloadType != "bytes" {
		t.Fatalf("订阅参数有误: %+v", mqtt)
	}
	v, code := point.Field([]byte("1.001"))
	r := point.Result(1, v, code)
	if r.Sample.PropertyID != property.ID || r.Sample.Value == nil || *r.Sample.Value != 1.001 || r.Sample.TransformType != "float64" || r.Version != 7 || r.Communication != comm.ID || r.Request != "" || !r.PriorityReport || !r.ReportAllSamples {
		t.Fatalf("样点或上报策略有误: %+v", r)
	}
	if r := point.Result(1, 3, ""); r.Sample.Code != "OUT_OF_RANGE" {
		t.Fatalf("超出有效范围的样点: %+v", r)
	}
}
