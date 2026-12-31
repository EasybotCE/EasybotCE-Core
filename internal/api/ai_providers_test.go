package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"easybot/internal/runtime"
	"easybot/internal/store"
)

func aiProviderTestServer(t *testing.T) (*store.Store, http.Handler) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "EasybotCE.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	createTestSession(t, db)
	return db, New(db, slog.New(slog.NewTextHandler(io.Discard, nil)), runtime.NewLogs(20, nil))
}

func aiProviderRequest(t *testing.T, handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: "test-session"})
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func aiProviderStoredKey(t *testing.T, db *store.Store, id string) string {
	t.Helper()
	record, err := db.Get(context.Background(), "ai-providers", id)
	if err != nil {
		t.Fatal(err)
	}
	var detail struct {
		APIKey string `json:"apiKey"`
	}
	if err := json.Unmarshal([]byte(record.Detail), &detail); err != nil {
		t.Fatalf("stored detail invalid: %s", record.Detail)
	}
	return detail.APIKey
}

func aiRecordID(t *testing.T, response *httptest.ResponseRecorder) string {
	t.Helper()
	var item struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &item); err != nil || item.ID == "" {
		t.Fatalf("response has no record id: %s", response.Body.String())
	}
	return item.ID
}

func TestAIProviderRecordsValidateAndRedactKey(t *testing.T) {
	db, handler := aiProviderTestServer(t)
	body := `{"kind":"ai-providers","name":"供应商 A","enabled":true,"detail":` +
		`"{\"provider\":\"openai\",\"baseUrl\":\"https://api.openai.com/v1\",\"apiKey\":\"sk-secret\"}"}`
	created := aiProviderRequest(t, handler, http.MethodPost, "/api/v1/records", body)
	if created.Code != http.StatusCreated {
		t.Fatalf("create returned %d: %s", created.Code, created.Body.String())
	}
	if strings.Contains(created.Body.String(), "sk-secret") {
		t.Fatalf("create leaked API key: %s", created.Body.String())
	}
	var item struct {
		ID     string `json:"id"`
		Detail string `json:"detail"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &item); err != nil || item.ID == "" {
		t.Fatalf("create response = %s", created.Body.String())
	}
	var public struct {
		APIKey           string `json:"apiKey"`
		APIKeyConfigured bool   `json:"apiKeyConfigured"`
	}
	if err := json.Unmarshal([]byte(item.Detail), &public); err != nil || public.APIKey != "" || !public.APIKeyConfigured {
		t.Fatalf("public detail = %s", item.Detail)
	}
	if key := aiProviderStoredKey(t, db, item.ID); key != "sk-secret" {
		t.Fatalf("stored key = %q, want sk-secret", key)
	}

	list := aiProviderRequest(t, handler, http.MethodGet, "/api/v1/records?kind=ai-providers", "")
	if list.Code != http.StatusOK || strings.Contains(list.Body.String(), "sk-secret") {
		t.Fatalf("list leaked key or failed: %d %s", list.Code, list.Body.String())
	}

	// 更新时留空 apiKey 应保留旧密钥。
	updateBody := `{"kind":"ai-providers","name":"改名","enabled":true,"detail":` +
		`"{\"provider\":\"openai\",\"baseUrl\":\"https://api.openai.com/v1\",\"apiKey\":\"\"}"}`
	updated := aiProviderRequest(t, handler, http.MethodPut, "/api/v1/records/ai-providers/"+item.ID, updateBody)
	if updated.Code != http.StatusOK || strings.Contains(updated.Body.String(), "sk-secret") {
		t.Fatalf("update failed or leaked key: %d %s", updated.Code, updated.Body.String())
	}
	if key := aiProviderStoredKey(t, db, item.ID); key != "sk-secret" {
		t.Fatalf("blank apiKey cleared stored key: %q", key)
	}

	// clearApiKey 明确清除密钥。
	clearBody := strings.Replace(updateBody, `\"apiKey\":\"\"`, `\"clearApiKey\":true`, 1)
	cleared := aiProviderRequest(t, handler, http.MethodPut, "/api/v1/records/ai-providers/"+item.ID, clearBody)
	if cleared.Code != http.StatusOK {
		t.Fatalf("clear returned %d: %s", cleared.Code, cleared.Body.String())
	}
	if key := aiProviderStoredKey(t, db, item.ID); key != "" {
		t.Fatalf("clearApiKey left key %q", key)
	}

	// 自定义供应商的地址不在 /v1 基础路径时被拒绝。
	bad := strings.Replace(
		body,
		`\"provider\":\"openai\",\"baseUrl\":\"https://api.openai.com/v1\"`,
		`\"provider\":\"custom\",\"baseUrl\":\"https://api.openai.com/v1/chat/completions\"`,
		1,
	)
	rejected := aiProviderRequest(t, handler, http.MethodPost, "/api/v1/records", bad)
	if rejected.Code != http.StatusBadRequest || !strings.Contains(rejected.Body.String(), "以 /v1 结尾") {
		t.Fatalf("invalid custom baseUrl returned %d: %s", rejected.Code, rejected.Body.String())
	}

	// 预置供应商允许各自兼容端点的基础路径（如 Gemini 的 /v1beta/openai）。
	presetBody := `{"kind":"ai-providers","name":"Gemini","enabled":true,"detail":` +
		`"{\"provider\":\"gemini\",\"baseUrl\":\"https://generativelanguage.googleapis.com/v1beta/openai\"}"}`
	preset := aiProviderRequest(t, handler, http.MethodPost, "/api/v1/records", presetBody)
	if preset.Code != http.StatusCreated {
		t.Fatalf("preset provider returned %d: %s", preset.Code, preset.Body.String())
	}
}

func TestAIModelRecordsRequireProviderAndBlockDeletion(t *testing.T) {
	_, handler := aiProviderTestServer(t)
	providerBody := `{"kind":"ai-providers","name":"供应商 A","enabled":true,"detail":` +
		`"{\"provider\":\"openai\",\"baseUrl\":\"https://api.openai.com/v1\"}"}`
	provider := aiProviderRequest(t, handler, http.MethodPost, "/api/v1/records", providerBody)
	if provider.Code != http.StatusCreated {
		t.Fatalf("create provider returned %d: %s", provider.Code, provider.Body.String())
	}
	providerID := aiRecordID(t, provider)

	missingProvider := `{"kind":"ai-models","name":"模型","enabled":true,"detail":` +
		`"{\"providerId\":\"missing\",\"model\":\"gpt-4o-mini\",\"stream\":true,\"timeoutSeconds\":60,\"maxRetries\":0,\"noRetryStatusCodes\":[],\"maxTokens\":2048}"}`
	rejected := aiProviderRequest(t, handler, http.MethodPost, "/api/v1/records", missingProvider)
	if rejected.Code != http.StatusBadRequest || !strings.Contains(rejected.Body.String(), "所选供应商不存在") {
		t.Fatalf("unknown provider returned %d: %s", rejected.Code, rejected.Body.String())
	}

	modelBody := `{"kind":"ai-models","name":"运维模型","enabled":true,"detail":` +
		`"{\"providerId\":\"` + providerID + `\",\"model\":\"gpt-4o-mini\",\"systemPrompt\":\"be brief\",\"stream\":true,\"timeoutSeconds\":60,\"maxRetries\":2,\"noRetryStatusCodes\":[400,401],\"maxTokens\":4096}"}`
	model := aiProviderRequest(t, handler, http.MethodPost, "/api/v1/records", modelBody)
	if model.Code != http.StatusCreated {
		t.Fatalf("create model returned %d: %s", model.Code, model.Body.String())
	}
	modelID := aiRecordID(t, model)

	// 供应商下仍有模型时不能删除。
	blocked := aiProviderRequest(t, handler, http.MethodDelete, "/api/v1/records/ai-providers/"+providerID, "")
	if blocked.Code != http.StatusBadRequest || !strings.Contains(blocked.Body.String(), "该供应商下仍有模型") {
		t.Fatalf("provider deletion returned %d: %s", blocked.Code, blocked.Body.String())
	}

	deletedModel := aiProviderRequest(t, handler, http.MethodDelete, "/api/v1/records/ai-models/"+modelID, "")
	if deletedModel.Code != http.StatusNoContent {
		t.Fatalf("model deletion returned %d: %s", deletedModel.Code, deletedModel.Body.String())
	}
	deletedProvider := aiProviderRequest(t, handler, http.MethodDelete, "/api/v1/records/ai-providers/"+providerID, "")
	if deletedProvider.Code != http.StatusNoContent {
		t.Fatalf("provider deletion returned %d: %s", deletedProvider.Code, deletedProvider.Body.String())
	}
}

func TestAIProviderModelsFetchesRemoteListWithoutLeakingKey(t *testing.T) {
	_, handler := aiProviderTestServer(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/models" {
			t.Errorf("upstream request = %s %s, want GET /v1/models", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-secret" {
			t.Errorf("Authorization = %q, want Bearer sk-secret", got)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"data": []map[string]string{
				{"id": " gpt-4o "},
				{"id": "gpt-4o-mini"},
				{"id": "gpt-4o"},
				{"id": ""},
			},
		})
	}))
	defer upstream.Close()

	detail, err := json.Marshal(map[string]any{
		"provider": "custom",
		"baseUrl":  upstream.URL + "/v1",
		"apiKey":   "sk-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(map[string]any{
		"kind":    "ai-providers",
		"name":    "供应商 A",
		"enabled": true,
		"detail":  string(detail),
	})
	if err != nil {
		t.Fatal(err)
	}
	provider := aiProviderRequest(t, handler, http.MethodPost, "/api/v1/records", string(body))
	if provider.Code != http.StatusCreated {
		t.Fatalf("create provider returned %d: %s", provider.Code, provider.Body.String())
	}
	providerID := aiRecordID(t, provider)

	response := aiProviderRequest(t, handler, http.MethodGet, "/api/v1/ai/providers/"+providerID+"/models", "")
	if response.Code != http.StatusOK {
		t.Fatalf("list models returned %d: %s", response.Code, response.Body.String())
	}
	if strings.Contains(response.Body.String(), "sk-secret") {
		t.Fatalf("list models leaked API key: %s", response.Body.String())
	}
	var result struct {
		Models []string `json:"models"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatalf("list models response invalid: %s", response.Body.String())
	}
	if len(result.Models) != 2 || result.Models[0] != "gpt-4o" || result.Models[1] != "gpt-4o-mini" {
		t.Fatalf("models = %v, want sorted unique [gpt-4o gpt-4o-mini]", result.Models)
	}

	missing := aiProviderRequest(t, handler, http.MethodGet, "/api/v1/ai/providers/missing/models", "")
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing provider returned %d: %s", missing.Code, missing.Body.String())
	}
}

func TestAIProviderModelsReportsUpstreamFailure(t *testing.T) {
	_, handler := aiProviderTestServer(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{
			"error": map[string]string{"message": "Incorrect API key provided"},
		})
	}))
	defer upstream.Close()

	detail, err := json.Marshal(map[string]any{
		"provider": "custom",
		"baseUrl":  upstream.URL + "/v1",
		"apiKey":   "sk-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(map[string]any{
		"kind":    "ai-providers",
		"name":    "供应商 A",
		"enabled": true,
		"detail":  string(detail),
	})
	if err != nil {
		t.Fatal(err)
	}
	provider := aiProviderRequest(t, handler, http.MethodPost, "/api/v1/records", string(body))
	if provider.Code != http.StatusCreated {
		t.Fatalf("create provider returned %d: %s", provider.Code, provider.Body.String())
	}
	providerID := aiRecordID(t, provider)

	response := aiProviderRequest(t, handler, http.MethodGet, "/api/v1/ai/providers/"+providerID+"/models", "")
	if response.Code != http.StatusBadGateway {
		t.Fatalf("failed upstream returned %d: %s", response.Code, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), "HTTP 401") || !strings.Contains(response.Body.String(), "Incorrect API key provided") {
		t.Fatalf("upstream error response = %s", response.Body.String())
	}
	if strings.Contains(response.Body.String(), "sk-secret") {
		t.Fatalf("upstream error leaked API key: %s", response.Body.String())
	}
}
