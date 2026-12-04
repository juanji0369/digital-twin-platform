package drivers

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/juanji0369/digital-twin-platform/gateway/internal/collection"
	"github.com/juanji0369/digital-twin-platform/internal/model"

	"github.com/eclipse/paho.mqtt.golang/packets"
)

// 使用真实 Paho 客户端，模拟 broker 在同一份 SUBACK 中允许一个主题、拒绝另一个。
func TestMQTTPartialSubscription(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			packet, err := packets.ReadPacket(conn)
			if err != nil {
				return
			}
			switch p := packet.(type) {
			case *packets.ConnectPacket:
				err = packets.NewControlPacket(packets.Connack).Write(conn)
			case *packets.SubscribePacket:
				ack := packets.NewControlPacket(packets.Suback).(*packets.SubackPacket)
				ack.MessageID = p.MessageID
				for _, topic := range p.Topics {
					code := byte(0)
					if topic == "rejected" {
						code = 0x80
					}
					ack.ReturnCodes = append(ack.ReturnCodes, code)
				}
				err = ack.Write(conn)
			case *packets.DisconnectPacket:
				return
			}
			if err != nil {
				return
			}
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	states := make(chan string, 16)
	reports := make(chan []collection.Result, 4)
	driver, err := MQTT(ctx, model.ConnectionOptions{MQTT: &model.MQTTConnectionOptions{Broker: "tcp://" + listener.Addr().String(), ClientID: "partial-suback", Timeout: 1000}}, nil, Callbacks{
		State: func(s string) {
			select {
			case states <- s:
			case <-ctx.Done():
			}
		},
		Batch: func(_ context.Context, r []collection.Result) {
			select {
			case reports <- r:
			case <-ctx.Done():
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer driver.Close()
	driver.(PointSubscriber).Update([]collection.Point{{PropertyID: "accepted", Options: model.PointOptions{MQTT: &model.MQTTPointOptions{Topic: "allowed", QOS: 1}}},
		{PropertyID: "failed", Options: model.PointOptions{MQTT: &model.MQTTPointOptions{Topic: "rejected"}}}})
	select {
	case batch := <-reports:
		if len(batch) != 1 || batch[0].Sample.PropertyID != "failed" || batch[0].Sample.Code != "SUBSCRIPTION_ERROR" {
			t.Fatal(batch)
		}
	case <-ctx.Done():
		t.Fatal("未收到被拒绝主题的功能结果")
	}
	select {
	case s := <-states:
		if s != "OK" {
			t.Fatal(s)
		}
	default:
		t.Fatal("缺少 broker 连接状态")
	}
}
