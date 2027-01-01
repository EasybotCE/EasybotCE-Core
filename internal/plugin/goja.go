package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"
	"github.com/dop251/goja/parser"
	"github.com/dop251/goja_nodejs/require"
)

// GojaRuntime serializes each plugin/server VM and bounds every entry into JS.
// Host calls share the execution deadline. Process memory is still owned by Core.
type GojaRuntime struct {
	Timeout  time.Duration
	Logger   Logger
	mu       sync.Mutex
	runtimes map[string]*gojaVM
}

type gojaVM struct {
	vm          *goja.Runtime
	ctx         context.Context
	cancel      context.CancelFunc
	gate        chan struct{}
	stopOnce    sync.Once
	callContext context.Context // Accessed only while holding gate.
	failures    int
	logWindow   time.Time
	logCount    int
}

func NewGojaRuntime(timeout time.Duration, logger Logger) *GojaRuntime {
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	return &GojaRuntime{Timeout: timeout, Logger: logger, runtimes: make(map[string]*gojaVM)}
}

func (g *GojaRuntime) Start(ctx context.Context, manifest Manifest, entry string, host Host) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	entry, err := filepath.Abs(entry)
	if err != nil {
		return nil, err
	}
	root := host.Root
	if root == "" {
		root = filepath.Dir(entry)
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if resolvedRoot, resolveErr := filepath.EvalSymlinks(root); resolveErr == nil {
		root = resolvedRoot
	}
	loader := func(name string) ([]byte, error) { return readPluginModule(root, name) }
	// Source maps use the same restricted loader, including maps requested by eval.
	vm := goja.New()
	vm.SetMaxCallStackSize(512)
	vm.SetParserOptions(parser.WithSourceMapLoader(loader))
	registry := require.NewRegistry(require.WithLoader(loader))
	modules := registry.Enable(vm)
	lifetime, cancel := context.WithCancel(context.Background())
	instance := &gojaVM{vm: vm, ctx: lifetime, cancel: cancel, gate: make(chan struct{}, 1)}
	instance.gate <- struct{}{}
	host.PluginID = manifest.ID
	// Network access is derived from the server binding's granted host list, not
	// from a shared process-wide client.
	var network *SafeHTTPClient
	if host.HTTP == nil && host.Permissions["http"] {
		network = &SafeHTTPClient{AllowedHosts: append([]string(nil), host.AllowedHosts...)}
		host.HTTP = network
	}
	key := pluginRunKey(manifest.ID, host.ServerID)
	g.mu.Lock()
	if g.runtimes[key] != nil {
		g.mu.Unlock()
		cancel()
		return nil, errors.New("plugin runtime is already running for this server")
	}
	g.runtimes[key] = instance
	g.mu.Unlock()
	stop := func() {
		instance.stopOnce.Do(func() {
			cancel()
			vm.Interrupt("plugin stopped")
			<-instance.gate
			defer func() { instance.gate <- struct{}{} }()
			if network != nil && network.client != nil {
				network.client.CloseIdleConnections()
			}
			if host.Events != nil {
				host.Events.UnsubscribePluginServer(host.PluginID, host.ServerID)
			}
			if host.UI != nil {
				host.UI.UnregisterPluginServer(host.PluginID, host.ServerID)
			}
			if host.Commands != nil {
				host.Commands.UnregisterPluginServer(host.PluginID, host.ServerID)
			}
			g.mu.Lock()
			if g.runtimes[key] == instance {
				delete(g.runtimes, key)
			}
			g.mu.Unlock()
		})
	}
	g.expose(instance, host)
	// Loading the entry as a module provides module.exports, __dirname and local require.
	if err := g.execute(instance, ctx, func() error { _, err := modules.Require(entry); return err }); err != nil {
		stop()
		return nil, err
	}
	return stop, nil
}

func readPluginModule(root, name string) ([]byte, error) {
	candidate := name
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(root, candidate)
	}
	candidate, err := filepath.Abs(filepath.Clean(candidate))
	if err != nil {
		return nil, err
	}
	canonicalRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	// Windows may expose the same directory through an 8.3 path and a long
	// path. Canonicalize both before the boundary comparison; otherwise valid
	// local require() calls are incorrectly treated as escaping the plugin.
	canonicalCandidate, err := filepath.EvalSymlinks(candidate)
	if errors.Is(err, os.ErrNotExist) {
		return nil, require.ModuleFileDoesNotExistError
	}
	if err != nil {
		return nil, err
	}
	relative, err := filepath.Rel(canonicalRoot, canonicalCandidate)
	if err != nil || !filepath.IsLocal(relative) {
		return nil, fmt.Errorf("plugin module path escapes its installation: root=%q name=%q rel=%q err=%v", canonicalRoot, name, relative, err)
	}
	assetRoot, err := os.OpenRoot(canonicalRoot)
	if err != nil {
		return nil, err
	}
	defer assetRoot.Close()
	file, err := assetRoot.Open(relative)
	if errors.Is(err, os.ErrNotExist) {
		return nil, require.ModuleFileDoesNotExistError
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, require.ModuleFileDoesNotExistError
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("plugin module must be a regular file")
	}
	if info.Size() > 16<<20 {
		return nil, errors.New("plugin module exceeds 16 MiB limit")
	}
	return ioReadLimited(file, 16<<20)
}

func (g *GojaRuntime) getRuntime(pluginID, serverID string) *gojaVM {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.runtimes[pluginRunKey(pluginID, serverID)]
}

func (g *GojaRuntime) execute(instance *gojaVM, ctx context.Context, fn func() error) error {
	callContext, cancel := context.WithTimeout(ctx, g.Timeout)
	defer cancel()
	stopLifetime := context.AfterFunc(instance.ctx, cancel)
	defer stopLifetime()
	select {
	case <-callContext.Done():
		return callContext.Err()
	case <-instance.gate:
	}
	defer func() { instance.gate <- struct{}{} }()
	if err := callContext.Err(); err != nil {
		return err
	}
	instance.vm.ClearInterrupt()
	instance.callContext = callContext
	done, watcherDone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(watcherDone)
		select {
		case <-callContext.Done():
			instance.vm.Interrupt(callContext.Err())
		case <-done:
		}
	}()
	err := recoverJSCall(fn)
	close(done)
	<-watcherDone
	instance.callContext = nil
	if callContext.Err() != nil {
		return callContext.Err()
	}
	return err
}

func recoverJSCall(fn func() error) (err error) {
	defer func() {
		if value := recover(); value != nil {
			err = fmt.Errorf("plugin callback panic: %v", value)
		}
	}()
	return fn()
}

func (g *GojaRuntime) invoke(instance *gojaVM, host Host, ctx context.Context, callback goja.Callable, input any) (any, error) {
	var output any
	err := g.execute(instance, ctx, func() error {
		value, err := callback(goja.Undefined(), instance.vm.ToValue(input))
		if err != nil {
			return err
		}
		if goja.IsUndefined(value) || goja.IsNull(value) {
			return nil
		}
		raw := value.Export()
		data, err := json.Marshal(raw)
		if err != nil {
			return errors.New("plugin result must be JSON serializable")
		}
		if len(data) > 1<<20 {
			return errors.New("plugin result exceeds 1 MiB limit")
		}
		return json.Unmarshal(data, &output)
	})
	// Serialize circuit state separately from a VM entry already released by execute.
	<-instance.gate
	if err == nil {
		instance.failures = 0
	} else {
		instance.failures++
	}
	faulted := instance.failures >= 3 && instance.ctx.Err() == nil
	instance.gate <- struct{}{}
	if faulted {
		instance.cancel()
		if host.OnFailure != nil {
			go host.OnFailure(err)
		}
	}
	return output, err
}

func (g *GojaRuntime) expose(instance *gojaVM, host Host) {
	vm := instance.vm
	_ = vm.Set("plugin", map[string]any{"id": host.PluginID, "serverId": host.ServerID, "apiVersion": APIVersion})
	logger := map[string]any{}
	for _, level := range []string{"debug", "info", "warn", "error"} {
		logger[level] = func(args ...any) { g.log(instance, host, level, args) }
	}
	_ = vm.Set("logger", logger)
	_ = vm.Set("on", func(event string, callback goja.Callable, priority ...int) (uint64, error) {
		if !host.Permissions["events"] || host.Events == nil {
			return 0, errors.New("events permission denied")
		}
		rank := 0
		if len(priority) > 0 {
			rank = priority[0]
		}
		subscription, err := host.Events.SubscribeScoped(host.PluginID, host.ServerID, event, rank, func(ctx context.Context, event EventEnvelope) (EventResult, error) {
			value, err := g.invoke(instance, host, ctx, callback, event)
			if err != nil {
				return EventResult{}, err
			}
			if value == nil {
				return EventResult{}, nil
			}
			if cancel, ok := value.(bool); ok {
				return EventResult{Cancel: cancel}, nil
			}
			data, _ := json.Marshal(value)
			var result EventResult
			err = json.Unmarshal(data, &result)
			return result, err
		})
		return subscription.ID, err
	})
	_ = vm.Set("off", func(id uint64) error {
		if !host.Permissions["events"] || host.Events == nil {
			return errors.New("events permission denied")
		}
		for _, subscription := range host.Events.Subscriptions() {
			if subscription.ID == id && subscription.PluginID == host.PluginID && subscription.ServerID == host.ServerID {
				host.Events.Unsubscribe(id)
				return nil
			}
		}
		return os.ErrNotExist
	})
	if host.Permissions["config"] && host.Config != nil {
		g.exposeData(instance, "config", host.Config, nil)
	}
	if host.Permissions["storage"] && host.Storage != nil {
		g.exposeData(instance, "storage", host.Storage, host.Storage.Delete)
	}
	if host.Permissions["http"] && host.HTTP != nil {
		_ = vm.Set("http", map[string]any{
			"get": func(url string) (any, error) { return requestPluginHTTP(instance, host.HTTP, "GET", url, nil) },
			"request": func(method, url string, body any) (any, error) {
				data, err := json.Marshal(body)
				if err != nil {
					return nil, err
				}
				return requestPluginHTTP(instance, host.HTTP, method, url, data)
			},
		})
	}
	// Ungranted host APIs are installed as inert stubs rather than omitted or
	// refusing with an error. A plugin that probes an optional capability must
	// not crash at load time; the stub does nothing and the plugin can detect
	// the limitation without a fatal exception.
	if !host.Permissions["command"] {
		_ = vm.Set("registerCommand", func(string, string, ...goja.Value) error { return nil })
	}
	if !host.Permissions["player"] {
		_ = vm.Set("player", map[string]any{
			"online":  func() (any, error) { return []any{}, nil },
			"trigger": func(string, string) (any, error) { return nil, nil },
		})
	}
	if !host.Permissions["binding"] {
		_ = vm.Set("binding", map[string]any{
			"isBound": func(string, string) (bool, error) { return false, nil },
		})
	}
	if !host.Permissions["ui"] || host.UI == nil {
		_ = vm.Set("registerPage", func(string, string, ...goja.Value) error { return nil })
	}
	if !host.Permissions["query"] {
		_ = vm.Set("query", map[string]any{
			"server": func(string) (any, error) { return nil, nil },
		})
	}
	if !host.Permissions["route"] || host.Route == nil {
		_ = vm.Set("route", map[string]any{
			"list": func() (any, error) { return []any{}, nil },
		})
	}
	if !host.Permissions["logs"] || host.Logs == nil {
		emptyPage := func(...any) (any, error) {
			return map[string]any{"items": []any{}, "total": 0, "limit": 0, "offset": 0}, nil
		}
		_ = vm.Set("logs", map[string]any{"query": emptyPage})
	}
	if !host.Permissions["server"] || host.Server == nil {
		noop := func(...any) (any, error) { return nil, nil }
		_ = vm.Set("server", map[string]any{
			"status": noop, "start": noop, "stop": noop, "restart": noop,
			"console": noop, "sendChat": noop, "runCommand": noop,
			"backup": noop, "backups": noop, "restore": noop,
			"config": noop, "updateConfig": noop, "upgrade": noop,
			"delete": noop, "install": noop,
			"files": noop, "readFile": noop, "writeFile": noop,
			"modules": noop, "setModuleEnabled": noop, "deleteModule": noop,
			"bridge": noop, "lockBackup": noop, "deleteBackup": noop,
			"setBackupRetention": noop,
		})
	}
	if !host.Permissions["adapter"] || host.Adapter == nil {
		empty := func(...any) (any, error) { return []any{}, nil }
		noop := func(...any) (any, error) { return nil, nil }
		_ = vm.Set("adapter", map[string]any{
			"list": empty, "groups": empty, "members": empty,
			"send": noop, "recall": noop, "info": noop, "friends": empty, "onebot": noop,
			"start": noop, "stop": noop, "restart": noop, "test": noop,
			"sendMarkdown": noop, "sendMedia": noop, "sendCard": noop, "uploadMedia": noop,
			"qq": noop,
		})
	}
	if host.Permissions["command"] && host.Commands != nil {
		_ = vm.Set("registerCommand", func(id, keyword string, options map[string]goja.Value) error {
			match := ""
			if value, ok := options["match"]; ok {
				match = value.String()
			}
			if match == "" {
				match = "exact"
			}
			permission := ""
			if value, ok := options["permission"]; ok {
				permission = value.String()
			}
			prefix := ""
			if value, ok := options["prefix"]; ok {
				prefix = value.String()
			}
			handler, ok := goja.AssertFunction(options["handler"])
			if !ok {
				return errors.New("command handler is required")
			}
			var aliases []string
			if aliasObj, ok := options["alias"].(*goja.Object); ok {
				if aliasObj.ClassName() == "Array" {
					n := aliasObj.Get("length").ToInteger()
					if n < 0 || n > 16 {
						return errors.New("command supports at most 16 aliases")
					}
					for i := int64(0); i < n; i++ {
						value, ok := aliasObj.Get(fmt.Sprint(i)).(goja.String)
						if !ok || value.Length() > 64 {
							return errors.New("command alias must be a string up to 64 bytes")
						}
						aliases = append(aliases, value.String())
					}
				} else {
					aliases = aliasObj.Keys()
				}
			}
			if len(aliases) > 16 {
				return errors.New("command supports at most 16 aliases")
			}
			for _, alias := range aliases {
				if len(alias) > 64 {
					return errors.New("command alias exceeds 64 bytes")
				}
			}
			return host.Commands.Register(PluginCommand{
				PluginID: host.PluginID, ServerID: host.ServerID, ID: id, Keyword: keyword, Prefix: prefix, Match: match, Aliases: aliases, Permission: permission,
				Handler: func(ctx context.Context, args []string) (any, error) {
					return g.invoke(instance, host, ctx, handler, map[string]any{"args": args})
				},
			})
		})
	}
	if host.Permissions["player"] && host.Player != nil {
		_ = vm.Set("player", map[string]any{
			"online": func() (any, error) {
				ctx := instance.callContext
				if ctx == nil {
					ctx = context.Background()
				}
				return host.Player.Online(ctx, host.ServerID)
			},
			"trigger": func(platformType, accountID string) (any, error) {
				ctx := instance.callContext
				if ctx == nil {
					ctx = context.Background()
				}
				player, err := host.Player.Trigger(ctx, host.ServerID, platformType, accountID)
				if err != nil || player == nil {
					return nil, err
				}
				return player, nil
			},
		})
	}
	if host.Permissions["binding"] && host.Binding != nil {
		_ = vm.Set("binding", map[string]any{
			"isBound": func(platformType, accountID string) (bool, error) {
				ctx := instance.callContext
				if ctx == nil {
					ctx = context.Background()
				}
				return host.Binding.IsBound(ctx, host.ServerID, platformType, accountID)
			},
		})
	}
	if host.Permissions["query"] && host.Query != nil {
		_ = vm.Set("query", map[string]any{
			"server": func(key string) (any, error) {
				ctx := instance.callContext
				if ctx == nil {
					ctx = context.Background()
				}
				return host.Query.Query(ctx, host.ServerID, key)
			},
		})
	}
	// 路由、服务器生命周期与 QQ/OneBot 管理使用宿主注入的服务器身份；脚本不能
	// 指定其他服务器。生命周期写操作在宿主中以异步受理方式执行，避免阻塞脚本 VM。
	callCtx := func() context.Context {
		if instance.callContext != nil {
			return instance.callContext
		}
		return context.Background()
	}
	if host.Permissions["route"] && host.Route != nil {
		_ = vm.Set("route", map[string]any{
			"list": func() (any, error) { return host.Route.List(callCtx(), host.ServerID) },
		})
	}
	if host.Permissions["server"] && host.Server != nil {
		_ = vm.Set("server", map[string]any{
			"status":  func() (any, error) { return host.Server.Status(callCtx(), host.ServerID) },
			"start":   func() (any, error) { return host.Server.Start(callCtx(), host.ServerID) },
			"stop":    func() (any, error) { return host.Server.Stop(callCtx(), host.ServerID) },
			"restart": func() (any, error) { return host.Server.Restart(callCtx(), host.ServerID) },
			"console": func(command string) (any, error) {
				return host.Server.Console(callCtx(), host.ServerID, command)
			},
			"sendChat": func(text string) (any, error) {
				if err := host.Server.SendChat(callCtx(), host.ServerID, text); err != nil {
					return nil, err
				}
				return true, nil
			},
			"runCommand": func(playerName, command string) (any, error) {
				return host.Server.RunCommand(callCtx(), host.ServerID, playerName, command)
			},
			"backup": func() (any, error) {
				return host.Server.Backup(callCtx(), host.ServerID)
			},
			"backups": func() (any, error) {
				return host.Server.Backups(callCtx(), host.ServerID)
			},
			"restore": func(file string) (any, error) {
				return host.Server.Restore(callCtx(), host.ServerID, file)
			},
			"config": func() (any, error) {
				return host.Server.Config(callCtx(), host.ServerID)
			},
			"updateConfig": func(options map[string]any) (any, error) {
				number := func(key string) (int, error) {
					value, ok := options[key]
					if !ok {
						return 0, errors.New(key + " is required")
					}
					switch typed := value.(type) {
					case int:
						return typed, nil
					case int64:
						return int(typed), nil
					case float64:
						return int(typed), nil
					case string:
						n, err := strconv.Atoi(strings.TrimSpace(typed))
						if err != nil {
							return 0, errors.New(key + " must be a number")
						}
						return n, nil
					}
					return 0, errors.New(key + " must be a number")
				}
				minMemory, err := number("minMemoryMb")
				if err != nil {
					return nil, err
				}
				maxMemory, err := number("maxMemoryMb")
				if err != nil {
					return nil, err
				}
				var args []string
				if raw, ok := options["jvmArgs"]; ok && raw != nil {
					items, ok := raw.([]any)
					if !ok {
						return nil, errors.New("jvmArgs must be an array of strings")
					}
					for _, item := range items {
						arg, ok := item.(string)
						if !ok {
							return nil, errors.New("jvmArgs must be an array of strings")
						}
						args = append(args, arg)
					}
				}
				return host.Server.UpdateConfig(callCtx(), host.ServerID, minMemory, maxMemory, args)
			},
			"upgrade": func(core, minecraftVersion, versionID string) (any, error) {
				return host.Server.Upgrade(callCtx(), host.ServerID, core, minecraftVersion, versionID)
			},
			"delete": func(options map[string]any) (any, error) {
				deleteFiles := false
				if value, ok := options["deleteFiles"].(bool); ok {
					deleteFiles = value
				}
				return host.Server.Delete(callCtx(), host.ServerID, deleteFiles)
			},
			"install": func(options map[string]any) (any, error) {
				return host.Server.Install(callCtx(), options)
			},
			"files": func(path ...string) (any, error) {
				rel := ""
				if len(path) > 0 {
					rel = path[0]
				}
				return host.Server.Files(callCtx(), host.ServerID, rel)
			},
			"readFile": func(path string) (any, error) {
				return host.Server.ReadFile(callCtx(), host.ServerID, path)
			},
			"writeFile": func(path, content string) (any, error) {
				return host.Server.WriteFile(callCtx(), host.ServerID, path, content)
			},
			"modules": func(kind string) (any, error) {
				return host.Server.Modules(callCtx(), host.ServerID, kind)
			},
			"setModuleEnabled": func(kind, name string, enabled bool) (any, error) {
				return host.Server.SetModuleEnabled(callCtx(), host.ServerID, kind, name, enabled)
			},
			"deleteModule": func(kind, name string) (any, error) {
				if err := host.Server.DeleteModule(callCtx(), host.ServerID, kind, name); err != nil {
					return nil, err
				}
				return true, nil
			},
			"bridge": func(refresh ...bool) (any, error) {
				force := false
				if len(refresh) > 0 {
					force = refresh[0]
				}
				return host.Server.Bridge(callCtx(), host.ServerID, force)
			},
			"lockBackup": func(name string, locked bool) (any, error) {
				return host.Server.LockBackup(callCtx(), host.ServerID, name, locked)
			},
			"deleteBackup": func(name string) (any, error) {
				if err := host.Server.DeleteBackup(callCtx(), host.ServerID, name); err != nil {
					return nil, err
				}
				return true, nil
			},
			"setBackupRetention": func(days int) (any, error) {
				return host.Server.SetBackupRetention(callCtx(), host.ServerID, days)
			},
		})
	}
	if host.Permissions["logs"] && host.Logs != nil {
		_ = vm.Set("logs", map[string]any{
			"query": func(options map[string]any) (any, error) {
				return host.Logs.Query(callCtx(), host.ServerID, options)
			},
		})
	}
	if host.Permissions["adapter"] && host.Adapter != nil {
		_ = vm.Set("adapter", map[string]any{
			"list": func() (any, error) { return host.Adapter.List(callCtx(), host.ServerID) },
			"groups": func(adapterID string) (any, error) {
				return host.Adapter.Groups(callCtx(), host.ServerID, adapterID)
			},
			"members": func(adapterID, groupID string) (any, error) {
				return host.Adapter.Members(callCtx(), host.ServerID, adapterID, groupID)
			},
			"send": func(adapterID, peerType, peerID, message string) (any, error) {
				return host.Adapter.Send(callCtx(), host.ServerID, adapterID, peerType, peerID, message)
			},
			"recall": func(adapterID, peerType, peerID, messageID string) (any, error) {
				if err := host.Adapter.Recall(callCtx(), host.ServerID, adapterID, peerType, peerID, messageID); err != nil {
					return nil, err
				}
				return true, nil
			},
			"info": func(adapterID, targetType, targetID string) (any, error) {
				return host.Adapter.Info(callCtx(), host.ServerID, adapterID, targetType, targetID)
			},
			"friends": func(adapterID string) (any, error) {
				return host.Adapter.Friends(callCtx(), host.ServerID, adapterID)
			},
			"onebot": func(adapterID, action string, params map[string]any) (any, error) {
				return host.Adapter.OneBot(callCtx(), host.ServerID, adapterID, action, params)
			},
			"start": func(adapterID string) (any, error) {
				return host.Adapter.Start(callCtx(), host.ServerID, adapterID)
			},
			"stop": func(adapterID string) (any, error) {
				return host.Adapter.Stop(callCtx(), host.ServerID, adapterID)
			},
			"restart": func(adapterID string) (any, error) {
				return host.Adapter.Restart(callCtx(), host.ServerID, adapterID)
			},
			"test": func(adapterID string) (any, error) {
				return host.Adapter.Test(callCtx(), host.ServerID, adapterID)
			},
			"sendMarkdown": func(adapterID, peerType, peerID, content, reference string) (any, error) {
				return host.Adapter.SendMarkdown(callCtx(), host.ServerID, adapterID, peerType, peerID, content, reference)
			},
			"sendMedia": func(adapterID, peerType, peerID, fileInfo, reference string) (any, error) {
				return host.Adapter.SendMedia(callCtx(), host.ServerID, adapterID, peerType, peerID, fileInfo, reference)
			},
			"sendCard": func(adapterID, peerType, peerID string, card map[string]any, reference string) (any, error) {
				return host.Adapter.SendCard(callCtx(), host.ServerID, adapterID, peerType, peerID, card, reference)
			},
			"uploadMedia": func(adapterID, peerType, peerID string, fileType int, fileURL string) (any, error) {
				return host.Adapter.UploadMedia(callCtx(), host.ServerID, adapterID, peerType, peerID, fileType, fileURL)
			},
			"qq": func(adapterID, action string, params map[string]any) (any, error) {
				return host.Adapter.QQAction(callCtx(), host.ServerID, adapterID, action, params)
			},
		})
	}
	if host.Permissions["ui"] && host.UI != nil {
		_ = vm.Set("registerPage", func(id, title string, schema any, options map[string]goja.Value) error {
			raw, err := json.Marshal(schema)
			if err != nil {
				return err
			}
			if len(raw) > 256<<10 {
				return errors.New("page schema exceeds limit")
			}
			page := Page{ID: id, PluginID: host.PluginID, ServerID: host.ServerID, Title: title, Schema: raw, Actions: map[string]PageAction{}}
			if menu, ok := options["menu"]; ok {
				page.Menu = menu.String()
			}
			if loader, ok := goja.AssertFunction(options["load"]); ok {
				page.Load = func(ctx context.Context, req PageRequest) (any, error) {
					// Guest code reads lowerCamelCase; Go structs export ToValue
					// with their field names, so build the payload explicitly.
					return g.invoke(instance, host, ctx, loader, map[string]any{"serverId": req.ServerID, "query": req.Query})
				}
			}
			if actions, ok := options["actions"].(*goja.Object); ok {
				if len(actions.Keys()) > 32 {
					return errors.New("page action limit exceeded")
				}
				for _, name := range actions.Keys() {
					if callback, ok := goja.AssertFunction(actions.Get(name)); ok {
						page.Actions[name] = func(ctx context.Context, req ActionRequest) (any, error) {
							return g.invoke(instance, host, ctx, callback, map[string]any{"serverId": req.ServerID, "input": req.Input})
						}
					}
				}
			}
			return host.UI.RegisterPage(page)
		})
	}
}

type pluginDataAPI interface {
	Get(context.Context, string) (json.RawMessage, error)
	Set(context.Context, string, json.RawMessage) error
}

func (g *GojaRuntime) exposeData(instance *gojaVM, name string, backend pluginDataAPI, remove func(context.Context, string) error) {
	api := map[string]any{
		"get": func(key string) (any, error) {
			raw, err := backend.Get(instance.callContext, key)
			if errors.Is(err, os.ErrNotExist) {
				return nil, nil
			}
			if err != nil {
				return nil, err
			}
			var value any
			err = json.Unmarshal(raw, &value)
			return value, err
		},
		"set": func(key string, value any) error {
			raw, err := json.Marshal(value)
			if err != nil {
				return err
			}
			return backend.Set(instance.callContext, key, raw)
		},
	}
	if remove != nil {
		api["delete"] = func(key string) error { return remove(instance.callContext, key) }
	}
	_ = instance.vm.Set(name, api)
}

func requestPluginHTTP(instance *gojaVM, client HTTPAPI, method, url string, body []byte) (any, error) {
	status, data, err := client.Do(instance.callContext, method, url, body)
	if err != nil {
		return nil, err
	}
	return map[string]any{"status": status, "body": string(data)}, nil
}

func (g *GojaRuntime) log(instance *gojaVM, host Host, level string, args []any) {
	if !host.Permissions["log"] {
		return
	}
	if time.Since(instance.logWindow) >= time.Minute {
		instance.logWindow = time.Now()
		instance.logCount = 0
	}
	if instance.logCount >= 100 {
		return
	}
	instance.logCount++
	parts := make([]string, 0, len(args))
	for _, value := range args {
		parts = append(parts, fmt.Sprint(value))
	}
	message := strings.Join(parts, " ")
	if len(message) > 8192 {
		message = message[:8192]
	}
	if host.Logger != nil {
		host.Logger.Log(level, message)
	} else if g.Logger != nil {
		g.Logger.Log(level, "["+host.PluginID+"/"+host.ServerID+"] "+message)
	}
}

func ioReadLimited(reader io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("resource exceeds byte limit")
	}
	return data, nil
}
