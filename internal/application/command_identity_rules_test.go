package application_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"time"

	"easybot/internal/application"
	"easybot/internal/model"
)

func TestIdentityRuleValidation(t *testing.T) {
	for _, detail := range []string{
		`{"rule":{"type":"any","children":[]}}`,
		`{"rule":{"type":"unknown"}}`,
		`{"rule":{"type":"all","children":[null]}}`,
		`{"rule":{"type":"bound","children":[{"type":"bound"}]}}`,
		`{"rule":{"type":"bound","userId":"u"}}`,
		`{"rule":{"type":"conversation","adapterId":"a","peerType":"unknown","peerId":"g"}}`,
		`{"rule":{"type":"bound"},"members":[{"adapterId":"a","platform":"qq","userId":"u"}]}`,
	} {
		if application.ValidateCommandRecord(model.Record{Kind: "command-identities", Detail: detail}) == nil {
			t.Fatalf("accepted invalid rule %s", detail)
		}
	}
	rule := &application.CommandIdentityRule{Type: "bound"}
	for range 5 {
		rule = &application.CommandIdentityRule{Type: "all", Children: []*application.CommandIdentityRule{rule}}
	}
	raw, _ := json.Marshal(application.CommandIdentity{Rule: rule})
	if application.ValidateCommandRecord(model.Record{Kind: "command-identities", Detail: string(raw)}) == nil {
		t.Fatal("accepted tree deeper than 5 levels")
	}
	children := make([]*application.CommandIdentityRule, 1000)
	for i := range children {
		children[i] = &application.CommandIdentityRule{Type: "bound"}
	}
	raw, _ = json.Marshal(application.CommandIdentity{Rule: &application.CommandIdentityRule{Type: "any", Children: children}})
	if application.ValidateCommandRecord(model.Record{Kind: "command-identities", Detail: string(raw)}) == nil {
		t.Fatal("accepted more than 1000 nodes")
	}
}

type identityRepositoryWithoutBindingChecker struct {
	application.ScopedCommandRepository
}

func TestIdentityNegationDoesNotAuthorizeOnMissingBindingChecker(t *testing.T) {
	db, _, _, item, event := fixture(t)
	ctx := context.Background()
	raw, _ := json.Marshal(application.CommandIdentity{Rule: &application.CommandIdentityRule{Type: "none", Children: []*application.CommandIdentityRule{{Type: "bound"}}}})
	identity, err := application.NewRecords(db).Create(ctx, model.Record{ServerID: event.ServerID, Kind: "command-identities", Name: "未绑定条件", Detail: string(raw), Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	var command application.TextCommand
	_ = json.Unmarshal([]byte(item.Detail), &command)
	command.Permission, command.IdentityID = "custom", identity.ID
	raw, _ = json.Marshal(command)
	item.Detail = string(raw)
	if _, err = db.Save(ctx, item); err != nil {
		t.Fatal(err)
	}
	service := application.NewCommands(identityRepositoryWithoutBindingChecker{db}, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	decision, err := service.SimulateForServer(ctx, event.ServerID, item.ID, event)
	if err != nil || decision.Allowed || decision.Reason != "permission_denied" {
		t.Fatalf("missing checker authorized negation: %+v %v", decision, err)
	}
	service = application.NewCommands(db, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	decision, err = service.SimulateForServer(ctx, event.ServerID, item.ID, event)
	if err != nil || !decision.Allowed {
		t.Fatalf("known unbound account should satisfy negation: %+v %v", decision, err)
	}
}

func TestBindingRequirementSharedBySimulationDiagnosisAndRuntime(t *testing.T) {
	db, service, sender, item, event := fixture(t)
	ctx := context.Background()
	var command application.TextCommand
	_ = json.Unmarshal([]byte(item.Detail), &command)
	command.RequireBinding = true
	raw, _ := json.Marshal(command)
	item.Detail = string(raw)
	if _, err := db.Save(ctx, item); err != nil {
		t.Fatal(err)
	}
	decision, err := service.SimulateForServer(ctx, event.ServerID, item.ID, event)
	if err != nil || decision.Allowed || decision.Reason != "binding_required" {
		t.Fatalf("simulation=%+v %v", decision, err)
	}
	report, err := service.DiagnoseForServer(ctx, event.ServerID, event)
	if err != nil || report.Allowed != 0 {
		t.Fatalf("diagnosis=%+v %v", report, err)
	}
	if err := service.Handle(ctx, event); err != nil {
		t.Fatal(err)
	}
	if len(sender.messages) != 0 {
		t.Fatal("unbound account executed command")
	}
}

func TestIdentityRuleRuntimeAndSimulation(t *testing.T) {
	db, service, sender, item, event := fixture(t)
	ctx := context.Background()
	rule := &application.CommandIdentityRule{Type: "all", Children: []*application.CommandIdentityRule{
		{Type: "conversation", AdapterID: event.AdapterID, PeerType: "group", PeerID: event.PeerID},
		{Type: "any", Children: []*application.CommandIdentityRule{
			{Type: "member", AdapterID: event.AdapterID, Platform: "qq", Role: "admin"},
			{Type: "bound"},
		}},
		{Type: "none", Children: []*application.CommandIdentityRule{{Type: "member", AdapterID: event.AdapterID, Platform: "qq", UserID: "blocked"}}},
	}}
	raw, _ := json.Marshal(application.CommandIdentity{Rule: rule})
	identity, err := application.NewRecords(db).Create(ctx, model.Record{ServerID: event.ServerID, Kind: "command-identities", Name: "组合角色", Detail: string(raw), Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	var command application.TextCommand
	_ = json.Unmarshal([]byte(item.Detail), &command)
	command.Permission, command.IdentityID = "custom", identity.ID
	raw, _ = json.Marshal(command)
	item.Detail = string(raw)
	if _, err = db.Save(ctx, item); err != nil {
		t.Fatal(err)
	}
	check := func(want bool) {
		t.Helper()
		decision, err := service.SimulateForServer(ctx, event.ServerID, item.ID, event)
		if err != nil || decision.Allowed != want {
			t.Fatalf("decision=%+v err=%v want=%v", decision, err, want)
		}
	}
	check(false)
	event.SenderRole = "admin"
	check(true)
	event.SenderID = "blocked"
	check(false)
	event.SenderID, event.SenderRole = "u", "member"
	challenge, err := db.StartBinding(ctx, "uuid", "", event.ServerID, time.Minute, 5)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ConfirmBindingFromConversation(ctx, event.ServerID, challenge.Code, "qq", "u", "用户", event.AdapterID, "group", event.PeerID); err != nil {
		t.Fatal(err)
	}
	check(true)
	if err = service.Handle(ctx, event); err != nil {
		t.Fatal(err)
	}
	if len(sender.messages) != 1 {
		t.Fatalf("runtime did not execute authorized command: %v", sender.messages)
	}
	identity.Enabled = false
	if _, err = db.Save(ctx, identity); err != nil {
		t.Fatal(err)
	}
	check(false)
}
