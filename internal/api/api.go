package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	"easybot/internal/adapter/onebot11"
	"easybot/internal/application"
	"easybot/internal/bridge"
	"easybot/internal/config"
	"easybot/internal/gateway"
	"easybot/internal/managedserver"
	"easybot/internal/plugin"
	"easybot/internal/rendering"
	"easybot/internal/runtime"
	"easybot/internal/store"
	"easybot/internal/template"
)

// TemplateManager and PluginManager are intentionally narrow API boundary interfaces.
// Implementations own validation, persistence, and runtime behavior; handlers only delegate.
type TemplateManager interface {
	List(context.Context) ([]template.Installed, error)
	Get(context.Context, string) (template.Installed, error)
	InstallDirectory(context.Context, string) (template.Installed, error)
	InstallZIP(context.Context, io.ReaderAt, int64) (template.Installed, error)
	Delete(context.Context, string) error
	Reload(context.Context, string) (template.Installed, error)
	ListBindings(context.Context, string) ([]template.Binding, error)
	SetBinding(context.Context, template.Binding) (template.Binding, error)
	RemoveBinding(context.Context, string, string) error
	Render(context.Context, rendering.Renderer, string, string, string, rendering.RenderContext) (rendering.RenderResult, error)
	SaveDraftZIP(context.Context, io.ReaderAt, int64) (template.Installed, error)
	SaveDesign(context.Context, template.Design) (template.Installed, error)
	PublishDraft(context.Context, string) (template.Installed, error)
	DiscardDraft(context.Context, string) error
	ListVersions(context.Context, string) ([]template.Version, error)
	Rollback(context.Context, string, string) (template.Installed, error)
}

type TemplateRenderer interface {
	Probe(context.Context) rendering.RuntimeStatus
	Render(context.Context, rendering.RenderRequest) (rendering.RenderResult, error)
}

type PluginManager interface {
	List(context.Context) ([]plugin.Installation, error)
	Get(context.Context, string) (plugin.Installation, error)
	Install(context.Context, plugin.Source) (plugin.Installation, error)
	Enable(context.Context, string) error
	Disable(context.Context, string) error
	Reload(context.Context, string) error
	Remove(context.Context, string) error
}
type ScopedPluginManager interface {
	PluginManager
	Bind(context.Context, string, string, plugin.BindingRequest) (plugin.Binding, error)
	ListBindings(context.Context, string) ([]plugin.Binding, error)
	Unbind(context.Context, string, string) error
	EnableForServer(context.Context, string, string) error
	DisableForServer(context.Context, string, string) error
	ReloadForServer(context.Context, string, string) error
	PageRegistry() *plugin.UIRegistry
	AuthorizePage(string, string, string) bool
}

type ManagedResource struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version,omitempty"`
	Author      string `json:"author,omitempty"`
	Description string `json:"description,omitempty"`
	Status      string `json:"status,omitempty"`
	Enabled     bool   `json:"enabled,omitempty"`
}

// TemplateResource is the template detail view. It includes the child items so
// the console can offer sub-template selection without a second request.
type TemplateResource struct {
	ManagedResource
	SchemaVersion int             `json:"schemaVersion"`
	Items         []template.Item `json:"items"`
	InstalledAt   time.Time       `json:"installedAt"`
	UpdatedAt     time.Time       `json:"updatedAt"`
	InstallDir    string          `json:"installDir,omitempty"`
}

// PluginResource is the plugin detail view. Declared permissions are only a
// declaration; each server binding grants the effective subset.
type PluginResource struct {
	ManagedResource
	SchemaVersion int                 `json:"schemaVersion"`
	APIVersion    int                 `json:"apiVersion"`
	Entry         string              `json:"entry"`
	Dependencies  []plugin.Dependency `json:"dependencies"`
	Permissions   []string            `json:"permissions"`
	ConfigSchema  json.RawMessage     `json:"configSchema,omitempty"`
	InstallDir    string              `json:"installDir,omitempty"`
	Error         string              `json:"error,omitempty"`
	InstalledAt   time.Time           `json:"installedAt"`
	UpdatedAt     time.Time           `json:"updatedAt"`
}

type ManagerOptions struct {
	Router         *bridge.Router
	Gateway        *gateway.Manager
	Host           *runtime.HostMonitor
	Download       *rendering.Download
	Templates      TemplateManager
	Renderer       TemplateRenderer
	Plugins        PluginManager
	ManagedServers *managedserver.Manager
}

type server struct {
	cleanup         application.Cleanup
	routeMu         sync.Mutex
	accessMu        sync.Mutex
	managers        ManagerOptions
	templates       TemplateManager
	renderer        TemplateRenderer
	plugins         PluginManager
	pluginLogSource func(string) []map[string]any
	socialService   *application.SocialGroups
	adapterService  *application.Adapters
	recordService   *application.Records
	serverService   *application.Servers
	snapshotService *application.BridgeSnapshots
	commandService  *application.Commands
	auth            *application.Auth
	logService      *application.Logs
	store           *store.Store
	bindings        *application.Bindings
	logger          *slog.Logger
	logs            *runtime.Logs
	adapterManager  *onebot11.Manager
	bridgeManager   *bridge.Manager
	loginMu         sync.Mutex
	loginAttempts   map[string]loginAttempt
}

// Version is injected once at link time for both API responses and the startup banner.
var Version = "v0.1.2-dev.0"

// Retained only for existing package-local test fixtures; throttling state is owned by application.Auth.
type loginAttempt struct {
	start time.Time
	count int
}

const sessionCookie = "easybot_session"

func New(db *store.Store, logger *slog.Logger, logs *runtime.Logs, writers ...*runtime.AsyncLogWriter) http.Handler {
	return NewWithAdapterManager(db, logger, logs, nil, writers...)
}

func NewWithAdapterManager(db *store.Store, logger *slog.Logger, logs *runtime.Logs, adapters *onebot11.Manager, writers ...*runtime.AsyncLogWriter) http.Handler {
	return NewForListener(db, logger, logs, adapters, "", "", "", writers...)
}

func NewForListener(db *store.Store, logger *slog.Logger, logs *runtime.Logs, adapters *onebot11.Manager, address string, password string, userID string, writers ...*runtime.AsyncLogWriter) http.Handler {
	return NewForListenerWithRuntimes(db, logger, logs, adapters, nil, address, password, userID, writers...)
}

func NewForListenerWithRuntimes(db *store.Store, logger *slog.Logger, logs *runtime.Logs, adapters *onebot11.Manager, bridges *bridge.Manager, address string, password string, userID string, writers ...*runtime.AsyncLogWriter) http.Handler {
	return NewForListenerWithBridge(db, logger, logs, adapters, bridges, address, password, userID, application.NewBridgeListener("", false), writers...)
}

func NewForListenerWithBridge(db *store.Store, logger *slog.Logger, logs *runtime.Logs, adapters *onebot11.Manager, bridges *bridge.Manager, address, password, userID string, listener application.BridgeListener, writers ...*runtime.AsyncLogWriter) http.Handler {
	return NewForListenerWithManagers(db, logger, logs, adapters, bridges, address, password, userID, listener, ManagerOptions{}, writers...)
}

func NewForListenerWithManagers(db *store.Store, logger *slog.Logger, logs *runtime.Logs, adapters *onebot11.Manager, bridges *bridge.Manager, address, password, userID string, listener application.BridgeListener, managers ManagerOptions, writers ...*runtime.AsyncLogWriter) http.Handler {
	s := &server{managers: managers, templates: managers.Templates, renderer: managers.Renderer, plugins: managers.Plugins, store: db, bindings: application.NewBindings(db), logger: logger, logs: logs, adapterManager: adapters, bridgeManager: bridges}
	s.cleanup.DB = db
	if adapters != nil {
		s.cleanup.Runtime = adapters
	}
	var adapterRuntime application.AdapterRuntime
	if adapters != nil {
		adapterRuntime = adapters
	}
	var bridgeRuntime application.BridgeRuntime
	if bridges != nil {
		bridgeRuntime = bridges
	}
	s.adapterService = application.NewAdapters(db, adapterRuntime, logger)
	s.socialService = application.NewSocialGroups(db, db, s.adapterService)
	s.recordService = application.NewRecords(db, bridgeRuntime)
	socialCommands := application.NewCommands(db, nil, logger)
	s.serverService = application.NewServers(db, bridgeRuntime, logs.New("bridge"))
	var snapshotRuntime application.SnapshotRuntime
	if bridges != nil {
		snapshotRuntime = bridges
	}
	s.snapshotService = application.NewBridgeSnapshots(db, snapshotRuntime, listener)
	s.auth = application.NewAuth(db, password, userID)
	var writer application.LogWriteController
	if len(writers) > 0 && writers[0] != nil {
		writer = writers[0]
	}
	s.logService = application.NewLogs(db, logs, writer)
	s.commandService = socialCommands
	mux := http.NewServeMux()
	s.registerRoutes(mux)
	handler := s.security(s.cors(mux))
	allowedHosts := os.Getenv("EASYBOT_ALLOWED_HOSTS")
	return s.observe(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !config.AllowedHost(r.Host, allowedHosts) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"message": "host not allowed"})
			return
		}
		handler.ServeHTTP(w, r)
	}))
}

func (s *server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"name": "EasybotCE", "status": "running", "version": Version, "database": s.store.Dialect()})
}

func (s *server) info(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"app": map[string]string{"version": Version}, "database": s.store.Dialect(), "address": os.Getenv("EASYBOT_ADDR")}})
}

func (s *server) dashboard(w http.ResponseWriter, r *http.Request) {
	counts := make(map[string]int)
	for _, kind := range []string{"adapters", "servers", "players", "social-accounts", "whitelist", "blacklist", "commands"} {
		count, err := s.store.Count(r.Context(), kind)
		if err != nil {
			http.Error(w, "database query failed", http.StatusInternalServerError)
			return
		}
		counts[kind] = count
	}
	elapsed := time.Since(startedAt)
	if elapsed < 0 {
		elapsed = 0
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"counts":        counts,
		"resources":     s.managers.Host.Snapshot(),
		"recent":        s.logs.Recent(8),
		"uptime":        elapsed.Round(time.Second).String(),
		"uptimeSeconds": int64(elapsed / time.Second),
		"startedAt":     startedAt.UTC().Format(time.RFC3339),
	})
}
