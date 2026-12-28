package application_test

import (
	"context"
	"easybot/internal/application"
	"encoding/json"
	"errors"
	"testing"
)

type gameStub struct{ lines []string }

func (g *gameStub) Execute(_ context.Context, sid, player, cmd string) (string, string) {
	g.lines = append(g.lines, sid+"|"+player+"|"+cmd)
	return "accepted", "game_submitted"
}
func TestGameSimulateAndExactlyOnce(t *testing.T) {
	db, service, sender, item, evt := fixture(t)
	ctx := context.Background()
	var cmd application.TextCommand
	if err := json.Unmarshal([]byte(item.Detail), &cmd); err != nil {
		t.Fatal(err)
	}
	cmd.Action = &application.CommandAction{Type: "minecraft", Command: "say {arg1}", Executor: "console"}
	cmd.Reply = ""
	data, _ := json.Marshal(cmd)
	item.Detail = string(data)
	if _, err := db.Save(ctx, item); err != nil {
		t.Fatal(err)
	}
	game := new(gameStub)
	service.SetGameExecutor(game, nil)
	sender.err = errors.New("unavailable")
	for _, bad := range []string{"x;stop", "x\nstop", "x|stop", "@a", "/stop"} {
		evt.Content = "/hi " + bad
		if d, _ := service.SimulateForServer(ctx, item.ServerID, item.ID, evt); d.Allowed {
			t.Fatalf("accepted %q", bad)
		}
	}
	evt.Content = "/hi Alex"
	d, err := service.SimulateForServer(ctx, item.ServerID, item.ID, evt)
	if err != nil || !d.Allowed || d.Reply != "say Alex" || len(game.lines) != 0 {
		t.Fatal(err, d, game.lines)
	}
	for range 2 {
		if err = service.Handle(ctx, evt); err != nil {
			t.Fatal(err)
		}
	}
	if len(game.lines) != 1 || game.lines[0] != item.ServerID+"||say Alex" {
		t.Fatal(game.lines)
	}
	a, err := db.CommandAudits(ctx)
	if err != nil || len(a) != 1 || a[0].Reason != "game_submitted" {
		t.Fatal(a, err)
	}
}
