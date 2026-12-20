package qqbot

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseQQConfigDefaultsAndValidation(t *testing.T) {
	c, err := ParseQQConfig(json.RawMessage(`{"AppID":"app","AppSecret":"secret"}`))
	if err != nil || c.APIBase != qqAPIBase || c.TokenURL != qqTokenURL || c.Intents == 0 || c.Heartbeat != 30000 {
		t.Fatalf("unexpected QQ config: %#v, %v", c, err)
	}
	if _, err := ParseQQConfig(json.RawMessage(`{"AppID":"","AppSecret":"secret"}`)); err == nil {
		t.Fatal("expected missing app id to be rejected")
	}
	if _, err := ParseQQConfig(json.RawMessage(`{"AppID":"app","AppSecret":"secret","HeartbeatInterval":10}`)); err != nil {
		t.Fatalf("invalid low heartbeat should use safe default: %v", err)
	}
	if _, err := ParseQQConfig(json.RawMessage(`{"AppID":"app","AppSecret":"secret","Mode":"webhook"}`)); err != nil {
		t.Fatalf("legacy webhook mode should be ignored: %v", err)
	}
}

func TestQQErrorDetailsPreservePlatformReasonWithoutSecrets(t *testing.T) {
	for _, status := range []int{400, 401, 403, 429, 502} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("X-Tps-Trace-Id", "trace-123")
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"code":304023,"message":"message rejected credential-one credential-two password=hidden","access_token":"must-not-expose"}`))
			}))
			defer server.Close()
			r := NewQQRuntime("test", QQConfig{AppSecret: "credential-one"}, nil)
			r.token = "credential-two"
			err := r.request(context.Background(), http.MethodPost, server.URL, nil, nil, "")
			if err == nil {
				t.Fatal("expected rejection")
			}
			for _, want := range []string{"304023", "message rejected", "trace-123"} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("missing %q: %v", want, err)
				}
			}
			for _, secret := range []string{"credential-one", "credential-two", "hidden", "must-not-expose"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("secret exposed: %v", err)
				}
			}
		})
	}
}

func TestQQErrorDetailsIgnoreHTMLAndBoundText(t *testing.T) {
	r := NewQQRuntime("test", QQConfig{}, nil)
	if got := r.responseErrorDetail([]byte("<html>internal proxy diagnostics</html>"), ""); got != "" {
		t.Fatalf("unexpected raw body: %s", got)
	}
	data, _ := json.Marshal(map[string]any{"code": "bad_request", "message": strings.Repeat("错", 2000) + "\nend"})
	got := r.responseErrorDetail(data, "trace\nline")
	if len([]rune(got)) > 700 || strings.Contains(got, "\n") || !strings.Contains(got, "bad_request") {
		t.Fatalf("unbounded or invalid diagnostic: %s", got)
	}
}

func TestQQHTTPStatusClassification(t *testing.T) {
	cases := []struct {
		status    int
		code      string
		retryable bool
	}{
		{http.StatusUnauthorized, "adapter_auth_failed", false},
		{http.StatusForbidden, "adapter_permission_denied", false},
		{http.StatusTooManyRequests, "adapter_rate_limited", true},
		{http.StatusBadRequest, "adapter_api_failed", false},
		{http.StatusBadGateway, "adapter_api_failed", true},
	}
	for _, test := range cases {
		t.Run(http.StatusText(test.status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(test.status)
			}))
			defer server.Close()

			runtime := NewQQRuntime("test", QQConfig{}, nil)
			err := runtime.request(context.Background(), http.MethodGet, server.URL, nil, nil, "")
			var apiErr *APIError
			if !errors.As(err, &apiErr) {
				t.Fatalf("expected APIError, got %v", err)
			}
			if apiErr.Code != test.code || apiErr.Retryable != test.retryable {
				t.Fatalf("APIError = %#v, want code %q retryable=%t", apiErr, test.code, test.retryable)
			}
		})
	}
}
