package qqbot

import (
	"context"
	"encoding/json"
	"github.com/gorilla/websocket"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestGatewayReconnectResumesAfterPersistedSequence(t *testing.T) {
	var attempts atomic.Int32
	resumed := make(chan map[string]any, 1)
	readyForEvent := make(chan struct{})
	received := make(chan Event, 1)
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			json.NewEncoder(w).Encode(map[string]any{"access_token": "token", "expires_in": 7200})
			return
		}
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		c.WriteJSON(map[string]any{"op": 10, "d": map[string]int{"heartbeat_interval": 1000}})
		var request map[string]any
		if c.ReadJSON(&request) != nil {
			return
		}
		if attempts.Add(1) == 1 {
			c.WriteJSON(map[string]any{"op": 0, "s": 1, "t": "READY", "d": map[string]any{"session_id": "session", "user": map[string]string{"id": "bot"}}})
			c.WriteJSON(map[string]any{"op": 0, "s": 2, "t": "GROUP_AT_MESSAGE_CREATE", "d": map[string]any{"id": "m", "group_openid": "g", "author": map[string]string{"member_openid": "u"}}})
			return
		}
		resumed <- request
		c.WriteJSON(map[string]any{"op": 0, "s": 3, "t": "RESUMED", "d": ""})
		c.WriteJSON(map[string]any{"op": 0, "s": 4, "t": "RESUMED"})
		<-readyForEvent
		c.WriteJSON(map[string]any{"op": 0, "s": 5, "t": "GROUP_AT_MESSAGE_CREATE", "d": map[string]any{"id": "after-resume", "group_openid": "g", "author": map[string]string{"member_openid": "u"}}})
		for {
			if _, _, err := c.ReadMessage(); err != nil {
				return
			}
			c.WriteJSON(map[string]any{"op": 11})
		}
	}))
	defer server.Close()
	config, err := ParseQQConfig(json.RawMessage(`{"AppID":"app","AppSecret":"secret","TokenURL":"` + server.URL + `/token","APIBase":"` + server.URL + `","GatewayURL":"` + strings.Replace(server.URL, "http", "ws", 1) + `/ws"}`))
	if err != nil {
		t.Fatal(err)
	}
	r := NewQQRuntime("a", config, nil)
	r.SetReceiver(func(event Event) error {
		select {
		case received <- event:
		default:
		}
		return nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.Start(ctx)
	defer r.Stop(context.Background())
	select {
	case request := <-resumed:
		d, _ := request["d"].(map[string]any)
		if request["op"] != float64(6) || d["session_id"] != "session" || d["seq"] != float64(2) {
			t.Fatal(request)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("did not resume")
	}
	select {
	case event := <-received:
		if event.ID != "m" {
			t.Fatalf("unexpected pre-resume event: %+v", event)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("pre-resume event was not delivered")
	}
	deadline := time.Now().Add(3 * time.Second)
	for r.Status().State != StateConnected && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if r.Status().State != StateConnected {
		t.Fatalf("RESUMED did not restore connected state: %+v", r.Status())
	}
	close(readyForEvent)
	select {
	case event := <-received:
		if event.ID != "after-resume" {
			t.Fatalf("unexpected post-resume event: %+v", event)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("post-resume event was not delivered")
	}
}
