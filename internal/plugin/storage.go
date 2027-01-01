package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"easybot/internal/model"
)

type Status string

const (
	StatusInstalled Status = "installed"
	StatusEnabled   Status = "enabled"
	StatusDisabled  Status = "disabled"
	StatusFailed    Status = "failed"
)

type Installation struct {
	Manifest    Manifest  `json:"manifest"`
	SourcePath  string    `json:"sourcePath"`
	InstallDir  string    `json:"installDir"`
	Status      Status    `json:"status"`
	InstalledAt time.Time `json:"installedAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
	Error       string    `json:"error,omitempty"`
}

type Binding struct {
	ServerID           string          `json:"serverId"`
	PluginID           string          `json:"pluginId"`
	Enabled            bool            `json:"enabled"`
	Config             json.RawMessage `json:"config,omitempty"`
	GrantedPermissions []string        `json:"grantedPermissions,omitempty"`
	AllowedHosts       []string        `json:"allowedHosts,omitempty"`
	Status             Status          `json:"status,omitempty"`
	Error              string          `json:"error,omitempty"`
	Failures           int             `json:"failures,omitempty"`
	UpdatedAt          time.Time       `json:"updatedAt"`
}

type BindingRequest struct {
	Enabled            bool            `json:"enabled"`
	Config             json.RawMessage `json:"config,omitempty"`
	GrantedPermissions []string        `json:"grantedPermissions,omitempty"`
	AllowedHosts       []string        `json:"allowedHosts,omitempty"`
}

type State struct {
	Installations map[string]Installation `json:"installations"`
	Bindings      map[string]Binding      `json:"bindings"`
}

type Repository interface {
	Load(context.Context) (State, error)
	Save(context.Context, State) error
}

type FileRepository struct {
	Path string
	mu   sync.Mutex
}

func (r *FileRepository) Load(ctx context.Context) (State, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return State{}, err
	}
	data, err := os.ReadFile(r.Path)
	if errors.Is(err, os.ErrNotExist) {
		return newState(), nil
	}
	if err != nil {
		return State{}, err
	}
	var state State
	if err = json.Unmarshal(data, &state); err != nil {
		return State{}, fmt.Errorf("plugin registry: %w", err)
	}
	if state.Installations == nil {
		state.Installations = map[string]Installation{}
	}
	if state.Bindings == nil {
		state.Bindings = map[string]Binding{}
	}
	return state, nil
}

func (r *FileRepository) Save(ctx context.Context, state State) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(r.Path), 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(r.Path), ".plugins-*.tmp")
	if err != nil {
		return err
	}
	name := file.Name()
	defer os.Remove(name)
	if err = file.Chmod(0600); err == nil {
		_, err = file.Write(data)
	}
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(name, r.Path)
}

func newState() State {
	return State{Installations: map[string]Installation{}, Bindings: map[string]Binding{}}
}
func bindingKey(serverID, pluginID string) string   { return serverID + "\x00" + pluginID }
func pluginRunKey(pluginID, serverID string) string { return pluginID + "\x00" + serverID }

type Runtime interface {
	Start(context.Context, Manifest, string, Host) (func(), error)
}
type Host struct {
	PluginID     string
	ServerID     string
	Root         string
	AllowedHosts []string
	InitError    error
	OnFailure    func(error)
	Permissions  map[string]bool
	Logger       Logger
	Config       ConfigAPI
	Storage      StorageAPI
	HTTP         HTTPAPI
	UI           *UIRegistry
	Events       *EventBus
	Commands     *CommandRegistry
	Player       PlayerAPI
	Binding      BindingAPI
	Query        QueryAPI
	Route        RouteAPI
	Server       ServerAPI
	Adapter      AdapterAPI
	Logs         LogsAPI
}
type Logger interface{ Log(level, message string) }

// RouteAPI 提供当前服务器相关的路由/连接配置只读视图。实现必须按服务器作用域过滤
// 并移除凭据字段，脚本不能通过参数读取其他服务器的拓扑。
type RouteAPI interface {
	List(context.Context, string) ([]map[string]any, error)
}

// ServerAPI 暴露当前服务器的状态与受控生命周期操作。实现只能作用于传入的
// serverID（由宿主注入），不能接受脚本指定的其他服务器。
type ServerAPI interface {
	Status(context.Context, string) (map[string]any, error)
	Start(context.Context, string) (map[string]any, error)
	Stop(context.Context, string) (map[string]any, error)
	Restart(context.Context, string) (map[string]any, error)
	Console(context.Context, string, string) (map[string]any, error)
	SendChat(context.Context, string, string) error
	RunCommand(context.Context, string, string, string) (map[string]any, error)
	// Backup 异步创建停服备份；Backups 返回备份列表；Restore 异步恢复指定备份。
	Backup(context.Context, string) (map[string]any, error)
	Backups(context.Context, string) ([]map[string]any, error)
	Restore(context.Context, string, string) (map[string]any, error)
	// Config/UpdateConfig 读写托管服务器运行配置（内存、JVM 参数等）；
	// Upgrade 按上游版本目录中的构建 ID 异步升级核心。
	Config(context.Context, string) (map[string]any, error)
	UpdateConfig(context.Context, string, int, int, []string) (map[string]any, error)
	Upgrade(context.Context, string, string, string, string) (map[string]any, error)
	// Delete 异步删除当前托管服务器（可选是否删除目录）；Install 按给定版本与
	// 运行参数创建并安装新的托管服务器，返回后台任务 ID。
	Delete(context.Context, string, bool) (map[string]any, error)
	Install(context.Context, map[string]any) (map[string]any, error)
	// Files/ReadFile/WriteFile 浏览与编辑当前托管服务器的文本文件；
	// Modules/SetModuleEnabled/DeleteModule 管理 plugins 或 mods 目录；
	// Bridge 返回只读 Bridge 聚合快照。
	Files(context.Context, string, string) (map[string]any, error)
	ReadFile(context.Context, string, string) (map[string]any, error)
	WriteFile(context.Context, string, string, string) (map[string]any, error)
	Modules(context.Context, string, string) ([]map[string]any, error)
	SetModuleEnabled(context.Context, string, string, string, bool) (map[string]any, error)
	DeleteModule(context.Context, string, string, string) error
	Bridge(context.Context, string, bool) (map[string]any, error)
	// LockBackup/DeleteBackup/SetBackupRetention 管理当前托管服务器的备份。
	LockBackup(context.Context, string, string, bool) (map[string]any, error)
	DeleteBackup(context.Context, string, string) error
	SetBackupRetention(context.Context, string, int) (map[string]any, error)
}

// LogsAPI 提供当前服务器作用域的运行日志只读查询。实现必须固定使用宿主
// 注入的 serverID，不允许脚本传入其他服务器 ID。
type LogsAPI interface {
	Query(context.Context, string, map[string]any) (map[string]any, error)
}

// AdapterAPI 暴露与当前服务器关联的 QQ 官方 Bot / OneBot 11 管理能力。实现必须
// 校验适配器或会话与当前服务器的关联，禁止读取或操作无关会话。
type AdapterAPI interface {
	List(context.Context, string) ([]map[string]any, error)
	Groups(context.Context, string, string) ([]map[string]any, error)
	Members(context.Context, string, string, string) ([]map[string]any, error)
	Send(context.Context, string, string, string, string, string) (string, error)
	Recall(context.Context, string, string, string, string, string) error
	Info(context.Context, string, string, string, string) (map[string]any, error)
	Friends(context.Context, string, string) ([]map[string]any, error)
	OneBot(context.Context, string, string, string, map[string]any) (map[string]any, error)
	// Start/Stop/Restart 异步控制已关联适配器的连接；Test 同步验证连接参数。
	Start(context.Context, string, string) (map[string]any, error)
	Stop(context.Context, string, string) (map[string]any, error)
	Restart(context.Context, string, string) (map[string]any, error)
	Test(context.Context, string, string) (map[string]any, error)
	// QQ 官方 Bot 扩展消息：Markdown、富媒体、图文卡片与 URL 媒体上传。
	SendMarkdown(context.Context, string, string, string, string, string, string) (string, error)
	SendMedia(context.Context, string, string, string, string, string, string) (string, error)
	SendCard(context.Context, string, string, string, string, map[string]any, string) (string, error)
	UploadMedia(context.Context, string, string, string, string, int, string) (map[string]any, error)
	// QQAction 执行 QQ 官方 Bot 高级管理动作（频道成员/权限/表情表态/私信/
	// Embed/Ark/媒体上传等），动作白名单与参数校验在适配器层完成。
	QQAction(context.Context, string, string, string, map[string]any) (any, error)
}
type ConfigAPI interface {
	Get(context.Context, string) (json.RawMessage, error)
	Set(context.Context, string, json.RawMessage) error
}
type StorageAPI interface {
	Get(context.Context, string) (json.RawMessage, error)
	Set(context.Context, string, json.RawMessage) error
	Delete(context.Context, string) error
}
type HTTPAPI interface {
	Do(context.Context, string, string, []byte) (int, []byte, error)
}
type HostFactory func(pluginID, serverID string, permissions []string, config json.RawMessage) Host
type ServerRepository interface {
	Get(context.Context, string, string) (model.Record, error)
}
type SourceInstaller interface {
	Install(context.Context, Source) (Installation, error)
}

type runningInstance struct {
	pluginID, serverID string
	stop               func()
}
type Manager struct {
	root       string
	repo       Repository
	runtime    Runtime
	host       HostFactory
	servers    ServerRepository
	limits     InstallLimits
	opMu       sync.Mutex // Serializes lifecycle and durable state transitions.
	mu         sync.Mutex // Protects only short reads and publication of state/instances.
	state      State
	running    map[string]*runningInstance
	events     *EventBus
	ui         *UIRegistry
	commands   *CommandRegistry
	logFailure func(pluginID, serverID string, err error)
	closed     bool
}

func NewManager(root string, repo Repository, runtime Runtime, host HostFactory, servers ...ServerRepository) (*Manager, error) {
	if root == "" || repo == nil {
		return nil, errors.New("plugin root and repository are required")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	state, err := repo.Load(context.Background())
	if err != nil {
		return nil, err
	}
	if state.Installations == nil {
		state.Installations = map[string]Installation{}
	}
	if state.Bindings == nil {
		state.Bindings = map[string]Binding{}
	}
	m := &Manager{root: root, repo: repo, runtime: runtime, host: host, state: state, running: map[string]*runningInstance{}, events: NewEventBus(), ui: NewUIRegistry(), commands: NewCommandRegistry()}
	if len(servers) > 0 {
		m.servers = servers[0]
	}
	m.events.SetAuthorizer(m.authorized)
	return m, nil
}
func (m *Manager) Events() *EventBus         { return m.events }
func (m *Manager) UI() *UIRegistry           { return m.ui }
func (m *Manager) PageRegistry() *UIRegistry { return m.ui }

func cloneState(s State) State {
	data, _ := json.Marshal(s)
	var result State
	_ = json.Unmarshal(data, &result)
	return result
}
func (m *Manager) snapshot() State { m.mu.Lock(); defer m.mu.Unlock(); return cloneState(m.state) }
func (m *Manager) commit(ctx context.Context, next State) error {
	if err := m.repo.Save(ctx, next); err != nil {
		return err
	}
	m.mu.Lock()
	m.state = next
	m.mu.Unlock()
	return nil
}
func (m *Manager) usable() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return errors.New("plugin manager is closed")
	}
	return nil
}
func (m *Manager) validateServer(ctx context.Context, serverID string) error {
	if serverID == "" {
		return errors.New("server id is required")
	}
	if m.servers == nil {
		return errors.New("server repository is unavailable")
	}
	server, err := m.servers.Get(ctx, "servers", serverID)
	if err != nil {
		return fmt.Errorf("server does not exist: %w", err)
	}
	if !server.Enabled {
		return errors.New("server is disabled")
	}
	return nil
}
func (m *Manager) authorized(pluginID, serverID string) bool {
	if serverID == "" {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	binding, ok := m.state.Bindings[bindingKey(serverID, pluginID)]
	return !m.closed && ok && binding.Enabled && binding.Status != StatusFailed && m.running[pluginRunKey(pluginID, serverID)] != nil
}
func (m *Manager) AuthorizePage(pluginID, pageID, serverID string) bool {
	if !m.authorized(pluginID, serverID) {
		return false
	}
	_, err := m.ui.GetForServer(pluginID, pageID, serverID)
	return err == nil
}

func (m *Manager) List(ctx context.Context) ([]Installation, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return m.ListAll(), nil
}
func (m *Manager) ListAll() []Installation {
	state := m.snapshot()
	out := make([]Installation, 0, len(state.Installations))
	for _, item := range state.Installations {
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Manifest.ID < out[j].Manifest.ID })
	return out
}
func (m *Manager) Get(ctx context.Context, id string) (Installation, error) {
	if err := ctx.Err(); err != nil {
		return Installation{}, err
	}
	return m.GetByID(id)
}
func (m *Manager) GetByID(id string) (Installation, error) {
	state := m.snapshot()
	item, ok := state.Installations[id]
	if !ok {
		return Installation{}, os.ErrNotExist
	}
	return item, nil
}

// SetFailureLogger is called at bootstrap, before serving lifecycle requests.
func (m *Manager) SetFailureLogger(log func(string, string, error)) { m.logFailure = log }

func (m *Manager) Install(ctx context.Context, source Source) (_ Installation, failure error) {
	installID := ""
	if m.logFailure != nil {
		defer func() {
			if failure != nil {
				m.logFailure(installID, "", failure)
			}
		}()
	}
	stage, err := stageSource(ctx, source, filepath.Join(m.root, ".staging"), m.limits)
	if err != nil {
		return Installation{}, err
	}
	installID = stage.manifest.ID
	defer stage.cleanup()
	m.opMu.Lock()
	defer m.opMu.Unlock()
	if err = m.usable(); err != nil {
		return Installation{}, err
	}
	previous := m.snapshot()
	id := stage.manifest.ID
	old, exists := previous.Installations[id]
	if exists && !source.Upgrade {
		return Installation{}, errors.New("plugin id is already installed; explicit upgrade is required")
	}
	if exists && compareVersions(stage.manifest.Version, old.Manifest.Version) <= 0 {
		return Installation{}, errors.New("upgrade version must be newer than the installed version")
	}
	m.mu.Lock()
	for _, instance := range m.running {
		if instance.pluginID == id {
			m.mu.Unlock()
			return Installation{}, errors.New("disable plugin instances before upgrading")
		}
	}
	m.mu.Unlock()
	proposed := cloneState(previous)
	now := time.Now().UTC()
	created := now
	if exists {
		created = old.InstalledAt
	}
	target := filepath.Join(m.root, id)
	installed := Installation{Manifest: stage.manifest, SourcePath: source.Path, InstallDir: target, Status: StatusInstalled, InstalledAt: created, UpdatedAt: now}
	proposed.Installations[id] = installed
	if err = validateDependencies(proposed, id); err != nil {
		return Installation{}, err
	}
	// An upgrade can revoke grants, but never adds grants for new permissions.
	for key, binding := range proposed.Bindings {
		if binding.PluginID == id {
			binding.GrantedPermissions = grantedIntersection(stage.manifest.Permissions, binding.GrantedPermissions)
			binding.Enabled = false
			binding.Status = StatusDisabled
			proposed.Bindings[key] = binding
		}
	}
	backup := target + ".previous"
	if _, err = os.Stat(backup); err == nil {
		return Installation{}, errors.New("previous plugin upgrade cleanup is pending")
	}
	if exists {
		if err = os.Rename(target, backup); err != nil {
			return Installation{}, err
		}
	}
	if err = os.Rename(stage.Root, target); err != nil {
		if exists {
			_ = os.Rename(backup, target)
		}
		return Installation{}, err
	}
	if err = m.commit(ctx, proposed); err != nil {
		_ = os.RemoveAll(target)
		if exists {
			_ = os.Rename(backup, target)
		}
		return Installation{}, err
	}
	if exists {
		_ = os.RemoveAll(backup)
	}
	return installed, nil
}

func validateDependencies(state State, id string) error {
	_, err := dependencyOrder(state, id)
	return err
}
func dependencyOrder(state State, id string) ([]string, error) {
	visiting, visited := map[string]bool{}, map[string]bool{}
	var order []string
	var visit func(string) error
	visit = func(current string) error {
		if visiting[current] {
			return fmt.Errorf("dependency cycle at %s", current)
		}
		if visited[current] {
			return nil
		}
		item, ok := state.Installations[current]
		if !ok {
			return fmt.Errorf("required dependency %s is missing", current)
		}
		visiting[current] = true
		for _, dep := range item.Manifest.Dependencies {
			installed, ok := state.Installations[dep.ID]
			if !ok {
				if dep.Required {
					return fmt.Errorf("required dependency %s is missing", dep.ID)
				}
				continue
			}
			if !versionMatches(installed.Manifest.Version, dep.Version) {
				return fmt.Errorf("dependency %s version %s does not satisfy %s", dep.ID, installed.Manifest.Version, dep.Version)
			}
			if dep.Required {
				if err := visit(dep.ID); err != nil {
					return err
				}
			}
		}
		delete(visiting, current)
		visited[current] = true
		order = append(order, current)
		return nil
	}
	if err := visit(id); err != nil {
		return nil, err
	}
	return order, nil
}
func grantedIntersection(declared, granted []string) []string {
	set := permissionSet(granted)
	var out []string
	for _, permission := range declared {
		if set[permission] {
			out = append(out, permission)
		}
	}
	sort.Strings(out)
	return out
}

func (m *Manager) Enable(ctx context.Context, id string) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	if err := m.usable(); err != nil {
		return err
	}
	next := m.snapshot()
	item, ok := next.Installations[id]
	if !ok {
		return os.ErrNotExist
	}
	if err := validateDependencies(next, id); err != nil {
		return err
	}
	item.Status = StatusEnabled
	item.Error = ""
	item.UpdatedAt = time.Now().UTC()
	next.Installations[id] = item
	return m.commit(ctx, next)
}

// EnableForServer starts one plugin instance for a server. It re-enables the
// binding when the caller already holds an explicit grant, so an operator can
// restart a plugin that was isolated by the failure circuit breaker without
// re-entering the whole grant form.
func (m *Manager) EnableForServer(ctx context.Context, serverID, id string) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	if err := m.usable(); err != nil {
		return err
	}
	previous := m.snapshot()
	binding, ok := previous.Bindings[bindingKey(serverID, id)]
	if !ok {
		return errors.New("plugin is not bound to this server")
	}
	if !binding.Enabled || binding.Status == StatusFailed {
		next := cloneState(previous)
		binding.Enabled = true
		binding.Error = ""
		binding.UpdatedAt = time.Now().UTC()
		next.Bindings[bindingKey(serverID, id)] = binding
		if err := m.commit(ctx, next); err != nil {
			return err
		}
	}
	return m.startOrDisable(ctx, serverID, id)
}

// Keep persisted state consistent when no instance was successfully started.
// Even if the HTTP request was canceled, record the failure before returning.
func (m *Manager) startOrDisable(ctx context.Context, serverID, id string) error {
	err := m.start(ctx, serverID, id)
	if err == nil {
		return nil
	}
	if m.logFailure != nil {
		m.logFailure(id, serverID, err)
	}
	if len(m.instances(id, serverID)) != 0 {
		return err
	}
	next := m.snapshot()
	key := bindingKey(serverID, id)
	binding, ok := next.Bindings[key]
	if !ok {
		return err
	}
	binding.Enabled = false
	binding.Status = StatusFailed
	binding.Error = err.Error()
	binding.Failures++
	binding.UpdatedAt = time.Now().UTC()
	next.Bindings[key] = binding
	return errors.Join(err, m.commit(context.WithoutCancel(ctx), next))
}

// enableLocked is retained for package-local compatibility. Lifecycle callers use opMu.
func (m *Manager) enableLocked(ctx context.Context, id, serverID string, _ map[string]bool, _ map[string]bool) error {
	return m.start(ctx, serverID, id)
}
func (m *Manager) start(ctx context.Context, serverID, id string) error {
	if err := m.usable(); err != nil {
		return err
	}
	if err := m.validateServer(ctx, serverID); err != nil {
		return err
	}
	previous := m.snapshot()
	order, err := dependencyOrder(previous, id)
	if err != nil {
		return err
	}
	for _, pluginID := range order {
		binding, ok := previous.Bindings[bindingKey(serverID, pluginID)]
		if !ok || !binding.Enabled {
			return fmt.Errorf("plugin %s is not enabled for server %s", pluginID, serverID)
		}
	}
	if m.runtime == nil {
		return errors.New("plugin runtime unavailable")
	}
	var started []*runningInstance
	next := cloneState(previous)
	rollback := func() {
		for i := len(started) - 1; i >= 0; i-- {
			m.stopInstance(started[i])
		}
	}
	for _, pluginID := range order {
		key := pluginRunKey(pluginID, serverID)
		m.mu.Lock()
		existing := m.running[key]
		m.mu.Unlock()
		if existing != nil {
			continue
		}
		item := previous.Installations[pluginID]
		binding := previous.Bindings[bindingKey(serverID, pluginID)]
		configValues := mergeConfigSchemaDefaults(item.Manifest.ConfigSchema, binding.Config)
		if len(configValues) > 0 && (!json.Valid(configValues) || !strings.HasPrefix(strings.TrimSpace(string(configValues)), "{")) {
			rollback()
			return errors.New("plugin config must be an object")
		}
		permissions := grantedIntersection(item.Manifest.Permissions, binding.GrantedPermissions)
		host := Host{}
		if m.host != nil {
			host = m.host(pluginID, serverID, permissions, configValues)
		}
		instance := &runningInstance{pluginID: pluginID, serverID: serverID}
		host.PluginID = pluginID
		host.ServerID = serverID
		host.Root = item.InstallDir
		host.AllowedHosts = append([]string(nil), binding.AllowedHosts...)
		if host.InitError != nil {
			rollback()
			return fmt.Errorf("initialize plugin %s: %w", pluginID, host.InitError)
		}
		host.Permissions = permissionSet(permissions)
		host.Events = m.events
		host.UI = m.ui
		host.Commands = m.commands
		host.OnFailure = func(failure error) { go m.runtimeFailed(instance, failure) }
		stop, startErr := m.runtime.Start(ctx, item.Manifest, filepath.Join(item.InstallDir, item.Manifest.Entry), host)
		if startErr != nil {
			m.events.UnsubscribePluginServer(pluginID, serverID)
			m.ui.UnregisterPluginServer(pluginID, serverID)
			m.commands.UnregisterPluginServer(pluginID, serverID)
			rollback()
			return fmt.Errorf("start plugin %s: %w", pluginID, startErr)
		}
		if stop == nil {
			m.events.UnsubscribePluginServer(pluginID, serverID)
			m.ui.UnregisterPluginServer(pluginID, serverID)
			m.commands.UnregisterPluginServer(pluginID, serverID)
			rollback()
			return errors.New("plugin runtime returned no stop function")
		}
		instance.stop = stop
		started = append(started, instance)
		binding.Status = StatusEnabled
		binding.Error = ""
		binding.Failures = 0
		binding.UpdatedAt = time.Now().UTC()
		next.Bindings[bindingKey(serverID, pluginID)] = binding
		item.Status = StatusEnabled
		item.Error = ""
		item.UpdatedAt = time.Now().UTC()
		next.Installations[pluginID] = item
	}
	if err = m.commit(ctx, next); err != nil {
		rollback()
		return err
	}
	m.mu.Lock()
	for _, instance := range started {
		m.running[pluginRunKey(instance.pluginID, instance.serverID)] = instance
	}
	m.mu.Unlock()
	return nil
}
func (m *Manager) stopInstance(instance *runningInstance) {
	m.mu.Lock()
	key := pluginRunKey(instance.pluginID, instance.serverID)
	if m.running[key] == instance {
		delete(m.running, key)
	}
	m.mu.Unlock()
	m.events.UnsubscribePluginServer(instance.pluginID, instance.serverID)
	m.ui.UnregisterPluginServer(instance.pluginID, instance.serverID)
	m.commands.UnregisterPluginServer(instance.pluginID, instance.serverID)
	if instance.stop != nil {
		instance.stop()
	}
}
func (m *Manager) runtimeFailed(instance *runningInstance, failure error) {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.mu.Lock()
	active := m.running[pluginRunKey(instance.pluginID, instance.serverID)] == instance
	m.mu.Unlock()
	if !active {
		return
	}
	next := m.snapshot()
	binding := next.Bindings[bindingKey(instance.serverID, instance.pluginID)]
	binding.Enabled = false
	binding.Status = StatusFailed
	binding.Failures++
	binding.Error = failure.Error()
	if m.logFailure != nil {
		m.logFailure(instance.pluginID, instance.serverID, failure)
	}
	binding.UpdatedAt = time.Now().UTC()
	next.Bindings[bindingKey(instance.serverID, instance.pluginID)] = binding
	if err := m.commit(context.Background(), next); err != nil {
		m.mu.Lock()
		m.state = next
		m.mu.Unlock()
	}
	m.stopInstance(instance)
}
func (m *Manager) StartEnabled(ctx context.Context) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	state := m.snapshot()
	keys := make([]string, 0, len(state.Bindings))
	for key, binding := range state.Bindings {
		if binding.Enabled {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	var failures []error
	for _, key := range keys {
		binding := state.Bindings[key]
		if err := m.startOrDisable(ctx, binding.ServerID, binding.PluginID); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (m *Manager) Disable(ctx context.Context, id string) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	next := m.snapshot()
	item, ok := next.Installations[id]
	if !ok {
		return os.ErrNotExist
	}
	item.Status = StatusDisabled
	item.UpdatedAt = time.Now().UTC()
	next.Installations[id] = item
	for key, binding := range next.Bindings {
		if binding.PluginID == id {
			binding.Enabled = false
			binding.Status = StatusDisabled
			binding.UpdatedAt = time.Now().UTC()
			next.Bindings[key] = binding
		}
	}
	if err := m.commit(ctx, next); err != nil {
		return err
	}
	for _, instance := range m.instances(id, "") {
		m.stopInstance(instance)
	}
	return nil
}
func (m *Manager) DisableForServer(ctx context.Context, serverID, id string) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	next := m.snapshot()
	binding, ok := next.Bindings[bindingKey(serverID, id)]
	if !ok {
		return os.ErrNotExist
	}
	binding.Enabled = false
	binding.Status = StatusDisabled
	binding.UpdatedAt = time.Now().UTC()
	next.Bindings[bindingKey(serverID, id)] = binding
	if err := m.commit(ctx, next); err != nil {
		return err
	}
	for _, instance := range m.instances(id, serverID) {
		m.stopInstance(instance)
	}
	return nil
}
func (m *Manager) instances(id, serverID string) []*runningInstance {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*runningInstance
	for _, instance := range m.running {
		if instance.pluginID == id && (serverID == "" || instance.serverID == serverID) {
			out = append(out, instance)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].serverID < out[j].serverID })
	return out
}

// Restore the last running binding after a transient reload failure. If
// restarting also fails, the binding must not remain marked as running.
func (m *Manager) reloadInstance(ctx context.Context, instance *runningInstance) error {
	m.stopInstance(instance)
	err := m.start(ctx, instance.serverID, instance.pluginID)
	if err == nil {
		return nil
	}
	if m.logFailure != nil {
		m.logFailure(instance.pluginID, instance.serverID, err)
	}
	restore := m.startOrDisable(context.WithoutCancel(ctx), instance.serverID, instance.pluginID)
	return errors.Join(err, restore)
}
func (m *Manager) Reload(ctx context.Context, id string) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	if _, ok := m.snapshot().Installations[id]; !ok {
		return os.ErrNotExist
	}
	var failures []error
	for _, instance := range m.instances(id, "") {
		if err := m.reloadInstance(ctx, instance); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}
func (m *Manager) ReloadForServer(ctx context.Context, serverID, id string) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	state := m.snapshot()
	binding, ok := state.Bindings[bindingKey(serverID, id)]
	if !ok || !binding.Enabled {
		return errors.New("plugin is not enabled for this server")
	}
	for _, instance := range m.instances(id, serverID) {
		return m.reloadInstance(ctx, instance)
	}
	return m.startOrDisable(ctx, serverID, id)
}
func (m *Manager) Close() {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.mu.Lock()
	m.closed = true
	var instances []*runningInstance
	for _, instance := range m.running {
		instances = append(instances, instance)
	}
	m.mu.Unlock()
	for _, instance := range instances {
		m.stopInstance(instance)
	}
}

func (m *Manager) Bind(ctx context.Context, serverID, id string, request BindingRequest) (Binding, error) {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	if err := m.validateServer(ctx, serverID); err != nil {
		return Binding{}, err
	}
	previous := m.snapshot()
	item, ok := previous.Installations[id]
	if !ok {
		return Binding{}, os.ErrNotExist
	}
	if len(request.Config) > 1<<20 {
		return Binding{}, errors.New("binding config exceeds 1 MiB")
	}
	if len(request.Config) > 0 {
		var object map[string]any
		if err := json.Unmarshal(request.Config, &object); err != nil || object == nil {
			return Binding{}, errors.New("binding config must be a JSON object")
		}
	}
	declared := permissionSet(item.Manifest.Permissions)
	seen := map[string]bool{}
	for _, grant := range request.GrantedPermissions {
		if !declared[grant] {
			return Binding{}, fmt.Errorf("permission %q is not declared by plugin", grant)
		}
		if seen[grant] {
			return Binding{}, fmt.Errorf("duplicate permission %q", grant)
		}
		seen[grant] = true
	}
	hosts, err := normalizeAllowedHosts(request.AllowedHosts)
	if err != nil {
		return Binding{}, err
	}
	binding := Binding{ServerID: serverID, PluginID: id, Enabled: request.Enabled, Config: append(json.RawMessage(nil), request.Config...), GrantedPermissions: append([]string(nil), request.GrantedPermissions...), AllowedHosts: hosts, Status: StatusDisabled, UpdatedAt: time.Now().UTC()}
	sort.Strings(binding.GrantedPermissions)
	if binding.Enabled {
		binding.Status = StatusInstalled
	}
	next := cloneState(previous)
	next.Bindings[bindingKey(serverID, id)] = binding
	if err = m.commit(ctx, next); err != nil {
		return Binding{}, err
	}
	instances := m.instances(id, serverID)
	for _, instance := range instances {
		m.stopInstance(instance)
	}
	if request.Enabled && len(instances) > 0 {
		if err = m.start(ctx, serverID, id); err != nil {
			restoreErr := m.commit(context.Background(), previous)
			if restoreErr == nil {
				restoreErr = m.startOrDisable(context.Background(), serverID, id)
			}
			return Binding{}, errors.Join(err, restoreErr)
		}
	}
	return m.GetBindingByServer(serverID, id)
}
func normalizeAllowedHosts(hosts []string) ([]string, error) {
	if len(hosts) > 64 {
		return nil, errors.New("at most 64 network hosts may be granted")
	}
	out := make([]string, 0, len(hosts))
	seen := map[string]bool{}
	for _, host := range hosts {
		host = strings.ToLower(strings.TrimSpace(host))
		if host == "" || len(host) > 253 || strings.ContainsAny(host, "/:\\@*\x00 \t\r\n") {
			return nil, fmt.Errorf("invalid network host %q", host)
		}
		if !seen[host] {
			out = append(out, host)
			seen[host] = true
		}
	}
	sort.Strings(out)
	return out, nil
}
func (m *Manager) GetBinding(ctx context.Context, serverID, id string) (Binding, error) {
	if err := ctx.Err(); err != nil {
		return Binding{}, err
	}
	return m.GetBindingByServer(serverID, id)
}
func (m *Manager) GetBindingByServer(serverID, id string) (Binding, error) {
	state := m.snapshot()
	binding, ok := state.Bindings[bindingKey(serverID, id)]
	if !ok {
		return Binding{}, os.ErrNotExist
	}
	return binding, nil
}
func (m *Manager) ListBindings(ctx context.Context, serverID string) ([]Binding, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return m.ListBindingsByServer(serverID), nil
}
func (m *Manager) ListBindingsByServer(serverID string) []Binding {
	state := m.snapshot()
	out := []Binding{}
	for _, binding := range state.Bindings {
		if binding.ServerID == serverID {
			out = append(out, binding)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PluginID < out[j].PluginID })
	return out
}
func (m *Manager) Unbind(ctx context.Context, serverID, id string) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	next := m.snapshot()
	if _, ok := next.Bindings[bindingKey(serverID, id)]; !ok {
		return os.ErrNotExist
	}
	delete(next.Bindings, bindingKey(serverID, id))
	if err := m.commit(ctx, next); err != nil {
		return err
	}
	for _, instance := range m.instances(id, serverID) {
		m.stopInstance(instance)
	}
	return nil
}
func (m *Manager) Remove(ctx context.Context, id string) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	previous := m.snapshot()
	installed, ok := previous.Installations[id]
	if !ok {
		return os.ErrNotExist
	}
	for _, binding := range previous.Bindings {
		if binding.PluginID == id {
			return fmt.Errorf("plugin is bound to server %s", binding.ServerID)
		}
	}
	for otherID, other := range previous.Installations {
		if otherID == id {
			continue
		}
		for _, dependency := range other.Manifest.Dependencies {
			if dependency.ID == id && dependency.Required {
				return fmt.Errorf("plugin is required by %s", otherID)
			}
		}
	}
	target := filepath.Join(m.root, id)
	if filepath.Clean(installed.InstallDir) != target {
		return errors.New("plugin directory escapes installation root")
	}
	trash, err := os.MkdirTemp(m.root, ".removing-")
	if err != nil {
		return err
	}
	if err = os.Remove(trash); err != nil {
		return err
	}
	if err = os.Rename(target, trash); err != nil {
		return err
	}
	next := cloneState(previous)
	delete(next.Installations, id)
	if err = m.commit(ctx, next); err != nil {
		_ = os.Rename(trash, target)
		return err
	}
	return os.RemoveAll(trash)
}
func permissionSet(in []string) map[string]bool {
	out := map[string]bool{}
	for _, permission := range in {
		out[permission] = true
	}
	return out
}
