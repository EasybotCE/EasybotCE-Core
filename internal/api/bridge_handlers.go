package api

import (
	"context"
	"easybot/internal/application"
	"easybot/internal/bridge"
	"errors"
	"net/http"
)

func (s *server) bridgeStatuses(w http.ResponseWriter, _ *http.Request) {
	items, err := s.serverService.Statuses()
	if err != nil {
		writeBridgeStatusError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}
func (s *server) bridgeStatus(w http.ResponseWriter, r *http.Request) {
	status, err := s.serverService.Status(r.PathValue("id"))
	if err != nil {
		writeBridgeStatusError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}
func (s *server) bridgeSend(w http.ResponseWriter, r *http.Request) {
	if !s.serverService.Available() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"message": application.ErrBridgeRuntimeUnavailable.Error()})
		return
	}
	var body struct {
		Text string `json:"text"`
	}
	if !decode(w, r, &body) {
		return
	}
	if err := s.serverService.Send(r.PathValue("id"), body.Text); err != nil {
		status := http.StatusServiceUnavailable
		var validation *application.ValidationError
		if errors.As(err, &validation) {
			status = http.StatusBadRequest
		}
		writeJSON(w, status, map[string]string{"message": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"sent": true})
}
func (s *server) rotateServerToken(w http.ResponseWriter, r *http.Request) {
	result, err := s.serverService.RotateToken(r.Context(), r.PathValue("serverId"))
	if err != nil {
		if errors.Is(err, application.ErrServerTokenGeneration) {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		} else {
			writeStoreError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// serverToken 只读返回当前服务器的接入令牌。令牌按服务器独立生成，
// 用于该服务器上的插件认证；响应禁止缓存，页面只在显式操作后才展示。
func (s *server) serverToken(w http.ResponseWriter, r *http.Request) {
	result, err := s.serverService.Token(r.Context(), r.PathValue("serverId"))
	if err != nil {
		if errors.Is(err, application.ErrServerTokenGeneration) {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		} else {
			writeStoreError(w, err)
		}
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}

// serverConsole 以控制台身份在当前服务器执行一条指令。
// 指令经 Bridge 交给插件执行，不调用宿主 shell；离线或未启用时明确返回错误。
func (s *server) serverConsole(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Command string `json:"command"`
	}
	if !decode(w, r, &body) {
		return
	}
	result, err := s.serverService.Console(r.Context(), r.PathValue("serverId"), body.Command)
	if err != nil {
		writeConsoleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func writeConsoleError(w http.ResponseWriter, err error) {
	var validation *application.ValidationError
	switch {
	case errors.Is(err, application.ErrBridgeRuntimeUnavailable), errors.Is(err, bridge.ErrServerOffline):
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"message": "插件未接入，无法执行控制台指令"})
	case errors.As(err, &validation):
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "validation_error", "message": validation.Message})
	case errors.Is(err, context.DeadlineExceeded):
		writeJSON(w, http.StatusGatewayTimeout, map[string]string{"message": "插件未在超时时间内返回结果"})
	default:
		writeStoreError(w, err)
	}
}

func writeBridgeStatusError(w http.ResponseWriter, err error) {
	if errors.Is(err, application.ErrBridgeRuntimeUnavailable) {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"message": err.Error()})
	} else if errors.Is(err, bridge.ErrUnknownServer) {
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "server not found"})
	} else {
		http.Error(w, "bridge status unavailable", http.StatusInternalServerError)
	}
}

func (s *server) serverBridgeSnapshot(w http.ResponseWriter, r *http.Request) {
	snapshot, err := s.snapshotService.Read(r.Context(), r.PathValue("serverId"), application.ParseSnapshotRefresh(r.URL.Query().Get("refresh")))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, snapshot)
}
