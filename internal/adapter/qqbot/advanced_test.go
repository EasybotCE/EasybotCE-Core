package qqbot

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestQQChunkedBinaryUploadAndMediaCache(t *testing.T) {
	var mu sync.Mutex
	putParts := []string{}
	finishBodies := []map[string]any{}
	prepareBodies := []map[string]any{}
	mergeBodies := []map[string]any{}
	urlUploads := 0
	var binaryFile string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch {
		case req.Method == http.MethodPut && strings.HasPrefix(req.URL.Path, "/put/"):
			data, _ := io.ReadAll(req.Body)
			mu.Lock()
			putParts = append(putParts, string(data))
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		case req.URL.Path == "/v2/groups/g1/upload_prepare":
			var body map[string]any
			_ = json.NewDecoder(req.Body).Decode(&body)
			mu.Lock()
			prepareBodies = append(prepareBodies, body)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"upload_id":"up1","block_size":"4","parts":[{"index":0,"presigned_url":"` + serverURL(req) + `/put/0","block_size":"4"},{"index":1,"presigned_url":"` + serverURL(req) + `/put/1","block_size":"4"}],"upload_config":{"concurrency":1,"retry_timeout":300,"retry_delay":1}}`))
		case req.URL.Path == "/v2/groups/g1/upload_part_finish":
			var body map[string]any
			_ = json.NewDecoder(req.Body).Decode(&body)
			mu.Lock()
			finishBodies = append(finishBodies, body)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		case req.URL.Path == "/v2/groups/g1/files":
			contentType := req.Header.Get("Content-Type")
			if strings.HasPrefix(contentType, "multipart/form-data") {
				if err := req.ParseMultipartForm(8 << 20); err != nil {
					t.Errorf("parse multipart: %v", err)
				}
				file, _, err := req.FormFile("file_data")
				if err != nil {
					t.Errorf("missing file_data: %v", err)
				} else {
					data, _ := io.ReadAll(file)
					_ = file.Close()
					mu.Lock()
					binaryFile = string(data)
					mu.Unlock()
					if req.FormValue("file_name") != "notes.txt" || req.FormValue("file_type") != "4" {
						t.Errorf("multipart fields name=%q type=%q", req.FormValue("file_name"), req.FormValue("file_type"))
					}
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"file_uuid":"fu-bin","file_info":"FI-BINARY","ttl":600}`))
				return
			}
			var body map[string]any
			_ = json.NewDecoder(req.Body).Decode(&body)
			mu.Lock()
			mergeBodies = append(mergeBodies, body)
			if _, isURL := body["url"]; isURL {
				urlUploads++
			}
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			switch {
			case body["upload_id"] == "up1":
				_, _ = w.Write([]byte(`{"file_uuid":"fu-chunk","file_info":"FI-CHUNKED","ttl":300}`))
			case body["url"] != nil:
				_, _ = w.Write([]byte(`{"file_uuid":"fu-url","file_info":"FI-URL","ttl":300}`))
			default:
				w.WriteHeader(http.StatusBadRequest)
			}
		case req.URL.Path == "/v2/groups/g1/messages":
			var body map[string]any
			_ = json.NewDecoder(req.Body).Decode(&body)
			mu.Lock()
			mergeBodies = append(mergeBodies, body)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"media-message"}`))
		default:
			t.Errorf("unexpected request %s %s", req.Method, req.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	r := connectedQQRuntime(server.URL)
	ctx := context.Background()

	chunked, err := r.UploadMediaChunked(ctx, "group", "g1", 4, "demo.bin", []byte("abcdefgh"))
	if err != nil || chunked["fileInfo"] != "FI-CHUNKED" || chunked["fileUuid"] != "fu-chunk" || chunked["ttl"] != 300 {
		t.Fatalf("chunked upload = %#v err=%v", chunked, err)
	}
	if len(putParts) != 2 || putParts[0] != "abcd" || putParts[1] != "efgh" {
		t.Fatalf("put parts = %#v", putParts)
	}
	if len(prepareBodies) != 1 {
		t.Fatalf("prepare bodies = %#v", prepareBodies)
	}
	md5All := md5.Sum([]byte("abcdefgh"))
	if prepareBodies[0]["md5"] != hex.EncodeToString(md5All[:]) || prepareBodies[0]["file_size"] != "8" || prepareBodies[0]["file_name"] != "demo.bin" {
		t.Fatalf("prepare body = %#v", prepareBodies[0])
	}
	if len(finishBodies) != 2 {
		t.Fatalf("finish bodies = %#v", finishBodies)
	}
	for i, body := range finishBodies {
		partMD5 := md5.Sum([]byte(putParts[i]))
		if body["upload_id"] != "up1" || body["part_index"] != float64(i) || body["block_size"] != "4" || body["md5"] != hex.EncodeToString(partMD5[:]) {
			t.Fatalf("finish body %d = %#v", i, body)
		}
	}
	if len(mergeBodies) != 1 || mergeBodies[0]["upload_id"] != "up1" || mergeBodies[0]["file_name"] != "demo.bin" || mergeBodies[0]["srv_send_msg"] != false {
		t.Fatalf("merge bodies = %#v", mergeBodies)
	}

	binary, err := r.UploadMediaBinary(ctx, "group", "g1", 4, "notes.txt", []byte("hello binary"))
	if err != nil || binary["fileInfo"] != "FI-BINARY" || binary["ttl"] != 600 || binaryFile != "hello binary" {
		t.Fatalf("binary upload = %#v err=%v file=%q", binary, err, binaryFile)
	}

	// SendMediaURL：同一 URL 在上传 TTL 内复用缓存，缓存过期后重新上传。
	id, err := r.SendMediaURL(ctx, "group", "g1", 1, "https://example.com/a.png", "ref1")
	if err != nil || id != "media-message" {
		t.Fatalf("send media url #1 = %q err=%v", id, err)
	}
	if _, err := r.SendMediaURL(ctx, "group", "g1", 1, "https://example.com/a.png", ""); err != nil {
		t.Fatalf("send media url #2: %v", err)
	}
	if urlUploads != 1 {
		t.Fatalf("url uploads within ttl = %d, want 1", urlUploads)
	}
	r.mu.Lock()
	for key := range r.mediaCache {
		r.mediaCache[key] = mediaCacheEntry{FileInfo: "expired", Expires: time.Now().Add(-time.Second)}
	}
	r.mu.Unlock()
	if _, err := r.SendMediaURL(ctx, "group", "g1", 1, "https://example.com/a.png", ""); err != nil {
		t.Fatalf("send media url after expiry: %v", err)
	}
	if urlUploads != 2 {
		t.Fatalf("url uploads after expiry = %d, want 2", urlUploads)
	}
	// 校验参数。
	if _, err := r.UploadMediaChunked(ctx, "group", "g1", 1, "x.png", nil); err == nil {
		t.Fatal("empty chunked upload accepted")
	}
	if _, err := r.UploadMediaBinary(ctx, "channel", "c1", 1, "x.png", []byte("x")); err == nil {
		t.Fatal("binary upload to channel accepted")
	}
	if _, err := r.UploadMediaBinary(ctx, "group", "g1", 1, "x.png", make([]byte, (5<<20)+1)); err == nil {
		t.Fatal("oversized binary upload accepted")
	}
}

func serverURL(req *http.Request) string {
	return "http://" + req.Host
}

func TestQQChannelAdvancedOperations(t *testing.T) {
	var mu sync.Mutex
	captured := []qqCapturedRequest{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var body map[string]any
		if req.Body != nil {
			_ = json.NewDecoder(req.Body).Decode(&body)
		}
		mu.Lock()
		captured = append(captured, qqCapturedRequest{Path: req.URL.Path, Body: body, Auth: req.Header.Get("Authorization")})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch req.Method + " " + req.URL.Path {
		case "POST /users/@me/dms":
			_, _ = w.Write([]byte(`{"guild_id":"dm1","channel_id":"dmc","create_time":"1700000000"}`))
		case "POST /dms/dm1/messages":
			_, _ = w.Write([]byte(`{"id":"dm-msg"}`))
		case "DELETE /dms/dm1/messages/dm-msg":
			_, _ = w.Write([]byte(`{}`))
		case "GET /guilds/guild1/members":
			if req.URL.Query().Get("after") == "0" {
				_, _ = w.Write([]byte(`[{"user":{"id":"1","username":"a"},"roles":["1"]},{"user":{"id":"2","username":"b"},"roles":[]}]`))
			} else {
				_, _ = w.Write([]byte(`[{"user":{"id":"3","username":"c"},"roles":[]}]`))
			}
		case "GET /guilds/guild1/members/u1":
			_, _ = w.Write([]byte(`{"user":{"id":"u1","username":"Alice"},"nick":"alice"}`))
		case "GET /channels/c1/members/u1/permissions":
			_, _ = w.Write([]byte(`{"permissions":"1"}`))
		case "PUT /channels/c1/members/u1/permissions":
			w.WriteHeader(http.StatusNoContent)
		case "GET /channels/c1/roles/r1/permissions":
			_, _ = w.Write([]byte(`{"permissions":"4"}`))
		case "PUT /channels/c1/roles/r1/permissions":
			w.WriteHeader(http.StatusNoContent)
		case "PUT /channels/c1/messages/m1/reactions/1/203", "DELETE /channels/c1/messages/m1/reactions/1/203":
			w.WriteHeader(http.StatusNoContent)
		case "GET /channels/c1/messages/m1/reactions/1/203":
			_, _ = w.Write([]byte(`{"users":[{"id":"u1","username":"Alice"}],"cookie":"","is_end":true}`))
		case "POST /channels/c1/messages":
			_, _ = w.Write([]byte(`{"id":"channel-msg"}`))
		default:
			t.Errorf("unexpected request %s %s", req.Method, req.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	r := connectedQQRuntime(server.URL)
	ctx := context.Background()

	dm, err := r.CreateDM(ctx, "u1", "guild1")
	if err != nil || dm["guild_id"] != "dm1" || dm["channel_id"] != "dmc" {
		t.Fatalf("create dm = %#v err=%v", dm, err)
	}
	if id, err := r.SendDM(ctx, "dm1", "hello dm", ""); err != nil || id != "dm-msg" {
		t.Fatalf("send dm = %q err=%v", id, err)
	}
	if _, err := r.SendDMMarkdown(ctx, "dm1", "**hi**", "ref-dm"); err != nil {
		t.Fatalf("send dm markdown: %v", err)
	}
	if err := r.DeleteDM(ctx, "dm1", "dm-msg", true); err != nil {
		t.Fatalf("delete dm: %v", err)
	}

	members, err := r.GuildMembers(ctx, "guild1", 2)
	if err != nil || len(members) != 3 {
		t.Fatalf("guild members = %#v err=%v", members, err)
	}
	member, err := r.GuildMember(ctx, "guild1", "u1")
	if err != nil || member["nick"] != "alice" {
		t.Fatalf("guild member = %#v err=%v", member, err)
	}
	permissions, err := r.ChannelPermissions(ctx, "c1", "member", "u1")
	if err != nil || permissions["permissions"] != "1" {
		t.Fatalf("member permissions = %#v err=%v", permissions, err)
	}
	if err := r.SetChannelPermissions(ctx, "c1", "member", "u1", "1", "4"); err != nil {
		t.Fatalf("set member permissions: %v", err)
	}
	rolePermissions, err := r.ChannelPermissions(ctx, "c1", "role", "r1")
	if err != nil || rolePermissions["permissions"] != "4" {
		t.Fatalf("role permissions = %#v err=%v", rolePermissions, err)
	}
	if err := r.SetChannelPermissions(ctx, "c1", "role", "r1", "0", "2"); err != nil {
		t.Fatalf("set role permissions: %v", err)
	}
	if err := r.AddReaction(ctx, "c1", "m1", 1, "203"); err != nil {
		t.Fatalf("add reaction: %v", err)
	}
	if err := r.RemoveReaction(ctx, "c1", "m1", 1, "203"); err != nil {
		t.Fatalf("remove reaction: %v", err)
	}
	users, err := r.ReactionUsers(ctx, "c1", "m1", 1, "203", "cookie-1", 20)
	if err != nil || users["is_end"] != true {
		t.Fatalf("reaction users = %#v err=%v", users, err)
	}
	embed := map[string]any{"title": "标题", "prompt": "通知", "fields": []any{map[string]any{"name": "字段"}}}
	if id, err := r.SendEmbed(ctx, "c1", embed, "ref-embed"); err != nil || id != "channel-msg" {
		t.Fatalf("send embed = %q err=%v", id, err)
	}
	ark := map[string]any{"template_id": 1, "kv": []any{map[string]any{"key": "#DESC#", "value": "描述"}}}
	if id, err := r.SendArk(ctx, "c1", ark, ""); err != nil || id != "channel-msg" {
		t.Fatalf("send ark = %q err=%v", id, err)
	}
	// 参数校验。
	if _, err := r.ChannelPermissions(ctx, "c1", "bad", "u1"); err == nil {
		t.Fatal("invalid permission target type accepted")
	}
	if err := r.SetChannelPermissions(ctx, "c1", "member", "u1", "not-a-number", "0"); err == nil {
		t.Fatal("invalid permission bitmap accepted")
	}
	if err := r.AddReaction(ctx, "c1", "m1", 9, "203"); err == nil {
		t.Fatal("invalid reaction type accepted")
	}
	if _, err := r.SendEmbed(ctx, "c1", nil, ""); err == nil {
		t.Fatal("empty embed accepted")
	}
	if _, err := r.SendArk(ctx, "c1", map[string]any{}, ""); err == nil {
		t.Fatal("empty ark accepted")
	}

	mu.Lock()
	defer mu.Unlock()
	find := func(method, path string) *qqCapturedRequest {
		for i := range captured {
			if captured[i].Path == path {
				return &captured[i]
			}
		}
		return nil
	}
	_ = find
	// 验证私信、权限与 Embed/Ark 的请求体。
	var dmMarkdown *qqCapturedRequest
	var embedReq, arkReq *qqCapturedRequest
	var permMember, permRole *qqCapturedRequest
	for i := range captured {
		c := &captured[i]
		switch {
		case c.Path == "/dms/dm1/messages" && c.Body["markdown"] != nil:
			dmMarkdown = c
		case c.Path == "/channels/c1/messages" && c.Body["embed"] != nil:
			embedReq = c
		case c.Path == "/channels/c1/messages" && c.Body["ark"] != nil:
			arkReq = c
		case c.Path == "/channels/c1/members/u1/permissions" && c.Body != nil:
			permMember = c
		case c.Path == "/channels/c1/roles/r1/permissions" && c.Body != nil:
			permRole = c
		}
	}
	if dmMarkdown == nil || dmMarkdown.Body["msg_id"] != "ref-dm" || dmMarkdown.Body["markdown"].(map[string]any)["content"] != "**hi**" {
		t.Fatalf("dm markdown request = %#v", dmMarkdown)
	}
	if embedReq == nil || embedReq.Body["msg_id"] != "ref-embed" || embedReq.Body["embed"].(map[string]any)["title"] != "标题" {
		t.Fatalf("embed request = %#v", embedReq)
	}
	if arkReq == nil || arkReq.Body["ark"].(map[string]any)["template_id"] != float64(1) {
		t.Fatalf("ark request = %#v", arkReq)
	}
	if permMember == nil || permMember.Body["add"] != "1" || permMember.Body["remove"] != "4" {
		t.Fatalf("member permission request = %#v", permMember)
	}
	if permRole == nil || permRole.Body["add"] != "0" || permRole.Body["remove"] != "2" {
		t.Fatalf("role permission request = %#v", permRole)
	}
}
