package bootstrap

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"easybot/internal/adapter/onebot11"
	"easybot/internal/api"
	"easybot/internal/application"
	"easybot/internal/application/events"
	"easybot/internal/bridge"
	"easybot/internal/config"
	"easybot/internal/gateway"
	"easybot/internal/managedserver"
	"easybot/internal/plugin"
	"easybot/internal/rendering"
	"easybot/internal/runtime"
	"easybot/internal/store"
	"easybot/internal/template"
	"easybot/internal/webui"
)

// Run loads modules, serves both listeners, and returns the process exit code.
func Run() (code int) {
	defer func() {
		if recovered := recover(); recovered != nil {
			consoleLogger().Error("程序异常退出", "error", fmt.Errorf("%v", recovered))
			code = 1
		}
	}()
	bootstrapLogger := consoleLogger()
	started := time.Now()
	settings, initialPassword, err := config.Load()
	if err != nil {
		bootstrapLogger.Error("启动配置读取失败", "error", err)
		return 1
	}
	logs := runtime.NewLogs(500, consoleLogger(settings.LogLevel))
	logger := logs.New("daemon")
	configLogger := logs.New("config")
	printBanner(logger)
	if initialPassword {
		configLogger.Info("首次启动已创建配置文件并生成默认管理密码", "path", settings.Path)
	} else {
		configLogger.Info("已加载守护进程配置", "path", settings.Path)
	}
	if settings.Create {
		configLogger.Warn("database.create=true 且 SQLite 文件不存在，本次启动将创建空数据库；确认数据无误后请把 create 改为 false", "path", settings.SQLitePath)
	}
	for name, value := range map[string]string{
		"EASYBOT_ADDR":          settings.Address,
		"EASYBOT_SQLITE_PATH":   settings.SQLitePath,
		"EASYBOT_ALLOWED_HOSTS": settings.AllowedHosts,
	} {
		if err := os.Setenv(name, value); err != nil {
			logger.Error("配置应用失败", "error", err)
			return 1
		}
	}
	databaseLogger := logger.WithGroup("DataBase")
	if settings.Database == "" {
		databaseLogger.Info("正在初始化 SQLite 数据库", "path", settings.SQLitePath)
	} else {
		databaseLogger.Info("正在初始化数据库...")
	}
	db, err := store.Open(settings.Database)
	if err != nil {
		databaseLogger.Error("数据库初始化失败", "error", err)
		return 1
	}
	defer db.Close()
	databaseLogger.Info("初始化完成，已连接 " + db.Dialect())

	address := settings.Address
	cert, key := settings.Certificate, settings.PrivateKey
	if err := config.ValidateListener(address, cert, key); err != nil {
		logger.Error("监听配置无效: "+address, "error", err)
		return 1
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		logger.Error("服务监听失败", "address", address, "error", err)
		return 1
	}
	defer listener.Close()
	bridgeListener, err := net.Listen("tcp", settings.BridgeAddress)
	if err != nil {
		logger.Error("Bridge 监听失败", "address", settings.BridgeAddress, "error", err)
		return 1
	}
	defer bridgeListener.Close()
	authLogger := logger.WithGroup("Authentication")
	admin, err := db.EnsureConfigAdmin(context.Background(), settings.Password)
	if err != nil {
		authLogger.Error("管理身份初始化失败", "error", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	authLogger.Info("管理密码认证初始化完成")
	defer stop()
	logLogger := logger.WithGroup("Log")
	logLogger.Info("正在初始化运行日志...")
	logSettings, err := db.GetLogSettings(context.Background())
	if err != nil {
		logLogger.Error("日志设置初始化失败", "error", err)
		return 1
	}
	writer := runtime.NewAsyncLogWriter(db, 2048)
	writer.SetEnabled(logSettings.Persistent)
	writer.SetMinLevel(logSettings.Level)
	logs.SetSink(writer.TryWrite)
	if logSettings.Persistent {
		logLogger.Info(fmt.Sprintf("持久化已启用，保留 %d 天，最多 %d 条", logSettings.RetentionDays, logSettings.MaxRows))
	} else {
		logLogger.Info("持久化已关闭，使用内存日志")
	}
	defer func() {
		flushCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		writer.Close(flushCtx)
	}()
	maintenanceCtx, stopMaintenance := context.WithCancel(ctx)
	maintenanceDone := make(chan struct{})
	go func() {
		defer close(maintenanceDone)
		maintainLogs(maintenanceCtx, db, logs.New("logs"))
	}()
	defer func() {
		stopMaintenance()
		<-maintenanceDone
	}()
	bridgeLogger := logs.New("bridge")
	assetDir := filepath.Join(filepath.Dir(settings.Path), "appdata")
	templateRepo, err := template.NewFileRepository(filepath.Join(assetDir, "templates.json"))
	if err != nil {
		logger.Error("模板注册表初始化失败", "error", err)
		return 1
	}
	templateService := template.NewService(filepath.Join(assetDir, "templates"), templateRepo)
	monitor := new(runtime.HostMonitor)
	go monitor.Run(ctx, filepath.Dir(settings.Path))
	browserDir := filepath.Join(assetDir, "chromium")
	renderer := rendering.NewChromiumRenderer(rendering.ChromiumConfig{
		ManagedDir:  browserDir,
		Executable:  os.Getenv("EASYBOT_CHROMIUM"),
		UserDataDir: os.Getenv("EASYBOT_CHROMIUM_PROFILE"),
		ArtifactDir: filepath.Join(assetDir, "render-jobs"),
		NoSandbox:   os.Getenv("EASYBOT_CHROMIUM_NO_SANDBOX") == "1",
	})
	defer renderer.Close()
	download := rendering.NewDownload(ctx, browserDir, renderer)
	defer download.Close()
	pluginRepo := &plugin.FileRepository{Path: filepath.Join(assetDir, "plugins.json")}
	pluginDataRoot := filepath.Join(assetDir, "plugin-data")
	// Plugin guest APIs are filled in once the bridge snapshot exists; the factory
	// only reads them when a plugin instance actually starts.
	var pluginBackend application.PluginHostBackend
	hostFactory := func(pluginID, serverID string, _ []string, config json.RawMessage) plugin.Host {
		configAPI, storageAPI, err := plugin.NewHostData(pluginDataRoot, pluginID, serverID, config)
		if err != nil {
			return plugin.Host{InitError: err}
		}
		return plugin.Host{Config: configAPI, Storage: storageAPI, Logger: plugin.SlogAdapter{Logger: logs.New(runtime.PluginLogSource(pluginID, serverID))}, Player: pluginBackend.Player(), Binding: pluginBackend.Binding(), Query: pluginBackend.Query(), Route: pluginBackend.Route(), Server: pluginBackend.Server(), Adapter: pluginBackend.Adapter(), Logs: pluginBackend.Logs()}
	}
	pluginManager, err := plugin.NewManager(filepath.Join(assetDir, "plugins"), pluginRepo, plugin.NewGojaRuntime(2*time.Second, plugin.SlogAdapter{Logger: logs.New("plugin")}), hostFactory, db)
	if err != nil {
		logger.Error("插件管理器初始化失败", "error", err)
		return 1
	}
	pluginManager.SetFailureLogger(func(pluginID, serverID string, err error) {
		if pluginID == "" {
			logs.New("plugin").Error("插件安装失败", "error", err)
			return
		}
		if serverID == "" {
			logs.New(runtime.PluginLogSource(pluginID, "")).Error("插件安装失败", "error", err)
			return
		}
		logs.New(runtime.PluginLogSource(pluginID, serverID)).Error("插件实例运行失败", "error", err)
	})
	defer pluginManager.Close()
	managedServers, err := managedserver.New(filepath.Join(assetDir, "servers"), db, logs.New("managed-server"))
	if err != nil {
		logger.Error("托管服务器管理器初始化失败", "error", err)
		return 1
	}
	// 托管进程状态变化以服务器作用域事件通知插件；订阅与授权仍由插件事件总线控制。
	managedServers.SetProcessObserver(func(event managedserver.ProcessEvent) {
		eventType := "server.process." + event.State
		payload, marshalErr := json.Marshal(map[string]any{"state": event.State, "pid": event.PID, "error": event.Error, "at": event.At})
		if marshalErr != nil {
			return
		}
		_, _ = pluginManager.Events().Publish(ctx, plugin.EventEnvelope{
			ID:         fmt.Sprintf("%s-%d", eventType, time.Now().UnixNano()),
			Type:       eventType,
			ServerID:   event.ServerID,
			OccurredAt: event.At,
			Source:     "managed",
			Payload:    json.RawMessage(payload),
		})
	})
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		managedServers.Shutdown(shutdownCtx)
	}()
	handlers := events.New(ctx, db, application.NewBindings(db), logs.New("adapter"), bridgeLogger)
	handlers.SetSocialPipeline(events.NewSocialPipeline(db), nil)
	handlers.SetExtensionPublisher(pluginManager.Events())
	adapters := onebot11.NewManager(ctx, db, handlers.OnSocialEvent)
	adapters.SetLogger(logs.New("adapter"))
	bridges := bridge.NewManager(db, bridgeLogger, handlers.BridgeCallbacks())
	bridges.SetMaxConnections(settings.BridgeMaxConnections)
	defer bridges.Close()
	bridgeInfo := application.NewBridgeListener(bridgeListener.Addr().String(), settings.BridgeCertificate != "")
	// Render context reads the server name, the triggering account's binding and
	// the online player list. The player list comes from a bridge snapshot and is
	// best-effort, so a disconnected server still renders a template.
	snapshots := application.NewBridgeSnapshots(db, bridges, bridgeInfo)
	pluginLogService := application.NewLogs(db, logs, writer)
	renderContext := application.StoreRenderContextProvider{Store: db, Players: application.SnapshotPlayerList{Snapshots: snapshots}}
	pluginBackend = application.PluginHostBackend{Store: db, Players: application.SnapshotPlayerList{Snapshots: snapshots}, Routes: db, ServerRecords: db, Bridges: bridges, Managed: managedServers, Adapters: adapters, Snapshots: snapshots, LogQuery: pluginLogService, Logger: logs.New("plugin")}
	if err := pluginManager.StartEnabled(ctx); err != nil {
		logger.Error("插件恢复启动失败", "error", err)
	}
	commands := application.NewCommands(db, adapters, logs.New("commands"))
	commands.SetPlaceholderResolver(bridges)
	commands.SetExtensionPublisher(pluginManager.Events())
	commands.SetPluginCommands(pluginManager)
	commands.SetImageExecutor(application.NewTemplateCommandExecutor(templateService, renderer, application.NewAdapters(db, adapters, logs.New("adapter")), renderContext))
	handlers.SetSocialProcessor(func(e onebot11.Event) error { return commands.Handle(ctx, e) })
	adapters.SetProcessor(handlers.ProcessSocialEvent)
	router := bridge.NewRouter(db, bridges, adapters, bridgeLogger)
	commands.SetGameExecutor(application.ServerGame{DB: db, Bridge: bridges, Local: managedServers}, router.CommandEvent)
	handlers.Connect(adapters, router)
	if err := adapters.StartEnabled(ctx); err != nil {
		logger.Error("适配器初始化失败", "error", err)
	} else if count := adapters.RuntimeCount(); count > 0 {
		logger.Info(fmt.Sprintf("已初始化 %d 个适配器实例", count))
	}
	gw := gateway.New(db.SaveGatewaySession, assetDir)
	defer gw.Close()
	apiHandler := api.NewForListenerWithManagers(db, logs.New("api"), logs, adapters, bridges, listener.Addr().String(), settings.Password, admin.ID, bridgeInfo, api.ManagerOptions{Gateway: gw, Router: router, Host: monitor, Download: download, Templates: templateService, Renderer: renderer, Plugins: pluginManager, ManagedServers: managedServers}, writer)
	server := &http.Server{
		Addr:              address,
		Handler:           webui.New(apiHandler),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      90 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	bridgeMux := http.NewServeMux()
	bridgeMux.Handle("/bridge", bridges)
	bridgeServer := &http.Server{Addr: settings.BridgeAddress, Handler: bridgeMux, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 90 * time.Second, IdleTimeout: 60 * time.Second}
	logs.New("web").Info("管理路由初始化完成")
	printStartup(logs.New("web"), listener.Addr().String(), cert != "", settings.Password, initialPassword)
	scheme := "ws"
	if settings.BridgeCertificate != "" {
		scheme = "wss"
	}
	logs.New("bridge").Info("监听地址: " + scheme + "://" + bridgeListener.Addr().String() + "/bridge")
	logger.WithGroup("Startup").Info(fmt.Sprintf("初始化完成，耗时 %d ms", time.Since(started).Milliseconds()))
	logger.Info("管理界面及后台服务初始化完成")
	serveErr := make(chan error, 2)
	go func() {
		if cert != "" {
			serveErr <- server.ServeTLS(listener, cert, key)
			return
		}
		serveErr <- server.Serve(listener)
	}()
	go func() {
		if settings.BridgeCertificate != "" {
			serveErr <- bridgeServer.ServeTLS(bridgeListener, settings.BridgeCertificate, settings.BridgePrivateKey)
			return
		}
		serveErr <- bridgeServer.Serve(bridgeListener)
	}()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		bridges.Close()
		adapters.Shutdown(shutdownCtx)
		if err := server.Shutdown(shutdownCtx); err != nil {
			logger.Error("管理服务关闭失败", "error", err)
		}
		if err := bridgeServer.Shutdown(shutdownCtx); err != nil {
			logger.Error("Bridge 服务关闭失败", "error", err)
		}
		logger.Info("守护进程服务已停止")
	case err := <-serveErr:
		if err != nil && err != http.ErrServerClosed {
			logger.Error("服务已停止", "error", err)
			return 1
		}
	}
	return 0
}
