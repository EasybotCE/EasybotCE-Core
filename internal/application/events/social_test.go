package events

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"easybot/internal/adapter/types"
	"easybot/internal/model"
	"easybot/internal/store"
)

func conversationKey(adapterID, peerType, peerID string) string {
	return adapterID + "\x00" + peerType + "\x00" + peerID
}

// policyStub keeps discovery rows apart from the server associations that decide
// admission, mirroring the store contract.
type policyStub struct {
	groups map[string]model.SocialGroup
	links  map[string]bool
}

func (p *policyStub) SocialGroup(_ context.Context, a, k, id string) (model.SocialGroup, error) {
	g, ok := p.groups[conversationKey(a, k, id)]
	if !ok {
		return g, sql.ErrNoRows
	}
	return g, nil
}
func (p *policyStub) ObserveSocialGroup(_ context.Context, g model.SocialGroup) error {
	p.groups[conversationKey(g.AdapterID, g.PeerType, g.PeerID)] = g
	return nil
}
func (p *policyStub) ServerConversationPolicy(_ context.Context, a, k, id string) (bool, bool, error) {
	enabled, ok := p.links[conversationKey(a, k, id)]
	return ok, enabled, nil
}

func TestSocialAdmissionRequiresEnabledServerAssociation(t *testing.T) {
	ctx := context.Background()
	policy := &policyStub{groups: map[string]model.SocialGroup{}, links: map[string]bool{}}
	p := NewSocialPipeline(policy)
	e := types.Event{ID: "1", Type: "message", MessageType: "group", PeerID: "group", SenderID: "user", SelfID: "bot"}
	admit := func(a string, event types.Event, want bool) {
		t.Helper()
		ok, err := p.Admit(ctx, a, event)
		if err != nil || ok != want {
			t.Fatalf("admit %s %+v = %v,%v want %v", a, event, ok, err, want)
		}
	}
	admit("a", e, false) // discovery is not permission
	if _, ok := policy.groups[conversationKey("a", "group", "group")]; !ok {
		t.Fatal("unlinked conversation was not observed")
	}
	policy.links[conversationKey("a", "group", "group")] = false
	admit("a", e, false) // a disabled association stays inert
	policy.groups[conversationKey("a", "group", "other")] = model.SocialGroup{AdapterID: "a", PeerType: "group", PeerID: "other"}
	policy.links[conversationKey("a", "group", "group")] = true
	admit("a", e, true)
	admit("a", e, false) // duplicate replay
	other := e
	other.PeerID = "other"
	policy.links[conversationKey("a", "group", "other")] = true
	admit("a", other, true)
	policy.links[conversationKey("b", "group", "group")] = true
	admit("b", e, true)
	other = e
	other.ID = "2"
	other.IsBot = true
	admit("a", other, false)
	other.IsBot = false
	other.SenderID = "bot"
	admit("a", other, false)
	other = e
	other.Type = "notice"
	admit("a", other, false)
	// Expired IDs can be processed again without suppressing repeated text.
	p.now = func() time.Time { return time.Now().Add(11 * time.Minute) }
	admit("a", e, true)
	e.ID = "3"
	admit("a", e, true)
}

func TestSocialPolicyIsAppliedBeforeAllConsumers(t *testing.T) {
	service, _, _, _, router := newService(t)
	policy := &policyStub{groups: map[string]model.SocialGroup{}, links: map[string]bool{}}
	count := 0
	service.SetSocialPipeline(NewSocialPipeline(policy), func(types.Event) { count++ })
	service.OnSocialEvent("a", groupEvent("hello"))
	if count != 0 || len(router.social) != 0 {
		t.Fatal("unlinked group reached business consumers")
	}
	policy.links[conversationKey("a", "group", "group1")] = false
	service.OnSocialEvent("a", groupEvent("hello"))
	if count != 0 || len(router.social) != 0 {
		t.Fatal("disabled association reached business consumers")
	}
	policy.links[conversationKey("a", "group", "group1")] = true
	service.OnSocialEvent("a", groupEvent("hello"))
	service.OnSocialEvent("a", groupEvent("hello"))
	if count != 1 || len(router.social) != 1 {
		t.Fatal("duplicate reached a consumer")
	}
}

// A discovered conversation becomes usable only after the console links it to an
// enabled server; the adapter side never stores enablement by itself.
func TestDiscoveryThenServerLinkEnablesConversation(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(filepath.Join(t.TempDir(), "discovery.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	adapter, err := db.Save(ctx, model.Record{Kind: "adapters", Name: "QQ", Detail: `{}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	server, err := db.Save(ctx, model.Record{Kind: "servers", Name: "one", Detail: `{}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	service, _, _, sender, _ := newService(t)
	service.SetSocialPipeline(NewSocialPipeline(db), nil)
	processed := 0
	service.SetSocialProcessor(func(types.Event) error { processed++; return nil })
	// A QQ member mentioning the bot with "启用" is an ordinary message now: it
	// only discovers the conversation and is not admitted anywhere.
	enable := types.Event{Mentioned: true, ID: "enable", MessageID: "source", Platform: "qqbot", SubType: "GROUP_AT_MESSAGE_CREATE", Type: "message", MessageType: "group", PeerID: "openid", SenderID: "member", Content: " 启用 "}
	if err := service.ProcessSocialEvent(adapter.ID, enable); err != nil {
		t.Fatal(err)
	}
	if processed != 0 || len(sender.calls) != 0 {
		t.Fatalf("activation-like message reached consumers: processed=%d replies=%v", processed, sender.calls)
	}
	if g, err := db.SocialGroup(ctx, adapter.ID, "group", "openid"); err != nil || g.Name != "openid" {
		t.Fatalf("conversation not observed: %+v %v", g, err)
	}
	if err := db.SetServerSocialGroup(ctx, server.ID, model.ServerSocialGroup{AdapterID: adapter.ID, PeerType: "group", PeerID: "openid", Linked: true, Enabled: true, CommandsEnabled: true}); err != nil {
		t.Fatal(err)
	}
	message := enable
	message.ID, message.MessageID, message.Content = "hello", "hello", "hello"
	if err := service.ProcessSocialEvent(adapter.ID, message); err != nil || processed != 1 {
		t.Fatalf("linked conversation was not admitted: processed=%d err=%v", processed, err)
	}
}
