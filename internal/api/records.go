package api

import (
	"database/sql"
	"easybot/internal/application"
	"errors"
	"net/http"
)

func (s *server) listUnassignedCommands(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListUnassignedCommands(r.Context())
	if err != nil {
		http.Error(w, "database query failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *server) assignUnassignedCommand(w http.ResponseWriter, r *http.Request) {
	var request struct {
		ServerID string `json:"serverId"`
	}
	if !decode(w, r, &request) {
		return
	}
	if request.ServerID == "" {
		writeStoreError(w, &application.ValidationError{Message: "请选择目标服务器"})
		return
	}
	if _, err := s.store.Get(r.Context(), "servers", request.ServerID); err != nil {
		writeStoreError(w, &application.ValidationError{Message: "目标服务器不存在"})
		return
	}
	item, err := s.store.Get(r.Context(), "commands", r.PathValue("id"))
	if err != nil || item.ServerID != "" {
		http.NotFound(w, r)
		return
	}
	if err := s.recordService.ValidateServerCommand(r.Context(), request.ServerID, item.Detail); err != nil {
		writeStoreError(w, err)
		return
	}
	if err := s.store.AssignUnassignedCommand(r.Context(), item.ID, request.ServerID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "database update failed", http.StatusInternalServerError)
		return
	}
	item.ServerID, item.Enabled = request.ServerID, false
	writeJSON(w, http.StatusOK, item)
}

func (s *server) listRecords(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("kind")
	if kind == "commands" || kind == "command-identities" {
		writeJSON(w, http.StatusGone, map[string]string{"message": "命令与身份需在服务器详情中查询"})
		return
	}
	items, err := s.recordService.List(r.Context(), r.URL.Query().Get("kind"))
	if err != nil {
		var validation *application.ValidationError
		if errors.As(err, &validation) {
			writeStoreError(w, err)
		} else {
			http.Error(w, "database query failed", http.StatusInternalServerError)
		}
		return
	}
	writeJSON(w, http.StatusOK, items)
}
func (s *server) createRecord(w http.ResponseWriter, r *http.Request) {
	var item application.Record
	if !decode(w, r, &item) {
		return
	}
	if item.Kind == "adapters" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "请使用适配器专用接口创建配置"})
		return
	}
	if item.Kind == "commands" || item.Kind == "command-identities" {
		writeJSON(w, http.StatusGone, map[string]string{"message": "命令与身份需在服务器详情中配置"})
		return
	}
	item, err := s.recordService.Create(r.Context(), item)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}
func (s *server) updateRecord(w http.ResponseWriter, r *http.Request) {
	var item application.Record
	if !decode(w, r, &item) {
		return
	}
	item.ID, item.Kind = r.PathValue("id"), r.PathValue("kind")
	if item.Kind == "adapters" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "请使用适配器专用接口更新配置或自启动设置"})
		return
	}
	if item.Kind == "commands" || item.Kind == "command-identities" {
		writeJSON(w, http.StatusGone, map[string]string{"message": "命令与身份需在服务器详情中配置"})
		return
	}
	item, err := s.recordService.Update(r.Context(), item)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}
func (s *server) deleteRecord(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("kind") == "commands" || r.PathValue("kind") == "command-identities" {
		writeJSON(w, http.StatusGone, map[string]string{"message": "命令与身份需在服务器详情中配置"})
		return
	}
	if r.PathValue("kind") == "adapters" {
		s.deleteAdapter(w, r)
		return
	}
	if err := s.recordService.Delete(r.Context(), r.PathValue("kind"), r.PathValue("id")); err != nil {
		writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
