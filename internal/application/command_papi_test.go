package application_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"easybot/internal/application"
	"easybot/internal/bridge"
	"easybot/internal/model"
)

type papiStub struct {
	calls                         int
	server, player, query, result string
	err                           error
}

func (p *papiStub) QueryPlaceholders(ctx context.Context, server, player, query string) (string, error) {
	p.calls++
	p.server, p.player, p.query = server, player, query
	return p.result, p.err
}

func TestCommandPAPI(t *testing.T) {
	for _, tc := range []struct {
		name, mode, permission, reply, output, reason, expected string
		err                                                     error
	}{
		{name: "server", mode: "auto", reply: "%server_online% {args} {sender} %server_online%", output: "{sender}", expected: "{sender} %player_uuid% %server_tps% {sender}"},
		{name: "literal", reply: "%server_online%", expected: "%server_online%"},
		{name: "denied", mode: "server", permission: "admin", reply: "%server_online%", reason: "permission_denied"},
		{name: "auto player", mode: "auto", reply: "%player_name%", reason: "binding_required"},
		{name: "bound", mode: "bound", reply: "%server_online%", reason: "binding_required"},
		{name: "offline", mode: "auto", reply: "%server_online%", err: bridge.ErrServerOffline, reason: "papi_offline"},
		{name: "timeout", mode: "server", reply: "%server_online%", err: context.DeadlineExceeded, reason: "papi_timeout"},
		{name: "missing expansion", mode: "server", reply: "%server_online%", output: "%server_online%", reason: "papi_unresolved"},
		{name: "invalid response", mode: "server", reply: "%server_online%", output: "1\n2", reason: "papi_invalid_result"},
		{name: "too long", mode: "server", reply: "%server_online%%server_online%", output: strings.Repeat("a", 2001), reason: "reply_too_long"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, service, sender, item, e := fixture(t)
			ctx := context.Background()
			e.Content = "/hello %player_uuid%"
			e.SenderName = "%server_tps%"
			var c application.TextCommand
			if err := json.Unmarshal([]byte(item.Detail), &c); err != nil {
				t.Fatal(err)
			}
			if tc.permission != "" {
				c.Permission = tc.permission
			}
			if tc.mode != "" {
				c.Action = &application.CommandAction{Type: "papi", PAPIPlayer: tc.mode}
			}
			c.Reply = tc.reply
			raw, _ := json.Marshal(c)
			item.Detail = string(raw)
			if _, err := db.Save(ctx, item); err != nil {
				t.Fatal(err)
			}
			p := &papiStub{result: tc.output, err: tc.err}
			service.SetPlaceholderResolver(p)
			d, err := service.SimulateForServer(ctx, e.ServerID, item.ID, e)
			denied := tc.reason == "permission_denied" || tc.reason == "binding_required"
			if err != nil || p.calls != 0 || d.Allowed == denied || denied && d.Reason != tc.reason {
				t.Fatalf("simulation=%+v err=%v calls=%d", d, err, p.calls)
			}
			for range 2 {
				if err := service.Handle(ctx, e); err != nil {
					t.Fatal(err)
				}
			}
			if denied || tc.mode == "" {
				if p.calls != 0 {
					t.Fatal("unexpected query")
				}
			} else if p.calls != 1 || p.server != e.ServerID || p.player != "" || p.query != "%server_online%" {
				t.Fatalf("query=%+v", p)
			}
			audits, err := db.CommandAudits(ctx)
			if err != nil || len(audits) != 1 {
				t.Fatalf("audit=%v err=%v", audits, err)
			}
			if tc.reason != "" {
				if len(sender.messages) != 0 || audits[0].Reason != tc.reason {
					t.Fatalf("messages=%v audit=%v", sender.messages, audits)
				}
			} else if len(sender.messages) != 1 || sender.messages[0] != tc.expected || audits[0].State != "accepted" {
				t.Fatalf("messages=%v audit=%v", sender.messages, audits)
			}
		})
	}
}

func TestPAPIBoundPlayerUsesOnlyCurrentServer(t *testing.T) {
	db, service, sender, item, e := fixture(t)
	ctx := context.Background()
	item.Detail = `{"keyword":"hello","prefix":"/","match":"exact","permission":"all","maxArgs":1,"perMinute":5,"reply":"%player_name% {arg1} %server_online%","action":{"type":"papi"}}`
	if _, err := db.Save(ctx, item); err != nil {
		t.Fatal(err)
	}
	ch, err := db.StartBinding(ctx, "player-id", "Alex", e.ServerID, 5*time.Minute, 5)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ConfirmBindingForServer(ctx, e.ServerID, ch.Code, e.Platform, e.SenderID, "Social nickname", e.PeerID); err != nil {
		t.Fatal(err)
	}
	p := &papiStub{result: "Alex\n42"}
	service.SetPlaceholderResolver(p)
	if err := db.Observe(ctx, model.Observation{Identity: "player-id", Name: "Wrong", ServerID: "elsewhere"}); err != nil {
		t.Fatal(err)
	}
	d, err := service.SimulateForServer(ctx, e.ServerID, item.ID, e)
	if err != nil || d.Reason != "papi_player_unknown" || p.calls != 0 {
		t.Fatalf("unknown player: %+v err=%v", d, err)
	}
	if err := db.Observe(ctx, model.Observation{Identity: "player-id", Name: "Alex", ServerID: e.ServerID}); err != nil {
		t.Fatal(err)
	}
	if err := service.Handle(ctx, e); err != nil {
		t.Fatal(err)
	}
	if p.calls != 1 || p.server != e.ServerID || p.player != "Alex" || p.query != "%player_name%\n%server_online%" || len(sender.messages) != 1 || sender.messages[0] != "Alex 世界 42" {
		t.Fatalf("query=%+v messages=%v", p, sender.messages)
	}
}

func TestPAPIConfigurationLimits(t *testing.T) {
	var tokens string
	for i := 0; i < 33; i++ {
		tokens += fmt.Sprintf("%%server_%d%%", i)
	}
	for _, tc := range [][2]string{{"auto", "no variables"}, {"sender", "%player_name%"}, {"auto", tokens}} {
		raw := fmt.Sprintf(`{"keyword":"test","match":"exact","permission":"all","perMinute":10,"action":{"type":"papi","papiPlayer":%q},"reply":%q}`, tc[0], tc[1])
		if _, err := application.ParseCommandDefinition(raw); err == nil {
			t.Fatalf("unexpectedly accepted %s", raw)
		}
	}
}
