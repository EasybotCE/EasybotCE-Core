package qqbot

import (
	"encoding/json"
	"testing"
	"time"
)

func TestQQDefaultIntentsIncludeGroupMemberEvents(t *testing.T) {
	config, err := ParseQQConfig(json.RawMessage(`{"AppID":"app","AppSecret":"secret"}`))
	if err != nil {
		t.Fatal(err)
	}
	if config.Intents&(1<<24) == 0 || config.Intents&(1<<25) == 0 {
		t.Fatalf("default intents = %d, want group member and group/c2c events", config.Intents)
	}
}

func TestQQGroupJoinRequestEventMapping(t *testing.T) {
	var got Event
	r := NewQQRuntime("a", QQConfig{}, func(event Event) { got = event })
	raw := `{"group_openid":"g1","join_request_id":"j1","member_openid":"u1","username":"Alice","apply_at":"2026-08-05T16:21:40+08:00","apply_source":"self_apply","verify_info":{"method":"verify_message","verify_message":"let me in"},"auto_approved":{"strategy_id":"st1"}}`
	if err := r.dispatch("GROUP_JOIN_REQUEST", json.RawMessage(raw)); err != nil {
		t.Fatal(err)
	}
	if got.Type != "request" || got.SubType != "group" || got.MessageType != "group" || got.NoticeType != "group_join_request" || got.PeerID != "g1" || got.SenderID != "u1" || got.SenderName != "Alice" {
		t.Fatalf("join request event = %+v", got)
	}
	if got.ID != "j1" || got.Flag != "j1" || got.Content != "let me in" || got.Comment != "let me in" {
		t.Fatalf("join request payload = %+v", got)
	}
	if want := time.Date(2026, 8, 5, 8, 21, 40, 0, time.UTC); !got.OccurredAt.Equal(want) {
		t.Fatalf("occurredAt = %s, want %s", got.OccurredAt, want)
	}
	if got.Raw == nil || !json.Valid(got.Raw) {
		t.Fatalf("raw event missing: %+v", got)
	}
}

func TestQQGroupMemberEventsMapping(t *testing.T) {
	cases := []struct {
		kind      string
		raw       string
		notice    string
		sender    string
		target    string
		operator  string
		role      string
		timestamp int64
	}{
		{"GROUP_MEMBER_ADD", `{"timestamp":1784276757,"group_openid":"g1","member_openid":"u2"}`, "group_member_add", "u2", "u2", "", "unknown", 1784276757},
		{"GROUP_MEMBER_REMOVE", `{"timestamp":1784276759,"group_openid":"g1","member_openid":"u2","user_openid":"u2"}`, "group_member_remove", "u2", "u2", "", "unknown", 1784276759},
		{"GROUP_MEMBER_ROLE_CHANGE", `{"timestamp":1796119332,"group_openid":"g1","member_openid":"bot1","op_member_openid":"owner1","member_role":"admin","previous_member_role":"member"}`, "group_member_role_change", "owner1", "bot1", "owner1", "admin", 1796119332},
		{"GROUP_ADD_ROBOT", `{"timestamp":1784570534,"group_openid":"g1","op_member_openid":"op1"}`, "group_add_robot", "op1", "", "op1", "unknown", 1784570534},
	}
	for _, test := range cases {
		t.Run(test.kind, func(t *testing.T) {
			var got Event
			r := NewQQRuntime("a", QQConfig{}, func(event Event) { got = event })
			if err := r.dispatch(test.kind, json.RawMessage(test.raw)); err != nil {
				t.Fatal(err)
			}
			if got.Type != "notice" || got.SubType != test.kind || got.MessageType != "group" || got.PeerID != "g1" || got.NoticeType != test.notice || got.SenderID != test.sender || got.TargetID != test.target || got.OperatorID != test.operator || got.SenderRole != test.role {
				t.Fatalf("event = %+v", got)
			}
			if got.ID == "" {
				t.Fatalf("notice event id is empty: %+v", got)
			}
			if want := time.Unix(test.timestamp, 0).UTC(); !got.OccurredAt.Equal(want) {
				t.Fatalf("occurredAt = %s, want %s", got.OccurredAt, want)
			}
		})
	}
}

func TestQQMessageStringTimestampStillParsed(t *testing.T) {
	var got Event
	r := NewQQRuntime("a", QQConfig{}, func(event Event) { got = event })
	raw := `{"id":"m1","group_openid":"g1","content":"hi","timestamp":"2026-08-05T16:21:40+08:00","author":{"member_openid":"u1"}}`
	if err := r.dispatch("GROUP_AT_MESSAGE_CREATE", json.RawMessage(raw)); err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 8, 5, 8, 21, 40, 0, time.UTC); !got.OccurredAt.Equal(want) {
		t.Fatalf("occurredAt = %s, want %s", got.OccurredAt, want)
	}
}
