package api

import (
	"easybot/internal/application"
	"errors"
	"net/http"
	"time"
)

func (s *server) bindingChallenges(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusGone, map[string]string{"message": "绑定码必须在服务器详情中创建"})
}

func (s *server) serverBindingChallenges(w http.ResponseWriter, r *http.Request) {
	var body struct {
		PlayerUUID      string `json:"playerUuid"`
		GroupID         string `json:"groupId"`
		LifetimeSeconds int    `json:"lifetimeSeconds"`
		MaxAttempts     int    `json:"maxAttempts"`
	}
	if !decode(w, r, &body) {
		return
	}
	policy, e := s.store.BindingPolicy(r.Context(), r.PathValue("serverId"))
	if e != nil {
		writeStoreError(w, e)
		return
	}
	if body.LifetimeSeconds == 0 {
		body.LifetimeSeconds = policy.Lifetime
	}
	if body.MaxAttempts == 0 {
		body.MaxAttempts = policy.Attempts
	}
	challenge, err := s.bindings.CreateChallenge(r.Context(), body.PlayerUUID, r.PathValue("serverId"), body.GroupID, time.Duration(body.LifetimeSeconds)*time.Second, body.MaxAttempts)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, challenge)
}

func (s *server) confirmBinding(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusGone, map[string]string{"message": "请在服务器所在群组中完成绑定"})
}

func (s *server) serverConfirmBinding(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code         string `json:"code"`
		PlatformType string `json:"platformType"`
		AccountID    string `json:"accountId"`
		DisplayName  string `json:"displayName"`
		GroupID      string `json:"groupId"`
	}
	if !decode(w, r, &body) {
		return
	}
	binding, err := s.bindings.ConfirmForServer(r.Context(), r.PathValue("serverId"), body.Code, body.PlatformType, body.AccountID, body.DisplayName, body.GroupID)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, application.ErrBindingConflict) {
			status = http.StatusConflict
		}
		writeJSON(w, status, map[string]string{"message": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, binding)
}

func (s *server) listBindings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusGone, map[string]string{"message": "请在对应服务器详情中查询绑定"})
}
func (s *server) deleteBinding(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusGone, map[string]string{"message": "请在对应服务器详情中解绑"})
}

func (s *server) serverDeleteBinding(w http.ResponseWriter, r *http.Request) {
	if err := s.bindings.DeleteForServer(r.Context(), r.PathValue("serverId"), r.PathValue("id")); err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, application.ErrBindingNotFound) {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]string{"message": err.Error()})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *server) bindingAudit(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusGone, map[string]string{"message": "请在对应服务器详情中查询绑定审计"})
}

func (s *server) bindingSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusGone, map[string]string{"message": "请在对应服务器详情中配置绑定策略"})
}

func (s *server) updateBindingSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusGone, map[string]string{"message": "请在对应服务器详情中配置绑定策略"})
}
