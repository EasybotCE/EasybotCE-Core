package application_test

import (
	"context"
	"easybot/internal/application"
	"easybot/internal/model"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"testing"
)

func TestDiagnosticsMatchRuntimePoliciesWithoutConsumingCooldown(t *testing.T) {
	for _, scenario := range []string{"allowed", "group_disabled", "commands_disabled", "scope", "permission", "arguments", "custom_identity"} {
		t.Run(scenario, func(t *testing.T) {
			db, service, sender, item, event := fixture(t)
			ctx := context.Background()
			var config application.TextCommand
			if err := json.Unmarshal([]byte(item.Detail), &config); err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "group_disabled", "commands_disabled":
				linked, err := db.ServerSocialGroup(ctx, item.ServerID, event.AdapterID, "group", event.PeerID)
				if err != nil {
					t.Fatal(err)
				}
				if scenario == "group_disabled" {
					linked.Enabled = false
				} else {
					linked.CommandsEnabled = false
				}
				if err = db.SetServerSocialGroup(ctx, item.ServerID, linked); err != nil {
					t.Fatal(err)
				}
			case "scope":
				config.UserIDs = []string{"another-user"}
			case "permission":
				config.Permission = "owner"
			case "arguments":
				event.Content = "/hi"
			case "custom_identity":
				raw, err := json.Marshal(application.CommandIdentity{Members: []application.CommandMember{{AdapterID: event.AdapterID, Platform: event.Platform, UserID: event.SenderID}}})
				if err != nil {
					t.Fatal(err)
				}
				identity, err := application.NewRecords(db).Create(ctx, model.Record{Kind: "command-identities", ServerID: item.ServerID, Name: "member", Detail: string(raw), Enabled: true})
				if err != nil {
					t.Fatal(err)
				}
				config.Permission = "custom"
				config.IdentityID = identity.ID
			}
			raw, err := json.Marshal(config)
			if err != nil {
				t.Fatal(err)
			}
			item.Detail = string(raw)
			if _, err = application.NewRecords(db).Update(ctx, item); err != nil {
				t.Fatal(err)
			}
			want, err := service.SimulateForServer(ctx, item.ServerID, item.ID, event)
			if err != nil {
				t.Fatal(err)
			}
			report, err := service.DiagnoseForServer(ctx, item.ServerID, event)
			if err != nil || len(report.Items) != 1 || report.Invalid != 0 {
				t.Fatal(report, err)
			}
			if report.Items[0].Result == nil || !reflect.DeepEqual(*report.Items[0].Result, want) {
				t.Fatalf("runtime=%+v diagnostic=%+v", want, report.Items[0])
			}
			if err = service.Handle(ctx, event); err != nil {
				t.Fatal(err)
			}
			if want.Allowed && len(sender.messages) != 1 {
				t.Fatal("diagnostic consumed runtime cooldown")
			}
			if !want.Allowed && len(sender.messages) != 0 {
				t.Fatal("denied command sent message")
			}
		})
	}
}

func TestDiagnosticsFirstDeniedMatchStillWins(t *testing.T) {
	db, service, sender, first, event := fixture(t)
	ctx := context.Background()
	second := first
	second.ID = ""
	second.Name = "second"
	second, err := application.NewRecords(db).Create(ctx, second)
	if err != nil {
		t.Fatal(err)
	}
	if second.ID < first.ID {
		first = second
	}
	var config application.TextCommand
	if err = json.Unmarshal([]byte(first.Detail), &config); err != nil {
		t.Fatal(err)
	}
	config.Permission = "owner"
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	first.Detail = string(raw)
	if _, err = application.NewRecords(db).Update(ctx, first); err != nil {
		t.Fatal(err)
	}
	report, err := service.DiagnoseForServer(ctx, first.ServerID, event)
	if err != nil || !report.Conflict || report.FirstMatchID != first.ID || report.Matched != 2 || report.Allowed != 1 {
		t.Fatal(report, err)
	}
	if err = service.Handle(ctx, event); err != nil {
		t.Fatal(err)
	}
	if len(sender.messages) != 0 {
		t.Fatal("runtime bypassed first denied match")
	}
}

func assertCommandServerJSON(t *testing.T, value any, want string) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var output map[string]json.RawMessage
	if err = json.Unmarshal(raw, &output); err != nil {
		t.Fatal(err)
	}
	field, exists := output["serverId"]
	if want == "" && !exists {
		return
	}
	var serverID string
	if !exists || json.Unmarshal(field, &serverID) != nil || serverID != want {
		t.Fatalf("response serverId=%s want %q; response=%s", field, want, raw)
	}
}

func TestServerDiagnosticsResolveConsumerAndIgnoreClaimedServer(t *testing.T) {
	db, service, _, first, event := fixture(t)
	ctx := context.Background()
	secondServer, second := secondCommandServer(t, db, first)
	if err := db.SetServerSocialGroup(ctx, secondServer.ID, model.ServerSocialGroup{AdapterID: event.AdapterID, PeerType: event.MessageType, PeerID: event.PeerID, Linked: true, Enabled: true, CommandsEnabled: false}); err != nil {
		t.Fatal(err)
	}
	event.ServerID = secondServer.ID
	decision, err := service.SimulateForServer(ctx, first.ServerID, first.ID, event)
	if err != nil || !decision.Allowed || decision.ServerID != first.ServerID {
		t.Fatalf("claimed server overrode simulation route: %+v err=%v", decision, err)
	}
	assertCommandServerJSON(t, decision, first.ServerID)
	if _, err = service.SimulateForServer(ctx, first.ServerID, second.ID, event); err == nil {
		t.Fatal("saved command from another server was simulated")
	}
	if decision, err = service.SimulateForServer(ctx, secondServer.ID, second.ID, event); err != nil || decision.Allowed || decision.Reason != "group_commands_disabled" {
		t.Fatalf("server-scoped inactive group simulation=%+v err=%v", decision, err)
	}
	if report, err := service.DiagnoseForServer(ctx, secondServer.ID, event); err != nil || report.ServerID != secondServer.ID {
		t.Fatalf("server-scoped diagnosis=%+v err=%v", report, err)
	}
	for _, serverID := range []string{"", first.ServerID} {
		report, diagnoseErr := service.DiagnoseForServer(ctx, serverID, event)
		if diagnoseErr != nil || report.ServerID != first.ServerID || len(report.Items) != 1 || report.Items[0].ID != first.ID || report.Allowed != 1 {
			t.Fatalf("server=%q report=%+v err=%v", serverID, report, diagnoseErr)
		}
		if report.Items[0].Result == nil || report.Items[0].Result.ServerID != first.ServerID {
			t.Fatalf("diagnostic decision lost resolved server: %+v", report.Items[0])
		}
		assertCommandServerJSON(t, report, first.ServerID)
		assertCommandServerJSON(t, report.Items[0].Result, first.ServerID)
		saved, simErr := service.SimulateForServer(ctx, serverID, first.ID, event)
		if simErr != nil || saved.ServerID != first.ServerID {
			t.Fatalf("server=%q saved simulation=%+v err=%v", serverID, saved, simErr)
		}
	}
	// Only the trusted route determines a draft's kind and server scope.
	draft := model.Record{Kind: "command-identities", ServerID: secondServer.ID, Detail: first.Detail, Enabled: true}
	decision, err = service.SimulateDraftForServer(ctx, first.ServerID, draft, event)
	if err != nil || !decision.Allowed || decision.ServerID != first.ServerID {
		t.Fatalf("draft scope was not set from route: %+v err=%v", decision, err)
	}
	assertCommandServerJSON(t, decision, first.ServerID)
}

func TestCommandIdentityReferenceCannotCrossServerOrUseLegacyGlobal(t *testing.T) {
	for _, owner := range []string{"another_server", "legacy_global"} {
		t.Run(owner, func(t *testing.T) {
			db, service, sender, first, event := fixture(t)
			ctx := context.Background()
			secondServer, _ := secondCommandServer(t, db, first)
			event.ServerID = secondServer.ID
			identityServerID := secondServer.ID
			if owner == "legacy_global" {
				identityServerID = ""
			}
			raw, err := json.Marshal(application.CommandIdentity{Members: []application.CommandMember{{AdapterID: event.AdapterID, Platform: event.Platform, UserID: event.SenderID}}})
			if err != nil {
				t.Fatal(err)
			}
			identity, err := db.Save(ctx, model.Record{Kind: "command-identities", ServerID: identityServerID, Name: "foreign member", Detail: string(raw), Enabled: true})
			if err != nil {
				t.Fatal(err)
			}
			var config application.TextCommand
			if err = json.Unmarshal([]byte(first.Detail), &config); err != nil {
				t.Fatal(err)
			}
			config.Permission, config.IdentityID = "custom", identity.ID
			raw, err = json.Marshal(config)
			if err != nil {
				t.Fatal(err)
			}
			first.Detail = string(raw)
			records := application.NewRecords(db)
			if err = records.ValidateServerCommand(ctx, first.ServerID, first.Detail); err == nil {
				t.Fatal("foreign identity passed draft validation")
			}
			if _, err = records.Update(ctx, first); err == nil {
				t.Fatal("foreign identity passed saved command update")
			}
			clone := first
			clone.ID = ""
			if _, err = records.Create(ctx, clone); err == nil {
				t.Fatal("foreign identity passed command creation")
			}
			if _, err = service.SimulateDraftForServer(ctx, first.ServerID, first, event); err == nil {
				t.Fatal("foreign identity entered draft simulation")
			}
			identity.ServerID = first.ServerID
			if _, err = records.Update(ctx, identity); err == nil {
				t.Fatal("identity ownership was transferred between servers")
			}
			// Already persisted invalid references must still fail closed at run
			// time, even if they bypassed the application write validation.
			if _, err = db.Save(ctx, first); err != nil {
				t.Fatal(err)
			}
			decision, err := service.SimulateForServer(ctx, first.ServerID, first.ID, event)
			if err != nil || decision.ServerID != first.ServerID || !decision.Matched || decision.Allowed || decision.Reason != "permission_denied" {
				t.Fatalf("foreign identity simulation=%+v err=%v", decision, err)
			}
			report, err := service.DiagnoseForServer(ctx, first.ServerID, event)
			if err != nil || len(report.Items) != 1 || report.Items[0].Result == nil || report.Items[0].Result.Allowed || report.Items[0].Result.Reason != decision.Reason {
				t.Fatalf("foreign identity diagnostic=%+v err=%v", report, err)
			}
			if err = service.Handle(ctx, event); err != nil {
				t.Fatal(err)
			}
			audits, err := db.CommandAuditsForServer(ctx, first.ServerID)
			if err != nil || len(audits) != 1 || audits[0].State != "rejected" || audits[0].Reason != "permission_denied" || len(sender.messages) != 0 {
				t.Fatalf("foreign identity executed: audits=%+v messages=%v err=%v", audits, sender.messages, err)
			}
		})
	}
}

func TestCommandValidationRequiresServerOwnership(t *testing.T) {
	db, service, _, item, event := fixture(t)
	ctx := context.Background()
	for _, serverID := range []string{"", "missing-server"} {
		if err := application.NewRecords(db).ValidateServerCommand(ctx, serverID, item.Detail); err == nil {
			t.Fatalf("server %q passed command validation", serverID)
		}
		if _, err := service.SimulateDraftForServer(ctx, serverID, item, event); err == nil {
			t.Fatalf("server %q passed draft simulation", serverID)
		}
	}
	if err := application.NewRecords(db).ValidateServerCommand(ctx, item.ServerID, item.Detail); err != nil {
		t.Fatal(err)
	}
}

func TestPrivateCommandDiagnosticsMatchRuntimeServerPolicies(t *testing.T) {
	for _, state := range []string{"allowed", "commands_disabled", "link_disabled", "server_disabled", "other_consumer"} {
		t.Run(state, func(t *testing.T) {
			db, service, sender, first, event := fixture(t)
			ctx := context.Background()
			event.MessageType, event.PeerID = "private", "private-account"
			if err := db.SetServerPrivateAccount(ctx, first.ServerID, event.AdapterID, event.PeerID, true); err != nil {
				t.Fatal(err)
			}
			secondServer, second := secondCommandServer(t, db, first)
			event.ServerID = secondServer.ID
			wantReason := "allowed"
			switch state {
			case "commands_disabled", "link_disabled", "other_consumer":
				link := model.ServerSocialGroup{AdapterID: event.AdapterID, PeerType: event.MessageType, PeerID: event.PeerID, Linked: true, Enabled: state == "commands_disabled", CommandsEnabled: false}
				if err := db.SetServerSocialGroup(ctx, first.ServerID, link); err != nil {
					t.Fatal(err)
				}
				wantReason = "group_commands_disabled"
				if state == "other_consumer" {
					if err := db.SetServerPrivateAccount(ctx, secondServer.ID, event.AdapterID, event.PeerID, true); err != nil {
						t.Fatal(err)
					}
				}
			case "server_disabled":
				server, err := db.Get(ctx, "servers", first.ServerID)
				if err != nil {
					t.Fatal(err)
				}
				server.Enabled = false
				if _, err = db.Save(ctx, server); err != nil {
					t.Fatal(err)
				}
				wantReason = "server_disabled"
			}
			decision, simErr := service.SimulateForServer(ctx, first.ServerID, first.ID, event)
			report, diagnoseErr := service.DiagnoseForServer(ctx, first.ServerID, event)
			draft, draftErr := service.SimulateDraftForServer(ctx, first.ServerID, first, event)
			if true {
				if simErr != nil || diagnoseErr != nil || draftErr != nil {
					t.Fatalf("private simulate=%v diagnose=%v draft=%v", simErr, diagnoseErr, draftErr)
				}
				if decision.Reason != wantReason || draft.Reason != wantReason || len(report.Items) != 1 || report.Items[0].Result == nil || report.Items[0].Result.Reason != wantReason {
					t.Fatalf("private state=%s decision=%+v draft=%+v report=%+v", state, decision, draft, report)
				}
				if decision.ServerID != first.ServerID || draft.ServerID != first.ServerID || report.ServerID != first.ServerID || report.Items[0].Result.ServerID != first.ServerID {
					t.Fatalf("private response used claimed server: decision=%+v draft=%+v report=%+v", decision, draft, report)
				}
				assertCommandServerJSON(t, decision, first.ServerID)
				assertCommandServerJSON(t, draft, first.ServerID)
				assertCommandServerJSON(t, report, first.ServerID)
				wantAllowed := 0
				if state == "allowed" {
					wantAllowed = 1
				}
				if decision.Allowed != (state == "allowed") || draft.Allowed != decision.Allowed || report.Allowed != wantAllowed {
					t.Fatalf("private allowance diverged: decision=%+v draft=%+v report=%+v", decision, draft, report)
				}
			}
			if err := service.Handle(ctx, event); err != nil {
				t.Fatal(err)
			}
			wantMessages := 0
			wantCommand, wantServer, wantReply := first.ID, first.ServerID, "你好 用户 世界"
			if state == "allowed" || state == "other_consumer" {
				wantMessages = 1
			}
			if state == "other_consumer" {
				wantCommand, wantServer, wantReply = second.ID, secondServer.ID, "second server reply"
			}
			audits, err := db.CommandAudits(ctx)
			if err != nil || len(audits) != wantMessages || len(sender.messages) != wantMessages {
				t.Fatalf("private state=%s audits=%+v messages=%v err=%v", state, audits, sender.messages, err)
			}
			if wantMessages == 1 && (sender.messages[0] != wantReply || audits[0].CommandID != wantCommand || audits[0].ServerID != wantServer) {
				t.Fatalf("private command routed to wrong server: audits=%+v messages=%v", audits, sender.messages)
			}
		})
	}
}

func TestUnassociatedPrivateCommandCannotUseClaimedServer(t *testing.T) {
	db, service, sender, item, event := fixture(t)
	ctx := context.Background()
	event.MessageType, event.PeerID = "private", "unassociated-account"
	if _, err := service.SimulateForServer(ctx, item.ServerID, item.ID, event); err == nil {
		t.Fatal("unassociated private account passed saved simulation")
	}
	if _, err := service.SimulateDraftForServer(ctx, item.ServerID, item, event); err == nil {
		t.Fatal("unassociated private account passed draft simulation")
	}
	if _, err := service.DiagnoseForServer(ctx, item.ServerID, event); err == nil {
		t.Fatal("unassociated private account passed scoped diagnostics")
	}
	if err := service.Handle(ctx, event); err != nil {
		t.Fatal(err)
	}
	report, err := service.Diagnose(ctx, event)
	if err != nil || len(report.Items) != 0 || report.ServerID != "" {
		t.Fatalf("unassociated private account found commands: %+v err=%v", report, err)
	}
	assertCommandServerJSON(t, report, "")
	audits, err := db.CommandAudits(ctx)
	if err != nil || len(audits) != 0 || len(sender.messages) != 0 {
		t.Fatalf("unassociated private account executed: audits=%+v messages=%v err=%v", audits, sender.messages, err)
	}
}

type failingCommandResolver struct {
	application.ScopedCommandRepository
	err error
}

func (r failingCommandResolver) ServerForConversation(context.Context, string, string, string) (string, error) {
	return "", r.err
}
func (r failingCommandResolver) ServerIDsForConversation(context.Context, string, string, string) ([]string, error) {
	return nil, r.err
}

func TestCommandResolutionFailureStopsRuntimeAndDiagnostics(t *testing.T) {
	db, _, sender, item, event := fixture(t)
	ctx := context.Background()
	resolveErr := errors.New("conversation has multiple active server owners")
	service := application.NewCommands(failingCommandResolver{ScopedCommandRepository: db, err: resolveErr}, sender, slog.Default())
	_, simErr := service.SimulateForServer(ctx, item.ServerID, item.ID, event)
	_, draftErr := service.SimulateDraftForServer(ctx, item.ServerID, item, event)
	_, diagnoseErr := service.DiagnoseForServer(ctx, item.ServerID, event)
	_, implicitDiagnoseErr := service.Diagnose(ctx, event)
	runtimeErr := service.Handle(ctx, event)
	for name, err := range map[string]error{"scoped simulate": simErr, "scoped draft": draftErr, "scoped diagnose": diagnoseErr} {
		if err != nil {
			t.Fatalf("%s unnecessarily depended on global conversation resolution: %v", name, err)
		}
	}
	for name, err := range map[string]error{"implicit diagnose": implicitDiagnoseErr, "runtime": runtimeErr} {
		if !errors.Is(err, resolveErr) {
			t.Fatalf("%s hid resolution failure: %v", name, err)
		}
	}
	audits, err := db.CommandAudits(ctx)
	if err != nil || len(audits) != 0 || len(sender.messages) != 0 {
		t.Fatalf("ambiguous ownership executed: audits=%+v messages=%v err=%v", audits, sender.messages, err)
	}
}
