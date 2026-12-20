package api

import (
	"easybot/internal/application"
	"easybot/internal/store"
	"errors"
	"net/http"
	"strconv"
)

func (s *server) listUnassignedCommands(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, offset := 0, 0
	if q.Has("limit") || q.Has("offset") {
		limit, _ = strconv.Atoi(q.Get("limit"))
		var err error
		if q.Has("offset") {
			offset, err = strconv.Atoi(q.Get("offset"))
		}
		if err != nil || limit < 1 || limit > 100 || offset < 0 {
			http.Error(w, "invalid pagination", 400)
			return
		}
	}
	items, err := s.store.UnassignedPage(r.Context(), limit, offset)
	if err != nil {
		http.Error(w, "database query failed", 500)
		return
	}
	if sid := q.Get("serverId"); sid != "" {
		// Reuse results only within this request. Assignment revalidates in its
		// transaction and a subsequent preview always reloads the target's links.
		reasons := make(map[string]string)
		commands := make(map[string]application.TextCommand)
		var ids []string
		needLinks := false
		for _, item := range items {
			if _, seen := reasons[item.Detail]; seen {
				continue
			}
			command, err := application.ParseCommandDefinition(item.Detail)
			if err != nil {
				reasons[item.Detail] = err.Error()
				continue
			}
			reasons[item.Detail] = ""
			if command.Permission == "custom" {
				ids = append(ids, command.IdentityID)
			}
			if len(command.Conversations) > 0 {
				needLinks = true
			}
			if command.Permission == "custom" || len(command.Conversations) > 0 {
				commands[item.Detail] = command
			}
		}
		view, err := s.store.CommandPreview(r.Context(), sid, ids, needLinks)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		validator := application.NewRecords(view)
		for detail, command := range commands {
			if err := validator.ValidateCommandReferences(r.Context(), sid, command); err != nil {
				reasons[detail] = err.Error()
			}
		}
		type preview struct {
			store.Record
			Reason string `json:"reason,omitempty"`
		}
		result := make([]preview, 0, len(items))
		for _, item := range items {
			result = append(result, preview{Record: item, Reason: reasons[item.Detail]})
		}
		writeJSON(w, 200, result)
		return
	}
	writeJSON(w, 200, items)
}

func (s *server) assignUnassignedCommand(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ServerID string  `json:"serverId"`
		Detail   *string `json:"detail"`
	}
	if !decode(w, r, &req) {
		return
	}
	if req.ServerID == "" {
		writeStoreError(w, &application.ValidationError{Message: "请选择目标服务器"})
		return
	}
	item, err := s.store.ResolveLegacyCommand(r.Context(), r.PathValue("id"), req.ServerID, req.Detail, func(view store.CommandSnapshot, detail string) error {
		return application.NewRecords(view).ValidateServerCommand(r.Context(), req.ServerID, detail)
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, 200, item)
}

func (s *server) discardUnassignedCommand(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Confirm bool `json:"confirm"`
	}
	if !decode(w, r, &req) {
		return
	}
	if !req.Confirm {
		writeStoreError(w, &application.ValidationError{Message: "请确认放弃迁移"})
		return
	}
	if _, err := s.store.ResolveLegacyCommand(r.Context(), r.PathValue("id"), "", nil, nil); err != nil {
		writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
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
