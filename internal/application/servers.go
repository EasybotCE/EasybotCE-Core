package application

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"sort"
	"strings"
	"time"

	"easybot/internal/bridge"
)

var (
	ErrBridgeRuntimeUnavailable = errors.New("Minecraft bridge runtime is unavailable.")
	ErrServerTokenGeneration    = errors.New("could not generate a server token")
)

// BridgeRuntime 是服务器用例需要的连接管理与发送端口。
type BridgeRuntime interface {
	Statuses() (map[string]bridge.Status, error)
	Status(string) (bridge.Status, error)
	SendToChat(string, string) error
	// RunCommand 以空玩家名在服务器控制台执行指令，返回插件的回调负载。
	RunCommand(ctx context.Context, serverID, playerName, command string) ([]byte, error)
	DisconnectServer(string)
}

type Servers struct {
	repository RecordRepository
	runtime    BridgeRuntime
	logger     *slog.Logger
}

func NewServers(repository RecordRepository, runtime BridgeRuntime, logger *slog.Logger) *Servers {
	return &Servers{repository: repository, runtime: runtime, logger: logger}
}
func (s *Servers) Available() bool { return s.runtime != nil }

func (s *Servers) Statuses() ([]bridge.Status, error) {
	if !s.Available() {
		return nil, ErrBridgeRuntimeUnavailable
	}
	statuses, err := s.runtime.Statuses()
	if err != nil {
		return nil, err
	}
	items := make([]bridge.Status, 0, len(statuses))
	for _, status := range statuses {
		items = append(items, status)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ServerName < items[j].ServerName })
	return items, nil
}
func (s *Servers) Status(id string) (bridge.Status, error) {
	if !s.Available() {
		return bridge.Status{}, ErrBridgeRuntimeUnavailable
	}
	return s.runtime.Status(id)
}
func (s *Servers) Send(id, text string) error {
	if !s.Available() {
		return ErrBridgeRuntimeUnavailable
	}
	text = strings.TrimSpace(text)
	if text == "" || len(text) > 2000 {
		return &ValidationError{Message: "text must be 1-2000 bytes"}
	}
	return s.runtime.SendToChat(id, text)
}

type ServerToken struct {
	ServerID string `json:"serverId"`
	Token    string `json:"token"`
}

// ConsoleCommandResult 是一次服务器控制台指令的执行结果。
// Output 是插件回调的可读文本；插件未返回可识别内容时保留原始负载。
type ConsoleCommandResult struct {
	ServerID string `json:"serverId"`
	Command  string `json:"command"`
	Output   string `json:"output"`
}

const (
	maxConsoleCommandBytes = 1000
	maxConsoleOutputBytes  = 8000
	consoleCommandTimeout  = 10 * time.Second
)

// Console 以控制台身份在当前服务器执行一条指令，指令不经过宿主 shell。
func (s *Servers) Console(ctx context.Context, id, command string) (ConsoleCommandResult, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return ConsoleCommandResult{}, &ValidationError{Message: "指令不能为空"}
	}
	if len(command) > maxConsoleCommandBytes {
		return ConsoleCommandResult{}, &ValidationError{Message: "指令不能超过 1000 字节"}
	}
	if strings.ContainsAny(command, "\r\n") {
		return ConsoleCommandResult{}, &ValidationError{Message: "一次只能执行一条指令"}
	}
	record, err := s.repository.Get(ctx, "servers", id)
	if err != nil {
		return ConsoleCommandResult{}, err
	}
	if !record.Enabled {
		return ConsoleCommandResult{}, &ValidationError{Message: "服务器已停用，无法执行控制台指令"}
	}
	if !s.Available() {
		return ConsoleCommandResult{}, ErrBridgeRuntimeUnavailable
	}
	runCtx, cancel := context.WithTimeout(ctx, consoleCommandTimeout)
	defer cancel()
	output, err := s.runtime.RunCommand(runCtx, id, "", command)
	if err != nil {
		return ConsoleCommandResult{}, err
	}
	if s.logger != nil {
		// 只记录指令与结果状态；输出正文可能包含玩家数据，默认不写入日志。
		s.logger.Info("Minecraft console command executed", "server", record.Name, "server_id", record.ID, "command", command)
	}
	return ConsoleCommandResult{ServerID: record.ID, Command: command, Output: readableConsoleOutput(output)}, nil
}

// readableConsoleOutput 优先取插件回调里的文本字段，取不到时保留原始负载。
func readableConsoleOutput(raw []byte) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "{}" || trimmed == "null" {
		return ""
	}
	var payload map[string]any
	if json.Unmarshal([]byte(trimmed), &payload) == nil {
		for _, key := range []string{"content", "output", "message", "result", "text"} {
			if value, ok := payload[key].(string); ok && strings.TrimSpace(value) != "" {
				return truncateConsoleOutput(value)
			}
		}
	}
	return truncateConsoleOutput(trimmed)
}

func truncateConsoleOutput(value string) string {
	value = strings.TrimSpace(value)
	if len(value) <= maxConsoleOutputBytes {
		return value
	}
	return value[:maxConsoleOutputBytes] + "…"
}

// Token 读取服务器当前令牌。历史记录缺少令牌时就地补齐并持久化，
// 保证每台服务器都有独立令牌可查看。查看动作只记录服务器名称，不记录令牌内容。
func (s *Servers) Token(ctx context.Context, id string) (ServerToken, error) {
	record, err := s.repository.Get(ctx, "servers", id)
	if err != nil {
		return ServerToken{}, err
	}
	token := serverToken(record.Detail)
	if token == "" {
		token, err = newServerToken()
		if err != nil {
			return ServerToken{}, ErrServerTokenGeneration
		}
		detail, err := setServerToken(record.Detail, token)
		if err != nil {
			return ServerToken{}, &ValidationError{Message: "stored server config is invalid JSON"}
		}
		record.Detail = detail
		if _, err := s.repository.Save(ctx, record); err != nil {
			return ServerToken{}, err
		}
	}
	if s.logger != nil {
		s.logger.Info("Minecraft server token viewed: " + record.Name)
	}
	return ServerToken{ServerID: record.ID, Token: token}, nil
}

// RedactServerToken 移除服务器详情中的令牌字段；公开 API 只通过令牌端点返回令牌。
// 按名称归一化匹配，任何大小写变体都不会被回显。
func RedactServerToken(detail string) (string, error) {
	values := make(map[string]json.RawMessage)
	if strings.TrimSpace(detail) != "" {
		if err := json.Unmarshal([]byte(detail), &values); err != nil {
			return detail, err
		}
	}
	for key := range values {
		if isServerTokenKey(key) {
			delete(values, key)
		}
	}
	if len(values) == 0 {
		return "{}", nil
	}
	encoded, err := json.Marshal(values)
	if err != nil {
		return detail, err
	}
	return string(encoded), nil
}

func (s *Servers) RotateToken(ctx context.Context, id string) (ServerToken, error) {
	record, err := s.repository.Get(ctx, "servers", id)
	if err != nil {
		return ServerToken{}, err
	}
	token, err := newServerToken()
	if err != nil {
		return ServerToken{}, ErrServerTokenGeneration
	}
	detail, err := setServerToken(record.Detail, token)
	if err != nil {
		return ServerToken{}, &ValidationError{Message: "stored server config is invalid JSON"}
	}
	record.Detail = detail
	if _, err := s.repository.Save(ctx, record); err != nil {
		return ServerToken{}, err
	}
	// 只有新令牌成功保存后才关闭旧连接，防止存储失败导致有效会话被误踢出。
	if s.runtime != nil {
		s.runtime.DisconnectServer(record.ID)
	}
	if s.logger != nil {
		s.logger.Warn("Minecraft server token rotated, active session closed: " + record.Name)
	}
	return ServerToken{ServerID: record.ID, Token: token}, nil
}

func newServerToken() (string, error) {
	value := make([]byte, 24)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return hex.EncodeToString(value), nil
}

func isServerTokenKey(key string) bool {
	return strings.EqualFold(key, "token") || strings.EqualFold(key, "serverToken")
}

func setServerToken(detail, token string) (string, error) {
	values := make(map[string]json.RawMessage)
	if strings.TrimSpace(detail) != "" {
		if err := json.Unmarshal([]byte(detail), &values); err != nil {
			return detail, err
		}
	}
	if values == nil {
		values = make(map[string]json.RawMessage)
	}
	encoded, err := json.Marshal(token)
	if err != nil {
		return detail, err
	}
	values["token"] = encoded
	result, err := json.Marshal(values)
	if err != nil {
		return detail, err
	}
	return string(result), nil
}

// serverToken 读取规范字段 token。
func serverToken(detail string) string {
	var values map[string]json.RawMessage
	if json.Unmarshal([]byte(detail), &values) != nil {
		return ""
	}
	var value string
	if json.Unmarshal(values["token"], &value) == nil {
		return value
	}
	return ""
}

func ensureServerToken(detail string) (string, error) {
	if serverToken(detail) != "" {
		return detail, nil
	}
	token, err := newServerToken()
	if err != nil {
		return detail, err
	}
	return setServerToken(detail, token)
}
