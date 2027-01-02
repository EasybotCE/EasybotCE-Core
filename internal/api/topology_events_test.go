package api

import (
	"context"
	"reflect"
	"testing"

	"easybot/internal/bridge"
	"easybot/internal/plugin"
)

type routeEventPlugins struct {
	PluginManager
	bus *plugin.EventBus
}

func (p routeEventPlugins) Events() *plugin.EventBus { return p.bus }

func TestRouteAppliedIncludesRemovedEndpointsOnce(t *testing.T) {
	bus := plugin.NewEventBus()
	bus.SetAuthorizer(func(string, string) bool { return true })
	got := map[string]int{}
	_, err := bus.Subscribe("test", "route.applied", 0, func(_ context.Context, e plugin.EventEnvelope) (plugin.EventResult, error) {
		got[e.ServerID]++
		return plugin.EventResult{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	s := server{plugins: routeEventPlugins{bus: bus}}
	route := func(dest string) *topology {
		return &topology{Routes: []connection{{Route: bridge.Route{ServerID: "A", Target: dest}}}}
	}
	s.publishRouteApplied(context.Background(), route("B"), route("C"))
	if !reflect.DeepEqual(got, map[string]int{"A": 1, "B": 1, "C": 1}) {
		t.Fatalf("retarget notifications: %v", got)
	}
	got = map[string]int{}
	s.publishRouteApplied(context.Background(), route("C"), &topology{})
	if !reflect.DeepEqual(got, map[string]int{"A": 1, "C": 1}) {
		t.Fatalf("clear notifications: %v", got)
	}
}
