package domain

import (
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"slices"
	"testing"
)

func TestChangedPathsUsesIDsAcrossReorderEditAndMove(t *testing.T) {
	makeConfig := func() model.Configuration {
		return model.Configuration{Name: "初始名称", Devices: []model.Device{{ID: "d1", Communication: []model.Communication{
			{ID: "c1", Properties: []model.Property{{ID: "p1", Unit: "m"}, {ID: "move"}}},
			{ID: "c2", Properties: []model.Property{{ID: "fixed"}}},
		}}}}
	}
	old, next := makeConfig(), makeConfig()
	next.Name = "新名称"
	channels := next.Devices[0].Communication
	channels[0].Properties[0].Unit = "cm"
	channels[1].Properties = append(channels[1].Properties, channels[0].Properties[1])
	channels[0].Properties = channels[0].Properties[:1]
	channels[0], channels[1] = channels[1], channels[0]
	got, err := ChangedPaths(old, next)
	want := []string{"devices[id=d1].communication[id=c1].properties[id=move]", "devices[id=d1].communication[id=c1].properties[id=p1].unit", "devices[id=d1].communication[id=c2].properties[id=move]", "name"}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("%v, %v", got, err)
	}
}
