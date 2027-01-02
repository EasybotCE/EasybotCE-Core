package api

import (
	"easybot/internal/application"
	"io"
	"net/http"
	"strconv"
	"strings"
)

func (s *server) adapterTypes(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.adapterService.Types())
}

func (s *server) adapters(w http.ResponseWriter, r *http.Request) {
	items, err := s.adapterService.List(r.Context())
	if err != nil {
		http.Error(w, "database query failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *server) createAdapter(w http.ResponseWriter, r *http.Request) {
	var body struct {
		AdapterType string `json:"adapterType"`
		DisplayName string `json:"displayName"`
		ConfigJSON  string `json:"configJson"`
	}
	if !decode(w, r, &body) {
		return
	}
	item, err := s.adapterService.Create(r.Context(), body.AdapterType, body.DisplayName, body.ConfigJSON)
	if err != nil {
		writeAdapterConfigError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *server) updateAdapter(w http.ResponseWriter, r *http.Request) {
	var body struct {
		DisplayName string `json:"displayName"`
		ConfigJSON  string `json:"configJson"`
	}
	if !decode(w, r, &body) {
		return
	}
	item, err := s.adapterService.Update(r.Context(), r.PathValue("id"), body.DisplayName, body.ConfigJSON)
	if err != nil {
		writeAdapterConfigError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *server) adapterStart(w http.ResponseWriter, r *http.Request) {
	result, err := s.adapterService.Start(r.Context(), r.PathValue("id"))
	if err != nil {
		writeAdapterError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, result)
}

func (s *server) adapterStop(w http.ResponseWriter, r *http.Request) {
	result, err := s.adapterService.Stop(r.Context(), r.PathValue("id"))
	if err != nil {
		writeAdapterError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *server) adapterRestart(w http.ResponseWriter, r *http.Request) {
	result, err := s.adapterService.Restart(r.Context(), r.PathValue("id"))
	if err != nil {
		writeAdapterError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, result)
}

func (s *server) adapterTest(w http.ResponseWriter, r *http.Request) {
	result, err := s.adapterService.Test(r.Context(), r.PathValue("id"))
	if err != nil {
		writeAdapterError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *server) adapterStatus(w http.ResponseWriter, r *http.Request) {
	result, err := s.adapterService.Status(r.PathValue("id"))
	if err != nil {
		writeAdapterError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *server) adapterCapabilities(w http.ResponseWriter, r *http.Request) {
	result, err := s.adapterService.Capabilities(r.Context(), r.PathValue("id"))
	if err != nil {
		writeAdapterError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *server) adapterGroups(w http.ResponseWriter, r *http.Request) {
	result, err := s.adapterService.Groups(r.Context(), r.PathValue("id"))
	if err != nil {
		writeAdapterError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *server) adapterSend(w http.ResponseWriter, r *http.Request) {
	if !s.adapterService.Available() {
		writeAdapterError(w, application.ErrAdapterRuntimeUnavailable)
		return
	}
	var body struct {
		MessageType string `json:"messageType"`
		PeerID      string `json:"peerId"`
		Message     string `json:"message"`
		MessageID   string `json:"messageId"`
	}
	if !decode(w, r, &body) {
		return
	}
	messageID, err := s.adapterService.SendReply(r.Context(), r.PathValue("id"), body.MessageType, body.PeerID, body.Message, body.MessageID)
	if err != nil {
		writeAdapterError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"messageId": messageID})
}

func (s *server) extendedAdapter(w http.ResponseWriter) bool {
	if s.adapterManager == nil {
		writeAdapterError(w, application.ErrAdapterRuntimeUnavailable)
		return false
	}
	return true
}

func validAdapterPeerType(value string) bool {
	return value == "group" || value == "private" || value == "channel"
}

// adapterRecall 撤回消息：OneBot 11 通过 delete_msg，QQ 官方 Bot 按会话类型
// 调用 v2 撤回接口。
func (s *server) adapterRecall(w http.ResponseWriter, r *http.Request) {
	if !s.extendedAdapter(w) {
		return
	}
	var body struct {
		PeerType  string `json:"peerType"`
		PeerID    string `json:"peerId"`
		MessageID string `json:"messageId"`
	}
	if !decode(w, r, &body) {
		return
	}
	if !validAdapterPeerType(body.PeerType) || body.PeerID == "" || body.MessageID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "peerType must be group/private/channel and peerId/messageId are required"})
		return
	}
	if err := s.adapterManager.Recall(r.Context(), r.PathValue("id"), body.PeerType, body.PeerID, body.MessageID); err != nil {
		writeAdapterError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// adapterInfo 查询群、频道服务器或子频道信息。
func (s *server) adapterInfo(w http.ResponseWriter, r *http.Request) {
	if !s.extendedAdapter(w) {
		return
	}
	targetType, targetID := r.URL.Query().Get("targetType"), r.URL.Query().Get("targetId")
	if targetType != "group" && targetType != "guild" && targetType != "channel" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "targetType must be group, guild or channel"})
		return
	}
	if targetID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "targetId is required"})
		return
	}
	info, err := s.adapterManager.Info(r.Context(), r.PathValue("id"), targetType, targetID)
	if err != nil {
		writeAdapterError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

// adapterFriends 返回 OneBot 11 好友列表。
func (s *server) adapterFriends(w http.ResponseWriter, r *http.Request) {
	if !s.extendedAdapter(w) {
		return
	}
	friends, err := s.adapterManager.Friends(r.Context(), r.PathValue("id"))
	if err != nil {
		writeAdapterError(w, err)
		return
	}
	if friends == nil {
		friends = []map[string]any{}
	}
	writeJSON(w, http.StatusOK, friends)
}

// adapterOneBotAction 执行白名单内的 OneBot 11 动作。
func (s *server) adapterOneBotAction(w http.ResponseWriter, r *http.Request) {
	if !s.extendedAdapter(w) {
		return
	}
	var body struct {
		Action string         `json:"action"`
		Params map[string]any `json:"params"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Action == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "action is required"})
		return
	}
	packet, err := s.adapterManager.Action(r.Context(), r.PathValue("id"), body.Action, body.Params)
	if err != nil {
		writeAdapterError(w, err)
		return
	}
	if packet == nil {
		packet = map[string]any{}
	}
	writeJSON(w, http.StatusOK, packet)
}

// adapterGroupBan 设置 OneBot 11 群禁言，duration 为秒（0 解除，最大 2592000）。
func (s *server) adapterGroupBan(w http.ResponseWriter, r *http.Request) {
	if !s.extendedAdapter(w) {
		return
	}
	var body struct {
		GroupID  string `json:"groupId"`
		UserID   string `json:"userId"`
		Duration int    `json:"duration"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.GroupID == "" || body.UserID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "groupId and userId are required"})
		return
	}
	if err := s.adapterManager.SetGroupBan(r.Context(), r.PathValue("id"), body.GroupID, body.UserID, body.Duration); err != nil {
		writeAdapterError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// adapterGroupKick 移除 OneBot 11 群成员。
// adapterSendMarkdown 发送 QQ 官方 Bot Markdown 消息（群聊/单聊/频道）。
func (s *server) adapterSendMarkdown(w http.ResponseWriter, r *http.Request) {
	if !s.extendedAdapter(w) {
		return
	}
	var body struct {
		PeerType  string `json:"peerType"`
		PeerID    string `json:"peerId"`
		Content   string `json:"content"`
		MessageID string `json:"messageId"`
	}
	if !decode(w, r, &body) {
		return
	}
	if !validAdapterPeerType(body.PeerType) || body.PeerID == "" || body.Content == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "peerType, peerId and content are required"})
		return
	}
	messageID, err := s.adapterManager.SendMarkdown(r.Context(), r.PathValue("id"), body.PeerType, body.PeerID, body.Content, body.MessageID)
	if err != nil {
		writeAdapterError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"messageId": messageID})
}

// adapterSendMedia 使用已上传的 file_info 发送 QQ 官方 Bot 富媒体消息。
func (s *server) adapterSendMedia(w http.ResponseWriter, r *http.Request) {
	if !s.extendedAdapter(w) {
		return
	}
	var body struct {
		PeerType  string `json:"peerType"`
		PeerID    string `json:"peerId"`
		FileInfo  string `json:"fileInfo"`
		MessageID string `json:"messageId"`
	}
	if !decode(w, r, &body) {
		return
	}
	if (body.PeerType != "group" && body.PeerType != "private") || body.PeerID == "" || body.FileInfo == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "group/private peerType, peerId and fileInfo are required"})
		return
	}
	messageID, err := s.adapterManager.SendMedia(r.Context(), r.PathValue("id"), body.PeerType, body.PeerID, body.FileInfo, body.MessageID)
	if err != nil {
		writeAdapterError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"messageId": messageID})
}

// adapterSendCard 发送 QQ 官方 Bot 图文卡片消息（仅群聊/单聊）。
func (s *server) adapterSendCard(w http.ResponseWriter, r *http.Request) {
	if !s.extendedAdapter(w) {
		return
	}
	var body struct {
		PeerType  string         `json:"peerType"`
		PeerID    string         `json:"peerId"`
		Card      map[string]any `json:"card"`
		MessageID string         `json:"messageId"`
	}
	if !decode(w, r, &body) {
		return
	}
	if (body.PeerType != "group" && body.PeerType != "private") || body.PeerID == "" || len(body.Card) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "group/private peerType, peerId and card are required"})
		return
	}
	messageID, err := s.adapterManager.SendCard(r.Context(), r.PathValue("id"), body.PeerType, body.PeerID, body.Card, body.MessageID)
	if err != nil {
		writeAdapterError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"messageId": messageID})
}

// adapterUploadMedia 通过公网 URL 上传 QQ 官方 Bot 媒体文件并返回 file_info。
func (s *server) adapterUploadMedia(w http.ResponseWriter, r *http.Request) {
	if !s.extendedAdapter(w) {
		return
	}
	var body struct {
		PeerType string `json:"peerType"`
		PeerID   string `json:"peerId"`
		FileType int    `json:"fileType"`
		URL      string `json:"url"`
	}
	if !decode(w, r, &body) {
		return
	}
	if (body.PeerType != "group" && body.PeerType != "private") || body.PeerID == "" || body.URL == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "group/private peerType, peerId and url are required"})
		return
	}
	result, err := s.adapterManager.UploadMedia(r.Context(), r.PathValue("id"), body.PeerType, body.PeerID, body.FileType, body.URL)
	if err != nil {
		writeAdapterError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// adapterQQAction 执行白名单内的 QQ 官方 Bot 高级管理动作（QQ 群管理、入群
// 审批、禁言/黑名单、Markdown 素材、频道成员/权限、私信、Embed/Ark 与媒体上传等）。
func (s *server) adapterQQAction(w http.ResponseWriter, r *http.Request) {
	if !s.extendedAdapter(w) {
		return
	}
	var body struct {
		Action string         `json:"action"`
		Params map[string]any `json:"params"`
	}
	if !decode(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.Action) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "action is required"})
		return
	}
	result, err := s.adapterManager.QQAction(r.Context(), r.PathValue("id"), body.Action, body.Params)
	if err != nil {
		writeAdapterError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": result})
}

// adapterMediaFile 通过 multipart/form-data 上传本地媒体文件：mode=chunked 走官方
// 分片流程（默认，≤200 MiB），mode=binary 走二进制直传（≤5 MiB）。字段：
// peerType、peerId、fileType、fileName、mode、file。
func (s *server) adapterMediaFile(w http.ResponseWriter, r *http.Request) {
	if !s.extendedAdapter(w) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, (200<<20)+(2<<20))
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "media file must be multipart/form-data within 200 MiB"})
		return
	}
	peerType, peerID := r.FormValue("peerType"), r.FormValue("peerId")
	fileType, convErr := strconv.Atoi(strings.TrimSpace(r.FormValue("fileType")))
	if convErr != nil || (peerType != "group" && peerType != "private") || peerID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "group/private peerType, peerId and numeric fileType are required"})
		return
	}
	f, header, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "file field is required"})
		return
	}
	defer f.Close()
	fileName := strings.TrimSpace(r.FormValue("fileName"))
	if fileName == "" {
		fileName = header.Filename
	}
	data, err := io.ReadAll(io.LimitReader(f, (200<<20)+1))
	if err != nil || len(data) == 0 || len(data) > 200<<20 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "media file must be between 1 byte and 200 MiB"})
		return
	}
	mode := strings.ToLower(strings.TrimSpace(r.FormValue("mode")))
	var result map[string]any
	if mode == "binary" {
		result, err = s.adapterManager.UploadMediaBinaryData(r.Context(), r.PathValue("id"), peerType, peerID, fileType, fileName, data)
	} else {
		result, err = s.adapterManager.UploadMediaChunkedData(r.Context(), r.PathValue("id"), peerType, peerID, fileType, fileName, data)
	}
	if err != nil {
		writeAdapterError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// adapterMarkdownImage 通过 multipart/form-data 上传 QQ 官方 Bot Markdown 素材
// 图片（png/jpeg/gif/webp，≤10 MiB），返回 qqbot-media:// 引用供 Markdown 使用。
func (s *server) adapterMarkdownImage(w http.ResponseWriter, r *http.Request) {
	if !s.extendedAdapter(w) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, (10<<20)+(1<<20))
	if err := r.ParseMultipartForm(10 << 20); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "Markdown image must be multipart/form-data within 10 MiB"})
		return
	}
	f, header, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "file field is required"})
		return
	}
	defer f.Close()
	fileName := strings.TrimSpace(r.FormValue("fileName"))
	if fileName == "" {
		fileName = header.Filename
	}
	data, err := io.ReadAll(io.LimitReader(f, (10<<20)+1))
	if err != nil || len(data) == 0 || len(data) > 10<<20 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "Markdown image must be between 1 byte and 10 MiB"})
		return
	}
	result, err := s.adapterManager.UploadMarkdownImageData(r.Context(), r.PathValue("id"), fileName, data)
	if err != nil {
		writeAdapterError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *server) adapterGroupKick(w http.ResponseWriter, r *http.Request) {
	if !s.extendedAdapter(w) {
		return
	}
	var body struct {
		GroupID          string `json:"groupId"`
		UserID           string `json:"userId"`
		RejectAddRequest bool   `json:"rejectAddRequest"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.GroupID == "" || body.UserID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "groupId and userId are required"})
		return
	}
	if err := s.adapterManager.SetGroupKick(r.Context(), r.PathValue("id"), body.GroupID, body.UserID, body.RejectAddRequest); err != nil {
		writeAdapterError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
