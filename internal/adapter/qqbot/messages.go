package qqbot

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"
)

// sendMessage 统一发送群聊/单聊/频道消息。body 为消息类型专属字段；reply 非空时
// 作为 msg_id 引用回复（群/单聊同时递增 msg_seq），频道沿用 msg_id 字段。
func (r *QQRuntime) sendMessage(ctx context.Context, kind, peer string, body map[string]any, reference string) (string, error) {
	if r.Status().State != StateConnected {
		return "", &APIError{Code: "adapter_offline", Message: "QQ Gateway 未连接", Retryable: true}
	}
	if _, err := r.accessToken(ctx); err != nil {
		return "", err
	}
	path := r.config.APIBase
	switch kind {
	case "group":
		path += "/v2/groups/" + url.PathEscape(peer) + "/messages"
	case "private":
		path += "/v2/users/" + url.PathEscape(peer) + "/messages"
	case "channel":
		path += "/channels/" + url.PathEscape(peer) + "/messages"
		delete(body, "msg_type")
		delete(body, "msg_seq")
	default:
		return "", &APIError{Code: "adapter_invalid_target", Message: "消息目标类型必须是 group、private 或 channel"}
	}
	if reference != "" {
		body["msg_id"] = reference
		if kind != "channel" {
			body["msg_seq"] = r.nextReplySeq(kind, peer, reference)
		}
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := r.request(ctx, http.MethodPost, path, body, &out, ""); err != nil {
		return "", err
	}
	r.mu.Lock()
	r.status.Sent++
	r.mu.Unlock()
	return out.ID, nil
}

// SendMarkdown 发送 Markdown 消息（msg_type=2）。群聊/单聊使用 markdown.content，
// 频道使用频道消息接口的 markdown 字段。自定义 Markdown 已对群聊/单聊所有机器人
// 开放；频道 Markdown 仍需平台内邀权限。
func (r *QQRuntime) SendMarkdown(ctx context.Context, kind, peer, content, reference string) (string, error) {
	content = strings.TrimSpace(content)
	if content == "" {
		return "", &APIError{Code: "adapter_invalid_target", Message: "Markdown 内容不能为空"}
	}
	if len(content) > 4000 {
		return "", &APIError{Code: "adapter_invalid_target", Message: "Markdown 内容不能超过 4000 字节"}
	}
	markdown := map[string]any{"content": content}
	if kind == "channel" {
		return r.sendMessage(ctx, kind, peer, map[string]any{"markdown": markdown}, reference)
	}
	if kind != "group" && kind != "private" {
		return "", &APIError{Code: "adapter_invalid_target", Message: "消息目标类型必须是 group、private 或 channel"}
	}
	return r.sendMessage(ctx, kind, peer, map[string]any{"msg_type": 2, "markdown": markdown}, reference)
}

// SendMedia 使用已上传的 file_info 发送富媒体消息（msg_type=7，仅群聊/单聊）。
func (r *QQRuntime) SendMedia(ctx context.Context, kind, peer, fileInfo, reference string) (string, error) {
	fileInfo = strings.TrimSpace(fileInfo)
	if fileInfo == "" || len(fileInfo) > 4096 {
		return "", &APIError{Code: "adapter_invalid_target", Message: "file_info 无效或超过 4096 字节"}
	}
	if kind != "group" && kind != "private" {
		return "", &APIError{Code: "adapter_invalid_target", Message: "富媒体消息仅支持 group 或 private"}
	}
	return r.sendMessage(ctx, kind, peer, map[string]any{"msg_type": 7, "media": map[string]any{"file_info": fileInfo}}, reference)
}

// validateQQCard 校验当前文档定义的图文卡片（type=tuwen）字段限制。
func validateQQCard(card map[string]any) error {
	if len(card) == 0 {
		return &APIError{Code: "adapter_invalid_target", Message: "card 不能为空"}
	}
	cardType, _ := card["type"].(string)
	if cardType != "tuwen" {
		return &APIError{Code: "adapter_invalid_target", Message: "card.type 仅支持 tuwen"}
	}
	content, ok := card["content"].(map[string]any)
	if !ok {
		return &APIError{Code: "adapter_invalid_target", Message: "card.content 必须是对象"}
	}
	text := func(key string, minRunes, maxRunes int) (string, error) {
		value, _ := content[key].(string)
		value = strings.TrimSpace(value)
		count := utf8.RuneCountInString(value)
		if count < minRunes || count > maxRunes {
			return "", &APIError{Code: "adapter_invalid_target", Message: "card.content." + key + " 长度无效"}
		}
		return value, nil
	}
	if _, err := text("title", 1, 50); err != nil {
		return err
	}
	if _, err := text("description", 1, 200); err != nil {
		return err
	}
	for _, key := range []string{"url", "pic_url"} {
		value, err := text(key, 1, 1024)
		if err != nil {
			return err
		}
		parsed, parseErr := url.ParseRequestURI(value)
		if parseErr != nil || parsed.Host == "" || parsed.Scheme != "https" {
			return &APIError{Code: "adapter_invalid_target", Message: "card.content." + key + " 必须是 https 链接"}
		}
	}
	return nil
}

// SendCard 发送图文卡片消息（msg_type=8，仅群聊/单聊）。
func (r *QQRuntime) SendCard(ctx context.Context, kind, peer string, card map[string]any, reference string) (string, error) {
	if err := validateQQCard(card); err != nil {
		return "", err
	}
	if kind != "group" && kind != "private" {
		return "", &APIError{Code: "adapter_invalid_target", Message: "图文卡片消息仅支持 group 或 private"}
	}
	return r.sendMessage(ctx, kind, peer, map[string]any{"msg_type": 8, "card": card}, reference)
}

// UploadMedia 通过公网 URL 上传图片/视频/语音/文件（file_type 1-4），返回
// file_info 供 SendMedia 使用。群聊与单聊的上传接口和文件不互通。
func (r *QQRuntime) UploadMedia(ctx context.Context, kind, peer string, fileType int, fileURL string) (map[string]any, error) {
	if kind != "group" && kind != "private" {
		return nil, &APIError{Code: "adapter_invalid_target", Message: "媒体上传仅支持 group 或 private"}
	}
	if fileType < 1 || fileType > 4 {
		return nil, &APIError{Code: "adapter_invalid_target", Message: "file_type 必须为 1-4（1=图片，2=视频，3=语音，4=文件）"}
	}
	fileURL = strings.TrimSpace(fileURL)
	if fileURL == "" || len(fileURL) > 2048 {
		return nil, &APIError{Code: "adapter_invalid_target", Message: "媒体 URL 不能为空且不超过 2048 字节"}
	}
	parsed, err := url.ParseRequestURI(fileURL)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, &APIError{Code: "adapter_invalid_target", Message: "媒体 URL 必须是 http 或 https 地址"}
	}
	if r.Status().State != StateConnected {
		return nil, &APIError{Code: "adapter_offline", Message: "QQ Gateway 未连接", Retryable: true}
	}
	if _, err := r.accessToken(ctx); err != nil {
		return nil, err
	}
	path := r.config.APIBase
	if kind == "group" {
		path += "/v2/groups/" + url.PathEscape(peer) + "/files"
	} else {
		path += "/v2/users/" + url.PathEscape(peer) + "/files"
	}
	body := map[string]any{"file_type": fileType, "url": fileURL, "srv_send_msg": false}
	var out struct {
		FileUUID string `json:"file_uuid"`
		FileInfo string `json:"file_info"`
		TTL      int    `json:"ttl"`
	}
	if err := r.request(ctx, http.MethodPost, path, body, &out, ""); err != nil {
		return nil, err
	}
	if strings.TrimSpace(out.FileInfo) == "" {
		return nil, &APIError{Code: "adapter_protocol_error", Message: "QQ 媒体上传未返回 file_info"}
	}
	return map[string]any{"fileUuid": out.FileUUID, "fileInfo": out.FileInfo, "ttl": out.TTL}, nil
}
