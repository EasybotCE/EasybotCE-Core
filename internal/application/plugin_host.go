package application

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	adaptertypes "easybot/internal/adapter/types"
	"easybot/internal/bridge"
	"easybot/internal/managedserver"
	"easybot/internal/model"
	"easybot/internal/plugin"
	"easybot/internal/rendering"
)

// PluginHostBackend wires the plugin guest APIs to application capabilities.
// Every call is scoped to the server the plugin runs under; the plugin cannot
// choose a different server.
type PluginHostBackend struct {
	Store         RenderContextStore
	Players       PlayerListProvider
	Routes        PluginRouteStore
	ServerRecords PluginServerStore
	Bridges       PluginBridgeRuntime
	Managed       PluginManagedRuntime
	Adapters      PluginAdapterRuntime
	Snapshots     PluginBridgeSnapshotReader
	LogQuery      PluginLogQuery
	Logger        *slog.Logger
}

// PluginRouteStore 读取路由记录；实现必须按 kind 返回记录而不附加全局缓存状态。
type PluginRouteStore interface {
	List(context.Context, string) ([]model.Record, error)
}

// PluginServerStore 提供服务器记录、适配器记录与服务器会话关联读取。
type PluginServerStore interface {
	Get(context.Context, string, string) (model.Record, error)
	ServerGroupDirectory(context.Context, string) ([]model.ServerSocialGroup, error)
	ServerSocialGroup(context.Context, string, string, string, string) (model.ServerSocialGroup, error)
}

// PluginBridgeRuntime 是桥接状态、广播与指令执行端口。
type PluginBridgeRuntime interface {
	Status(string) (bridge.Status, error)
	SendToChat(string, string) error
	RunCommand(context.Context, string, string, string) ([]byte, error)
}

// PluginManagedRuntime 是本机托管服务器进程管理端口。
type PluginManagedRuntime interface {
	List() ([]managedserver.Instance, error)
	Start(context.Context, string) error
	Stop(context.Context, string) error
	Restart(context.Context, string) error
	Command(string, string) error
	Backup(context.Context, string) (string, error)
	BackupDetails(string) ([]managedserver.BackupInfo, error)
	BackupPath(string, string) (string, error)
	Restore(context.Context, string, string) error
	RuntimeConfig(context.Context, string) (managedserver.RuntimeConfig, error)
	UpdateRuntimeConfig(context.Context, string, int, int, []string) (managedserver.RuntimeConfig, error)
	UpgradeToVersion(context.Context, string, string, string, string) error
	Delete(context.Context, string, bool) error
	StartInstall(context.Context, managedserver.InstallRequest) (managedserver.Job, error)
	ListModules(context.Context, string, string) ([]managedserver.ModuleFile, error)
	SetModuleEnabled(context.Context, string, string, string, bool) (managedserver.ModuleFile, error)
	DeleteModule(context.Context, string, string, string) error
	ListServerFiles(context.Context, string, string) (managedserver.ServerFileList, error)
	ReadServerFile(context.Context, string, string) (managedserver.ServerFileContent, error)
	WriteServerFile(context.Context, string, string, string) (managedserver.ServerFileContent, error)
	LockBackup(string, string, bool) error
	DeleteBackup(string, string) error
	SetBackupRetention(context.Context, string, int) error
}

// PluginBridgeSnapshotReader 读取当前服务器的只读 Bridge 聚合快照。
type PluginBridgeSnapshotReader interface {
	Read(context.Context, string, bool) (BridgeSnapshot, error)
}

// PluginLogQuery 按服务器作用域查询运行日志（持久化与内存缓冲合并）。
type PluginLogQuery interface {
	List(context.Context, model.LogFilter) (LogPage, error)
}

// PluginAdapterRuntime 是 QQ 官方 Bot / OneBot 11 管理端口。
type PluginAdapterRuntime interface {
	Start(context.Context, string) error
	Stop(context.Context, string) error
	Restart(context.Context, string) error
	Test(context.Context, string) (map[string]any, error)
	Status(string) (adaptertypes.Status, error)
	Groups(context.Context, string) ([]map[string]any, error)
	GroupMembers(context.Context, string, string) ([]model.Member, string, error)
	Send(context.Context, string, string, string, string) (string, error)
	SendMarkdown(context.Context, string, string, string, string, string) (string, error)
	SendMedia(context.Context, string, string, string, string, string) (string, error)
	SendCard(context.Context, string, string, string, map[string]any, string) (string, error)
	UploadMedia(context.Context, string, string, string, int, string) (map[string]any, error)
	QQAction(context.Context, string, string, map[string]any) (any, error)
	Recall(context.Context, string, string, string, string) error
	Info(context.Context, string, string, string) (map[string]any, error)
	Friends(context.Context, string) ([]map[string]any, error)
	Action(context.Context, string, string, map[string]any) (map[string]any, error)
}

func (b PluginHostBackend) Player() plugin.PlayerAPI   { return pluginPlayerAPI{b} }
func (b PluginHostBackend) Binding() plugin.BindingAPI { return pluginBindingAPI{b} }
func (b PluginHostBackend) Query() plugin.QueryAPI     { return pluginQueryAPI{b} }
func (b PluginHostBackend) Route() plugin.RouteAPI     { return pluginRouteAPI{b} }
func (b PluginHostBackend) Server() plugin.ServerAPI   { return pluginServerAPI{b} }
func (b PluginHostBackend) Adapter() plugin.AdapterAPI { return pluginAdapterAPI{b} }
func (b PluginHostBackend) Logs() plugin.LogsAPI       { return pluginLogsAPI{b} }

type pluginPlayerAPI struct{ backend PluginHostBackend }

func (a pluginPlayerAPI) Online(ctx context.Context, serverID string) ([]plugin.PlayerRef, error) {
	if a.backend.Players == nil {
		return []plugin.PlayerRef{}, nil
	}
	players, err := a.backend.Players.OnlinePlayers(ctx, serverID)
	if err != nil {
		return nil, err
	}
	out := make([]plugin.PlayerRef, 0, len(players))
	for _, player := range players {
		out = append(out, plugin.PlayerRef{ID: player.ID, Name: player.Name, Online: player.Online})
	}
	return out, nil
}

func (a pluginPlayerAPI) Trigger(ctx context.Context, serverID, platformType, accountID string) (*plugin.PlayerRef, error) {
	if a.backend.Store == nil {
		return nil, nil
	}
	playerUUID, playerName, bound, err := a.backend.Store.ServerPlayerBindingForAccount(ctx, serverID, platformType, accountID)
	if err != nil || !bound {
		return nil, err
	}
	return &plugin.PlayerRef{ID: playerUUID, Name: playerName, Online: true}, nil
}

type pluginBindingAPI struct{ backend PluginHostBackend }

func (a pluginBindingAPI) IsBound(ctx context.Context, serverID, platformType, accountID string) (bool, error) {
	if a.backend.Store == nil {
		return false, nil
	}
	_, _, bound, err := a.backend.Store.ServerPlayerBindingForAccount(ctx, serverID, platformType, accountID)
	return bound, err
}

// pluginQueryAPI exposes a small, read-only set of server facts. It never runs
// arbitrary commands; unknown keys are rejected so a plugin cannot probe for
// unintended data.
type pluginQueryAPI struct{ backend PluginHostBackend }

func (a pluginQueryAPI) Query(ctx context.Context, serverID, key string) (any, error) {
	switch key {
	case "serverName":
		if a.backend.Store == nil {
			return "", nil
		}
		return a.backend.Store.ServerName(ctx, serverID)
	case "onlineCount":
		if a.backend.Players == nil {
			return 0, nil
		}
		players, err := a.backend.Players.OnlinePlayers(ctx, serverID)
		if err != nil {
			return nil, err
		}
		return len(players), nil
	case "onlinePlayers":
		if a.backend.Players == nil {
			return []rendering.Player{}, nil
		}
		return a.backend.Players.OnlinePlayers(ctx, serverID)
	}
	return nil, errors.New("unsupported query key")
}

// toJSONMap 把带 json 标签的 Go 结构转成脚本友好的小写键名对象。
func toJSONMap(value any) (map[string]any, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// toJSONSlice 把带 json 标签的切片转成脚本友好的对象数组。
func toJSONSlice[T any](items []T) ([]map[string]any, error) {
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		row, err := toJSONMap(item)
		if err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, nil
}

// pluginRouteAPI 只返回当前服务器参与（作为来源或目标）的连接，并移除网关密钥。
// 插件不能通过参数读取其他服务器的路由。
type pluginRouteAPI struct{ backend PluginHostBackend }

func (a pluginRouteAPI) List(ctx context.Context, serverID string) ([]map[string]any, error) {
	if a.backend.Routes == nil || serverID == "" {
		return []map[string]any{}, nil
	}
	records, err := a.backend.Routes.List(ctx, "routes")
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(records))
	for _, record := range records {
		var route struct {
			bridge.Route
			Mode     string `json:"mode,omitempty"`
			Bind     string `json:"bind,omitempty"`
			Host     string `json:"host,omitempty"`
			Address  string `json:"address,omitempty"`
			Auth     string `json:"auth,omitempty"`
			Forward  string `json:"forward,omitempty"`
			Convert  bool   `json:"convert,omitempty"`
			Protocol int    `json:"protocol,omitempty"`
			Capture  *bool  `json:"capture,omitempty"`
		}
		if json.Unmarshal([]byte(record.Detail), &route) != nil {
			continue
		}
		if route.ServerID != serverID && route.Target != serverID {
			continue
		}
		kind := route.Kind
		if kind == "" {
			kind = "message"
		}
		events := route.Events
		if events == nil {
			events = []string{}
		}
		prefixes := route.ExcludePrefixes
		if prefixes == nil {
			prefixes = []string{}
		}
		row := map[string]any{
			"id":              record.ID,
			"type":            kind,
			"enabled":         record.Enabled,
			"serverId":        route.ServerID,
			"targetServerId":  route.Target,
			"adapterId":       route.AdapterID,
			"groupId":         route.GroupID,
			"direction":       route.Direction,
			"events":          events,
			"mcFormat":        route.MinecraftFmt,
			"socialFormat":    route.SocialFmt,
			"excludePrefixes": prefixes,
		}
		if kind == "player" {
			row["mode"] = route.Mode
			row["bind"] = route.Bind
			row["host"] = route.Host
			row["address"] = route.Address
			row["auth"] = route.Auth
			row["forward"] = route.Forward
			row["convert"] = route.Convert
			row["protocol"] = route.Protocol
			if route.Capture != nil {
				row["capture"] = *route.Capture
			}
		}
		out = append(out, row)
	}
	return out, nil
}

// pluginServerAPI 暴露当前服务器的状态与受控生命周期操作。所有操作只使用宿主
// 注入的 serverID；启动/停止/重启异步受理，避免长时间阻塞插件虚拟机。
type pluginServerAPI struct{ backend PluginHostBackend }

func serverDetailMode(detail string) string {
	var d struct {
		Mode string `json:"mode"`
	}
	_ = json.Unmarshal([]byte(detail), &d)
	return d.Mode
}

func (a pluginServerAPI) record(ctx context.Context, serverID string) (model.Record, error) {
	if a.backend.ServerRecords == nil {
		return model.Record{}, errors.New("服务器存储不可用")
	}
	return a.backend.ServerRecords.Get(ctx, "servers", serverID)
}

func (a pluginServerAPI) requireManaged(ctx context.Context, serverID string, needEnabled bool) error {
	if a.backend.Managed == nil {
		return errors.New("本机托管运行时不可用")
	}
	record, err := a.record(ctx, serverID)
	if err != nil {
		return err
	}
	if serverDetailMode(record.Detail) != "managed" {
		return errors.New("当前服务器为远程接入模式，不支持本机进程操作")
	}
	if needEnabled && !record.Enabled {
		return errors.New("服务器已停用")
	}
	return nil
}

func (a pluginServerAPI) background(serverID, operation string, timeout time.Duration, run func(context.Context) error) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		if err := run(ctx); err != nil && a.backend.Logger != nil {
			a.backend.Logger.Warn("插件请求的服务器操作失败", "server_id", serverID, "operation", operation, "error", err)
		}
	}()
}

func (a pluginServerAPI) Status(ctx context.Context, serverID string) (map[string]any, error) {
	record, err := a.record(ctx, serverID)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"serverId": serverID,
		"name":     record.Name,
		"enabled":  record.Enabled,
		"managed":  serverDetailMode(record.Detail) == "managed",
	}
	if a.backend.Bridges != nil {
		if status, err := a.backend.Bridges.Status(serverID); err == nil {
			if m, e := toJSONMap(status); e == nil {
				out["bridge"] = m
			}
		}
	}
	if a.backend.Managed != nil && out["managed"] == true {
		if list, err := a.backend.Managed.List(); err == nil {
			for _, instance := range list {
				if instance.ServerID != serverID {
					continue
				}
				if m, e := toJSONMap(instance); e == nil {
					out["instance"] = m
				}
				break
			}
		}
	}
	return out, nil
}

func (a pluginServerAPI) Start(ctx context.Context, serverID string) (map[string]any, error) {
	if err := a.requireManaged(ctx, serverID, true); err != nil {
		return nil, err
	}
	a.background(serverID, "start", 30*time.Second, func(c context.Context) error { return a.backend.Managed.Start(c, serverID) })
	return map[string]any{"accepted": true, "async": true, "operation": "start", "serverId": serverID}, nil
}

func (a pluginServerAPI) Stop(ctx context.Context, serverID string) (map[string]any, error) {
	if err := a.requireManaged(ctx, serverID, false); err != nil {
		return nil, err
	}
	a.background(serverID, "stop", 30*time.Second, func(c context.Context) error { return a.backend.Managed.Stop(c, serverID) })
	return map[string]any{"accepted": true, "async": true, "operation": "stop", "serverId": serverID}, nil
}

func (a pluginServerAPI) Restart(ctx context.Context, serverID string) (map[string]any, error) {
	if err := a.requireManaged(ctx, serverID, true); err != nil {
		return nil, err
	}
	a.background(serverID, "restart", 45*time.Second, func(c context.Context) error { return a.backend.Managed.Restart(c, serverID) })
	return map[string]any{"accepted": true, "async": true, "operation": "restart", "serverId": serverID}, nil
}

// Console 在托管服务器上写入进程标准输入，在远程接入服务器上通过 Bridge
// RUN_COMMAND 以控制台身份执行。它不经过宿主 shell。
func (a pluginServerAPI) Console(ctx context.Context, serverID, command string) (map[string]any, error) {
	command = strings.TrimSpace(command)
	if command == "" || len(command) > 1000 || strings.ContainsAny(command, "\r\n") {
		return nil, errors.New("指令必须为 1-1000 字节的单行文本")
	}
	record, err := a.record(ctx, serverID)
	if err != nil {
		return nil, err
	}
	if !record.Enabled {
		return nil, errors.New("服务器已停用")
	}
	if serverDetailMode(record.Detail) == "managed" {
		if a.backend.Managed == nil {
			return nil, errors.New("本机托管运行时不可用")
		}
		if err := a.backend.Managed.Command(serverID, command); err != nil {
			return nil, err
		}
		return map[string]any{"serverId": serverID, "command": command, "accepted": true, "target": "managed-process"}, nil
	}
	if a.backend.Bridges == nil {
		return nil, errors.New("Bridge 运行时不可用")
	}
	output, err := a.backend.Bridges.RunCommand(ctx, serverID, "", command)
	if err != nil {
		return nil, err
	}
	return map[string]any{"serverId": serverID, "command": command, "output": readableConsoleOutput(output)}, nil
}

func (a pluginServerAPI) SendChat(ctx context.Context, serverID, text string) error {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > 2000 {
		return errors.New("聊天文本必须为 1-2000 字节")
	}
	record, err := a.record(ctx, serverID)
	if err != nil {
		return err
	}
	if !record.Enabled {
		return errors.New("服务器已停用")
	}
	if a.backend.Bridges == nil {
		return errors.New("Bridge 运行时不可用")
	}
	return a.backend.Bridges.SendToChat(serverID, text)
}

func (a pluginServerAPI) RunCommand(ctx context.Context, serverID, playerName, command string) (map[string]any, error) {
	command = strings.TrimSpace(command)
	if command == "" || len(command) > 1000 || strings.ContainsAny(command, "\r\n") {
		return nil, errors.New("指令必须为 1-1000 字节的单行文本")
	}
	playerName = strings.TrimSpace(playerName)
	if len(playerName) > 64 || strings.ContainsAny(playerName, "\r\n") {
		return nil, errors.New("玩家名无效")
	}
	record, err := a.record(ctx, serverID)
	if err != nil {
		return nil, err
	}
	if !record.Enabled {
		return nil, errors.New("服务器已停用")
	}
	if a.backend.Bridges == nil {
		return nil, errors.New("Bridge 运行时不可用")
	}
	output, err := a.backend.Bridges.RunCommand(ctx, serverID, playerName, command)
	if err != nil {
		return nil, err
	}
	return map[string]any{"serverId": serverID, "playerName": playerName, "command": command, "output": readableConsoleOutput(output)}, nil
}

// Backup 异步创建停服备份。备份会先停止托管服务器，可能耗时较长，因此仅返回
// 已受理；完成后可用 Backups 查看结果。
func (a pluginServerAPI) Backup(ctx context.Context, serverID string) (map[string]any, error) {
	if err := a.requireManaged(ctx, serverID, false); err != nil {
		return nil, err
	}
	a.background(serverID, "backup", 10*time.Minute, func(c context.Context) error {
		_, err := a.backend.Managed.Backup(c, serverID)
		return err
	})
	return map[string]any{"accepted": true, "async": true, "operation": "backup", "serverId": serverID}, nil
}

func (a pluginServerAPI) Backups(ctx context.Context, serverID string) ([]map[string]any, error) {
	if err := a.requireManaged(ctx, serverID, false); err != nil {
		return nil, err
	}
	if a.backend.Managed == nil {
		return nil, errors.New("本机托管运行时不可用")
	}
	items, err := a.backend.Managed.BackupDetails(serverID)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		if m, e := toJSONMap(item); e == nil {
			out = append(out, m)
		}
	}
	return out, nil
}

// Restore 异步恢复指定备份（仅 .zip 文件名），内部会先停止服务器并在完成后替换
// 目录；成功后需重新 Start。
func (a pluginServerAPI) Restore(ctx context.Context, serverID, file string) (map[string]any, error) {
	if err := a.requireManaged(ctx, serverID, false); err != nil {
		return nil, err
	}
	file = strings.TrimSpace(file)
	if file == "" || filepath.Base(file) != file || !strings.HasSuffix(strings.ToLower(file), ".zip") {
		return nil, errors.New("备份文件名必须是 .zip 且不含目录")
	}
	if a.backend.Managed == nil {
		return nil, errors.New("本机托管运行时不可用")
	}
	if _, err := a.backend.Managed.BackupPath(serverID, file); err != nil {
		return nil, err
	}
	a.background(serverID, "restore", 10*time.Minute, func(c context.Context) error {
		return a.backend.Managed.Restore(c, serverID, file)
	})
	return map[string]any{"accepted": true, "async": true, "operation": "restore", "file": file, "serverId": serverID}, nil
}

// Config 返回托管服务器的运行配置；UpdateConfig 持久化新的内存范围与 JVM 参数，
// 需要重启托管进程后生效。两者均不返回 Bridge token 或绝对路径。
func (a pluginServerAPI) Config(ctx context.Context, serverID string) (map[string]any, error) {
	if err := a.requireManaged(ctx, serverID, false); err != nil {
		return nil, err
	}
	if a.backend.Managed == nil {
		return nil, errors.New("本机托管运行时不可用")
	}
	config, err := a.backend.Managed.RuntimeConfig(ctx, serverID)
	if err != nil {
		return nil, err
	}
	return toJSONMap(config)
}

func (a pluginServerAPI) UpdateConfig(ctx context.Context, serverID string, minMemoryMB, maxMemoryMB int, jvmArgs []string) (map[string]any, error) {
	if err := a.requireManaged(ctx, serverID, false); err != nil {
		return nil, err
	}
	if a.backend.Managed == nil {
		return nil, errors.New("本机托管运行时不可用")
	}
	config, err := a.backend.Managed.UpdateRuntimeConfig(ctx, serverID, minMemoryMB, maxMemoryMB, jvmArgs)
	if err != nil {
		return nil, err
	}
	row, err := toJSONMap(config)
	if err != nil {
		return nil, err
	}
	row["requiresRestart"] = true
	return row, nil
}

// Upgrade 按上游版本目录中的构建 ID 异步升级托管服务器核心；版本解析与备份
// 下载可能耗时较长，仅返回已受理，结果可通过服务器状态与日志查看。
func (a pluginServerAPI) Upgrade(ctx context.Context, serverID, core, minecraftVersion, versionID string) (map[string]any, error) {
	if err := a.requireManaged(ctx, serverID, false); err != nil {
		return nil, err
	}
	versionID = strings.TrimSpace(versionID)
	if versionID == "" {
		return nil, errors.New("缺少升级版本 ID")
	}
	a.background(serverID, "upgrade", 30*time.Minute, func(c context.Context) error {
		return a.backend.Managed.UpgradeToVersion(c, serverID, core, minecraftVersion, versionID)
	})
	return map[string]any{"accepted": true, "async": true, "operation": "upgrade", "serverId": serverID, "versionId": versionID}, nil
}

func optionString(options map[string]any, key string) string {
	value, _ := options[key].(string)
	return strings.TrimSpace(value)
}

func optionInt(options map[string]any, key string) int {
	switch value := options[key].(type) {
	case int:
		return value
	case int64:
		return int(value)
	case float64:
		return int(value)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(value))
		return n
	}
	return 0
}

func optionBool(options map[string]any, key string) bool {
	switch value := options[key].(type) {
	case bool:
		return value
	case string:
		parsed, _ := strconv.ParseBool(strings.TrimSpace(value))
		return parsed
	}
	return false
}

func optionStrings(options map[string]any, key string) []string {
	items, ok := options[key].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if value, ok := item.(string); ok {
			out = append(out, value)
		}
	}
	return out
}

// Delete 异步删除当前托管服务器；deleteFiles 为 true 时同时删除服务器目录。
func (a pluginServerAPI) Delete(ctx context.Context, serverID string, deleteFiles bool) (map[string]any, error) {
	if err := a.requireManaged(ctx, serverID, false); err != nil {
		return nil, err
	}
	if a.backend.Managed == nil {
		return nil, errors.New("本机托管运行时不可用")
	}
	a.background(serverID, "delete", 30*time.Second, func(c context.Context) error {
		return a.backend.Managed.Delete(c, serverID, deleteFiles)
	})
	return map[string]any{"accepted": true, "async": true, "operation": "delete", "serverId": serverID, "deleteFiles": deleteFiles}, nil
}

// Install 创建新的托管服务器记录并启动安装任务，返回 jobId 与 serverId。版本对象
// 需包含 id/core/minecraftVersion/downloadUrl 等字段；下载地址仍受核心上游域名限制。
func (a pluginServerAPI) Install(ctx context.Context, options map[string]any) (map[string]any, error) {
	if a.backend.Managed == nil {
		return nil, errors.New("本机托管运行时不可用")
	}
	name := optionString(options, "name")
	subdirectory := optionString(options, "subdirectory")
	core := strings.ToLower(optionString(options, "core"))
	minecraftVersion := optionString(options, "minecraftVersion")
	if name == "" || subdirectory == "" || core == "" || minecraftVersion == "" {
		return nil, errors.New("安装需要 name、subdirectory、core 与 minecraftVersion")
	}
	rawVersion, ok := options["version"].(map[string]any)
	if !ok || len(rawVersion) == 0 {
		return nil, errors.New("version 必须是包含 id/core/minecraftVersion/downloadUrl 的对象")
	}
	encoded, err := json.Marshal(rawVersion)
	if err != nil {
		return nil, err
	}
	var version managedserver.Version
	if err := json.Unmarshal(encoded, &version); err != nil {
		return nil, errors.New("version 字段格式无效")
	}
	if version.ID == "" || version.Download == "" {
		return nil, errors.New("version 缺少 id 或 downloadUrl")
	}
	req := managedserver.InstallRequest{
		Server:           model.Record{Kind: "servers", Name: name, Enabled: true, Detail: "{}"},
		Core:             core,
		MinecraftVersion: minecraftVersion,
		Version:          version,
		Subdirectory:     subdirectory,
		Vendor:           optionString(options, "javaVendor"),
		MinMemory:        optionInt(options, "minMemoryMb"),
		MaxMemory:        optionInt(options, "maxMemoryMb"),
		JVMArgs:          optionStrings(options, "jvmArgs"),
		EULAAccepted:     optionBool(options, "eulaAccepted"),
	}
	if req.Vendor == "" {
		req.Vendor = "temurin"
	}
	job, err := a.backend.Managed.StartInstall(ctx, req)
	if err != nil {
		return nil, err
	}
	return map[string]any{"accepted": true, "jobId": job.ID, "serverId": job.ServerID, "state": job.State, "stage": job.Stage}, nil
}

// Files/ReadFile/WriteFile 只在本机托管服务器上浏览与编辑文本文件；远程接入
// 服务器没有本机目录。路径、扩展名、大小与 UTF-8 校验由托管管理器执行。
func (a pluginServerAPI) Files(ctx context.Context, serverID, path string) (map[string]any, error) {
	if err := a.requireManaged(ctx, serverID, false); err != nil {
		return nil, err
	}
	list, err := a.backend.Managed.ListServerFiles(ctx, serverID, path)
	if err != nil {
		return nil, err
	}
	return toJSONMap(list)
}

func (a pluginServerAPI) ReadFile(ctx context.Context, serverID, path string) (map[string]any, error) {
	if err := a.requireManaged(ctx, serverID, false); err != nil {
		return nil, err
	}
	content, err := a.backend.Managed.ReadServerFile(ctx, serverID, path)
	if err != nil {
		return nil, err
	}
	return toJSONMap(content)
}

func (a pluginServerAPI) WriteFile(ctx context.Context, serverID, path, content string) (map[string]any, error) {
	if err := a.requireManaged(ctx, serverID, false); err != nil {
		return nil, err
	}
	written, err := a.backend.Managed.WriteServerFile(ctx, serverID, path, content)
	if err != nil {
		return nil, err
	}
	return toJSONMap(written)
}

// Modules/SetModuleEnabled/DeleteModule 管理当前托管服务器的 plugins 或 mods
// 目录；远程接入服务器返回错误。变更在服务端重启后生效。
func (a pluginServerAPI) Modules(ctx context.Context, serverID, kind string) ([]map[string]any, error) {
	if err := a.requireManaged(ctx, serverID, false); err != nil {
		return nil, err
	}
	items, err := a.backend.Managed.ListModules(ctx, serverID, kind)
	if err != nil {
		return nil, err
	}
	return toJSONSlice(items)
}

func (a pluginServerAPI) SetModuleEnabled(ctx context.Context, serverID, kind, name string, enabled bool) (map[string]any, error) {
	if err := a.requireManaged(ctx, serverID, false); err != nil {
		return nil, err
	}
	file, err := a.backend.Managed.SetModuleEnabled(ctx, serverID, kind, name, enabled)
	if err != nil {
		return nil, err
	}
	return toJSONMap(file)
}

func (a pluginServerAPI) DeleteModule(ctx context.Context, serverID, kind, name string) error {
	if err := a.requireManaged(ctx, serverID, false); err != nil {
		return err
	}
	return a.backend.Managed.DeleteModule(ctx, serverID, kind, name)
}

// Bridge 返回当前服务器的只读 Bridge 聚合快照（连接、能力、画像、扩展、玩家），
// 不包含令牌。远程与托管服务器均可读取；refresh 为 true 时跳过短期缓存。
func (a pluginServerAPI) Bridge(ctx context.Context, serverID string, refresh bool) (map[string]any, error) {
	if a.backend.Snapshots == nil {
		return nil, errors.New("Bridge 快照服务不可用")
	}
	snapshot, err := a.backend.Snapshots.Read(ctx, serverID, refresh)
	if err != nil {
		return nil, err
	}
	return toJSONMap(snapshot)
}

// LockBackup/DeleteBackup/SetBackupRetention 管理当前托管服务器的备份；已锁定
// 的备份无法删除，保留数量限制为 1 到 100。
func (a pluginServerAPI) LockBackup(ctx context.Context, serverID, name string, locked bool) (map[string]any, error) {
	if err := a.requireManaged(ctx, serverID, false); err != nil {
		return nil, err
	}
	if err := a.backend.Managed.LockBackup(serverID, name, locked); err != nil {
		return nil, err
	}
	return map[string]any{"name": name, "locked": locked}, nil
}

func (a pluginServerAPI) DeleteBackup(ctx context.Context, serverID, name string) error {
	if err := a.requireManaged(ctx, serverID, false); err != nil {
		return err
	}
	return a.backend.Managed.DeleteBackup(serverID, name)
}

func (a pluginServerAPI) SetBackupRetention(ctx context.Context, serverID string, retention int) (map[string]any, error) {
	if err := a.requireManaged(ctx, serverID, false); err != nil {
		return nil, err
	}
	if err := a.backend.Managed.SetBackupRetention(ctx, serverID, retention); err != nil {
		return nil, err
	}
	return map[string]any{"backupRetention": retention}, nil
}

// pluginAdapterAPI 暴露与当前服务器关联的适配器与会话能力。只有与当前服务器
// 建立关联的适配器或会话才可被查询和操作。
type pluginAdapterAPI struct{ backend PluginHostBackend }

func (a pluginAdapterAPI) linked(ctx context.Context, serverID string) ([]model.ServerSocialGroup, error) {
	if a.backend.ServerRecords == nil {
		return nil, errors.New("服务器存储不可用")
	}
	rows, err := a.backend.ServerRecords.ServerGroupDirectory(ctx, serverID)
	if err != nil {
		return nil, err
	}
	out := make([]model.ServerSocialGroup, 0, len(rows))
	for _, row := range rows {
		if row.Linked {
			out = append(out, row)
		}
	}
	return out, nil
}

func (a pluginAdapterAPI) requireAdapterLinked(ctx context.Context, serverID, adapterID string) error {
	if adapterID == "" {
		return errors.New("适配器 ID 不能为空")
	}
	rows, err := a.linked(ctx, serverID)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if row.AdapterID == adapterID {
			return nil
		}
	}
	return errors.New("适配器未关联当前服务器")
}

func (a pluginAdapterAPI) requireConversation(ctx context.Context, serverID, adapterID, peerType, peerID string) error {
	if a.backend.ServerRecords == nil {
		return errors.New("服务器存储不可用")
	}
	if peerID == "" || len(peerID) > 128 {
		return errors.New("会话 ID 无效")
	}
	if _, err := a.backend.ServerRecords.ServerSocialGroup(ctx, serverID, adapterID, peerType, peerID); err != nil {
		return errors.New("会话未关联当前服务器")
	}
	return nil
}

func (a pluginAdapterAPI) runtime() (PluginAdapterRuntime, error) {
	if a.backend.Adapters == nil {
		return nil, errors.New("适配器运行时不可用")
	}
	return a.backend.Adapters, nil
}

func (a pluginAdapterAPI) List(ctx context.Context, serverID string) ([]map[string]any, error) {
	rows, err := a.linked(ctx, serverID)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	out := []map[string]any{}
	for _, row := range rows {
		if seen[row.AdapterID] {
			continue
		}
		seen[row.AdapterID] = true
		if a.backend.ServerRecords == nil {
			continue
		}
		record, err := a.backend.ServerRecords.Get(ctx, "adapters", row.AdapterID)
		if err != nil {
			continue
		}
		var detail struct {
			AdapterType string `json:"adapterType"`
		}
		_ = json.Unmarshal([]byte(record.Detail), &detail)
		item := map[string]any{"id": record.ID, "name": record.Name, "type": detail.AdapterType, "enabled": record.Enabled}
		if a.backend.Adapters != nil {
			if status, err := a.backend.Adapters.Status(record.ID); err == nil {
				if m, e := toJSONMap(status); e == nil {
					item["status"] = m
				}
			}
		}
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i]["id"].(string) < out[j]["id"].(string)
	})
	return out, nil
}

func (a pluginAdapterAPI) Groups(ctx context.Context, serverID, adapterID string) ([]map[string]any, error) {
	if err := a.requireAdapterLinked(ctx, serverID, adapterID); err != nil {
		return nil, err
	}
	runtime, err := a.runtime()
	if err != nil {
		return nil, err
	}
	items, err := runtime.Groups(ctx, adapterID)
	if err != nil {
		return nil, err
	}
	if items == nil {
		return []map[string]any{}, nil
	}
	return items, nil
}

func (a pluginAdapterAPI) Members(ctx context.Context, serverID, adapterID, groupID string) ([]map[string]any, error) {
	if err := a.requireConversation(ctx, serverID, adapterID, "group", groupID); err != nil {
		return nil, err
	}
	runtime, err := a.runtime()
	if err != nil {
		return nil, err
	}
	members, _, err := runtime.GroupMembers(ctx, adapterID, groupID)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(members))
	for _, member := range members {
		item, err := toJSONMap(member)
		if err != nil {
			continue
		}
		out = append(out, item)
	}
	return out, nil
}

func (a pluginAdapterAPI) Send(ctx context.Context, serverID, adapterID, peerType, peerID, message string) (string, error) {
	if peerType != "group" && peerType != "private" && peerType != "channel" {
		return "", errors.New("会话类型必须是 group、private 或 channel")
	}
	if err := a.requireConversation(ctx, serverID, adapterID, peerType, peerID); err != nil {
		return "", err
	}
	message = strings.TrimSpace(message)
	if message == "" || len(message) > 4000 {
		return "", errors.New("消息内容必须为 1-4000 字节")
	}
	runtime, err := a.runtime()
	if err != nil {
		return "", err
	}
	return runtime.Send(ctx, adapterID, peerType, peerID, message)
}

func (a pluginAdapterAPI) Recall(ctx context.Context, serverID, adapterID, peerType, peerID, messageID string) error {
	if peerType != "group" && peerType != "private" && peerType != "channel" {
		return errors.New("会话类型必须是 group、private 或 channel")
	}
	if err := a.requireConversation(ctx, serverID, adapterID, peerType, peerID); err != nil {
		return err
	}
	if strings.TrimSpace(messageID) == "" || len(messageID) > 256 {
		return errors.New("消息 ID 无效")
	}
	runtime, err := a.runtime()
	if err != nil {
		return err
	}
	return runtime.Recall(ctx, adapterID, peerType, peerID, messageID)
}

func (a pluginAdapterAPI) Info(ctx context.Context, serverID, adapterID, targetType, targetID string) (map[string]any, error) {
	if targetType != "group" && targetType != "guild" && targetType != "channel" {
		return nil, errors.New("目标类型必须是 group、guild 或 channel")
	}
	if err := a.requireAdapterLinked(ctx, serverID, adapterID); err != nil {
		return nil, err
	}
	if targetType == "group" {
		if err := a.requireConversation(ctx, serverID, adapterID, "group", targetID); err != nil {
			return nil, err
		}
	}
	runtime, err := a.runtime()
	if err != nil {
		return nil, err
	}
	info, err := runtime.Info(ctx, adapterID, targetType, targetID)
	if err != nil {
		return nil, err
	}
	if info == nil {
		return map[string]any{}, nil
	}
	return info, nil
}

func (a pluginAdapterAPI) Friends(ctx context.Context, serverID, adapterID string) ([]map[string]any, error) {
	if err := a.requireAdapterLinked(ctx, serverID, adapterID); err != nil {
		return nil, err
	}
	runtime, err := a.runtime()
	if err != nil {
		return nil, err
	}
	items, err := runtime.Friends(ctx, adapterID)
	if err != nil {
		return nil, err
	}
	if items == nil {
		return []map[string]any{}, nil
	}
	return items, nil
}

func (a pluginAdapterAPI) OneBot(ctx context.Context, serverID, adapterID, action string, params map[string]any) (map[string]any, error) {
	if err := a.requireAdapterLinked(ctx, serverID, adapterID); err != nil {
		return nil, err
	}
	runtime, err := a.runtime()
	if err != nil {
		return nil, err
	}
	packet, err := runtime.Action(ctx, adapterID, action, params)
	if err != nil {
		return nil, err
	}
	if packet == nil {
		return map[string]any{}, nil
	}
	return packet, nil
}

func (a pluginAdapterAPI) background(serverID, adapterID, operation string, timeout time.Duration, run func(context.Context) error) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		if err := run(ctx); err != nil && a.backend.Logger != nil {
			a.backend.Logger.Warn("插件请求的适配器操作失败", "server_id", serverID, "adapter_id", adapterID, "operation", operation, "error", err)
		}
	}()
}

func (a pluginAdapterAPI) Start(ctx context.Context, serverID, adapterID string) (map[string]any, error) {
	if err := a.requireAdapterLinked(ctx, serverID, adapterID); err != nil {
		return nil, err
	}
	runtime, err := a.runtime()
	if err != nil {
		return nil, err
	}
	a.background(serverID, adapterID, "start", 20*time.Second, func(c context.Context) error { return runtime.Start(c, adapterID) })
	return map[string]any{"accepted": true, "async": true, "operation": "start", "adapterId": adapterID}, nil
}

func (a pluginAdapterAPI) Stop(ctx context.Context, serverID, adapterID string) (map[string]any, error) {
	if err := a.requireAdapterLinked(ctx, serverID, adapterID); err != nil {
		return nil, err
	}
	runtime, err := a.runtime()
	if err != nil {
		return nil, err
	}
	a.background(serverID, adapterID, "stop", 20*time.Second, func(c context.Context) error { return runtime.Stop(c, adapterID) })
	return map[string]any{"accepted": true, "async": true, "operation": "stop", "adapterId": adapterID}, nil
}

func (a pluginAdapterAPI) Restart(ctx context.Context, serverID, adapterID string) (map[string]any, error) {
	if err := a.requireAdapterLinked(ctx, serverID, adapterID); err != nil {
		return nil, err
	}
	runtime, err := a.runtime()
	if err != nil {
		return nil, err
	}
	a.background(serverID, adapterID, "restart", 30*time.Second, func(c context.Context) error { return runtime.Restart(c, adapterID) })
	return map[string]any{"accepted": true, "async": true, "operation": "restart", "adapterId": adapterID}, nil
}

func (a pluginAdapterAPI) Test(ctx context.Context, serverID, adapterID string) (map[string]any, error) {
	if err := a.requireAdapterLinked(ctx, serverID, adapterID); err != nil {
		return nil, err
	}
	runtime, err := a.runtime()
	if err != nil {
		return nil, err
	}
	result, err := runtime.Test(ctx, adapterID)
	if err != nil {
		return nil, err
	}
	if result == nil {
		return map[string]any{}, nil
	}
	return result, nil
}

// SendMarkdown 发送 QQ 官方 Bot Markdown 消息；群/私聊/频道会话都必须关联当前服务器。
func (a pluginAdapterAPI) SendMarkdown(ctx context.Context, serverID, adapterID, peerType, peerID, content, reference string) (string, error) {
	if !validAdapterPeerType(peerType) {
		return "", errors.New("会话类型必须是 group、private 或 channel")
	}
	if err := a.requireConversation(ctx, serverID, adapterID, peerType, peerID); err != nil {
		return "", err
	}
	runtime, err := a.runtime()
	if err != nil {
		return "", err
	}
	return runtime.SendMarkdown(ctx, adapterID, peerType, peerID, content, reference)
}

func (a pluginAdapterAPI) SendMedia(ctx context.Context, serverID, adapterID, peerType, peerID, fileInfo, reference string) (string, error) {
	if peerType != "group" && peerType != "private" {
		return "", errors.New("富媒体消息仅支持 group 或 private")
	}
	if err := a.requireConversation(ctx, serverID, adapterID, peerType, peerID); err != nil {
		return "", err
	}
	runtime, err := a.runtime()
	if err != nil {
		return "", err
	}
	return runtime.SendMedia(ctx, adapterID, peerType, peerID, fileInfo, reference)
}

func (a pluginAdapterAPI) SendCard(ctx context.Context, serverID, adapterID, peerType, peerID string, card map[string]any, reference string) (string, error) {
	if peerType != "group" && peerType != "private" {
		return "", errors.New("图文卡片消息仅支持 group 或 private")
	}
	if err := a.requireConversation(ctx, serverID, adapterID, peerType, peerID); err != nil {
		return "", err
	}
	runtime, err := a.runtime()
	if err != nil {
		return "", err
	}
	return runtime.SendCard(ctx, adapterID, peerType, peerID, card, reference)
}

func (a pluginAdapterAPI) UploadMedia(ctx context.Context, serverID, adapterID, peerType, peerID string, fileType int, fileURL string) (map[string]any, error) {
	if peerType != "group" && peerType != "private" {
		return nil, errors.New("媒体上传仅支持 group 或 private")
	}
	if err := a.requireConversation(ctx, serverID, adapterID, peerType, peerID); err != nil {
		return nil, err
	}
	runtime, err := a.runtime()
	if err != nil {
		return nil, err
	}
	result, err := runtime.UploadMedia(ctx, adapterID, peerType, peerID, fileType, fileURL)
	if err != nil {
		return nil, err
	}
	if result == nil {
		return map[string]any{}, nil
	}
	return result, nil
}

// validAdapterPeerType 与 API 层保持一致，供插件宿主与 HTTP 入口复用。
func validAdapterPeerType(value string) bool {
	return value == "group" || value == "private" || value == "channel"
}

// QQAction 执行 QQ 官方 Bot 高级管理动作。除要求适配器关联当前服务器外，
// 若参数带有 peerType+peerId，还要求该会话关联当前服务器。
func (a pluginAdapterAPI) QQAction(ctx context.Context, serverID, adapterID, action string, params map[string]any) (any, error) {
	if err := a.requireAdapterLinked(ctx, serverID, adapterID); err != nil {
		return nil, err
	}
	if params == nil {
		params = map[string]any{}
	}
	peerType, _ := params["peerType"].(string)
	peerID, _ := params["peerId"].(string)
	if peerType != "" && peerID != "" {
		if !validAdapterPeerType(peerType) {
			return nil, errors.New("会话类型必须是 group、private 或 channel")
		}
		if err := a.requireConversation(ctx, serverID, adapterID, peerType, peerID); err != nil {
			return nil, err
		}
	}
	runtime, err := a.runtime()
	if err != nil {
		return nil, err
	}
	return runtime.QQAction(ctx, adapterID, action, params)
}

const pluginLogMaxLimit = 200

type pluginLogsAPI struct{ backend PluginHostBackend }

// Query 按当前服务器作用域查询运行日志。支持的选项包括 level/levels、
// component、query、requestId、from、to、limit、offset；serverId 始终使用宿主
// 注入的服务器，脚本传入的值会被忽略。
func (a pluginLogsAPI) Query(ctx context.Context, serverID string, options map[string]any) (map[string]any, error) {
	if a.backend.LogQuery == nil {
		return nil, errors.New("日志查询服务不可用")
	}
	if serverID == "" {
		return nil, errors.New("缺少服务器作用域")
	}
	filter, err := pluginLogFilter(options)
	if err != nil {
		return nil, err
	}
	filter.ServerID = serverID
	page, err := a.backend.LogQuery.List(ctx, filter)
	if err != nil {
		return nil, err
	}
	return toJSONMap(page)
}

func pluginLogFilter(options map[string]any) (model.LogFilter, error) {
	filter := model.LogFilter{Limit: 100}
	if options == nil {
		return filter, nil
	}
	levels, err := pluginLogLevels(options)
	if err != nil {
		return model.LogFilter{}, err
	}
	filter.Levels = levels
	for key, target := range map[string]*string{"component": &filter.Component, "requestId": &filter.RequestID} {
		value, present, err := pluginLogString(options, key)
		if err != nil {
			return model.LogFilter{}, err
		}
		if present {
			*target = value
		}
	}
	// query 兼容 q；两者同时出现时优先 query。
	keyword, present, err := pluginLogString(options, "query")
	if err != nil {
		return model.LogFilter{}, err
	}
	if !present {
		keyword, _, err = pluginLogString(options, "q")
		if err != nil {
			return model.LogFilter{}, err
		}
	}
	filter.Query = keyword
	from, err := pluginLogTime(options, "from")
	if err != nil {
		return model.LogFilter{}, err
	}
	to, err := pluginLogTime(options, "to")
	if err != nil {
		return model.LogFilter{}, err
	}
	if from != nil && to != nil && from.After(*to) {
		return model.LogFilter{}, errors.New("from must not be after to")
	}
	filter.From, filter.To = from, to
	if value, present, err := pluginLogInteger(options, "limit"); err != nil {
		return model.LogFilter{}, err
	} else if present {
		if value < 1 || value > pluginLogMaxLimit {
			return model.LogFilter{}, errors.New("limit must be between 1 and 200")
		}
		filter.Limit = value
	}
	if value, present, err := pluginLogInteger(options, "offset"); err != nil {
		return model.LogFilter{}, err
	} else if present {
		if value < 0 {
			return model.LogFilter{}, errors.New("offset must be a non-negative integer")
		}
		filter.Offset = value
	}
	return filter, nil
}

func pluginLogLevels(options map[string]any) ([]string, error) {
	levels := []string{}
	seen := map[string]bool{}
	add := func(raw []string) error {
		for _, part := range raw {
			level := strings.ToLower(strings.TrimSpace(part))
			if level == "" {
				continue
			}
			if level != "debug" && level != "info" && level != "warn" && level != "error" {
				return errors.New("level must be debug/info/warn/error")
			}
			if !seen[level] {
				seen[level] = true
				levels = append(levels, level)
			}
		}
		return nil
	}
	if raw, ok := options["level"]; ok && raw != nil {
		value, ok := raw.(string)
		if !ok {
			return nil, errors.New("level must be a string")
		}
		if err := add(strings.Split(value, ",")); err != nil {
			return nil, err
		}
	}
	if raw, ok := options["levels"]; ok && raw != nil {
		switch typed := raw.(type) {
		case string:
			if err := add(strings.Split(typed, ",")); err != nil {
				return nil, err
			}
		case []string:
			if err := add(typed); err != nil {
				return nil, err
			}
		case []any:
			for _, item := range typed {
				value, ok := item.(string)
				if !ok {
					return nil, errors.New("levels must be an array of strings")
				}
				if err := add([]string{value}); err != nil {
					return nil, err
				}
			}
		default:
			return nil, errors.New("levels must be an array of strings")
		}
	}
	return levels, nil
}

func pluginLogString(options map[string]any, key string) (string, bool, error) {
	raw, ok := options[key]
	if !ok || raw == nil {
		return "", false, nil
	}
	value, ok := raw.(string)
	if !ok {
		return "", true, errors.New(key + " must be a string")
	}
	return strings.TrimSpace(value), true, nil
}

func pluginLogTime(options map[string]any, key string) (*time.Time, error) {
	value, present, err := pluginLogString(options, key)
	if err != nil || !present || value == "" {
		return nil, err
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return nil, errors.New(key + " must be an RFC3339 timestamp")
	}
	return &parsed, nil
}

func pluginLogInteger(options map[string]any, key string) (int, bool, error) {
	raw, ok := options[key]
	if !ok || raw == nil {
		return 0, false, nil
	}
	switch typed := raw.(type) {
	case int:
		return typed, true, nil
	case int64:
		return int(typed), true, nil
	case float64:
		if math.IsNaN(typed) || math.IsInf(typed, 0) || math.Trunc(typed) != typed || typed < math.MinInt32 || typed > math.MaxInt32 {
			return 0, true, errors.New(key + " must be an integer")
		}
		return int(typed), true, nil
	case string:
		value, err := strconv.Atoi(strings.TrimSpace(typed))
		if err != nil {
			return 0, true, errors.New(key + " must be an integer")
		}
		return value, true, nil
	default:
		return 0, true, errors.New(key + " must be an integer")
	}
}
