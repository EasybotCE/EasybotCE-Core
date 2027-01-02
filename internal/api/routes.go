package api

import "net/http"

func (s *server) registerRoutes(mux *http.ServeMux) {
	s.workspaceRoutes(mux)
	s.registerSystemRoutes(mux)
	s.registerAuthRoutes(mux)
	s.registerRecordRoutes(mux)
	s.registerCommandDiagnosticRoutes(mux)
	s.registerAdapterRoutes(mux)
	s.registerLogRoutes(mux)
	s.registerBridgeRoutes(mux)
	s.registerBindingRoutes(mux)
	s.registerExtensionRoutes(mux)
	s.registerManagedServerRoutes(mux)
}

func (s *server) registerSystemRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/health", s.health)
	mux.HandleFunc("GET /api/v1/app/info", s.info)
	mux.HandleFunc("GET /api/v1/dashboard/data", s.dashboard)
}

func (s *server) registerAuthRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/setup/status", s.setupStatus)
	mux.HandleFunc("GET /api/v1/auth/session", s.authSession)
	mux.HandleFunc("POST /api/v1/auth/login", s.login)
	mux.HandleFunc("POST /api/v1/auth/logout", s.logout)
}

func (s *server) registerRecordRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/servers", s.listServers)
	mux.HandleFunc("DELETE /api/v1/commands/unassigned/{id}", s.discardUnassignedCommand)
	mux.HandleFunc("GET /api/v1/commands/unassigned", s.listUnassignedCommands)
	mux.HandleFunc("POST /api/v1/commands/unassigned/{id}/assign", s.assignUnassignedCommand)
	serverRoute := func(pattern string, handler http.HandlerFunc) {
		mux.HandleFunc(pattern, s.withServerScope(handler))
	}
	serverRoute("GET /api/v1/servers/{serverId}", s.getServer)
	serverRoute("GET /api/v1/servers/{serverId}/bridge", s.serverBridgeSnapshot)
	serverRoute("PUT /api/v1/servers/{serverId}", s.updateServer)
	serverRoute("GET /api/v1/servers/{serverId}/groups", s.serverGroups)
	serverRoute("PUT /api/v1/servers/{serverId}/private-accounts/{adapterId}/{accountId}", s.setServerPrivateAccount)
	serverRoute("PUT /api/v1/servers/{serverId}/groups/{adapterId}/{peerType}/{peerId}", s.saveServerGroup)
	serverRoute("GET /api/v1/servers/{serverId}/commands", s.serverCommands)
	serverRoute("GET /api/v1/servers/{serverId}/commands/{id}", s.getServerCommand)
	serverRoute("GET /api/v1/servers/{serverId}/records/{kind}", s.serverRecords)
	serverRoute("GET /api/v1/servers/{serverId}/records/{kind}/{id}", s.getServerRecord)
	serverRoute("POST /api/v1/servers/{serverId}/records/{kind}", s.createServerRecord)
	serverRoute("PUT /api/v1/servers/{serverId}/records/{kind}/{id}", s.updateServerRecord)
	serverRoute("POST /api/v1/servers/{serverId}/commands", s.createServerCommand)
	serverRoute("PUT /api/v1/servers/{serverId}/commands/{id}", s.updateServerCommand)
	serverRoute("DELETE /api/v1/servers/{serverId}/records/{kind}/{id}", s.deleteServerRecord)
	serverRoute("DELETE /api/v1/servers/{serverId}/commands/{id}", s.deleteServerCommand)
	serverRoute("POST /api/v1/servers/{serverId}/commands/{id}/simulate", s.simulateServerCommand)
	serverRoute("POST /api/v1/servers/{serverId}/commands/diagnose", s.diagnoseServerCommands)
	serverRoute("POST /api/v1/servers/{serverId}/commands/simulate", s.simulateServerCommandDraft)
	serverRoute("POST /api/v1/servers/{serverId}/commands/validate", s.validateServerCommand)
	serverRoute("GET /api/v1/servers/{serverId}/commands/audit", s.serverCommandAudit)
	mux.HandleFunc("POST /api/v1/commands/{id}/simulate", s.simulateCommand)
	mux.HandleFunc("GET /api/v1/commands/audit", s.commandAudit)
	mux.HandleFunc("GET /api/v1/records", s.listRecords)
	mux.HandleFunc("POST /api/v1/records", s.createRecord)
	mux.HandleFunc("PUT /api/v1/records/{kind}/{id}", s.updateRecord)
	mux.HandleFunc("DELETE /api/v1/records/{kind}/{id}", s.deleteRecord)
	mux.HandleFunc("GET /api/v1/ai/providers/{id}/models", s.aiProviderModels)
}

func (s *server) registerAdapterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/social/groups", s.socialGroups)
	mux.HandleFunc("PUT /api/v1/adapter/{id}/enabled", s.adapterEnabled)
	mux.HandleFunc("DELETE /api/v1/adapter/{id}", s.deleteAdapter)
	mux.HandleFunc("GET /api/v1/adapter/types", s.adapterTypes)
	mux.HandleFunc("GET /api/v1/adapter/list", s.adapters)
	mux.HandleFunc("POST /api/v1/adapter/create", s.createAdapter)
	mux.HandleFunc("PUT /api/v1/adapter/{id}", s.updateAdapter)
	mux.HandleFunc("POST /api/v1/adapter/{id}/start", s.adapterStart)
	mux.HandleFunc("POST /api/v1/adapter/{id}/stop", s.adapterStop)
	mux.HandleFunc("POST /api/v1/adapter/{id}/test", s.adapterTest)
	mux.HandleFunc("POST /api/v1/adapter/{id}/restart", s.adapterRestart)
	mux.HandleFunc("GET /api/v1/adapter/{id}/status", s.adapterStatus)
	mux.HandleFunc("GET /api/v1/adapter/{id}/capabilities", s.adapterCapabilities)
	mux.HandleFunc("POST /api/v1/adapter/{id}/send", s.adapterSend)
	mux.HandleFunc("GET /api/v1/adapter/{id}/groups", s.adapterGroups)
	mux.HandleFunc("POST /api/v1/adapter/{id}/recall", s.adapterRecall)
	mux.HandleFunc("GET /api/v1/adapter/{id}/info", s.adapterInfo)
	mux.HandleFunc("GET /api/v1/adapter/{id}/friends", s.adapterFriends)
	mux.HandleFunc("POST /api/v1/adapter/{id}/onebot", s.adapterOneBotAction)
	mux.HandleFunc("POST /api/v1/adapter/{id}/group-ban", s.adapterGroupBan)
	mux.HandleFunc("POST /api/v1/adapter/{id}/group-kick", s.adapterGroupKick)
	mux.HandleFunc("POST /api/v1/adapter/{id}/send-markdown", s.adapterSendMarkdown)
	mux.HandleFunc("POST /api/v1/adapter/{id}/send-media", s.adapterSendMedia)
	mux.HandleFunc("POST /api/v1/adapter/{id}/send-card", s.adapterSendCard)
	mux.HandleFunc("POST /api/v1/adapter/{id}/upload-media", s.adapterUploadMedia)
	mux.HandleFunc("POST /api/v1/adapter/{id}/qq", s.adapterQQAction)
	mux.HandleFunc("POST /api/v1/adapter/{id}/media-file", s.adapterMediaFile)
	mux.HandleFunc("POST /api/v1/adapter/{id}/markdown-image", s.adapterMarkdownImage)
}

func (s *server) registerLogRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/logs", s.recentLogs)
	mux.HandleFunc("GET /api/v1/logs/export", s.exportLogs)
	mux.HandleFunc("GET /api/v1/logs/stream", s.streamLogs)
	mux.HandleFunc("GET /api/v1/logs/status", s.logStatus)
	mux.HandleFunc("PUT /api/v1/logs/settings", s.updateLogSettings)
}

func (s *server) registerBridgeRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/bridge/status", s.bridgeStatuses)
	mux.HandleFunc("GET /api/v1/bridge/{id}/status", s.bridgeStatus)
	mux.HandleFunc("POST /api/v1/bridge/{id}/send", s.bridgeSend)
	serverRoute := func(pattern string, handler http.HandlerFunc) {
		mux.HandleFunc(pattern, s.withServerScope(handler))
	}
	serverRoute("GET /api/v1/servers/{serverId}/token", s.serverToken)
	serverRoute("POST /api/v1/servers/{serverId}/console", s.serverConsole)
	serverRoute("POST /api/v1/servers/{serverId}/token", s.rotateServerToken)
}

func (s *server) registerBindingRoutes(mux *http.ServeMux) {
	serverRoute := func(pattern string, handler http.HandlerFunc) {
		mux.HandleFunc(pattern, s.withServerScope(handler))
	}
	serverRoute("GET /api/v1/servers/{serverId}/bindings", s.listServerBindings)
	serverRoute("POST /api/v1/servers/{serverId}/bindings/challenges", s.serverBindingChallenges)
	serverRoute("POST /api/v1/servers/{serverId}/bindings/confirm", s.serverConfirmBinding)
	serverRoute("DELETE /api/v1/servers/{serverId}/bindings/{id}", s.serverDeleteBinding)
	serverRoute("GET /api/v1/servers/{serverId}/bindings/audit", s.serverBindingAudit)
	serverRoute("GET /api/v1/servers/{serverId}/bindings/settings", s.serverBindingSettings)
	serverRoute("PUT /api/v1/servers/{serverId}/bindings/settings", s.updateServerBindingSettings)
	mux.HandleFunc("GET /api/v1/bindings", s.listBindings)
	mux.HandleFunc("POST /api/v1/bindings/challenges", s.bindingChallenges)
	mux.HandleFunc("POST /api/v1/bindings/confirm", s.confirmBinding)
	mux.HandleFunc("DELETE /api/v1/bindings/{id}", s.deleteBinding)
	mux.HandleFunc("GET /api/v1/bindings/audit", s.bindingAudit)
	mux.HandleFunc("GET /api/v1/bindings/settings", s.bindingSettings)
	mux.HandleFunc("PUT /api/v1/bindings/settings", s.updateBindingSettings)
}

func (s *server) registerCommandDiagnosticRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/commands/validate", s.validateCommand)
	mux.HandleFunc("POST /api/v1/commands/simulate", s.simulateCommandDraft)
	mux.HandleFunc("POST /api/v1/commands/diagnose", s.diagnoseCommands)
}
