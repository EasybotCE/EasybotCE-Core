package application_test

import (
	"bytes"
	"context"
	"easybot/internal/adapter/types"
	"easybot/internal/application"
	"easybot/internal/model"
	"easybot/internal/store"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type replySender struct {
	mu       sync.Mutex
	messages []string
	refs     []string
	err      error
}

type retrySender struct {
	calls int
	code  string
}

func (s *retrySender) SendReply(context.Context, string, string, string, string, string) (string, error) {
	s.calls++
	if s.calls == 1 {
		return "", &types.APIError{Code: s.code, Retryable: true, Message: "test failure"}
	}
	return "accepted", nil
}
func TestCommandRetriesOnlyExplicitNonAcceptance(t *testing.T) {
	for _, code := range []string{"adapter_rate_limited", "adapter_network_error"} {
		t.Run(code, func(t *testing.T) {
			db, _, _, _, e := fixture(t)
			sender := &retrySender{code: code}
			service := application.NewCommands(db, sender, slog.New(slog.NewTextHandler(io.Discard, nil)))
			if err := service.Handle(context.Background(), e); err != nil {
				t.Fatal(err)
			}
			want := 1
			state := "failed"
			if code == "adapter_rate_limited" {
				want = 2
				state = "accepted"
			}
			if sender.calls != want {
				t.Fatal(sender.calls, want)
			}
			audits, _ := db.CommandAudits(context.Background())
			if len(audits) != 1 || audits[0].State != state {
				t.Fatal(audits)
			}
		})
	}
}

func (s *replySender) SendReply(_ context.Context, _, _, _, message, reference string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.messages = append(s.messages, message)
	s.refs = append(s.refs, reference)
	return "receipt", s.err
}
func fixture(t *testing.T) (*store.Store, *application.Commands, *replySender, model.Record, types.Event) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "commands.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	a, err := db.Save(ctx, model.Record{Kind: "adapters", Name: "bot", Detail: `{"adapterType":"Onebot11"}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.ObserveSocialGroup(ctx, model.SocialGroup{AdapterID: a.ID, PeerType: "group", PeerID: "g", Name: "群"}); err != nil {
		t.Fatal(err)
	}
	server, err := db.Save(ctx, model.Record{Kind: "servers", Name: "test server", Detail: `{}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.SetServerSocialGroup(ctx, server.ID, model.ServerSocialGroup{AdapterID: a.ID, PeerType: "group", PeerID: "g", Linked: true, Enabled: true, CommandsEnabled: true}); err != nil {
		t.Fatal(err)
	}
	c := application.TextCommand{Keyword: "hi", Aliases: []string{"hello"}, Prefix: "/", Match: "exact", Reply: "你好 {sender} {arg1}", Permission: "all", MinArgs: 1, MaxArgs: 1, UserCooldown: 10, PerMinute: 2}
	raw, _ := json.Marshal(c)
	item, err := application.NewRecords(db).Create(ctx, model.Record{Kind: "commands", ServerID: server.ID, Name: "问候", Detail: string(raw), Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	sender := &replySender{}
	service := application.NewCommands(db, sender, slog.New(slog.NewTextHandler(io.Discard, nil)))
	e := types.Event{ID: "e", MessageID: "m", AdapterID: a.ID, ServerID: server.ID, Platform: "qq", Type: "message", MessageType: "group", PeerID: "g", SenderID: "u", SenderName: "用户", SenderRole: "member", Content: "/hello 世界", OccurredAt: time.Now()}
	return db, service, sender, item, e
}

type imageExecutorStub struct{ renderErr, sendErr error }

func (s imageExecutorStub) RenderCommandImage(context.Context, types.Event, string, string) ([]byte, error) {
	return []byte("png"), s.renderErr
}
func (s imageExecutorStub) SendCommandImage(context.Context, types.Event, []byte) error {
	return s.sendErr
}

func TestImageCommandFallsBackToConfiguredText(t *testing.T) {
	db, service, sender, item, event := fixture(t)
	var command application.TextCommand
	if err := json.Unmarshal([]byte(item.Detail), &command); err != nil {
		t.Fatal(err)
	}
	command.Action = &application.CommandAction{Type: "image-template", TemplateID: "status", ItemKey: "main", FallbackOnFailure: true, TextFallback: "图片暂不可用"}
	command.Reply = ""
	raw, _ := json.Marshal(command)
	item.Detail = string(raw)
	if _, err := db.Save(context.Background(), item); err != nil {
		t.Fatal(err)
	}
	if err := application.ValidateCommandRecord(item); err != nil {
		t.Fatal(err)
	}
	service.SetImageExecutor(imageExecutorStub{renderErr: context.DeadlineExceeded})
	if err := service.Handle(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	if len(sender.messages) != 1 || sender.messages[0] != "图片暂不可用" {
		t.Fatalf("fallback messages=%v", sender.messages)
	}
	audits, err := db.CommandAudits(context.Background())
	if err != nil || len(audits) != 1 || audits[0].State != "accepted" || audits[0].Reason != "template_render_failed_fallback_sent" {
		t.Fatalf("audits=%+v err=%v", audits, err)
	}
}

func TestCommandExecutionDedupCooldownAndGroupSwitch(t *testing.T) {
	db, s, sender, item, e := fixture(t)
	ctx := context.Background()
	d, err := s.Simulate(ctx, item.ID, e)
	if err != nil || !d.Allowed || d.Reply != "你好 用户 世界" {
		t.Fatalf("%+v %v", d, err)
	}
	s.Handle(ctx, e)
	s.Handle(ctx, e)
	e.ID = "second"
	s.Handle(ctx, e)
	if len(sender.messages) != 1 || sender.refs[0] != "m" {
		t.Fatalf("duplicate/cooldown sent %+v", sender.messages)
	}
	// A newly constructed engine still respects the durable execution receipt.
	again := application.NewCommands(db, sender, slog.New(slog.NewTextHandler(io.Discard, nil)))
	e.ID = "e"
	again.Handle(ctx, e)
	if len(sender.messages) != 1 {
		t.Fatal("restart repeated reply")
	}
	if err := db.SetServerSocialGroup(ctx, item.ServerID, model.ServerSocialGroup{AdapterID: e.AdapterID, PeerType: "group", PeerID: "g", Linked: true, Enabled: true, CommandsEnabled: false}); err != nil {
		t.Fatal(err)
	}
	e.ID = "third"
	e.SenderID = "third-user"
	again.Handle(ctx, e)
	rows, err := db.CommandAudits(ctx)
	if err != nil || len(rows) != 2 {
		t.Fatalf("%+v %v", rows, err)
	}
	reasons := map[string]bool{}
	for _, row := range rows {
		reasons[row.Reason] = true
	}
	for _, reason := range []string{"platform_accepted", "user_cooldown"} {
		if !reasons[reason] {
			t.Fatal(reason)
		}
	}
	if len(sender.messages) != 1 {
		t.Fatalf("disabled server group sent a reply: %v", sender.messages)
	}
}
func TestCommandPermissionsRegexAndScope(t *testing.T) {
	db, s, _, item, e := fixture(t)
	ctx := context.Background()
	var c application.TextCommand
	json.Unmarshal([]byte(item.Detail), &c)
	for _, permission := range []string{"all", "admin", "owner"} {
		for _, role := range []string{"unknown", "member", "admin", "owner"} {
			c.Permission = permission
			raw, _ := json.Marshal(c)
			item.Detail = string(raw)
			db.Save(ctx, item)
			e.SenderRole = role
			d, err := s.Simulate(ctx, item.ID, e)
			want := permission == "all" || (permission == "admin" && (role == "admin" || role == "owner")) || (permission == "owner" && role == "owner")
			if err != nil || d.Allowed != want {
				t.Fatalf("%s/%s: %+v %v", permission, role, d, err)
			}
		}
	}
	identityRaw, _ := json.Marshal(application.CommandIdentity{Members: []application.CommandMember{{AdapterID: e.AdapterID, Platform: "qq", UserID: "u"}}})
	identity, _ := application.NewRecords(db).Create(ctx, model.Record{Kind: "command-identities", ServerID: item.ServerID, Name: "测试身份", Enabled: true, Detail: string(identityRaw)})
	c.Permission = "custom"
	c.IdentityID = identity.ID
	c.Match = "regex"
	c.Keyword = "hi (.+)"
	c.Aliases = nil
	raw, _ := json.Marshal(c)
	item.Detail = string(raw)
	db.Save(ctx, item)
	e.Content = "/hi 文本"
	d, _ := s.SimulateForServer(ctx, item.ServerID, item.ID, e)
	if !d.Allowed || len(d.Args) != 1 {
		t.Fatal(d)
	}
	e.Platform = "qqbot"
	d, _ = s.Simulate(ctx, item.ID, e)
	if d.Allowed {
		t.Fatal("cross-platform identity")
	}
	e.Platform = "qq"
	identity.Enabled = false
	db.Save(ctx, identity)
	d, _ = s.Simulate(ctx, item.ID, e)
	if d.Allowed {
		t.Fatal("disabled identity cached")
	}
	c.Permission = "all"
	c.UserIDs = []string{"other"}
	raw, _ = json.Marshal(c)
	item.Detail = string(raw)
	db.Save(ctx, item)
	d, _ = s.Simulate(ctx, item.ID, e)
	if d.Reason != "scope_denied" {
		t.Fatal(d)
	}
}
func TestCommandMinuteLimitAndAllowlist(t *testing.T) {
	db, s, sender, item, e := fixture(t)
	ctx := context.Background()
	var c application.TextCommand
	json.Unmarshal([]byte(item.Detail), &c)
	c.UserCooldown = 0
	c.PerMinute = 1
	raw, _ := json.Marshal(c)
	item.Detail = string(raw)
	db.Save(ctx, item)
	s.Handle(ctx, e)
	e.ID = "next"
	e.SenderID = "other"
	s.Handle(ctx, e)
	if len(sender.messages) != 1 {
		t.Fatal("rate limit failed")
	}
	allowedCommand := item
	allowedCommand.ID, allowedCommand.Name = "", "allowed command"
	c.Keyword, c.Aliases = "other", nil
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	allowedCommand.Detail = string(raw)
	allowedCommand, err = application.NewRecords(db).Create(ctx, allowedCommand)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.SetServerSocialGroup(ctx, item.ServerID, model.ServerSocialGroup{AdapterID: e.AdapterID, PeerType: "group", PeerID: "g", Linked: true, Enabled: true, CommandsEnabled: true, AllowedCommands: []string{allowedCommand.ID}}); err != nil {
		t.Fatal(err)
	}
	d, err := s.SimulateForServer(ctx, item.ServerID, item.ID, e)
	if err != nil || d.Reason != "group_command_not_allowed" {
		t.Fatal(d, err)
	}
}
func TestInvalidCommandCannotBeSaved(t *testing.T) {
	db, _, _, item, _ := fixture(t)
	ctx := context.Background()
	for _, raw := range []string{`{"keyword":"hi","match":"regex","reply":"a","permission":"all","perMinute":1,"maxArgs":0,"prefix":"/","aliases":["x"]}`, `{"keyword":"hi","match":"exact","reply":"a","permission":"binding","perMinute":1}`, `{"keyword":"(a","match":"regex","reply":"a","permission":"all","perMinute":1}`, `{"keyword":"hi","match":"exact","reply":"a","permission":"all","perMinute":0}`} {
		item.Detail = raw
		if _, err := application.NewRecords(db).Update(ctx, item); err == nil {
			t.Fatal("accepted invalid config", raw)
		}
	}
}

func TestLegacyPreviewIsPreservedButCannotRunOrBeCreated(t *testing.T) {
	db, service, sender, runtimeItem, event := fixture(t)
	ctx := context.Background()
	records := application.NewRecords(db)
	// Existing runtime records must still pass both application and storage validation.
	runtimeItem.Name = "updated runtime"
	if _, err := records.Update(ctx, runtimeItem); err != nil {
		t.Fatal(err)
	}
	raw := `{"schemaVersion":1,"triggers":["hello 世界"],"match":"regex","permission":"all","reply":"preview"}`
	if _, err := records.Create(ctx, model.Record{Kind: "commands", ServerID: runtimeItem.ServerID, Name: "preview", Detail: raw, Enabled: true}); err == nil {
		t.Fatal("duplicate preview contract accepted")
	}
	// Storage fixture represents already persisted PR #10 data.
	preview, err := db.Save(ctx, model.Record{Kind: "commands", ServerID: runtimeItem.ServerID, Name: "preview", Detail: raw, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := records.Update(ctx, preview); err == nil {
		t.Fatal("duplicate preview contract updated")
	}
	decision, err := service.SimulateForServer(ctx, runtimeItem.ServerID, preview.ID, event)
	if err != nil || decision.Matched || decision.Allowed {
		t.Fatal("preview entered runtime simulation", decision, err)
	}
	if err := records.Delete(ctx, "commands", runtimeItem.ID); err != nil {
		t.Fatal(err)
	}
	if err := service.Handle(ctx, event); err != nil {
		t.Fatal(err)
	}
	audits, err := db.CommandAudits(ctx)
	if err != nil || len(audits) != 0 || len(sender.messages) != 0 {
		t.Fatal("preview executed or wrote audit", audits, sender.messages, err)
	}
	preview.Detail = `{"schemaVersion":0,"keyword":"hi","reply":"unsafe"}`
	if _, err := records.Update(ctx, preview); err == nil {
		t.Fatal("invalid preview version fell through to runtime validation")
	}
	stored, err := db.Get(ctx, "commands", preview.ID)
	if err != nil || stored.Detail != string(raw) {
		t.Fatal("failed update changed preview", err)
	}
}

func secondCommandServer(t *testing.T, db *store.Store, original model.Record) (model.Record, model.Record) {
	t.Helper()
	ctx := context.Background()
	server, err := db.Save(ctx, model.Record{Kind: "servers", Name: "second command server", Detail: `{}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	item := original
	item.ID, item.ServerID, item.Name = "", server.ID, "second server command"
	var config application.TextCommand
	if err = json.Unmarshal([]byte(item.Detail), &config); err != nil {
		t.Fatal(err)
	}
	config.Reply = "second server reply"
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	item.Detail = string(raw)
	item, err = application.NewRecords(db).Create(ctx, item)
	if err != nil {
		t.Fatal(err)
	}
	return server, item
}

func TestCommandConsumerSwitchScopesCooldownRateLimitAndAudit(t *testing.T) {
	for _, reason := range []string{"user_cooldown", "peer_cooldown", "rate_limited"} {
		t.Run(reason, func(t *testing.T) {
			db, service, sender, first, event := fixture(t)
			var executionLogs bytes.Buffer
			service = application.NewCommands(db, sender, slog.New(slog.NewJSONHandler(&executionLogs, nil)))
			ctx := context.Background()
			var config application.TextCommand
			if err := json.Unmarshal([]byte(first.Detail), &config); err != nil {
				t.Fatal(err)
			}
			config.UserCooldown, config.PeerCooldown, config.PerMinute = 0, 0, 600
			switch reason {
			case "user_cooldown":
				config.UserCooldown = 60
			case "peer_cooldown":
				config.PeerCooldown = 60
			case "rate_limited":
				config.PerMinute = 1
			}
			raw, err := json.Marshal(config)
			if err != nil {
				t.Fatal(err)
			}
			first.Detail = string(raw)
			if first, err = application.NewRecords(db).Update(ctx, first); err != nil {
				t.Fatal(err)
			}
			secondServer, second := secondCommandServer(t, db, first)
			link := model.ServerSocialGroup{AdapterID: event.AdapterID, PeerType: event.MessageType, PeerID: event.PeerID, Linked: true, Enabled: true}
			if err = db.SetServerSocialGroup(ctx, secondServer.ID, link); err != nil {
				t.Fatal(err)
			}
			// The event's claimed server cannot override the sole active consumer.
			event.ServerID = secondServer.ID
			if err = service.Handle(ctx, event); err != nil {
				t.Fatal(err)
			}
			event.ID = "first-server-limited"
			if err = service.Handle(ctx, event); err != nil {
				t.Fatal(err)
			}
			if len(sender.messages) != 1 || sender.messages[0] != "你好 用户 世界" {
				t.Fatalf("first consumer messages=%v", sender.messages)
			}
			// Move command consumption while retaining the same adapter, peer and
			// sender. The first server's limits must not suppress the second one.
			if err = db.SetServerSocialGroup(ctx, first.ServerID, link); err != nil {
				t.Fatal(err)
			}
			link.CommandsEnabled = true
			if err = db.SetServerSocialGroup(ctx, secondServer.ID, link); err != nil {
				t.Fatal(err)
			}
			event.ID, event.ServerID = "e", first.ServerID
			for range 2 {
				if err = service.Handle(ctx, event); err != nil {
					t.Fatal(err)
				}
			}
			if len(sender.messages) != 2 || sender.messages[1] != "second server reply" {
				t.Fatalf("second consumer messages=%v", sender.messages)
			}
			decoder := json.NewDecoder(&executionLogs)
			for _, wantServerID := range []string{first.ServerID, first.ServerID, secondServer.ID} {
				var entry map[string]any
				if err = decoder.Decode(&entry); err != nil || entry["server_id"] != wantServerID || entry["msg"] != "命令处理" {
					t.Fatalf("command log=%v err=%v want server=%q", entry, err, wantServerID)
				}
			}
			var unexpected map[string]any
			if err = decoder.Decode(&unexpected); err != io.EOF {
				t.Fatalf("unexpected duplicate command log=%v err=%v", unexpected, err)
			}
			firstAudits, err := db.CommandAuditsForServer(ctx, first.ServerID)
			if err != nil || len(firstAudits) != 2 {
				t.Fatalf("first server audits=%+v err=%v", firstAudits, err)
			}
			seen := map[string]bool{}
			for _, audit := range firstAudits {
				if audit.ServerID != first.ServerID || audit.CommandID != first.ID {
					t.Fatalf("foreign first-server audit: %+v", audit)
				}
				seen[audit.Reason] = true
			}
			if !seen["platform_accepted"] || !seen[reason] {
				t.Fatalf("first server audit reasons=%v", seen)
			}
			secondAudits, err := db.CommandAuditsForServer(ctx, secondServer.ID)
			if err != nil || len(secondAudits) != 1 || secondAudits[0].ServerID != secondServer.ID || secondAudits[0].CommandID != second.ID || secondAudits[0].State != "accepted" {
				t.Fatalf("second server audits=%+v err=%v", secondAudits, err)
			}
		})
	}
}

func TestCommandNeverFallsBackToLegacyGlobalConfiguration(t *testing.T) {
	for _, state := range []string{"unlinked", "commands_disabled", "server_disabled"} {
		t.Run(state, func(t *testing.T) {
			db, service, sender, item, event := fixture(t)
			ctx := context.Background()
			legacy := item
			legacy.ID, legacy.ServerID, legacy.Name = "", "", "legacy global command"
			var err error
			if legacy, err = db.Save(ctx, legacy); err != nil {
				t.Fatal(err)
			}
			switch state {
			case "unlinked":
				err = db.SetServerSocialGroup(ctx, item.ServerID, model.ServerSocialGroup{AdapterID: event.AdapterID, PeerType: event.MessageType, PeerID: event.PeerID, Linked: false})
			case "commands_disabled":
				err = db.SetServerSocialGroup(ctx, item.ServerID, model.ServerSocialGroup{AdapterID: event.AdapterID, PeerType: event.MessageType, PeerID: event.PeerID, Linked: true, Enabled: true, CommandsEnabled: false})
			case "server_disabled":
				server, getErr := db.Get(ctx, "servers", item.ServerID)
				if getErr != nil {
					t.Fatal(getErr)
				}
				server.Enabled = false
				_, err = db.Save(ctx, server)
			}
			if err != nil {
				t.Fatal(err)
			}
			// A legacy enabled global group row and a forged payload server are
			// both insufficient to execute any command without an active owner.
			if err = service.Handle(ctx, event); err != nil {
				t.Fatal(err)
			}
			report, err := service.Diagnose(ctx, event)
			if err != nil || len(report.Items) != 0 || report.Allowed != 0 || report.ServerID != "" {
				t.Fatalf("unexpected fallback diagnostic=%+v err=%v", report, err)
			}
			assertCommandServerJSON(t, report, "")
			decision, err := service.Simulate(ctx, legacy.ID, event)
			if err == nil && (decision.Matched || decision.Allowed) {
				t.Fatalf("legacy command entered simulation: %+v", decision)
			}
			audits, err := db.CommandAudits(ctx)
			if err != nil || len(audits) != 0 || len(sender.messages) != 0 {
				t.Fatalf("legacy command executed: audits=%+v messages=%v err=%v", audits, sender.messages, err)
			}
		})
	}
}
