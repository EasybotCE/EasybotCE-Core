package api

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"easybot/internal/plugin"
	"easybot/internal/rendering"
	"easybot/internal/runtime"
	"easybot/internal/template"
)

func (s *server) registerExtensionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/templates", s.listTemplates)
	mux.HandleFunc("POST /api/v1/templates/import", s.importTemplate)
	mux.HandleFunc("POST /api/v1/templates/import-directory", s.importTemplateDirectory)
	mux.HandleFunc("GET /api/v1/templates/runtime", s.templateRuntime)
	for _, method := range []string{"GET", "POST", "DELETE"} {
		mux.HandleFunc(method+" /api/v1/templates/runtime/download", s.browserDownload)
	}
	mux.HandleFunc("GET /api/v1/templates/{templateId}", s.getTemplate)
	mux.HandleFunc("DELETE /api/v1/templates/{templateId}", s.deleteTemplate)
	mux.HandleFunc("POST /api/v1/templates/{templateId}/reload", s.reloadTemplate)
	mux.HandleFunc("POST /api/v1/templates/{templateId}/items/{itemKey}/preview", s.previewTemplate)
	mux.HandleFunc("POST /api/v1/templates/design", s.saveTemplateDesign)
	mux.HandleFunc("POST /api/v1/templates/{templateId}/draft", s.saveTemplateDraft)
	mux.HandleFunc("POST /api/v1/templates/{templateId}/draft/publish", s.publishTemplateDraft)
	mux.HandleFunc("DELETE /api/v1/templates/{templateId}/draft", s.discardTemplateDraft)
	mux.HandleFunc("GET /api/v1/templates/{templateId}/versions", s.listTemplateVersions)
	mux.HandleFunc("POST /api/v1/templates/{templateId}/versions/{version}/rollback", s.rollbackTemplate)
	mux.HandleFunc("GET /api/v1/render-jobs/{renderId}", s.getRenderJob)
	mux.HandleFunc("GET /api/v1/render-jobs/{renderId}/image", s.getRenderJobImage)
	mux.HandleFunc("GET /api/v1/plugins", s.listPlugins)
	mux.HandleFunc("POST /api/v1/plugins/import", s.importPlugin)
	mux.HandleFunc("GET /api/v1/plugins/{pluginId}", s.getPlugin)
	mux.HandleFunc("DELETE /api/v1/plugins/{pluginId}", s.deletePlugin)
	mux.HandleFunc("POST /api/v1/plugins/{pluginId}/enable", s.enablePlugin)
	mux.HandleFunc("POST /api/v1/plugins/{pluginId}/disable", s.disablePlugin)
	mux.HandleFunc("POST /api/v1/plugins/{pluginId}/reload", s.reloadPlugin)
	mux.HandleFunc("GET /api/v1/plugins/{pluginId}/logs", s.pluginLogs)
	mux.HandleFunc("GET /api/v1/plugins/{pluginId}/events", s.pluginEvents)
	mux.HandleFunc("GET /api/v1/plugins/{pluginId}/permissions", s.pluginPermissions)
	mux.HandleFunc("GET /api/v1/plugin-pages", s.pluginPages)
	mux.HandleFunc("GET /api/v1/plugins/{pluginId}/pages/{pageId}", s.pluginPage)
	mux.HandleFunc("POST /api/v1/plugins/{pluginId}/pages/{pageId}/actions/{action}", s.pluginPageAction)
	serverRoute := func(pattern string, handler http.HandlerFunc) { mux.HandleFunc(pattern, s.withServerScope(handler)) }
	serverRoute("GET /api/v1/servers/{serverId}/templates", s.serverTemplates)
	serverRoute("PUT /api/v1/servers/{serverId}/templates/{templateId}", s.saveServerTemplate)
	serverRoute("DELETE /api/v1/servers/{serverId}/templates/{templateId}", s.deleteServerTemplate)
	serverRoute("GET /api/v1/servers/{serverId}/plugins", s.serverPlugins)
	serverRoute("PUT /api/v1/servers/{serverId}/plugins/{pluginId}", s.saveServerPlugin)
	serverRoute("DELETE /api/v1/servers/{serverId}/plugins/{pluginId}", s.deleteServerPlugin)
	serverRoute("POST /api/v1/servers/{serverId}/plugins/{pluginId}/enable", s.enableServerPlugin)
	serverRoute("POST /api/v1/servers/{serverId}/plugins/{pluginId}/disable", s.disableServerPlugin)
	serverRoute("POST /api/v1/servers/{serverId}/plugins/{pluginId}/reload", s.reloadServerPlugin)
}

func (s *server) listTemplates(w http.ResponseWriter, r *http.Request) {
	if s.templates == nil {
		managerUnavailable(w, "template manager")
		return
	}
	items, err := s.templates.List(r.Context())
	if err != nil {
		managerError(w, err)
		return
	}
	out := make([]ManagedResource, 0, len(items))
	for _, v := range items {
		out = append(out, templateView(v).ManagedResource)
	}
	writeJSON(w, http.StatusOK, out)
}
func (s *server) getTemplate(w http.ResponseWriter, r *http.Request) {
	if s.templates == nil {
		managerUnavailable(w, "template manager")
		return
	}
	v, err := s.templates.Get(r.Context(), r.PathValue("templateId"))
	if err != nil {
		managerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, templateView(v))
}
func templateView(v template.Installed) TemplateResource {
	items := v.Manifest.Items
	if items == nil {
		items = []template.Item{}
	}
	return TemplateResource{
		ManagedResource: ManagedResource{ID: v.Manifest.ID, Name: v.Manifest.Name, Version: v.Manifest.Version, Author: v.Manifest.Author, Description: v.Manifest.Description, Status: "installed", Enabled: true},
		SchemaVersion:   v.Manifest.SchemaVersion,
		Items:           items,
		InstalledAt:     v.InstalledAt,
		UpdatedAt:       v.UpdatedAt,
		InstallDir:      v.Root,
	}
}
func (s *server) importTemplate(w http.ResponseWriter, r *http.Request) {
	if s.templates == nil {
		managerUnavailable(w, "template manager")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<20)
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "ZIP file is required and must be at most 64 MiB"})
		return
	}
	f, h, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "ZIP file is required"})
		return
	}
	defer f.Close()
	if !strings.EqualFold(filepath.Ext(h.Filename), ".zip") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "only ZIP template imports are supported"})
		return
	}
	data, err := io.ReadAll(io.LimitReader(f, (64<<20)+1))
	if err != nil || len(data) > 64<<20 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "ZIP exceeds size limit"})
		return
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "invalid ZIP archive"})
		return
	}
	if len(z.File) > template.MaxFiles {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "too many ZIP entries"})
		return
	}
	v, err := s.templates.InstallZIP(r.Context(), bytes.NewReader(data), int64(len(data)))
	if err != nil {
		managerError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, templateView(v))
}
func (s *server) importTemplateDirectory(w http.ResponseWriter, r *http.Request) {
	if s.templates == nil {
		managerUnavailable(w, "template manager")
		return
	}
	var body struct {
		Path string `json:"path"`
	}
	if !decode(w, r, &body) {
		return
	}
	if !filepath.IsAbs(body.Path) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "directory path must be absolute"})
		return
	}
	installed, err := s.templates.InstallDirectory(r.Context(), body.Path)
	if err != nil {
		managerError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, templateView(installed))
}
func (s *server) deleteTemplate(w http.ResponseWriter, r *http.Request) {
	if s.templates == nil {
		managerUnavailable(w, "template manager")
		return
	}
	if err := s.templates.Delete(r.Context(), r.PathValue("templateId")); err != nil {
		managerError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *server) reloadTemplate(w http.ResponseWriter, r *http.Request) {
	if s.templates == nil {
		managerUnavailable(w, "template manager")
		return
	}
	v, err := s.templates.Reload(r.Context(), r.PathValue("templateId"))
	if err != nil {
		managerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, templateView(v))
}
func (s *server) templateRuntime(w http.ResponseWriter, r *http.Request) {
	if s.renderer == nil {
		writeJSON(w, http.StatusOK, rendering.RuntimeStatus{Available: false, Error: "Chromium renderer is unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, s.renderer.Probe(r.Context()))
}
func (s *server) previewTemplate(w http.ResponseWriter, r *http.Request) {
	if s.templates == nil || s.renderer == nil {
		managerUnavailable(w, "template renderer")
		return
	}
	var body struct {
		Context  rendering.RenderContext `json:"context"`
		ServerID string                  `json:"serverId"`
	}
	if !decode(w, r, &body) {
		return
	}
	serverID := r.PathValue("serverId")
	if serverID != "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "preview route does not accept path server identity"})
		return
	}
	serverID = body.Context.ServerID
	if body.ServerID != "" && body.ServerID != serverID {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "server identity mismatch"})
		return
	}
	result, err := s.templates.Render(r.Context(), s.renderer, serverID, r.PathValue("templateId"), r.PathValue("itemKey"), body.Context)
	if err != nil {
		managerError(w, err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	if result.JobID != "" {
		// The render id lets the console correlate a preview with its logs and
		// failed requests without re-rendering.
		w.Header().Set("X-Easybot-Render-Id", result.JobID)
	}
	_, _ = w.Write(result.PNG)
}

// renderJobs resolves the optional job store so diagnostics endpoints stay
// available only when the configured renderer exposes them.
func (s *server) renderJobs() rendering.JobStore {
	if provider, ok := s.renderer.(interface{ Jobs() rendering.JobStore }); ok {
		return provider.Jobs()
	}
	return nil
}
func (s *server) getRenderJob(w http.ResponseWriter, r *http.Request) {
	jobs := s.renderJobs()
	if jobs == nil {
		managerUnavailable(w, "render job store")
		return
	}
	job, err := jobs.GetJob(r.Context(), r.PathValue("renderId"))
	if err != nil {
		managerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}
func (s *server) getRenderJobImage(w http.ResponseWriter, r *http.Request) {
	jobs := s.renderJobs()
	if jobs == nil {
		managerUnavailable(w, "render job store")
		return
	}
	image, err := jobs.OpenJobImage(r.Context(), r.PathValue("renderId"))
	if err != nil {
		managerError(w, err)
		return
	}
	defer image.Close()
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.Copy(w, io.LimitReader(image, 64<<20))
}

// readTemplateZIP enforces the same archive limits for the draft upload path as
// for a first install.
func readTemplateZIP(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<20)
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "ZIP file is required and must be at most 64 MiB"})
		return nil, false
	}
	f, h, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "ZIP file is required"})
		return nil, false
	}
	defer f.Close()
	if !strings.EqualFold(filepath.Ext(h.Filename), ".zip") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "only ZIP template imports are supported"})
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(f, (64<<20)+1))
	if err != nil || len(data) > 64<<20 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "ZIP exceeds size limit"})
		return nil, false
	}
	return data, true
}

func (s *server) saveTemplateDraft(w http.ResponseWriter, r *http.Request) {
	if s.templates == nil {
		managerUnavailable(w, "template manager")
		return
	}
	data, ok := readTemplateZIP(w, r)
	if !ok {
		return
	}
	installed, err := s.templates.SaveDraftZIP(r.Context(), bytes.NewReader(data), int64(len(data)))
	if err != nil {
		managerError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, templateView(installed))
}
func (s *server) saveTemplateDesign(w http.ResponseWriter, r *http.Request) {
	if s.templates == nil {
		managerUnavailable(w, "template manager")
		return
	}
	var design template.Design
	if !decode(w, r, &design) {
		return
	}
	installed, err := s.templates.SaveDesign(r.Context(), design)
	if err != nil {
		managerError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, templateView(installed))
}
func (s *server) publishTemplateDraft(w http.ResponseWriter, r *http.Request) {
	if s.templates == nil {
		managerUnavailable(w, "template manager")
		return
	}
	installed, err := s.templates.PublishDraft(r.Context(), r.PathValue("templateId"))
	if err != nil {
		managerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, templateView(installed))
}
func (s *server) discardTemplateDraft(w http.ResponseWriter, r *http.Request) {
	if s.templates == nil {
		managerUnavailable(w, "template manager")
		return
	}
	if err := s.templates.DiscardDraft(r.Context(), r.PathValue("templateId")); err != nil {
		managerError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *server) listTemplateVersions(w http.ResponseWriter, r *http.Request) {
	if s.templates == nil {
		managerUnavailable(w, "template manager")
		return
	}
	versions, err := s.templates.ListVersions(r.Context(), r.PathValue("templateId"))
	if err != nil {
		managerError(w, err)
		return
	}
	if versions == nil {
		versions = []template.Version{}
	}
	writeJSON(w, http.StatusOK, versions)
}
func (s *server) rollbackTemplate(w http.ResponseWriter, r *http.Request) {
	if s.templates == nil {
		managerUnavailable(w, "template manager")
		return
	}
	installed, err := s.templates.Rollback(r.Context(), r.PathValue("templateId"), r.PathValue("version"))
	if err != nil {
		managerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, templateView(installed))
}
func (s *server) serverTemplates(w http.ResponseWriter, r *http.Request) {
	if s.templates == nil {
		managerUnavailable(w, "template manager")
		return
	}
	items, err := s.templates.ListBindings(r.Context(), r.PathValue("serverId"))
	if err != nil {
		managerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}
func (s *server) saveServerTemplate(w http.ResponseWriter, r *http.Request) {
	if s.templates == nil {
		managerUnavailable(w, "template manager")
		return
	}
	var body template.Binding
	if !decode(w, r, &body) {
		return
	}
	body.ServerID = r.PathValue("serverId")
	body.TemplateID = r.PathValue("templateId")
	v, err := s.templates.SetBinding(r.Context(), body)
	if err != nil {
		managerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}
func (s *server) deleteServerTemplate(w http.ResponseWriter, r *http.Request) {
	if s.templates == nil {
		managerUnavailable(w, "template manager")
		return
	}
	if err := s.templates.RemoveBinding(r.Context(), r.PathValue("serverId"), r.PathValue("templateId")); err != nil {
		managerError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *server) serverPlugins(w http.ResponseWriter, r *http.Request) {
	manager, ok := s.plugins.(ScopedPluginManager)
	if !ok {
		managerUnavailable(w, "scoped plugin manager")
		return
	}
	items, err := manager.ListBindings(r.Context(), r.PathValue("serverId"))
	if err != nil {
		managerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}
func (s *server) saveServerPlugin(w http.ResponseWriter, r *http.Request) {
	manager, ok := s.plugins.(ScopedPluginManager)
	if !ok {
		managerUnavailable(w, "scoped plugin manager")
		return
	}
	var req plugin.BindingRequest
	if !decode(w, r, &req) {
		return
	}
	binding, err := manager.Bind(r.Context(), r.PathValue("serverId"), r.PathValue("pluginId"), req)
	if err != nil {
		managerError(w, err)
		return
	}
	if binding.Enabled {
		if err := manager.EnableForServer(r.Context(), binding.ServerID, binding.PluginID); err != nil {
			managerError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, binding)
}
func (s *server) deleteServerPlugin(w http.ResponseWriter, r *http.Request) {
	manager, ok := s.plugins.(ScopedPluginManager)
	if !ok {
		managerUnavailable(w, "scoped plugin manager")
		return
	}
	if err := manager.Unbind(r.Context(), r.PathValue("serverId"), r.PathValue("pluginId")); err != nil {
		managerError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *server) enableServerPlugin(w http.ResponseWriter, r *http.Request) {
	manager, ok := s.plugins.(ScopedPluginManager)
	if !ok {
		managerUnavailable(w, "scoped plugin manager")
		return
	}
	id, serverID := r.PathValue("pluginId"), r.PathValue("serverId")
	if err := manager.EnableForServer(r.Context(), serverID, id); err != nil {
		managerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"pluginId": id, "serverId": serverID, "status": "enabled"})
}
func (s *server) disableServerPlugin(w http.ResponseWriter, r *http.Request) {
	manager, ok := s.plugins.(ScopedPluginManager)
	if !ok {
		managerUnavailable(w, "scoped plugin manager")
		return
	}
	id, serverID := r.PathValue("pluginId"), r.PathValue("serverId")
	if err := manager.DisableForServer(r.Context(), serverID, id); err != nil {
		managerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"pluginId": id, "serverId": serverID, "status": "disabled"})
}
func (s *server) reloadServerPlugin(w http.ResponseWriter, r *http.Request) {
	manager, ok := s.plugins.(ScopedPluginManager)
	if !ok {
		managerUnavailable(w, "scoped plugin manager")
		return
	}
	id, serverID := r.PathValue("pluginId"), r.PathValue("serverId")
	if err := manager.ReloadForServer(r.Context(), serverID, id); err != nil {
		managerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"pluginId": id, "serverId": serverID, "status": "reloaded"})
}

type pluginLogEntry struct {
	runtime.LogEntry
	Scope    string `json:"scope"`
	ServerID string `json:"serverId,omitempty"`
}

func (s *server) pluginLogs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	scope, serverID := q.Get("scope"), q.Get("serverId")
	if (scope != "" && scope != "install" && scope != "server") || (scope == "install" && serverID != "") {
		http.Error(w, "invalid plugin log scope", http.StatusBadRequest)
		return
	}
	out := []pluginLogEntry{}
	if s.logs != nil {
		id := r.PathValue("pluginId")
		for _, entry := range s.logs.Recent(500) {
			owner, ok := runtime.PluginLogOwner(entry.Source, id)
			if !ok || (serverID != "" && owner != serverID) {
				continue
			}
			kind := "server"
			if owner == "" {
				kind = "install"
			}
			if scope == "" || scope == kind {
				out = append(out, pluginLogEntry{LogEntry: entry, Scope: kind, ServerID: owner})
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) pluginEvents(w http.ResponseWriter, r *http.Request) {
	manager, ok := s.plugins.(interface{ Events() *plugin.EventBus })
	if !ok {
		managerUnavailable(w, "plugin event bus")
		return
	}
	// SubscriptionInfo omits handler functions so the API never tries to
	// serialize runtime callbacks.
	out := []plugin.SubscriptionInfo{}
	for _, info := range manager.Events().SubscriptionInfos() {
		if info.PluginID == r.PathValue("pluginId") {
			out = append(out, info)
		}
	}
	writeJSON(w, http.StatusOK, out)
}
func (s *server) pluginPermissions(w http.ResponseWriter, r *http.Request) {
	if s.plugins == nil {
		managerUnavailable(w, "plugin manager")
		return
	}
	v, err := s.plugins.Get(r.Context(), r.PathValue("pluginId"))
	if err != nil {
		managerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v.Manifest.Permissions)
}
func (s *server) pluginPages(w http.ResponseWriter, r *http.Request) {
	manager, ok := s.plugins.(ScopedPluginManager)
	if !ok {
		managerUnavailable(w, "plugin UI registry")
		return
	}
	serverID := r.URL.Query().Get("serverId")
	if _, err := s.store.Get(r.Context(), "servers", serverID); err != nil {
		writeStoreError(w, err)
		return
	}
	var pages []plugin.Page
	for _, page := range manager.PageRegistry().ListForServer(serverID) {
		if manager.AuthorizePage(page.PluginID, page.ID, serverID) {
			pages = append(pages, page)
		}
	}
	writeJSON(w, http.StatusOK, pages)
}
func (s *server) pluginPage(w http.ResponseWriter, r *http.Request) {
	manager, ok := s.plugins.(ScopedPluginManager)
	if !ok {
		managerUnavailable(w, "plugin UI registry")
		return
	}
	serverID := r.URL.Query().Get("serverId")
	pluginID, pageID := r.PathValue("pluginId"), r.PathValue("pageId")
	if !manager.AuthorizePage(pluginID, pageID, serverID) {
		writeJSON(w, http.StatusForbidden, map[string]string{"message": "plugin page is not authorized for this server"})
		return
	}
	var query map[string]string
	_ = json.NewDecoder(r.Body).Decode(&query)
	data, err := manager.PageRegistry().LoadForServer(r.Context(), pluginID, pageID, serverID, plugin.PageRequest{ServerID: serverID, Query: query})
	if err != nil {
		managerError(w, err)
		return
	}
	page, err := manager.PageRegistry().GetForServer(pluginID, pageID, serverID)
	if err != nil {
		managerError(w, err)
		return
	}
	actions := make([]string, 0, len(page.Actions))
	for name := range page.Actions {
		actions = append(actions, name)
	}
	sort.Strings(actions)
	writeJSON(w, http.StatusOK, map[string]any{"page": page, "data": data, "actions": actions})
}
func (s *server) pluginPageAction(w http.ResponseWriter, r *http.Request) {
	manager, ok := s.plugins.(ScopedPluginManager)
	if !ok {
		managerUnavailable(w, "plugin UI registry")
		return
	}
	serverID := r.URL.Query().Get("serverId")
	pluginID, pageID := r.PathValue("pluginId"), r.PathValue("pageId")
	if !manager.AuthorizePage(pluginID, pageID, serverID) {
		writeJSON(w, http.StatusForbidden, map[string]string{"message": "plugin page action is not authorized for this server"})
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "invalid action body"})
		return
	}
	result, err := manager.PageRegistry().InvokeForServer(r.Context(), pluginID, pageID, serverID, r.PathValue("action"), plugin.ActionRequest{ServerID: serverID, Input: raw})
	if err != nil {
		managerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": result})
}

func (s *server) listPlugins(w http.ResponseWriter, r *http.Request) {
	if s.plugins == nil {
		managerUnavailable(w, "plugin manager")
		return
	}
	items, err := s.plugins.List(r.Context())
	if err != nil {
		managerError(w, err)
		return
	}
	out := make([]ManagedResource, 0, len(items))
	for _, v := range items {
		out = append(out, pluginView(v).ManagedResource)
	}
	writeJSON(w, http.StatusOK, out)
}
func (s *server) getPlugin(w http.ResponseWriter, r *http.Request) {
	if s.plugins == nil {
		managerUnavailable(w, "plugin manager")
		return
	}
	v, err := s.plugins.Get(r.Context(), r.PathValue("pluginId"))
	if err != nil {
		managerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, pluginView(v))
}
func pluginView(v plugin.Installation) PluginResource {
	dependencies := v.Manifest.Dependencies
	if dependencies == nil {
		dependencies = []plugin.Dependency{}
	}
	permissions := v.Manifest.Permissions
	if permissions == nil {
		permissions = []string{}
	}
	status := string(v.Status)
	return PluginResource{
		ManagedResource: ManagedResource{ID: v.Manifest.ID, Name: v.Manifest.Name, Version: v.Manifest.Version, Author: v.Manifest.Author, Description: v.Manifest.Description, Status: status, Enabled: v.Status == plugin.StatusEnabled},
		SchemaVersion:   v.Manifest.SchemaVersion,
		APIVersion:      v.Manifest.APIVersion,
		Entry:           v.Manifest.Entry,
		Dependencies:    dependencies,
		Permissions:     permissions,
		ConfigSchema:    v.Manifest.ConfigSchema,
		InstallDir:      v.InstallDir,
		Error:           v.Error,
		InstalledAt:     v.InstalledAt,
		UpdatedAt:       v.UpdatedAt,
	}
}
func (s *server) enablePlugin(w http.ResponseWriter, r *http.Request) { s.pluginAction(w, r, "enable") }
func (s *server) disablePlugin(w http.ResponseWriter, r *http.Request) {
	s.pluginAction(w, r, "disable")
}
func (s *server) reloadPlugin(w http.ResponseWriter, r *http.Request) { s.pluginAction(w, r, "reload") }
func (s *server) pluginAction(w http.ResponseWriter, r *http.Request, action string) {
	if s.plugins == nil {
		managerUnavailable(w, "plugin manager")
		return
	}
	id := r.PathValue("pluginId")
	var err error
	switch action {
	case "enable":
		err = s.plugins.Enable(r.Context(), id)
	case "disable":
		err = s.plugins.Disable(r.Context(), id)
	case "reload":
		err = s.plugins.Reload(r.Context(), id)
	}
	if err != nil {
		managerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "action": action, "accepted": true})
}
func (s *server) importPlugin(w http.ResponseWriter, r *http.Request) {
	if s.plugins == nil {
		managerUnavailable(w, "plugin manager")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 128<<20)
	if err := r.ParseMultipartForm(128 << 20); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "plugin file is required"})
		return
	}
	f, h, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "plugin file is required"})
		return
	}
	defer f.Close()
	kind := plugin.SourceFile
	if strings.EqualFold(filepath.Ext(h.Filename), ".zip") {
		kind = plugin.SourceZip
	}
	// Replacing an installed plugin always requires an explicit upgrade flag and
	// a newer version; the install layer re-validates both.
	upgrade := r.FormValue("upgrade") == "true" || r.FormValue("upgrade") == "1"
	v, err := s.plugins.Install(r.Context(), plugin.Source{Reader: f, Name: h.Filename, Kind: kind, Upgrade: upgrade})
	if err != nil {
		managerError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, pluginView(v))
}
func (s *server) deletePlugin(w http.ResponseWriter, r *http.Request) {
	if s.plugins == nil {
		managerUnavailable(w, "plugin manager")
		return
	}
	if err := s.plugins.Remove(r.Context(), r.PathValue("pluginId")); err != nil {
		managerError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func managerUnavailable(w http.ResponseWriter, name string) {
	writeJSON(w, http.StatusServiceUnavailable, map[string]string{"code": "manager_unavailable", "message": name + " is not connected"})
}
func managerError(w http.ResponseWriter, err error) {
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, os.ErrNotExist) {
		writeJSON(w, http.StatusNotFound, map[string]string{"code": "not_found", "message": "resource not found"})
		return
	}
	writeJSON(w, http.StatusBadRequest, map[string]string{"code": "manager_error", "message": err.Error()})
}
