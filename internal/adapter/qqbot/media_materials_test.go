package qqbot

import (
	"context"
	"crypto/md5"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestQQMarkdownMaterialUploadListAndDelete(t *testing.T) {
	imageData := []byte("fake-png-bytes")
	md5Sum := md5.Sum(imageData)
	sha1Sum := sha1.Sum(imageData)
	md5Hex := hex.EncodeToString(md5Sum[:])
	sha1Hex := hex.EncodeToString(sha1Sum[:])
	var prepareBody, completeBody map[string]any
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		calls = append(calls, req.Method+" "+req.URL.RequestURI())
		switch req.Method + " " + req.URL.Path {
		case "POST /v2/media-images/prepare":
			if req.Header.Get("Authorization") != "QQBot token-value" {
				t.Errorf("prepare missing authorization")
			}
			if err := json.NewDecoder(req.Body).Decode(&prepareBody); err != nil {
				t.Errorf("decode prepare: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"upload_id":"up1","presigned_url":"http://` + req.Host + `/put/img","expires_in":3600}`))
		case "PUT /put/img":
			if req.Header.Get("Authorization") != "" {
				t.Errorf("presigned PUT must not carry Authorization")
			}
			if req.Header.Get("Content-Type") != "image/png" {
				t.Errorf("presigned PUT Content-Type = %q", req.Header.Get("Content-Type"))
			}
			data, _ := io.ReadAll(req.Body)
			if string(data) != string(imageData) {
				t.Errorf("presigned PUT body = %q", data)
			}
			w.Header().Set("ETag", `"`+md5Hex+`"`)
			w.WriteHeader(http.StatusOK)
		case "POST /v2/media-images/complete":
			if req.Header.Get("Authorization") != "QQBot token-value" {
				t.Errorf("complete missing authorization")
			}
			if err := json.NewDecoder(req.Body).Decode(&completeBody); err != nil {
				t.Errorf("decode complete: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"image_id":"img1","url":"qqbot-media://image/v1/token","ttl":7776000,"preview_url":"https://preview.example/img1"}`))
		case "GET /v2/media-images":
			if req.URL.Query().Get("cursor") != "next-1" {
				t.Errorf("list cursor = %q", req.URL.Query().Get("cursor"))
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"images":[{"image_id":"img1","url":"qqbot-media://image/v1/token","file_name":"a.png"}],"next_cursor":"","total":1}`))
		case "DELETE /v2/media-images/img1/delete":
			if req.Header.Get("Authorization") != "QQBot token-value" {
				t.Errorf("delete missing authorization")
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		default:
			t.Errorf("unexpected request %s %s", req.Method, req.URL.RequestURI())
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	r := connectedQQRuntime(server.URL)
	ctx := context.Background()

	uploaded, err := r.UploadMarkdownImage(ctx, "a.png", imageData)
	if err != nil {
		t.Fatalf("upload markdown image: %v", err)
	}
	if uploaded["imageId"] != "img1" || uploaded["url"] != "qqbot-media://image/v1/token" || uploaded["ttl"] != float64(7776000) && uploaded["ttl"] != 7776000 {
		t.Fatalf("upload result = %#v", uploaded)
	}
	if prepareBody["file_name"] != "a.png" || prepareBody["file_size"] != float64(len(imageData)) || prepareBody["content_type"] != "image/png" || prepareBody["md5"] != md5Hex || prepareBody["sha1"] != sha1Hex {
		t.Fatalf("prepare body = %#v", prepareBody)
	}
	if completeBody["upload_id"] != "up1" || completeBody["md5"] != md5Hex {
		t.Fatalf("complete body = %#v", completeBody)
	}
	images, err := r.MarkdownImages(ctx, "next-1")
	if err != nil || len(images["images"].([]any)) != 1 {
		t.Fatalf("markdown images = %#v err=%v", images, err)
	}
	if err := r.DeleteMarkdownImage(ctx, "img1"); err != nil {
		t.Fatalf("delete markdown image: %v", err)
	}
	wantCalls := []string{
		"POST /v2/media-images/prepare",
		"PUT /put/img",
		"POST /v2/media-images/complete",
		"GET /v2/media-images?cursor=next-1",
		"DELETE /v2/media-images/img1/delete",
	}
	if strings.Join(calls, "|") != strings.Join(wantCalls, "|") {
		t.Fatalf("calls = %v, want %v", calls, wantCalls)
	}
}

func TestQQMarkdownMaterialValidation(t *testing.T) {
	r := connectedQQRuntime("http://127.0.0.1:1")
	ctx := context.Background()
	if _, err := r.UploadMarkdownImage(ctx, "a.bmp", []byte("x")); err == nil {
		t.Fatal("unsupported image extension accepted")
	}
	if _, err := r.UploadMarkdownImage(ctx, "dir/a.png", []byte("x")); err == nil {
		t.Fatal("image path accepted")
	}
	if _, err := r.UploadMarkdownImage(ctx, "a.png", nil); err == nil {
		t.Fatal("empty image accepted")
	}
	if _, err := r.UploadMarkdownImage(ctx, "a.png", make([]byte, (10<<20)+1)); err == nil {
		t.Fatal("image above 10 MiB accepted")
	}
	if err := r.DeleteMarkdownImage(ctx, ""); err == nil {
		t.Fatal("empty image id accepted")
	}
	if err := r.DeleteMarkdownImage(ctx, "a/b"); err == nil {
		t.Fatal("path image id accepted")
	}
}
