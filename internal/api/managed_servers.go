package api

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"easybot/internal/managedserver"
)

func (s *server) registerManagedServerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/managed-servers/cores", s.managedCores)
	mux.HandleFunc("GET /api/v1/managed-servers/minecraft-versions", s.managedMinecraftVersions)
	mux.HandleFunc("GET /api/v1/managed-servers/versions", s.managedVersions)
	mux.HandleFunc("GET /api/v1/managed-servers", s.managedList)
	mux.HandleFunc("POST /api/v1/managed-servers/install", s.managedInstall)
	mux.HandleFunc("GET /api/v1/managed-jobs/{jobId}", s.managedJob)
	mux.HandleFunc("DELETE /api/v1/managed-jobs/{jobId}", s.managedCancelJob)
	mux.HandleFunc("POST /api/v1/managed-jobs/{jobId}/retry", s.managedRetryJob)
	mux.HandleFunc("POST /api/v1/managed-servers/{serverId}/start", s.managedStart)
	mux.HandleFunc("POST /api/v1/managed-servers/{serverId}/stop", s.managedStop)
	mux.HandleFunc("POST /api/v1/managed-servers/{serverId}/restart", s.managedRestart)
	mux.HandleFunc("POST /api/v1/managed-servers/{serverId}/console", s.managedConsole)
	mux.HandleFunc("POST /api/v1/managed-servers/{serverId}/backups", s.managedBackup)
	mux.HandleFunc("GET /api/v1/managed-servers/{serverId}/backups", s.managedBackupList)
	mux.HandleFunc("GET /api/v1/managed-servers/{serverId}/backups/{file}", s.managedBackupDownload)
	mux.HandleFunc("PUT /api/v1/managed-servers/{serverId}/backups/{file}/lock", s.managedBackupLock)
	mux.HandleFunc("DELETE /api/v1/managed-servers/{serverId}/backups/{file}", s.managedBackupDelete)
	mux.HandleFunc("POST /api/v1/managed-servers/{serverId}/backups/{file}/restore", s.managedRestore)
	mux.HandleFunc("POST /api/v1/managed-servers/{serverId}/upgrade", s.managedUpgrade)
	mux.HandleFunc("PUT /api/v1/managed-servers/{serverId}/backup-settings", s.managedBackupSettings)
	mux.HandleFunc("DELETE /api/v1/managed-servers/{serverId}", s.managedDelete)
}

func (s *server) managedManager(w http.ResponseWriter) *managedserver.Manager {
	m := s.managers.ManagedServers
	if m == nil {
		managerUnavailable(w, "托管服务器")
		return nil
	}
	return m
}
func (s *server) managedCores(w http.ResponseWriter, _ *http.Request) {
	if s.managedManager(w) == nil {
		return
	}
	writeJSON(w, 200, managedserver.Cores())
}
func (s *server) managedMinecraftVersions(w http.ResponseWriter, r *http.Request) {
	m := s.managedManager(w)
	if m == nil {
		return
	}
	items, err := m.Catalog().MinecraftVersions(r.Context(), r.URL.Query().Get("core"))
	if err != nil {
		writeJSON(w, 502, map[string]string{"message": err.Error()})
		return
	}
	writeJSON(w, 200, items)
}
func (s *server) managedVersions(w http.ResponseWriter, r *http.Request) {
	m := s.managedManager(w)
	if m == nil {
		return
	}
	items, err := m.Catalog().Versions(r.Context(), r.URL.Query().Get("core"), r.URL.Query().Get("minecraftVersion"))
	if err != nil {
		writeJSON(w, 502, map[string]string{"message": err.Error()})
		return
	}
	writeJSON(w, 200, items)
}
func (s *server) managedList(w http.ResponseWriter, _ *http.Request) {
	m := s.managedManager(w)
	if m == nil {
		return
	}
	items, err := m.List()
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, 200, items)
}
func (s *server) managedInstall(w http.ResponseWriter, r *http.Request) {
	m := s.managedManager(w)
	if m == nil {
		return
	}
	var req managedserver.InstallRequest
	if !decode(w, r, &req) {
		return
	}
	job, err := m.StartInstall(r.Context(), req)
	if err != nil {
		writeJSON(w, 400, map[string]string{"message": err.Error()})
		return
	}
	writeJSON(w, 202, job)
}
func (s *server) managedJob(w http.ResponseWriter, r *http.Request) {
	m := s.managedManager(w)
	if m == nil {
		return
	}
	job, err := m.Job(r.PathValue("jobId"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, 200, job)
}
func (s *server) managedCancelJob(w http.ResponseWriter, r *http.Request) {
	m := s.managedManager(w)
	if m == nil {
		return
	}
	if err := m.CancelJob(r.PathValue("jobId")); err != nil {
		writeJSON(w, 409, map[string]string{"message": err.Error()})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *server) managedRetryJob(w http.ResponseWriter, r *http.Request) {
	m := s.managedManager(w)
	if m == nil {
		return
	}
	job, err := m.RetryJob(r.PathValue("jobId"))
	if err != nil {
		writeJSON(w, 409, map[string]string{"message": err.Error()})
		return
	}
	writeJSON(w, 202, job)
}
func (s *server) managedStart(w http.ResponseWriter, r *http.Request) {
	m := s.managedManager(w)
	if m == nil {
		return
	}
	if err := m.Start(r.Context(), r.PathValue("serverId")); err != nil {
		managedError(w, err)
		return
	}
	w.WriteHeader(204)
}
func (s *server) managedStop(w http.ResponseWriter, r *http.Request) {
	m := s.managedManager(w)
	if m == nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	if err := m.Stop(ctx, r.PathValue("serverId")); err != nil {
		managedError(w, err)
		return
	}
	w.WriteHeader(204)
}
func (s *server) managedRestart(w http.ResponseWriter, r *http.Request) {
	m := s.managedManager(w)
	if m == nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := m.Restart(ctx, r.PathValue("serverId")); err != nil {
		managedError(w, err)
		return
	}
	w.WriteHeader(204)
}
func (s *server) managedConsole(w http.ResponseWriter, r *http.Request) {
	m := s.managedManager(w)
	if m == nil {
		return
	}
	var body struct {
		Command string `json:"command"`
	}
	if !decode(w, r, &body) {
		return
	}
	if err := m.Command(r.PathValue("serverId"), body.Command); err != nil {
		managedError(w, err)
		return
	}
	writeJSON(w, 202, map[string]string{"state": "sent", "source": "local-process"})
}
func (s *server) managedBackup(w http.ResponseWriter, r *http.Request) {
	m := s.managedManager(w)
	if m == nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	name, err := m.Backup(ctx, r.PathValue("serverId"))
	if err != nil {
		managedError(w, err)
		return
	}
	writeJSON(w, 201, map[string]string{"file": filepath.Base(name)})
}
func (s *server) managedBackupList(w http.ResponseWriter, r *http.Request) {
	m := s.managedManager(w)
	if m == nil {
		return
	}
	var items any
	var err error
	if r.URL.Query().Get("details") == "1" {
		items, err = m.BackupDetails(r.PathValue("serverId"))
	} else {
		items, err = m.BackupList(r.PathValue("serverId"))
	}
	if err != nil {
		managedError(w, err)
		return
	}
	writeJSON(w, 200, items)
}

func (s *server) managedBackupLock(w http.ResponseWriter, r *http.Request) {
	m := s.managedManager(w)
	if m == nil {
		return
	}
	var body struct {
		Locked bool `json:"locked"`
	}
	if !decode(w, r, &body) {
		return
	}
	if err := m.LockBackup(r.PathValue("serverId"), r.PathValue("file"), body.Locked); err != nil {
		managedError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) managedBackupDelete(w http.ResponseWriter, r *http.Request) {
	m := s.managedManager(w)
	if m == nil {
		return
	}
	if err := m.DeleteBackup(r.PathValue("serverId"), r.PathValue("file")); err != nil {
		managedError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) managedUpgrade(w http.ResponseWriter, r *http.Request) {
	m := s.managedManager(w)
	if m == nil {
		return
	}
	var version managedserver.Version
	if !decode(w, r, &version) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	if err := m.Upgrade(ctx, r.PathValue("serverId"), version); err != nil {
		managedError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) managedBackupSettings(w http.ResponseWriter, r *http.Request) {
	m := s.managedManager(w)
	if m == nil {
		return
	}
	var body struct {
		Retention int `json:"retention"`
	}
	if !decode(w, r, &body) {
		return
	}
	if err := m.SetBackupRetention(r.Context(), r.PathValue("serverId"), body.Retention); err != nil {
		managedError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *server) managedBackupDownload(w http.ResponseWriter, r *http.Request) {
	m := s.managedManager(w)
	if m == nil {
		return
	}
	name := r.PathValue("file")
	if name == "" || filepath.Base(name) != name || !strings.HasSuffix(name, ".zip") {
		http.NotFound(w, r)
		return
	}
	root, err := m.BackupPath(r.PathValue("serverId"), name)
	if err != nil {
		managedError(w, err)
		return
	}
	http.ServeFile(w, r, root)
}
func (s *server) managedRestore(w http.ResponseWriter, r *http.Request) {
	m := s.managedManager(w)
	if m == nil {
		return
	}
	name := r.PathValue("file")
	if name == "" || filepath.Base(name) != name || !strings.HasSuffix(name, ".zip") {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	if err := m.Restore(ctx, r.PathValue("serverId"), name); err != nil {
		managedError(w, err)
		return
	}
	w.WriteHeader(204)
}
func (s *server) managedDelete(w http.ResponseWriter, r *http.Request) {
	m := s.managedManager(w)
	if m == nil {
		return
	}
	var body struct {
		DeleteFiles bool `json:"deleteFiles"`
		Confirm     bool `json:"confirm"`
	}
	if !decode(w, r, &body) {
		return
	}
	if !body.Confirm {
		writeJSON(w, 400, map[string]string{"message": "请确认删除托管服务器"})
		return
	}
	if err := m.Delete(r.Context(), r.PathValue("serverId"), body.DeleteFiles); err != nil {
		managedError(w, err)
		return
	}
	w.WriteHeader(204)
}
func managedError(w http.ResponseWriter, err error) {
	if os.IsNotExist(err) {
		writeJSON(w, 404, map[string]string{"message": "托管服务器或备份不存在"})
		return
	}
	writeJSON(w, 409, map[string]string{"message": err.Error()})
}
