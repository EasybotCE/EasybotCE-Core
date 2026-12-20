package onebot11

import (
	"context"
	"easybot/internal/model"
	"encoding/json"
	"github.com/gorilla/websocket"
	"strings"
	"testing"
	"time"
)

type socialRecords struct{ items []model.Record }

func (s socialRecords) List(context.Context, string) ([]model.Record, error) { return s.items, nil }
func TestManagerCallbackCanReplyWithoutBlockingReader(t *testing.T) {
	mock := newOneBotMock(t, func(c *websocket.Conn) {
		for {
			var p map[string]any
			if c.ReadJSON(&p) != nil {
				return
			}
			data := map[string]any{"user_id": 7, "message_id": 88}
			if c.WriteJSON(map[string]any{"echo": p["echo"], "status": "ok", "data": data}) != nil {
				return
			}
			if p["action"] == "get_login_info" {
				c.WriteJSON(map[string]any{"post_type": "message", "message_type": "group", "group_id": 99, "user_id": 5, "self_id": 7, "message_id": 42, "message": []any{map[string]any{"type": "text", "data": map[string]string{"text": "hello"}}}, "sender": map[string]string{"role": "admin", "card": "群名片"}})
			}
		}
	})
	defer mock.Close()
	raw, _ := json.Marshal(map[string]any{"adapterType": "Onebot11", "config": map[string]any{"WsUrl": "ws" + strings.TrimPrefix(mock.URL, "http"), "AccessToken": "mock-token", "UseHeartBeat": false}})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	result := make(chan error, 1)
	var manager *Manager
	manager = NewManager(ctx, socialRecords{[]model.Record{{ID: "a", Enabled: true, Detail: string(raw)}}}, func(id string, e Event) {
		if e.Type != "message" {
			return
		}
		if e.Platform != "qq" || e.AdapterID != "a" || e.SenderRole != "admin" || e.SenderName != "群名片" || e.Content != "hello" {
			result <- context.Canceled
			return
		}
		_, err := manager.Send(ctx, id, "group", e.PeerID, "reply")
		result <- err
	})
	defer manager.Shutdown(context.Background())
	if err := manager.StartEnabled(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("callback reply: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("reader blocked while business callback awaited reply")
	}
}

func TestParseMessageSegmentsKeepsImageURL(t *testing.T) {
	segments, content := parseMessageSegments([]any{
		map[string]any{"type": "text", "data": map[string]any{"text": "看图"}},
		map[string]any{"type": "image", "data": map[string]any{"file": "https://img.test/a.png"}},
	}, "")
	if len(segments) != 2 || segments[1].Type != "image" || segments[1].Data["url"] != "https://img.test/a.png" || content != "看图[图片]" {
		t.Fatalf("unexpected segments %#v content %q", segments, content)
	}
}

func TestParseMessageSegmentsConvertsCQImage(t *testing.T) {
	segments, content := parseMessageSegments("看图[CQ:image,file=file.png,url=https://img.test/a.png]", "")
	if len(segments) != 2 || segments[1].Type != "image" || segments[1].Data["url"] != "https://img.test/a.png" || content != "看图[图片]" {
		t.Fatalf("unexpected CQ image %#v content %q", segments, content)
	}
}

func TestParseMixedTextAndImageSegmentsPreservesOrder(t *testing.T) {
	arrayMessage := []any{
		map[string]any{"type": "text", "data": map[string]any{"text": "看"}},
		map[string]any{"type": "image", "data": map[string]any{"url": "https://img.test/a.png"}},
		map[string]any{"type": "text", "data": map[string]any{"text": "图"}},
	}
	cqMessage := "看[CQ:image,file=a.png,url=https://img.test/a.png]图"
	for name, input := range map[string]any{"array": arrayMessage, "CQ string": cqMessage} {
		t.Run(name, func(t *testing.T) {
			segments, content := parseMessageSegments(input, "")
			if content != "看[图片]图" || len(segments) != 3 {
				t.Fatalf("parsed content/segments = %q %#v", content, segments)
			}
			if segments[0].Type != "text" || segments[0].Data["text"] != "看" ||
				segments[1].Type != "image" || segments[1].Data["url"] != "https://img.test/a.png" ||
				segments[2].Type != "text" || segments[2].Data["text"] != "图" {
				t.Fatalf("segment order/content changed: %#v", segments)
			}
		})
	}
}
