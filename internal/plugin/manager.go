package plugin

import "context"

// PluginCommands lists the commands registered by plugins running on one server.
// It satisfies the command system's plugin source so the application layer does
// not need to reach into the registry.
func (m *Manager) PluginCommands(serverID string) []PluginCommandMeta {
	if m.commands == nil || serverID == "" {
		return nil
	}
	return m.commands.ListForServer(serverID)
}

// InvokePluginCommand runs one registered plugin command under its VM deadline.
func (m *Manager) InvokePluginCommand(ctx context.Context, pluginID, serverID, id string, args []string) (any, error) {
	if m.commands == nil {
		return nil, context.Canceled
	}
	return m.commands.Invoke(pluginID, serverID, id, ctx, args)
}

// ListWithContext and GetWithContext are readable aliases for the primary ctx-first methods.
func (m *Manager) ListWithContext(ctx context.Context) ([]Installation, error) { return m.List(ctx) }
func (m *Manager) GetWithContext(ctx context.Context, id string) (Installation, error) {
	return m.Get(ctx, id)
}

// LoadBindingsContext lists only bindings owned by one server.
func (m *Manager) LoadBindingsContext(ctx context.Context, serverID string) ([]Binding, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return m.ListBindings(ctx, serverID)
}

// GetBindingContext returns the binding for one server and plugin pair.
func (m *Manager) GetBindingContext(ctx context.Context, serverID, pluginID string) (Binding, error) {
	if err := ctx.Err(); err != nil {
		return Binding{}, err
	}
	return m.GetBinding(ctx, serverID, pluginID)
}

// BindContext and UnbindContext keep the server identity explicit at every call.
func (m *Manager) BindContext(ctx context.Context, serverID, pluginID string, req BindingRequest) (Binding, error) {
	return m.Bind(ctx, serverID, pluginID, req)
}
func (m *Manager) UnbindContext(ctx context.Context, serverID, pluginID string) error {
	return m.Unbind(ctx, serverID, pluginID)
}
