package bridge

import (
	"context"
	"testing"
	"time"

	"easybot/internal/model"
)

func TestSharedGroupChatUsesEachServersAssociation(t *testing.T) {
	for _, mode := range []string{"unlinked", "link-disabled", "server-disabled", "enabled"} {
		t.Run(mode, func(t *testing.T) {
			db, manager, router, social, oneID, _ := newTestStack(t)
			ctx := context.Background()
			adapterID := adapterOf(t, manager)
			two, err := db.Save(ctx, model.Record{Kind: "servers", Name: "second", Detail: `{"token":"second-token"}`, Enabled: true})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = db.Save(ctx, model.Record{Kind: "sync-rules", Name: "second route", Detail: `{"serverId":"` + two.ID + `","adapterId":"` + adapterID + `","groupId":"999","direction":"both"}`, Enabled: true}); err != nil {
				t.Fatal(err)
			}
			// Both sockets are authenticated before a policy change, just as a live
			// connection may outlast a configuration edit.
			oneConn := dialPlugin(t, manager, testToken, oneID)
			twoConn := dialPlugin(t, manager, "second-token", two.ID)
			if mode != "unlinked" {
				if err = db.SetServerSocialGroup(ctx, two.ID, model.ServerSocialGroup{AdapterID: adapterID, PeerType: "group", PeerID: "999", Linked: true, Enabled: mode != "link-disabled", CommandsEnabled: false}); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "server-disabled" {
				two.Enabled = false
				if _, err = db.Save(ctx, two); err != nil {
					t.Fatal(err)
				}
			}
			router.OnMinecraftChat(two.ID, SyncMessagePacket{Message: "from second", Player: PlayerInfo{PlayerName: "Steve"}})
			_, sent := social.last()
			if sent != (mode == "enabled") {
				t.Fatalf("second-server outbound sent=%v mode=%s", sent, mode)
			}
			router.OnMinecraftChat(oneID, SyncMessagePacket{Message: "from first", Player: PlayerInfo{PlayerName: "Alex"}})
			if call, ok := social.last(); !ok || call.text != "[生存服] Alex: from first" {
				t.Fatalf("first server association changed: %+v %v", call, ok)
			}

			router.OnSocialEvent("shared-group-event", adapterID, "999", "User", "to servers")
			var packet map[string]any
			_ = oneConn.SetReadDeadline(time.Now().Add(time.Second))
			if err = oneConn.ReadJSON(&packet); err != nil || packet["exec_op"] != ExecSendToChat {
				t.Fatalf("first server lost its delivery: %+v %v", packet, err)
			}
			_ = twoConn.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
			err = twoConn.ReadJSON(&packet)
			if mode == "enabled" {
				if err != nil || packet["exec_op"] != ExecSendToChat {
					t.Fatalf("enabled second server lost delivery: %+v %v", packet, err)
				}
			} else if err == nil {
				t.Fatalf("%s second server received shared group chat: %+v", mode, packet)
			}
		})
	}
}

func TestRelayFiltersAndDeliveryState(t *testing.T) {
	db, manager, r, social, sid, id := newTestStack(t)
	ctx := context.Background()
	adapter := adapterOf(t, manager)
	row, err := db.Get(ctx, "sync-rules", id)
	if err != nil {
		t.Fatal(err)
	}
	row.Detail = `{"serverId":"` + sid + `","adapterId":"` + adapter + `","groupId":"999","direction":"both","excludePrefixes":["!"]}`
	if _, err = db.Save(ctx, row); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"/op test", "绑定 ABCD", "bind TEST", "!quiet"} {
		r.OnMinecraftChat(sid, SyncMessagePacket{Message: line})
		r.OnSocialMessage(adapter, "999", "sender", line)
	}
	if _, ok := social.last(); ok || len(r.Recent(id)) > 0 {
		t.Fatal("excluded content forwarded")
	}
	r.OnSocialMessage(adapter, "999", "sender", "hello")
	if recent := r.Recent(id); len(recent) != 1 || recent[0].Error == "" || recent[0].Direction != DirectionChatToMC {
		t.Fatal(recent)
	}
	r.OnMinecraftChat(sid, SyncMessagePacket{Message: "visible"})
	if recent := r.Recent(id); len(recent) != 2 || recent[0].Error != "" || recent[0].Direction != DirectionMCToChat {
		t.Fatal(recent)
	}
	row.Enabled = false
	if _, err = db.Save(ctx, row); err != nil {
		t.Fatal(err)
	}
	r.OnSocialMessage(adapter, "999", "sender", "paused")
	if len(r.Recent(id)) != 2 {
		t.Fatal("paused relay forwarded")
	}
}
