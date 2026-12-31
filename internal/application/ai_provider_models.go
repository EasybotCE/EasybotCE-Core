package application

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	aiProviderModelsTimeout  = 15 * time.Second
	aiProviderModelsMaxBytes = 4 << 20
	aiProviderModelsMaxCount = 2000
	aiProviderModelsMaxRunes = 120
)

// AIProviderRequestError 表示访问外部模型服务失败；API 层将其映射为 502。
type AIProviderRequestError struct{ Message string }

func (e *AIProviderRequestError) Error() string { return e.Message }

var aiProviderModelsClient = &http.Client{
	Timeout: aiProviderModelsTimeout,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return errors.New("too many redirects")
		}
		if len(via) > 0 && req.URL.Host != via[0].URL.Host {
			return errors.New("cross-host redirect rejected")
		}
		if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
			return errors.New("invalid redirect scheme")
		}
		return nil
	},
}

// ListAIProviderModels 使用已保存的供应商地址与密钥请求其 /models 接口，返回去重排序后的模型名称。
// 密钥只在 Core 后端出站请求中使用，不会出现在响应或错误信息中。
func (s *Records) ListAIProviderModels(ctx context.Context, providerID string) ([]string, error) {
	providerID = strings.TrimSpace(providerID)
	if providerID == "" {
		return nil, &ValidationError{Message: "请选择所属供应商"}
	}
	record, err := s.repository.Get(ctx, aiProviderKind, providerID)
	if err != nil {
		return nil, err
	}
	var cfg aiProviderConfig
	if json.Unmarshal([]byte(record.Detail), &cfg) != nil {
		return nil, &ValidationError{Message: "供应商配置格式无效"}
	}
	baseURL, ok := parseAIProviderBaseURL(cfg.BaseURL)
	if !ok {
		return nil, &ValidationError{Message: "API 地址格式无效"}
	}
	endpoint := *baseURL
	endpoint.Path = strings.TrimRight(endpoint.Path, "/") + "/models"
	endpoint.RawPath = ""

	requestCtx, cancel := context.WithTimeout(ctx, aiProviderModelsTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(requestCtx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, &AIProviderRequestError{Message: "API 地址格式无效"}
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "EasybotCE")
	if cfg.APIKey != "" {
		request.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	}

	response, err := aiProviderModelsClient.Do(request)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, &AIProviderRequestError{Message: "获取模型超时，请检查网络或 API 地址"}
		}
		return nil, &AIProviderRequestError{Message: "无法连接供应商 API，请检查网络或 API 地址"}
	}
	defer response.Body.Close()

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		detail := readAIProviderError(response.Body)
		message := "获取模型失败：供应商返回 HTTP " + strconv.Itoa(response.StatusCode)
		if detail != "" {
			message += "（" + detail + "）"
		}
		return nil, &AIProviderRequestError{Message: message}
	}

	body, err := io.ReadAll(io.LimitReader(response.Body, aiProviderModelsMaxBytes+1))
	if err != nil {
		return nil, &AIProviderRequestError{Message: "读取供应商返回的模型列表失败"}
	}
	if len(body) > aiProviderModelsMaxBytes {
		return nil, &AIProviderRequestError{Message: "供应商返回的模型列表过大"}
	}
	var payload struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &payload) != nil {
		return nil, &AIProviderRequestError{Message: "供应商返回的模型列表格式无效"}
	}

	seen := make(map[string]bool, len(payload.Data))
	models := make([]string, 0, len(payload.Data))
	for _, item := range payload.Data {
		modelID := strings.TrimSpace(item.ID)
		if modelID == "" || seen[modelID] || utf8.RuneCountInString(modelID) > aiProviderModelsMaxRunes {
			continue
		}
		if strings.IndexFunc(modelID, unicode.IsControl) >= 0 {
			continue
		}
		seen[modelID] = true
		models = append(models, modelID)
		if len(models) >= aiProviderModelsMaxCount {
			break
		}
	}
	sort.Strings(models)
	return models, nil
}

// readAIProviderError 仅从标准 JSON 错误响应中提取简短提示，限制长度并忽略其他内容。
func readAIProviderError(body io.Reader) string {
	data, err := io.ReadAll(io.LimitReader(body, 64<<10))
	if err != nil || len(data) == 0 {
		return ""
	}
	var payload struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
	}
	if json.Unmarshal(data, &payload) != nil {
		return ""
	}
	message := strings.TrimSpace(payload.Message)
	if len(payload.Error) > 0 {
		var nested struct {
			Message string `json:"message"`
		}
		var text string
		if json.Unmarshal(payload.Error, &nested) == nil && strings.TrimSpace(nested.Message) != "" {
			message = nested.Message
		} else if json.Unmarshal(payload.Error, &text) == nil && strings.TrimSpace(text) != "" {
			message = text
		}
	}
	message = strings.Join(strings.Fields(message), " ")
	message = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, message)
	runes := []rune(message)
	if len(runes) > 200 {
		message = string(runes[:200]) + "…"
	}
	return message
}
