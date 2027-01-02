package application

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"easybot/internal/model"
)

// Record 共享持久化与 HTTP 数据形状；命令和身份的 ServerID 是独立归属字段。
type Record = model.Record

type RecordRepository interface {
	Get(context.Context, string, string) (Record, error)
	List(context.Context, string) ([]Record, error)
	Save(context.Context, Record) (Record, error)
	Delete(context.Context, string, string) error
}

// ValidationError 表示用例输入不满足要求，不携带 HTTP 状态。
type ValidationError struct{ Message string }

func (e *ValidationError) Error() string { return e.Message }

func (e *ValidationError) Is(target error) bool {
	other, ok := target.(*ValidationError)
	return ok && e.Message == other.Message
}

type ServerDisconnector interface {
	DisconnectServer(string)
}

type Records struct {
	repository RecordRepository
	bridges    ServerDisconnector
}

// aiConfigMu 串行化 AI 配置之间以及 AI 配置与适配器删除的引用校验和写入，
// 避免并发请求绕过群聊唯一性或模型/Skill 引用完整性检查。
var aiConfigMu sync.Mutex

func aiConfigKind(kind string) bool {
	return kind == aiProviderKind || kind == aiModelKind || kind == aiChatKind || kind == aiSkillKind
}

func NewRecords(repository RecordRepository, bridges ...ServerDisconnector) *Records {
	s := &Records{repository: repository}
	if len(bridges) > 0 {
		s.bridges = bridges[0]
	}
	return s
}

// 群组只能从平台获取；保留数据库 kind 以兼容已有数据。
func recordKindAvailable(kind string) bool {
	return kind != "routes" && kind != "groups" && model.Kinds[kind]
}

func (s *Records) List(ctx context.Context, kind string) ([]Record, error) {
	if !recordKindAvailable(kind) {
		return nil, &ValidationError{Message: "unknown record kind"}
	}
	items, err := s.repository.List(ctx, kind)
	if err != nil {
		return nil, err
	}
	if kind != "adapters" && kind != "servers" && kind != "ai-providers" {
		return items, nil
	}
	for i := range items {
		item, err := publicRecord(items[i])
		if err != nil {
			return nil, err
		}
		items[i] = item
	}
	return items, nil
}

func (s *Records) validateServerReference(ctx context.Context, item Record) error {
	if item.Kind != "commands" && item.Kind != "command-identities" {
		return nil
	}
	if item.ServerID == "" {
		return &ValidationError{Message: "命令和身份必须归属服务器"}
	}
	if _, err := s.repository.Get(ctx, "servers", item.ServerID); err != nil {
		return &ValidationError{Message: "所属服务器不存在"}
	}
	return nil
}

func (s *Records) Create(ctx context.Context, item Record) (Record, error) {
	item.ID = ""
	if aiConfigKind(item.Kind) {
		aiConfigMu.Lock()
		defer aiConfigMu.Unlock()
	}
	if err := s.validateServerReference(ctx, item); err != nil {
		return Record{}, err
	}
	if err := ValidateCommandRecord(item); err != nil {
		return Record{}, err
	}
	if err := s.validateCommandIdentity(ctx, item); err != nil {
		return Record{}, err
	}
	if !recordKindAvailable(item.Kind) {
		return Record{}, unavailableRecordKind()
	}
	if item.Kind == "ai-providers" {
		normalized, err := applyAIProvider(item, "")
		if err != nil {
			return Record{}, err
		}
		item = normalized
	}
	if item.Kind == aiModelKind {
		normalized, err := s.applyAIModel(ctx, item, nil)
		if err != nil {
			return Record{}, err
		}
		item = normalized
	}
	if item.Kind == aiChatKind {
		normalized, err := s.applyAIChat(ctx, item, nil)
		if err != nil {
			return Record{}, err
		}
		item = normalized
	}
	if item.Kind == aiSkillKind {
		normalized, err := s.applyAISkill(item)
		if err != nil {
			return Record{}, err
		}
		item = normalized
	}
	if item.Kind == "servers" {
		detail, err := ensureServerToken(item.Detail)
		if err != nil {
			return Record{}, &ValidationError{Message: "server config must be valid JSON"}
		}
		item.Detail = detail
	}
	item, err := s.repository.Save(ctx, item)
	if err != nil {
		if errors.Is(err, model.ErrDuplicateAIChat) {
			return Record{}, &ValidationError{Message: "该群聊已存在 AI 对话配置"}
		}
		return Record{}, err
	}
	return publicRecord(item)
}

func (s *Records) Update(ctx context.Context, item Record) (Record, error) {
	if aiConfigKind(item.Kind) {
		aiConfigMu.Lock()
		defer aiConfigMu.Unlock()
	}
	if err := s.validateServerReference(ctx, item); err != nil {
		return Record{}, err
	}
	if item.Kind == "commands" || item.Kind == "command-identities" {
		existing, err := s.repository.Get(ctx, item.Kind, item.ID)
		if err != nil {
			return Record{}, err
		}
		if existing.ServerID != item.ServerID {
			return Record{}, &ValidationError{Message: "不能修改命令或身份的服务器归属"}
		}
	}
	if err := ValidateCommandRecord(item); err != nil {
		return Record{}, err
	}
	if err := s.validateCommandIdentity(ctx, item); err != nil {
		return Record{}, err
	}
	if !recordKindAvailable(item.Kind) {
		return Record{}, unavailableRecordKind()
	}
	if item.Kind == "ai-providers" {
		existing, err := s.repository.Get(ctx, "ai-providers", item.ID)
		if err != nil {
			return Record{}, err
		}
		normalized, err := applyAIProvider(item, existing.Detail)
		if err != nil {
			return Record{}, err
		}
		item = normalized
	}
	if item.Kind == aiModelKind {
		existing, err := s.repository.Get(ctx, aiModelKind, item.ID)
		if err != nil {
			return Record{}, err
		}
		normalized, err := s.applyAIModel(ctx, item, &existing)
		if err != nil {
			return Record{}, err
		}
		item = normalized
	}
	if item.Kind == aiChatKind {
		existing, err := s.repository.Get(ctx, aiChatKind, item.ID)
		if err != nil {
			return Record{}, err
		}
		normalized, err := s.applyAIChat(ctx, item, &existing)
		if err != nil {
			return Record{}, err
		}
		item = normalized
	}
	if item.Kind == aiSkillKind {
		normalized, err := s.applyAISkill(item)
		if err != nil {
			return Record{}, err
		}
		item = normalized
	}
	revoke := false
	if item.Kind == "servers" {
		existing, err := s.repository.Get(ctx, "servers", item.ID)
		if err != nil {
			return Record{}, err
		}
		before, after := serverLocation(existing.Detail), serverLocation(item.Detail)
		if (before.Mode == "managed" || after.Mode == "managed") && before != after {
			return Record{}, &ValidationError{Message: "通用设置不能更改托管模式或目录"}
		}
		token := serverToken(item.Detail)
		if token == "" {
			token = serverToken(existing.Detail)
		}
		var detail string
		if token == "" {
			// 历史记录缺少令牌时就地补齐，保持“每台服务器一个独立令牌”的不变量。
			detail, err = ensureServerToken(item.Detail)
		} else {
			detail, err = setServerToken(item.Detail, token)
		}
		if err != nil {
			return Record{}, &ValidationError{Message: "server config must be valid JSON"}
		}
		item.Detail = detail
		revoke = !item.Enabled || serverToken(item.Detail) != serverToken(existing.Detail)
	}
	item, err := s.repository.Save(ctx, item)
	if err != nil {
		if errors.Is(err, model.ErrDuplicateAIChat) {
			return Record{}, &ValidationError{Message: "该群聊已存在 AI 对话配置"}
		}
		return Record{}, err
	}
	if revoke && s.bridges != nil {
		s.bridges.DisconnectServer(item.ID)
	}
	return publicRecord(item)
}

func serverLocation(raw string) (location struct{ Mode, Directory string }) {
	_ = json.Unmarshal([]byte(raw), &location)
	return location
}

func (s *Records) Delete(ctx context.Context, kind, id string) error {
	if !recordKindAvailable(kind) {
		return unavailableRecordKind()
	}
	if aiConfigKind(kind) || kind == "adapters" {
		aiConfigMu.Lock()
		defer aiConfigMu.Unlock()
	}
	if kind == "servers" {
		current, err := s.repository.Get(ctx, kind, id)
		if err != nil {
			return err
		}
		if serverLocation(current.Detail).Mode == "managed" {
			return &ValidationError{Message: "请使用托管服务器删除接口并选择是否保留文件"}
		}
	}
	if err := s.rejectAIReference(ctx, kind, id); err != nil {
		return err
	}
	if err := s.repository.Delete(ctx, kind, id); err != nil {
		return err
	}
	if kind == "servers" && s.bridges != nil {
		s.bridges.DisconnectServer(id)
	}
	return nil
}

func unavailableRecordKind() error {
	return &ValidationError{Message: "群组列表由平台适配器 API 提供，不支持手动配置"}
}

// publicRecord 是 HTTP 层可见的记录形状：适配器隐去凭据，服务器隐去令牌。
// 令牌只通过 Servers.Token 返回，避免列表与详情响应长期回显可伪造接入的密钥。
func publicRecord(item Record) (Record, error) {
	switch item.Kind {
	case "adapters":
		return publicAdapterRecord(item), nil
	case "ai-providers":
		return publicAIProviderRecord(item), nil
	case "servers":
		detail, err := RedactServerToken(item.Detail)
		if err != nil {
			return item, &ValidationError{Message: "server config must be valid JSON"}
		}
		item.Detail = detail
	}
	return item, nil
}
