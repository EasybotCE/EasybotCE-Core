package events

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"testing"

	"easybot/internal/adapter/onebot11"
	"easybot/internal/application"
	"easybot/internal/bridge"
	"easybot/internal/model"
	"easybot/internal/store"
)

type recordsStub struct {
	detail  string
	err     error
	lookups [][2]string
}

func (r *recordsStub) Get(_ context.Context, kind, id string) (model.Record, error) {
	r.lookups = append(r.lookups, [2]string{kind, id})
	return model.Record{Detail: r.detail}, r.err
}

type bindingsStub struct {
	conversationCalls [][]string
	calls             [][]string
	err               error
	serverID          string
	joined            *model.BindingPlayerJoin
	joinResult        model.BindingJoinResult
}

func (b *bindingsStub) Confirm(_ context.Context, code, platform, account, name, group string) (model.Binding, error) {
	b.calls = append(b.calls, []string{code, platform, account, name, group})
	return model.Binding{}, b.err
}
func (b *bindingsStub) ConfirmForServer(_ context.Context, serverID, code, platform, account, name, group string) (model.Binding, error) {
	b.calls = append(b.calls, []string{code, platform, account, name, group, serverID})
	return model.Binding{}, b.err
}
func (b *bindingsStub) ConfirmFromConversation(_ context.Context, code, platform, account, name, adapter, peerType, peer string) (model.Binding, error) {
	b.conversationCalls = append(b.conversationCalls, []string{code, platform, account, name, adapter, peerType, peer})
	return model.Binding{}, b.err
}
func (b *bindingsStub) PlayerJoin(_ context.Context, event model.BindingPlayerJoin) (model.BindingJoinResult, error) {
	b.joined = &event
	return b.joinResult, b.err
}

type senderStub struct{ calls [][]string }

func (s *senderStub) Send(_ context.Context, adapter, kind, peer, message string) (string, error) {
	s.calls = append(s.calls, []string{adapter, kind, peer, message})
	return "reply", nil
}

type routerStub struct {
	social [][]string
	server string
	chat   []bridge.SyncMessagePacket
}

func (r *routerStub) OnSocialEvent(eventID, adapter, group, name, content string) {
	r.social = append(r.social, []string{eventID, adapter, group, name, content})
}
func (r *routerStub) OnMinecraftChat(server string, packet bridge.SyncMessagePacket) {
	r.server = server
	r.chat = append(r.chat, packet)
}

func newService(t *testing.T) (*Service, *recordsStub, *bindingsStub, *senderStub, *routerStub) {
	t.Helper()
	records := &recordsStub{}
	bindings := &bindingsStub{}
	sender := &senderStub{}
	router := &routerStub{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	service := New(context.Background(), records, bindings, logger, logger)
	service.Connect(sender, router)
	return service, records, bindings, sender, router
}

func groupEvent(content string) onebot11.Event {
	return onebot11.Event{Type: "message", MessageType: "group", ID: "event1", SelfID: "bot", SenderID: "player", SenderName: "玩家", PeerID: "group1", Content: content}
}

func TestBindingCommandUsesConversationEvidence(t *testing.T) {
	tests := []struct {
		name, command, detail, platform string
		lookupErr, bindErr              error
	}{
		{name: "Chinese", command: "绑定 123456", detail: `{"adapterType":"qq"}`, platform: "qq"},
		{name: "English case and spaces", command: "  BiNd   123456  ", detail: `{"adapterType":"onebot11"}`, platform: "onebot11"},
		{name: "unknown adapter", command: "bind 123456", platform: "onebot11", lookupErr: errors.New("not found")},
		{name: "invalid adapter detail", command: "bind 123456", detail: "invalid JSON", platform: "onebot11"},
		{name: "rejected binding", command: "bind 123456", detail: "{}", platform: "onebot11", bindErr: errors.New("expired")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service, records, bindings, sender, router := newService(t)
			records.detail, records.err, bindings.err = tt.detail, tt.lookupErr, tt.bindErr
			service.OnSocialEvent("adapter1", groupEvent(tt.command))
			if len(bindings.calls) != 0 || !reflect.DeepEqual(bindings.conversationCalls, [][]string{{"123456", tt.platform, "player", "玩家", "adapter1", "group", "group1"}}) {
				t.Fatalf("binding confirmation lost conversation evidence: legacy=%v conversations=%v", bindings.calls, bindings.conversationCalls)
			}
			message := "绑定成功。"
			if tt.bindErr != nil {
				message = "绑定失败：验证码无效、已过期或账号冲突。"
			}
			if !reflect.DeepEqual(sender.calls, [][]string{{"adapter1", "group", "group1", message}}) {
				t.Fatalf("reply = %v", sender.calls)
			}
			if !reflect.DeepEqual(records.lookups, [][2]string{{"adapters", "adapter1"}}) || len(router.social) != 0 {
				t.Fatalf("lookups = %v; unexpected forwarded command = %v", records.lookups, router.social)
			}
		})
	}
}

func TestIgnoreNonGroupAndSelfEvents(t *testing.T) {
	events := []onebot11.Event{groupEvent("绑定 123456"), groupEvent("绑定 123456"), groupEvent("绑定 123456")}
	events[0].Type = "notice"
	events[1].MessageType = "private"
	events[2].SenderID = events[2].SelfID
	for _, event := range events {
		service, records, bindings, sender, router := newService(t)
		service.OnSocialEvent("adapter1", event)
		if len(records.lookups)+len(bindings.calls)+len(bindings.conversationCalls)+len(sender.calls)+len(router.social) != 0 {
			t.Fatalf("ignored event triggered use cases: %+v", event)
		}
	}
}

func TestForwardOrdinarySocialEvents(t *testing.T) {
	for _, content := range []string{"hello", "bind", "bind 123 extra", "绑定"} {
		service, records, bindings, sender, router := newService(t)
		service.OnSocialEvent("adapter1", groupEvent(content))
		want := [][]string{{"event1", "adapter1", "group1", "玩家", content}}
		if !reflect.DeepEqual(router.social, want) || len(records.lookups)+len(bindings.calls)+len(sender.calls) != 0 {
			t.Fatalf("content %q: forwarded = %v", content, router.social)
		}
	}
}

func newBindingRuntimeFixture(t *testing.T, commandOwner bool) (*Service, *store.Store, string, []model.Record, *senderStub) {
	t.Helper()
	db, err := store.Open(t.TempDir() + "/runtime-bindings.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	adapter, err := db.Save(ctx, model.Record{Kind: "adapters", Name: "adapter", Detail: `{"adapterType":"qq"}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ObserveSocialGroup(ctx, model.SocialGroup{AdapterID: adapter.ID, PeerType: "group", PeerID: "shared", Name: "shared"}); err != nil {
		t.Fatal(err)
	}
	servers := make([]model.Record, 0, 2)
	for _, name := range []string{"one", "two"} {
		server, err := db.Save(ctx, model.Record{Kind: "servers", Name: name, Detail: `{}`, Enabled: true})
		if err != nil {
			t.Fatal(err)
		}
		if err := db.SetServerSocialGroup(ctx, server.ID, model.ServerSocialGroup{AdapterID: adapter.ID, PeerType: "group", PeerID: "shared", Linked: true, Enabled: true, CommandsEnabled: commandOwner && len(servers) == 0}); err != nil {
			t.Fatal(err)
		}
		servers = append(servers, server)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	service := New(ctx, db, application.NewBindings(db), logger, logger)
	sender := &senderStub{}
	service.Connect(sender, nil)
	service.SetSocialPipeline(NewSocialPipeline(db), nil)
	return service, db, adapter.ID, servers, sender
}

func TestBindingCommandUsesChallengeServerInSharedConversation(t *testing.T) {
	for _, commandOwner := range []bool{false, true} {
		name := "commands-disabled"
		if commandOwner {
			name = "another-server-owns-commands"
		}
		t.Run(name, func(t *testing.T) {
			service, db, adapter, servers, sender := newBindingRuntimeFixture(t, commandOwner)
			processed := 0
			service.SetSocialProcessor(func(onebot11.Event) error { processed++; return errors.New("binding must not reach command processor") })
			challenge, err := service.BridgeCallbacks().OnStartBind(servers[1].ID, "Steve")
			if err != nil || challenge.ServerID != servers[1].ID {
				t.Fatalf("Bridge start=%+v err=%v", challenge, err)
			}
			event := groupEvent("绑定 " + challenge.Code)
			event.PeerID, event.ServerID = "shared", servers[0].ID
			if err := service.ProcessSocialEvent(adapter, event); err != nil {
				t.Fatal(err)
			}
			if processed != 0 || len(sender.calls) != 1 || sender.calls[0][3] != "绑定成功。" {
				t.Fatalf("shared binding processed=%d replies=%v", processed, sender.calls)
			}
			for i, server := range servers {
				items, err := db.ListBindingsForServer(context.Background(), server.ID)
				if err != nil || len(items) != i {
					t.Fatalf("server %d bindings=%+v err=%v", i, items, err)
				}
				if len(items) == 1 && (items[0].ServerID != servers[1].ID || items[0].AccountID != event.SenderID || items[0].PlatformType != "qq") {
					t.Fatalf("binding used command owner's scope: %+v", items[0])
				}
			}
			if err := service.ProcessSocialEvent(adapter, event); err != nil || len(sender.calls) != 1 {
				t.Fatalf("duplicate event was replayed: replies=%v err=%v", sender.calls, err)
			}
			event.ID = "replayed-code"
			if err := service.ProcessSocialEvent(adapter, event); err != nil || len(sender.calls) != 2 || sender.calls[1][3] == "绑定成功。" {
				t.Fatalf("consumed challenge replay accepted: replies=%v err=%v", sender.calls, err)
			}
			audit, err := db.BindingAuditForServer(context.Background(), servers[1].ID, 10)
			if err != nil || len(audit) != 1 {
				t.Fatalf("binding replay changed audit: %+v %v", audit, err)
			}
		})
	}
}

func TestBindingCommandRechecksServerAndConversationAuthorization(t *testing.T) {
	service, db, adapter, servers, sender := newBindingRuntimeFixture(t, true)
	ctx := context.Background()
	challenge, err := service.BridgeCallbacks().OnStartBind(servers[1].ID, "Steve")
	if err != nil {
		t.Fatal(err)
	}
	// The first server still admits this shared group, while the challenge owner
	// has disabled its own link. It must not inherit the first server's permission.
	link := model.ServerSocialGroup{AdapterID: adapter, PeerType: "group", PeerID: "shared", Linked: true, Enabled: false}
	if err := db.SetServerSocialGroup(ctx, servers[1].ID, link); err != nil {
		t.Fatal(err)
	}
	event := groupEvent("绑定 " + challenge.Code)
	event.PeerID, event.ServerID = "shared", servers[0].ID
	if err := service.ProcessSocialEvent(adapter, event); err != nil || len(sender.calls) != 1 || sender.calls[0][3] == "绑定成功。" {
		t.Fatalf("disabled link accepted: replies=%v err=%v", sender.calls, err)
	}
	link.Enabled = true
	if err := db.SetServerSocialGroup(ctx, servers[1].ID, link); err != nil {
		t.Fatal(err)
	}
	servers[1].Enabled = false
	if _, err := db.Save(ctx, servers[1]); err != nil {
		t.Fatal(err)
	}
	event.ID = "disabled-server"
	if err := service.ProcessSocialEvent(adapter, event); err != nil || len(sender.calls) != 2 || sender.calls[1][3] == "绑定成功。" {
		t.Fatalf("disabled server accepted: replies=%v err=%v", sender.calls, err)
	}
	if items, err := db.ListBindingsForServer(ctx, servers[1].ID); err != nil || len(items) != 0 {
		t.Fatalf("unauthorized events created binding: %+v %v", items, err)
	}
	servers[1].Enabled = true
	if _, err := db.Save(ctx, servers[1]); err != nil {
		t.Fatal(err)
	}
	event.ID = "authorized-retry"
	if err := service.ProcessSocialEvent(adapter, event); err != nil || len(sender.calls) != 3 || sender.calls[2][3] != "绑定成功。" {
		t.Fatalf("authorization failure consumed challenge: replies=%v err=%v", sender.calls, err)
	}
}

func TestBridgeBindingCallbacksStayWithinServer(t *testing.T) {
	service, db, _, servers, _ := newBindingRuntimeFixture(t, true)
	ctx := context.Background()
	callbacks := service.BridgeCallbacks()
	first, err := callbacks.OnStartBind(servers[0].ID, "Steve")
	if err != nil {
		t.Fatal(err)
	}
	firstBinding, err := db.ConfirmBindingForServer(ctx, servers[0].ID, first.Code, "qq", "one-account", "", "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := callbacks.OnStartBind(servers[1].ID, "Steve")
	if err != nil || second.ServerID != servers[1].ID || second.Code == first.Code {
		t.Fatalf("second server challenge=%+v err=%v", second, err)
	}
	packet := bridge.SyncMessagePacket{Player: bridge.PlayerInfo{PlayerUUID: "uuid-steve", PlayerName: "Steve"}}
	joinedOne, err := callbacks.OnPlayerJoin(servers[0].ID, packet, true, "code=#code")
	if err != nil || joinedOne.Kick {
		t.Fatalf("bound server denied join: %+v %v", joinedOne, err)
	}
	joinedTwo, err := callbacks.OnPlayerJoin(servers[1].ID, packet, true, "code=#code")
	if err != nil || !joinedTwo.Kick || joinedTwo.Challenge == nil || joinedTwo.Challenge.ServerID != servers[1].ID || joinedTwo.Challenge.Code != second.Code {
		t.Fatalf("other server inherited admission/challenge: %+v %v", joinedTwo, err)
	}
	if account, err := callbacks.OnGetSocialAccount(servers[0].ID, "STEVE"); err != nil || account.ID != firstBinding.ID {
		t.Fatalf("first server lookup=%+v %v", account, err)
	}
	if _, err := callbacks.OnGetSocialAccount(servers[1].ID, "Steve"); !errors.Is(err, model.ErrBindingNotFound) {
		t.Fatalf("second server lookup leaked first binding: %v", err)
	}
	if _, err := db.ConfirmBindingForServer(ctx, servers[1].ID, second.Code, "discord", "two-account", "", ""); err != nil {
		t.Fatal(err)
	}
	if account, err := callbacks.OnGetSocialAccount(servers[1].ID, "Steve"); err != nil || account.AccountID != "two-account" || account.ServerID != servers[1].ID {
		t.Fatalf("second server lookup=%+v %v", account, err)
	}
	if err := db.DeleteBindingForServer(ctx, servers[0].ID, firstBinding.ID); err != nil {
		t.Fatal(err)
	}
	joinedOne, err = callbacks.OnPlayerJoin(servers[0].ID, packet, true, "#code")
	if err != nil || !joinedOne.Kick || joinedOne.Challenge == nil || joinedOne.Challenge.ServerID != servers[0].ID {
		t.Fatalf("first server unbind did not change admission: %+v %v", joinedOne, err)
	}
	joinedTwo, err = callbacks.OnPlayerJoin(servers[1].ID, packet, true, "#code")
	if err != nil || joinedTwo.Kick {
		t.Fatalf("first server unbind changed second admission: %+v %v", joinedTwo, err)
	}
}

func TestBridgeCallbacks(t *testing.T) {
	service, _, _, _, router := newService(t)
	callbacks := service.BridgeCallbacks()
	packet := bridge.SyncMessagePacket{Player: bridge.PlayerInfo{PlayerName: "Steve"}}
	callbacks.OnChat("server1", packet)
	if router.server != "server1" || !reflect.DeepEqual(router.chat, []bridge.SyncMessagePacket{packet}) {
		t.Fatalf("Minecraft chat lost routing context: %+v", router)
	}
	callbacks.OnEnterExit("server1", bridge.SyncEnterExitMessagePacket{IsEnter: true})
	callbacks.OnEnterExit("server1", bridge.SyncEnterExitMessagePacket{})
	callbacks.OnDeath("server1", bridge.SyncDeathMessagePacket{})
	callbacks.OnState("server1", true)
	callbacks.OnState("server1", false)
	if len(router.chat) != 1 || len(router.social) != 0 {
		t.Fatalf("non-chat callbacks unexpectedly routed events: %+v", router)
	}
}

func TestBridgePlayerJoinUsesBindingAdmission(t *testing.T) {
	service, _, bindings, _, _ := newService(t)
	bindings.joinResult = model.BindingJoinResult{Kick: true, KickMessage: "绑定"}
	callback := service.BridgeCallbacks().OnPlayerJoin
	got, err := callback("server-1", bridge.SyncMessagePacket{Player: bridge.PlayerInfo{PlayerUUID: "uuid-1", PlayerName: "Steve"}}, true, "#code")
	if err != nil || !got.Kick || got.KickMessage != "绑定" {
		t.Fatalf("join result = %+v, %v", got, err)
	}
	if bindings.joined == nil || bindings.joined.PlayerUUID != "uuid-1" || bindings.joined.PlayerName != "Steve" || bindings.joined.ServerID != "server-1" || !bindings.joined.RequireBinding || bindings.joined.KickMessage != "#code" {
		t.Fatalf("join event = %+v", bindings.joined)
	}
}

func TestBridgeReportPlayerIsPreLogin(t *testing.T) {
	service, db, _, servers, _ := newBindingRuntimeFixture(t, true)
	service.BridgeCallbacks().OnReportPlayer(servers[1].ID, bridge.PlayerInfo{PlayerName: "Steve", PlayerUUID: "uuid-steve"})
	got, err := db.Observations(context.Background())
	if err != nil || len(got) != 1 || got[0].ServerID != servers[1].ID || got[0].Name != "Steve" || got[0].Identity != "uuid-steve" || got[0].Joined {
		t.Fatalf("pre-login observation=%v err=%v", got, err)
	}
}
