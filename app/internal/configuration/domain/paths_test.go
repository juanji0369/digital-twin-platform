package domain

import (
	"github.com/juanji0369/digital-twin-platform/internal/model"
	"slices"
	"testing"
)

func TestChangedPathsUsesIDsAcrossReorderEditAndMove(t *testing.T) {
	makeConfig := func() model.Configuration {
		return model.Configuration{Name: "初始名称", Devices: []model.Device{{ID: "d1", Communication: []model.Communication{
			{ID: "c1", Subscriptions: []model.Property{{ID: "p1", Unit: "m"}, {ID: "move"}}},
			{ID: "c2", Subscriptions: []model.Property{{ID: "fixed"}}},
		}}}}
	}
	old, next := makeConfig(), makeConfig()
	next.Name = "新名称"
	channels := next.Devices[0].Communication
	channels[0].Subscriptions[0].Unit = "cm"
	channels[1].Subscriptions = append(channels[1].Subscriptions, channels[0].Subscriptions[1])
	channels[0].Subscriptions = channels[0].Subscriptions[:1]
	channels[0], channels[1] = channels[1], channels[0]
	got, err := ChangedPaths(old, next)
	want := []string{"devices[id=d1].communication[id=c1].subscriptions[id=move]", "devices[id=d1].communication[id=c1].subscriptions[id=p1].unit", "devices[id=d1].communication[id=c2].subscriptions[id=move]", "name"}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("%v, %v", got, err)
	}
}
