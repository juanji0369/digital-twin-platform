package domain

import (
	"encoding/json"
	"testing"

	"github.com/juanji0369/digital-twin-platform/internal/model"
)

func TestDraftEndpointIDBeforePublishValidation(t *testing.T) {
	for _, tc := range []struct{ protocol, raw, want string }{
		{"MODBUS_TCP", `{"host":"device","port":502}`, "MODBUS_TCP:device:502"},
		{"TCP_CLIENT", `{"host":"::1","port":502}`, "TCP_CLIENT:[::1]:502"},
		{"TCP", `{"deviceIp":"::1","devicePort":42}`, "TCP:[::1]:42"},
		{"TCP", `{"deviceIp":"::1"}`, "TCP:::1"},
		{"MQTT", `{"broker":"tcp://broker:1883","clientId":"g"}`, "MQTT:tcp://broker:1883:g"},
		{"OPC_UA", `{"endpoint":"opc.tcp://server:4840"}`, "OPC_UA:opc.tcp://server:4840"},
		{"MQTT", `{"broker":"tcp://broker:1883"}`, "draft"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			comm := model.Communication{ID: "draft", Protocol: tc.protocol, Config: json.RawMessage(tc.raw)}
			cfg := model.Configuration{GatewayID: "g", Devices: []model.Device{{ID: "d", Communication: []model.Communication{comm}}}}
			if err := Normalize("g", &cfg, true); err != nil {
				t.Fatal(err)
			}
			if got := cfg.Devices[0].Communication[0].ID; got != tc.want {
				t.Fatalf("草稿通信 ID = %q，期望 %q", got, tc.want)
			}
			if err := Validate(cfg); err == nil {
				t.Fatal("发布时应拒绝未填全的通信配置")
			}
		})
	}
}
