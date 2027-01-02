package events

import (
	"context"
	"database/sql"
	"errors"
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

func TestSocialAdmissionKeepsBasicMessagesAndReportsServerScope(t *testing.T) {
	ctx := context.Background()
	policy := &policyStub{groups: map[string]model.SocialGroup{}, links: map[string]bool{}}
	p := NewSocialPipeline(policy)
	e := types.Event{ID: "1", Type: "message", MessageType: "group", PeerID: "group", SenderID: "user", SelfID: "bot"}
	admit := func(a string, event types.Event, want Admission) {
		t.Helper()
		got, err := p.Admit(ctx, a, event)
		if err != nil || got != want {
			t.Fatalf("admit %s %+v = %+v,%v want %+v", a, event, got, err, want)
		}
	}
	// 未关联服务器：基础消息仍通过（AI 对话等基础功能可用），并记录会话发现。
	admit("a", e, Admission{Admitted: true, ServerLinked: false, ServerEnabled: false})
	if _, ok := policy.groups[conversationKey("a", "group", "group")]; !ok {
		t.Fatal("unlinked conversation was not observed")
	}
	// 重复事件仍被基础过滤拦截。
	admit("a", e, Admission{})
	// 关联但服务器未启用：基础功能可用，服务器功能跳过。
	policy.links[conversationKey("a", "group", "group")] = false
	other := e
	other.ID = "2"
	admit("a", other, Admission{Admitted: true, ServerLinked: true, ServerEnabled: false})
	// 关联且启用：基础与服务器功能都可用。
	policy.links[conversationKey("a", "group", "group")] = true
	third := e
	third.ID = "3"
	admit("a", third, Admission{Admitted: true, ServerLinked: true, ServerEnabled: true})
	// 不同适配器独立去重。
	policy.links[conversationKey("b", "group", "group")] = true
	admit("b", e, Admission{Admitted: true, ServerLinked: true, ServerEnabled: true})
	// 机器人与自身消息不进基础流程。
	bot := e
	bot.ID = "4"
	bot.IsBot = true
	admit("a", bot, Admission{})
	self := e
	self.ID = "5"
	self.SenderID = "bot"
	admit("a", self, Admission{})
	// notice 不作为基础消息（QQ 群通知走发现）。
	notice := e
	notice.ID = "6"
	notice.Type = "notice"
	admit("a", notice, Admission{})
	// 过期后的相同事件可以再次通过（原有去重时间窗）。
	p.now = func() time.Time { return time.Now().Add(11 * time.Minute) }
	admit("a", e, Admission{Admitted: true, ServerLinked: true, ServerEnabled: true})
}

func TestBasicConsumerRunsWithoutServerLinkWhileServerFeaturesWaitForEnabledServer(t *testing.T) {
	service, _, _, _, router := newService(t)
	policy := &policyStub{groups: map[string]model.SocialGroup{}, links: map[string]bool{}}
	basic, server := 0, 0
	service.SetSocialPipeline(NewSocialPipeline(policy), func(types.Event) { basic++ })
	service.SetSocialProcessor(func(types.Event) error { server++; return nil })
	service.OnSocialEvent("a", groupEvent("hello"))
	if basic != 1 || server != 0 || len(router.social) != 0 {
		t.Fatalf("unlinked conversation basic=%d server=%d router=%d", basic, server, len(router.social))
	}
	policy.links[conversationKey("a", "group", "group1")] = false
	event := groupEvent("hello")
	event.ID = "event2"
	service.OnSocialEvent("a", event)
	if basic != 2 || server != 0 || len(router.social) != 0 {
		t.Fatalf("disabled association basic=%d server=%d router=%d", basic, server, len(router.social))
	}
	policy.links[conversationKey("a", "group", "group1")] = true
	event = groupEvent("hello")
	event.ID = "event3"
	service.OnSocialEvent("a", event)
	service.OnSocialEvent("a", event)
	if basic != 3 || server != 1 || len(router.social) != 1 {
		t.Fatalf("enabled association basic=%d server=%d router=%d", basic, server, len(router.social))
	}
}

func TestProcessorRetryRunsBasicConsumerOnce(t *testing.T) {
	service, _, _, _, router := newService(t)
	policy := &policyStub{groups: map[string]model.SocialGroup{}, links: map[string]bool{}}
	policy.links[conversationKey("a", "group", "group1")] = true
	basic, attempts := 0, 0
	service.SetSocialPipeline(NewSocialPipeline(policy), func(types.Event) { basic++ })
	failure := errors.New("processor failed")
	service.SetSocialProcessor(func(types.Event) error {
		attempts++
		if attempts == 1 {
			return failure
		}
		return nil
	})
	event := groupEvent("hello")
	if err := service.ProcessSocialEvent("a", event); !errors.Is(err, failure) {
		t.Fatalf("first attempt error = %v, want %v", err, failure)
	}
	if basic != 0 || attempts != 1 || len(router.social) != 0 {
		t.Fatalf("failed attempt basic=%d attempts=%d router=%d", basic, attempts, len(router.social))
	}
	if err := service.ProcessSocialEvent("a", event); err != nil {
		t.Fatalf("retry error = %v", err)
	}
	if basic != 1 || attempts != 2 || len(router.social) != 1 {
		t.Fatalf("retry basic=%d attempts=%d router=%d, want 1,2,1", basic, attempts, len(router.social))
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

func TestMessageAndRecallDeduplicateIndependently(t *testing.T) {
	p := NewSocialPipeline(nil)
	ctx := context.Background()
	msg := types.Event{Type: "message", Platform: "qq", MessageType: "group", PeerID: "g", SenderID: "u", MessageID: "42"}
	recall := msg
	recall.Type, recall.NoticeType, recall.ID = "notice", "group_recall", "42"
	check := func(e types.Event, want bool) {
		t.Helper()
		got, err := p.Admit(ctx, "adapter", e)
		if err != nil || got.Admitted != want {
			t.Fatalf("admit %s: %+v, %v", e.Type, got, err)
		}
	}
	check(msg, true)
	check(recall, true)
	check(recall, false)
	p.Forget("adapter", recall)
	check(msg, false)
	check(recall, true)
}
