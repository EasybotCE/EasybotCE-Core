package application

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"easybot/internal/model"
)

type bindingRepositoryStub struct {
	lifetime        time.Duration
	maxAttempts     int
	playerUUID      string
	playerName      string
	serverID        string
	challenge       model.BindingChallenge
	checkedServerID string
	checkedIdentity string
	bound           bool
	legacyConfirms  int
	conversation    []string
}

func (s *bindingRepositoryStub) CreateBindingChallenge(_ context.Context, _, _, _ string, lifetime time.Duration, maxAttempts int) (model.BindingChallenge, error) {
	s.lifetime, s.maxAttempts = lifetime, maxAttempts
	return model.BindingChallenge{}, nil
}
func (s *bindingRepositoryStub) StartBinding(_ context.Context, playerUUID, playerName, serverID string, lifetime time.Duration, maxAttempts int) (model.BindingChallenge, error) {
	s.lifetime, s.maxAttempts = lifetime, maxAttempts
	s.playerUUID, s.playerName, s.serverID = playerUUID, playerName, serverID
	if s.challenge.Code == "" {
		s.challenge = model.BindingChallenge{Code: "ABCD", ExpiresAt: time.Now().Add(time.Minute)}
	}
	return s.challenge, nil
}
func (*bindingRepositoryStub) IsPlayerBound(context.Context, string) (bool, error) { return false, nil }
func (s *bindingRepositoryStub) IsPlayerBoundForServer(_ context.Context, serverID, identity string) (bool, error) {
	s.checkedServerID, s.checkedIdentity = serverID, identity
	return s.bound, nil
}
func (*bindingRepositoryStub) SocialAccountForPlayer(context.Context, string, string) (model.Binding, error) {
	return model.Binding{}, model.ErrBindingNotFound
}
func (s *bindingRepositoryStub) ConfirmBindingFromConversation(_ context.Context, serverID, code, platform, account, name, adapter, peerType, peer string) (model.Binding, error) {
	s.conversation = []string{serverID, code, platform, account, name, adapter, peerType, peer}
	return model.Binding{}, nil
}
func (s *bindingRepositoryStub) ConfirmBinding(context.Context, string, string, string, string, string) (model.Binding, error) {
	s.legacyConfirms++
	return model.Binding{}, nil
}
func (*bindingRepositoryStub) ListBindings(context.Context) ([]model.Binding, error) { return nil, nil }
func (*bindingRepositoryStub) DeleteBinding(context.Context, string) error           { return nil }
func (*bindingRepositoryStub) BindingAudit(context.Context, int) ([]map[string]any, error) {
	return nil, nil
}
func (*bindingRepositoryStub) MaxPlayersPerAccount(context.Context) (int, error) {
	return model.DefaultMaxPlayersPerAccount, nil
}
func (*bindingRepositoryStub) SetMaxPlayersPerAccount(_ context.Context, value int) (int, error) {
	return model.ClampPlayersPerAccount(value), nil
}

func TestCreateChallengeDefaults(t *testing.T) {
	repository := &bindingRepositoryStub{}
	service := NewBindings(repository)
	if _, err := service.CreateChallenge(context.Background(), "player", "", "", 0, 0); err != nil {
		t.Fatal(err)
	}
	if repository.lifetime != 5*time.Minute || repository.maxAttempts != 5 {
		t.Fatalf("defaults = (%s, %d), want (5m, 5)", repository.lifetime, repository.maxAttempts)
	}
}

func TestPlayerJoinUsesPluginPlayerNameIdentity(t *testing.T) {
	repository := &bindingRepositoryStub{}
	service := NewBindings(repository)
	result, err := service.PlayerJoin(context.Background(), model.BindingPlayerJoin{
		PlayerUUID: "minecraft-uuid", PlayerName: "Steve", ServerID: "server-1", RequireBinding: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Kick || result.Challenge == nil || result.Challenge.Code != "ABCD" || result.KickMessage == "" {
		t.Fatalf("join result = %+v", result)
	}
	if repository.playerUUID != "" || repository.playerName != "Steve" || repository.serverID != "server-1" {
		t.Fatalf("challenge identity = uuid:%q name:%q server:%q", repository.playerUUID, repository.playerName, repository.serverID)
	}
}

func TestPlayerJoinUsesUUIDWhenNameIsUnavailable(t *testing.T) {
	repository := &bindingRepositoryStub{}
	service := NewBindings(repository)
	result, err := service.PlayerJoin(context.Background(), model.BindingPlayerJoin{PlayerUUID: "uuid-only", ServerID: "server-two", RequireBinding: true})
	if err != nil || !result.Kick || result.Challenge == nil {
		t.Fatalf("UUID join result=%+v err=%v", result, err)
	}
	if repository.checkedServerID != "server-two" || repository.checkedIdentity != "uuid-only" || repository.playerUUID != "uuid-only" || repository.serverID != "server-two" {
		t.Fatalf("UUID join lost server or player identity: %+v", repository)
	}
}

func TestPlayerJoinRejectsMissingServer(t *testing.T) {
	repository := &bindingRepositoryStub{bound: true}
	_, err := NewBindings(repository).PlayerJoin(context.Background(), model.BindingPlayerJoin{PlayerUUID: "player", RequireBinding: true})
	if !errors.Is(err, model.ErrChallengeInvalid) || repository.checkedIdentity != "" {
		t.Fatalf("unscoped join reached binding lookup: repository=%+v err=%v", repository, err)
	}
}

func TestBindingGroupMessageUsesChallengeScopeAndNeverFallsBack(t *testing.T) {
	ctx := context.Background()
	repository := &bindingRepositoryStub{}
	service := NewBindings(repository)
	result, err := service.HandleGroupMessage(ctx, model.BindingGroupMessage{
		ServerID: "command-owner", AdapterID: "adapter", PeerType: "group", PeerID: "shared",
		PlatformType: "qq", AccountID: "account", DisplayName: "name", Text: "绑定 ABCD",
	})
	want := []string{"", "ABCD", "qq", "account", "name", "adapter", "group", "shared"}
	if err != nil || result.Binding == nil || !reflect.DeepEqual(repository.conversation, want) || repository.legacyConfirms != 0 {
		t.Fatalf("conversation confirmation=%v result=%+v err=%v", repository.conversation, result, err)
	}
	for _, event := range []model.BindingGroupMessage{
		{ServerID: "server"}, {AdapterID: "adapter"}, {PeerType: "group", PeerID: "shared"},
	} {
		event.PlatformType, event.AccountID, event.Text = "qq", "account", "绑定 ABCD"
		repository.conversation = nil
		result, err := service.HandleGroupMessage(ctx, event)
		if err != nil || !result.Handled || result.Binding != nil || repository.legacyConfirms != 0 || repository.conversation != nil {
			t.Fatalf("incomplete scoped message fell back to global confirmation: event=%+v result=%+v repository=%+v err=%v", event, result, repository, err)
		}
	}
}

func TestStartBindNormalizesToPlayerNameIdentity(t *testing.T) {
	repository := &bindingRepositoryStub{}
	service := NewBindings(repository)
	if _, err := service.StartBind(context.Background(), "minecraft-uuid", "Steve", "server-1"); err != nil {
		t.Fatal(err)
	}
	if repository.playerUUID != "" || repository.playerName != "Steve" {
		t.Fatalf("start bind identity = uuid:%q name:%q", repository.playerUUID, repository.playerName)
	}
}
