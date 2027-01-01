package events

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"testing"

	"easybot/internal/adapter/onebot11"
	"easybot/internal/adapter/types"
	"easybot/internal/model"
	"easybot/internal/plugin"
)

type noticePolicyStub struct {
	linked, enabled bool
	servers         []string
	observed        []model.SocialGroup
}

func (s *noticePolicyStub) Get(context.Context, string, string) (model.Record, error) {
	return model.Record{}, nil
}
func (s *noticePolicyStub) SocialGroup(context.Context, string, string, string) (model.SocialGroup, error) {
	return model.SocialGroup{}, sql.ErrNoRows
}
func (s *noticePolicyStub) ObserveSocialGroup(_ context.Context, group model.SocialGroup) error {
	s.observed = append(s.observed, group)
	return nil
}
func (s *noticePolicyStub) ServerConversationPolicy(context.Context, string, string, string) (bool, bool, error) {
	return s.linked, s.enabled, nil
}
func (s *noticePolicyStub) ServerIDsForConversation(context.Context, string, string, string) ([]string, error) {
	return s.servers, nil
}

type noticePublisherStub struct{ events []plugin.EventEnvelope }

func (p *noticePublisherStub) Publish(_ context.Context, envelope plugin.EventEnvelope) (plugin.PublishResult, error) {
	p.events = append(p.events, envelope)
	return plugin.PublishResult{Delivered: 1}, nil
}

func TestOneBotNoticesPublishServerScopedPluginEvents(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	policy := &noticePolicyStub{linked: true, enabled: true, servers: []string{"srv1", "srv2"}}
	publisher := &noticePublisherStub{}
	var consumed []types.Event
	service := New(context.Background(), policy, &bindingsStub{}, logger, logger)
	service.SetSocialPipeline(NewSocialPipeline(policy), func(event types.Event) { consumed = append(consumed, event) })
	service.SetExtensionPublisher(publisher)

	notice := onebot11.Event{
		Type: "notice", Platform: "qq", NoticeType: "group_recall", ID: "notice-1",
		MessageType: "group", PeerID: "100", SenderID: "200",
	}
	if err := service.ProcessSocialEvent("adapter1", notice); err != nil {
		t.Fatal(err)
	}
	if len(publisher.events) != 2 {
		t.Fatalf("notice events = %d: %#v", len(publisher.events), publisher.events)
	}
	for i, wantServer := range []string{"srv1", "srv2"} {
		event := publisher.events[i]
		if event.Type != "adapter.notice.received" || event.ServerID != wantServer || event.Source != "adapter1" || event.Actor != "200" || event.ID != "notice-1" {
			t.Fatalf("notice event %d = %+v", i, event)
		}
	}
	if len(consumed) != 0 {
		t.Fatalf("notice reached message consumers: %#v", consumed)
	}

	// 请求事件使用独立类型，且同样只发给关联服务器。
	publisher.events = nil
	request := onebot11.Event{
		Type: "request", Platform: "qq", SubType: "group", ID: "request-1",
		MessageType: "group", PeerID: "100", SenderID: "200", Content: "please",
	}
	if err := service.ProcessSocialEvent("adapter1", request); err != nil {
		t.Fatal(err)
	}
	if len(publisher.events) != 2 || publisher.events[0].Type != "adapter.request.received" {
		t.Fatalf("request events = %#v", publisher.events)
	}

	// 未关联启用服务器的群通知不会投递给插件。
	policy.linked, policy.enabled, policy.servers = false, false, nil
	publisher.events = nil
	unlinked := onebot11.Event{
		Type: "notice", Platform: "qq", NoticeType: "group_increase", ID: "notice-2",
		MessageType: "group", PeerID: "300", SenderID: "400",
	}
	if err := service.ProcessSocialEvent("adapter1", unlinked); err != nil {
		t.Fatal(err)
	}
	if len(publisher.events) != 0 {
		t.Fatalf("unlinked notice published: %#v", publisher.events)
	}
	if len(policy.observed) != 1 || policy.observed[0].PeerID != "300" {
		t.Fatalf("unlinked notice observation = %#v", policy.observed)
	}
}

func TestOneBotPrivateNoticeRequiresNoConversationLink(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	policy := &noticePolicyStub{linked: true, enabled: true, servers: []string{"srv-private"}}
	publisher := &noticePublisherStub{}
	service := New(context.Background(), policy, &bindingsStub{}, logger, logger)
	service.SetSocialPipeline(NewSocialPipeline(policy), nil)
	service.SetExtensionPublisher(publisher)
	friend := onebot11.Event{
		Type: "notice", Platform: "qq", NoticeType: "friend_add", ID: "friend-1",
		MessageType: "private", PeerID: "42", SenderID: "42",
	}
	if err := service.ProcessSocialEvent("adapter1", friend); err != nil {
		t.Fatal(err)
	}
	if len(publisher.events) != 1 || publisher.events[0].Type != "adapter.notice.received" || publisher.events[0].ServerID != "srv-private" {
		t.Fatalf("private notice events = %#v", publisher.events)
	}
}

func TestQQBotGroupNoticeAndRequestPublishServerScopedPluginEvents(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	policy := &noticePolicyStub{linked: true, enabled: true, servers: []string{"srv1", "srv2"}}
	publisher := &noticePublisherStub{}
	var consumed []types.Event
	service := New(context.Background(), policy, &bindingsStub{}, logger, logger)
	service.SetSocialPipeline(NewSocialPipeline(policy), func(event types.Event) { consumed = append(consumed, event) })
	service.SetExtensionPublisher(publisher)

	notice := types.Event{
		Type: "notice", Platform: "qqbot", NoticeType: "group_member_add", ID: "qq-notice-1",
		MessageType: "group", PeerID: "g1", SenderID: "u1", TargetID: "u1",
	}
	if err := service.ProcessSocialEvent("adapter1", notice); err != nil {
		t.Fatal(err)
	}
	if len(publisher.events) != 2 || publisher.events[0].Type != "adapter.notice.received" || publisher.events[0].ServerID != "srv1" || publisher.events[0].Actor != "u1" || publisher.events[0].ID != "qq-notice-1" {
		t.Fatalf("QQ notice events = %#v", publisher.events)
	}
	if len(consumed) != 0 {
		t.Fatalf("QQ notice reached message consumers: %#v", consumed)
	}

	publisher.events = nil
	request := types.Event{
		Type: "request", Platform: "qqbot", SubType: "group", NoticeType: "group_join_request", ID: "j1",
		MessageType: "group", PeerID: "g1", SenderID: "u2", Content: "let me in", Comment: "let me in", Flag: "j1",
	}
	if err := service.ProcessSocialEvent("adapter1", request); err != nil {
		t.Fatal(err)
	}
	if len(publisher.events) != 2 || publisher.events[0].Type != "adapter.request.received" || publisher.events[0].ServerID != "srv1" || publisher.events[1].ServerID != "srv2" || publisher.events[0].Actor != "u2" || publisher.events[0].ID != "j1" {
		t.Fatalf("QQ request events = %#v", publisher.events)
	}

	// 未关联启用服务器的 QQ 群事件只记录群发现，不投递给插件。
	policy.linked, policy.enabled, policy.servers = false, false, nil
	publisher.events = nil
	unlinked := types.Event{
		Type: "notice", Platform: "qqbot", NoticeType: "group_member_remove", ID: "qq-notice-2",
		MessageType: "group", PeerID: "g2", SenderID: "u3", TargetID: "u3",
	}
	if err := service.ProcessSocialEvent("adapter1", unlinked); err != nil {
		t.Fatal(err)
	}
	if len(publisher.events) != 0 {
		t.Fatalf("unlinked QQ notice published: %#v", publisher.events)
	}
	found := false
	for _, observed := range policy.observed {
		if observed.PeerID == "g2" {
			found = true
		}
	}
	if !found {
		t.Fatalf("unlinked QQ group was not observed: %#v", policy.observed)
	}
}
