package qqbot

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type mediaCacheEntry struct {
	FileInfo string
	Expires  time.Time
}

func (r *QQRuntime) ensureConnected(ctx context.Context) error {
	if r.Status().State != StateConnected {
		return &APIError{Code: "adapter_offline", Message: "QQ Gateway 未连接", Retryable: true}
	}
	_, err := r.accessToken(ctx)
	return err
}

func intFromAny(value any) int {
	switch typed := value.(type) {
	case int:
		return typed
	case int64:
		return int(typed)
	case float64:
		return int(typed)
	case json.Number:
		n, _ := typed.Int64()
		return int(n)
	}
	return 0
}

func jsonSize(raw json.RawMessage) int {
	text := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	n, _ := strconv.Atoi(text)
	return n
}

func mediaKey(kind, peer string, fileType int, fileURL string) string {
	return kind + "\x00" + peer + "\x00" + strconv.Itoa(fileType) + "\x00" + fileURL
}

func (r *QQRuntime) cachedMedia(key string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.mediaCache[key]
	if !ok {
		return "", false
	}
	if !entry.Expires.IsZero() && time.Now().After(entry.Expires) {
		delete(r.mediaCache, key)
		return "", false
	}
	return entry.FileInfo, true
}

func (r *QQRuntime) rememberMedia(key, fileInfo string, ttl int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.mediaCache == nil {
		r.mediaCache = map[string]mediaCacheEntry{}
	}
	now := time.Now()
	for k, entry := range r.mediaCache {
		if !entry.Expires.IsZero() && now.After(entry.Expires) {
			delete(r.mediaCache, k)
		}
	}
	if len(r.mediaCache) >= 256 {
		var oldestKey string
		var oldest time.Time
		for k, entry := range r.mediaCache {
			if oldestKey == "" || entry.Expires.Before(oldest) {
				oldestKey, oldest = k, entry.Expires
			}
		}
		if oldestKey != "" {
			delete(r.mediaCache, oldestKey)
		}
	}
	expires := time.Time{}
	if ttl > 0 {
		lead := ttl / 2
		if lead > 30 {
			lead = 30
		}
		expires = now.Add(time.Duration(ttl-lead) * time.Second)
	}
	r.mediaCache[key] = mediaCacheEntry{FileInfo: fileInfo, Expires: expires}
}

// SendMediaURL 按 URL 上传并发送富媒体消息；在 file_info 的 TTL 过期前复用缓存，
// 过期后自动重新上传。ttl=0 表示平台不设过期时间，缓存长期有效。
func (r *QQRuntime) SendMediaURL(ctx context.Context, kind, peer string, fileType int, fileURL, reference string) (string, error) {
	if kind != "group" && kind != "private" {
		return "", &APIError{Code: "adapter_invalid_target", Message: "富媒体消息仅支持 group 或 private"}
	}
	if fileType < 1 || fileType > 4 {
		return "", &APIError{Code: "adapter_invalid_target", Message: "file_type 必须为 1-4（1=图片，2=视频，3=语音，4=文件）"}
	}
	fileURL = strings.TrimSpace(fileURL)
	parsed, err := url.ParseRequestURI(fileURL)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || len(fileURL) > 2048 {
		return "", &APIError{Code: "adapter_invalid_target", Message: "媒体 URL 必须是 http 或 https 地址且不超过 2048 字节"}
	}
	key := mediaKey(kind, peer, fileType, fileURL)
	if fileInfo, ok := r.cachedMedia(key); ok {
		return r.SendMedia(ctx, kind, peer, fileInfo, reference)
	}
	uploaded, err := r.UploadMedia(ctx, kind, peer, fileType, fileURL)
	if err != nil {
		return "", err
	}
	fileInfo, _ := uploaded["fileInfo"].(string)
	if fileInfo == "" {
		return "", &APIError{Code: "adapter_protocol_error", Message: "QQ 媒体上传未返回 file_info"}
	}
	r.rememberMedia(key, fileInfo, intFromAny(uploaded["ttl"]))
	return r.SendMedia(ctx, kind, peer, fileInfo, reference)
}

func mediaBasePath(apiBase, kind, peer string) (string, error) {
	switch kind {
	case "group":
		return apiBase + "/v2/groups/" + url.PathEscape(peer), nil
	case "private":
		return apiBase + "/v2/users/" + url.PathEscape(peer), nil
	default:
		return "", &APIError{Code: "adapter_invalid_target", Message: "媒体上传仅支持 group 或 private"}
	}
}

func validateMediaFile(fileType int, fileName string) error {
	if fileType < 1 || fileType > 4 {
		return &APIError{Code: "adapter_invalid_target", Message: "file_type 必须为 1-4（1=图片，2=视频，3=语音，4=文件）"}
	}
	fileName = strings.TrimSpace(fileName)
	if fileName == "" || filepath.Base(fileName) != fileName || len(fileName) > 200 {
		return &APIError{Code: "adapter_invalid_target", Message: "文件名无效或超过 200 字节"}
	}
	return nil
}

// UploadMediaBinary 通过 multipart/form-data 直传 ≤5 MiB 的文件内容（文档
// 「直接上传二进制数据」）。大于 5 MiB 时应使用分片上传。
func (r *QQRuntime) UploadMediaBinary(ctx context.Context, kind, peer string, fileType int, fileName string, data []byte) (map[string]any, error) {
	base, err := mediaBasePath(r.config.APIBase, kind, peer)
	if err != nil {
		return nil, err
	}
	if err := validateMediaFile(fileType, fileName); err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, &APIError{Code: "adapter_invalid_target", Message: "上传内容不能为空"}
	}
	if len(data) > 5<<20 {
		return nil, &APIError{Code: "adapter_invalid_target", Message: "二进制直传不能超过 5 MiB，请使用分片上传"}
	}
	if err := r.ensureConnected(ctx); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	_ = writer.WriteField("file_type", strconv.Itoa(fileType))
	_ = writer.WriteField("file_name", fileName)
	_ = writer.WriteField("srv_send_msg", "false")
	part, err := writer.CreateFormFile("file_data", fileName)
	if err != nil {
		return nil, err
	}
	if _, err = part.Write(data); err != nil {
		return nil, err
	}
	if err = writer.Close(); err != nil {
		return nil, err
	}
	var out struct {
		FileUUID string `json:"file_uuid"`
		FileInfo string `json:"file_info"`
		TTL      int    `json:"ttl"`
	}
	if err := r.requestRaw(ctx, http.MethodPost, base+"/files", buf.Bytes(), writer.FormDataContentType(), &out, ""); err != nil {
		return nil, err
	}
	if strings.TrimSpace(out.FileInfo) == "" {
		return nil, &APIError{Code: "adapter_protocol_error", Message: "QQ 媒体上传未返回 file_info"}
	}
	return map[string]any{"fileUuid": out.FileUUID, "fileInfo": out.FileInfo, "ttl": out.TTL}, nil
}

func mediaHashes(data []byte) (string, string, string) {
	md5Sum := md5.Sum(data)
	sha1Sum := sha1.Sum(data)
	head := data
	if len(head) > 10002432 {
		head = head[:10002432]
	}
	md5Head := md5.Sum(head)
	return hex.EncodeToString(md5Sum[:]), hex.EncodeToString(sha1Sum[:]), hex.EncodeToString(md5Head[:])
}

// UploadMediaChunked 按官方分片流程上传：upload_prepare 获取预签名分片 URL，
// 逐片 PUT 并 upload_part_finish，最后调用 files 接口携带 upload_id 合并得到
// file_info。单文件上限 200 MiB。
func (r *QQRuntime) UploadMediaChunked(ctx context.Context, kind, peer string, fileType int, fileName string, data []byte) (map[string]any, error) {
	base, err := mediaBasePath(r.config.APIBase, kind, peer)
	if err != nil {
		return nil, err
	}
	if err := validateMediaFile(fileType, fileName); err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data) > 200<<20 {
		return nil, &APIError{Code: "adapter_invalid_target", Message: "分片上传内容必须为 1 字节至 200 MiB"}
	}
	if err := r.ensureConnected(ctx); err != nil {
		return nil, err
	}
	md5Hex, sha1Hex, md5Head := mediaHashes(data)
	var prepared struct {
		UploadID  string          `json:"upload_id"`
		BlockSize json.RawMessage `json:"block_size"`
		Parts     []struct {
			Index        int             `json:"index"`
			PresignedURL string          `json:"presigned_url"`
			BlockSize    json.RawMessage `json:"block_size"`
		} `json:"parts"`
	}
	prepareBody := map[string]any{
		"file_type": fileType,
		"file_size": strconv.Itoa(len(data)),
		"file_name": fileName,
		"md5":       md5Hex,
		"sha1":      sha1Hex,
		"md5_10m":   md5Head,
	}
	if err := r.request(ctx, http.MethodPost, base+"/upload_prepare", prepareBody, &prepared, ""); err != nil {
		return nil, err
	}
	if prepared.UploadID == "" || len(prepared.Parts) == 0 {
		return nil, &APIError{Code: "adapter_protocol_error", Message: "QQ 分片预上传未返回 upload_id 或分片 URL"}
	}
	offset := 0
	for index, part := range prepared.Parts {
		if part.PresignedURL == "" {
			return nil, &APIError{Code: "adapter_protocol_error", Message: "QQ 分片预上传缺少预签名 URL"}
		}
		size := jsonSize(part.BlockSize)
		if size <= 0 {
			size = jsonSize(prepared.BlockSize)
		}
		if remaining := len(data) - offset; remaining <= 0 || size <= 0 || size > remaining {
			size = remaining
		}
		if size <= 0 {
			return nil, &APIError{Code: "adapter_protocol_error", Message: "QQ 分片大小无效"}
		}
		chunk := data[offset : offset+size]
		putReq, err := http.NewRequestWithContext(ctx, http.MethodPut, part.PresignedURL, bytes.NewReader(chunk))
		if err != nil {
			return nil, &APIError{Code: "adapter_invalid_target", Message: "预签名上传地址无效"}
		}
		putReq.Header.Set("Content-Type", "application/octet-stream")
		putReq.ContentLength = int64(size)
		putResp, err := http.DefaultClient.Do(putReq)
		if err != nil {
			return nil, &APIError{Code: "adapter_network_error", Message: "QQ 分片上传 HTTP PUT 失败", Retryable: true}
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(putResp.Body, 1<<20))
		putResp.Body.Close()
		if putResp.StatusCode < 200 || putResp.StatusCode >= 300 {
			return nil, &APIError{Code: "adapter_api_failed", Message: fmt.Sprintf("QQ 分片上传返回 HTTP %d", putResp.StatusCode), Retryable: putResp.StatusCode >= 500}
		}
		chunkMD5 := md5.Sum(chunk)
		finishBody := map[string]any{
			"upload_id":  prepared.UploadID,
			"part_index": part.Index,
			"block_size": strconv.Itoa(size),
			"md5":        hex.EncodeToString(chunkMD5[:]),
		}
		if err := r.request(ctx, http.MethodPost, base+"/upload_part_finish", finishBody, nil, ""); err != nil {
			return nil, err
		}
		offset += size
		if index == len(prepared.Parts)-1 && offset != len(data) {
			return nil, &APIError{Code: "adapter_protocol_error", Message: "QQ 分片上传未覆盖完整文件"}
		}
	}
	var out struct {
		FileUUID string `json:"file_uuid"`
		FileInfo string `json:"file_info"`
		TTL      int    `json:"ttl"`
	}
	mergeBody := map[string]any{"file_type": fileType, "srv_send_msg": false, "file_name": fileName, "upload_id": prepared.UploadID}
	if err := r.request(ctx, http.MethodPost, base+"/files", mergeBody, &out, ""); err != nil {
		return nil, err
	}
	if strings.TrimSpace(out.FileInfo) == "" {
		return nil, &APIError{Code: "adapter_protocol_error", Message: "QQ 分片上传合并未返回 file_info"}
	}
	return map[string]any{"fileUuid": out.FileUUID, "fileInfo": out.FileInfo, "ttl": out.TTL}, nil
}

// SendEmbed 发送频道 Embed 消息（仅频道支持）。
func (r *QQRuntime) SendEmbed(ctx context.Context, channelID string, embed map[string]any, reference string) (string, error) {
	if len(embed) == 0 {
		return "", &APIError{Code: "adapter_invalid_target", Message: "embed 不能为空"}
	}
	if strings.TrimSpace(channelID) == "" {
		return "", &APIError{Code: "adapter_invalid_target", Message: "子频道 ID 不能为空"}
	}
	return r.sendMessage(ctx, "channel", channelID, map[string]any{"embed": embed}, reference)
}

// SendArk 发送频道 Ark 消息（模板与权限由平台决定）。
func (r *QQRuntime) SendArk(ctx context.Context, channelID string, ark map[string]any, reference string) (string, error) {
	if len(ark) == 0 {
		return "", &APIError{Code: "adapter_invalid_target", Message: "ark 不能为空"}
	}
	if strings.TrimSpace(channelID) == "" {
		return "", &APIError{Code: "adapter_invalid_target", Message: "子频道 ID 不能为空"}
	}
	return r.sendMessage(ctx, "channel", channelID, map[string]any{"ark": ark}, reference)
}

// CreateDM 在机器人与同一频道成员之间创建私信会话，返回 guild_id/channel_id。
func (r *QQRuntime) CreateDM(ctx context.Context, recipientID, sourceGuildID string) (map[string]any, error) {
	if strings.TrimSpace(recipientID) == "" || strings.TrimSpace(sourceGuildID) == "" {
		return nil, &APIError{Code: "adapter_invalid_target", Message: "recipient_id 与 source_guild_id 不能为空"}
	}
	if err := r.ensureConnected(ctx); err != nil {
		return nil, err
	}
	out := map[string]any{}
	body := map[string]any{"recipient_id": recipientID, "source_guild_id": sourceGuildID}
	if err := r.request(ctx, http.MethodPost, r.config.APIBase+"/users/@me/dms", body, &out, ""); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *QQRuntime) sendDM(ctx context.Context, guildID string, body map[string]any, reference string) (string, error) {
	if strings.TrimSpace(guildID) == "" {
		return "", &APIError{Code: "adapter_invalid_target", Message: "私信会话 guild_id 不能为空"}
	}
	if err := r.ensureConnected(ctx); err != nil {
		return "", err
	}
	if reference != "" {
		body["msg_id"] = reference
	}
	var out struct {
		ID string `json:"id"`
	}
	path := r.config.APIBase + "/dms/" + url.PathEscape(guildID) + "/messages"
	if err := r.request(ctx, http.MethodPost, path, body, &out, ""); err != nil {
		return "", err
	}
	r.mu.Lock()
	r.status.Sent++
	r.mu.Unlock()
	return out.ID, nil
}

// SendDM 发送频道私信文本消息。
func (r *QQRuntime) SendDM(ctx context.Context, guildID, content, reference string) (string, error) {
	content = strings.TrimSpace(content)
	if content == "" {
		return "", &APIError{Code: "adapter_invalid_target", Message: "私信内容不能为空"}
	}
	return r.sendDM(ctx, guildID, map[string]any{"content": content}, reference)
}

// SendDMMarkdown 发送频道私信 Markdown 消息。
func (r *QQRuntime) SendDMMarkdown(ctx context.Context, guildID, content, reference string) (string, error) {
	content = strings.TrimSpace(content)
	if content == "" {
		return "", &APIError{Code: "adapter_invalid_target", Message: "私信 Markdown 内容不能为空"}
	}
	return r.sendDM(ctx, guildID, map[string]any{"markdown": map[string]any{"content": content}}, reference)
}

// DeleteDM 撤回频道私信消息。
func (r *QQRuntime) DeleteDM(ctx context.Context, guildID, messageID string, hideTip bool) error {
	if strings.TrimSpace(guildID) == "" || strings.TrimSpace(messageID) == "" {
		return &APIError{Code: "adapter_invalid_target", Message: "私信 guild_id 与 message_id 不能为空"}
	}
	if err := r.ensureConnected(ctx); err != nil {
		return err
	}
	path := r.config.APIBase + "/dms/" + url.PathEscape(guildID) + "/messages/" + url.PathEscape(messageID) + "?hidetip=" + strconv.FormatBool(hideTip)
	return r.request(ctx, http.MethodDelete, path, nil, nil, "")
}

// GuildMembers 分页拉取频道成员列表（私域机器人能力），按 user.id 去重并返回。
func (r *QQRuntime) GuildMembers(ctx context.Context, guildID string, limit int) ([]map[string]any, error) {
	if strings.TrimSpace(guildID) == "" {
		return nil, &APIError{Code: "adapter_invalid_target", Message: "频道 ID 不能为空"}
	}
	if limit <= 0 || limit > 400 {
		limit = 100
	}
	if err := r.ensureConnected(ctx); err != nil {
		return nil, err
	}
	out := []map[string]any{}
	seen := map[string]bool{}
	after := "0"
	for page := 0; page < 100; page++ {
		path := r.config.APIBase + "/guilds/" + url.PathEscape(guildID) + "/members?limit=" + strconv.Itoa(limit) + "&after=" + url.QueryEscape(after)
		var items []map[string]any
		if err := r.request(ctx, http.MethodGet, path, nil, &items, ""); err != nil {
			return nil, err
		}
		if len(items) == 0 {
			break
		}
		last := ""
		for _, item := range items {
			user, _ := item["user"].(map[string]any)
			if user == nil {
				continue
			}
			id, _ := user["id"].(string)
			if id == "" {
				continue
			}
			last = id
			if !seen[id] {
				seen[id] = true
				out = append(out, item)
			}
		}
		if len(items) < limit || last == "" || last == after {
			break
		}
		after = last
		if page == 99 {
			return nil, &APIError{Code: "adapter_directory_limit", Message: "频道成员列表超过本次发现上限"}
		}
	}
	return out, nil
}

// GuildMember 获取频道成员详情。
func (r *QQRuntime) GuildMember(ctx context.Context, guildID, userID string) (map[string]any, error) {
	if strings.TrimSpace(guildID) == "" || strings.TrimSpace(userID) == "" {
		return nil, &APIError{Code: "adapter_invalid_target", Message: "频道 ID 与用户 ID 不能为空"}
	}
	if err := r.ensureConnected(ctx); err != nil {
		return nil, err
	}
	out := map[string]any{}
	path := r.config.APIBase + "/guilds/" + url.PathEscape(guildID) + "/members/" + url.PathEscape(userID)
	if err := r.request(ctx, http.MethodGet, path, nil, &out, ""); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *QQRuntime) channelPermissionPath(channelID, targetType, targetID string) (string, error) {
	if strings.TrimSpace(channelID) == "" || strings.TrimSpace(targetID) == "" {
		return "", &APIError{Code: "adapter_invalid_target", Message: "子频道 ID 与目标 ID 不能为空"}
	}
	switch targetType {
	case "member":
		return r.config.APIBase + "/channels/" + url.PathEscape(channelID) + "/members/" + url.PathEscape(targetID) + "/permissions", nil
	case "role":
		return r.config.APIBase + "/channels/" + url.PathEscape(channelID) + "/roles/" + url.PathEscape(targetID) + "/permissions", nil
	default:
		return "", &APIError{Code: "adapter_invalid_target", Message: "targetType 必须是 member 或 role"}
	}
}

// ChannelPermissions 查询子频道中指定成员或身份组的权限位图。
func (r *QQRuntime) ChannelPermissions(ctx context.Context, channelID, targetType, targetID string) (map[string]any, error) {
	path, err := r.channelPermissionPath(channelID, targetType, targetID)
	if err != nil {
		return nil, err
	}
	if err := r.ensureConnected(ctx); err != nil {
		return nil, err
	}
	out := map[string]any{}
	if err := r.request(ctx, http.MethodGet, path, nil, &out, ""); err != nil {
		return nil, err
	}
	return out, nil
}

// SetChannelPermissions 修改子频道成员或身份组权限。add/remove 为十进制位图字符串。
func (r *QQRuntime) SetChannelPermissions(ctx context.Context, channelID, targetType, targetID, add, remove string) error {
	path, err := r.channelPermissionPath(channelID, targetType, targetID)
	if err != nil {
		return err
	}
	add, remove = strings.TrimSpace(add), strings.TrimSpace(remove)
	if add == "" {
		add = "0"
	}
	if remove == "" {
		remove = "0"
	}
	if _, err := strconv.ParseUint(add, 10, 64); err != nil {
		return &APIError{Code: "adapter_invalid_target", Message: "add 必须是十进制位图字符串"}
	}
	if _, err := strconv.ParseUint(remove, 10, 64); err != nil {
		return &APIError{Code: "adapter_invalid_target", Message: "remove 必须是十进制位图字符串"}
	}
	if err := r.ensureConnected(ctx); err != nil {
		return err
	}
	return r.request(ctx, http.MethodPut, path, map[string]any{"add": add, "remove": remove}, nil, "")
}

func (r *QQRuntime) reactionPath(channelID, messageID string, emojiType int, emojiID string) (string, error) {
	if strings.TrimSpace(channelID) == "" || strings.TrimSpace(messageID) == "" || strings.TrimSpace(emojiID) == "" {
		return "", &APIError{Code: "adapter_invalid_target", Message: "子频道 ID、消息 ID 与表情 ID 不能为空"}
	}
	if emojiType < 1 || emojiType > 3 {
		return "", &APIError{Code: "adapter_invalid_target", Message: "表情类型必须为 1-3"}
	}
	return r.config.APIBase + "/channels/" + url.PathEscape(channelID) + "/messages/" + url.PathEscape(messageID) + "/reactions/" + strconv.Itoa(emojiType) + "/" + url.PathEscape(emojiID), nil
}

// AddReaction 为频道消息添加机器人表情表态。
func (r *QQRuntime) AddReaction(ctx context.Context, channelID, messageID string, emojiType int, emojiID string) error {
	path, err := r.reactionPath(channelID, messageID, emojiType, emojiID)
	if err != nil {
		return err
	}
	if err := r.ensureConnected(ctx); err != nil {
		return err
	}
	return r.request(ctx, http.MethodPut, path, nil, nil, "")
}

// RemoveReaction 删除机器人自己对频道消息的表情表态。
func (r *QQRuntime) RemoveReaction(ctx context.Context, channelID, messageID string, emojiType int, emojiID string) error {
	path, err := r.reactionPath(channelID, messageID, emojiType, emojiID)
	if err != nil {
		return err
	}
	if err := r.ensureConnected(ctx); err != nil {
		return err
	}
	return r.request(ctx, http.MethodDelete, path, nil, nil, "")
}

// ReactionUsers 分页拉取对消息指定表情表态的用户列表。
func (r *QQRuntime) ReactionUsers(ctx context.Context, channelID, messageID string, emojiType int, emojiID, cookie string, limit int) (map[string]any, error) {
	path, err := r.reactionPath(channelID, messageID, emojiType, emojiID)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	if err := r.ensureConnected(ctx); err != nil {
		return nil, err
	}
	query := url.Values{"limit": []string{strconv.Itoa(limit)}}
	if cookie != "" {
		query.Set("cookie", cookie)
	}
	out := map[string]any{}
	if err := r.request(ctx, http.MethodGet, path+"?"+query.Encode(), nil, &out, ""); err != nil {
		return nil, err
	}
	return out, nil
}
