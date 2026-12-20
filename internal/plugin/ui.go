package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

type PageRequest struct {
	ServerID string
	Query    map[string]string
}
type ActionRequest struct {
	ServerID string
	Input    json.RawMessage
}
type PageLoader func(context.Context, PageRequest) (any, error)
type PageAction func(context.Context, ActionRequest) (any, error)

// Page is a declarative UI contribution. Schema is never injected into the host
// document: the WebUI maps supported field types to its own components.
type Page struct {
	ID       string                `json:"id"`
	PluginID string                `json:"pluginId"`
	ServerID string                `json:"serverId,omitempty"`
	Title    string                `json:"title"`
	Menu     string                `json:"menu,omitempty"`
	Schema   json.RawMessage       `json:"schema"`
	Load     PageLoader            `json:"-"`
	Actions  map[string]PageAction `json:"-"`
}

const (
	maxPagesPerPluginServer = 32
	maxPagesTotal           = 512
)

type UIRegistry struct {
	mu    sync.RWMutex
	pages map[string]Page
}

func NewUIRegistry() *UIRegistry { return &UIRegistry{pages: map[string]Page{}} }

func pageKey(pluginID, serverID, pageID string) string {
	return pluginID + "\x00" + serverID + "\x00" + pageID
}

func (r *UIRegistry) RegisterPage(p Page) error {
	if p.PluginID == "" || p.ID == "" || p.Title == "" {
		return errors.New("plugin, page id and title are required")
	}
	if len(p.ID) > 64 || len(p.Title) > 128 || len(p.Menu) > 64 {
		return errors.New("page identifiers exceed their length limits")
	}
	if len(p.Schema) == 0 || len(p.Schema) > 256<<10 || !json.Valid(p.Schema) {
		return errors.New("page schema must be valid JSON within 256 KiB")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.pages) >= maxPagesTotal {
		return errors.New("plugin page registry is full")
	}
	count := 0
	for _, existing := range r.pages {
		if existing.PluginID == p.PluginID && existing.ServerID == p.ServerID {
			count++
		}
	}
	if count >= maxPagesPerPluginServer {
		return errors.New("plugin page limit exceeded")
	}
	key := pageKey(p.PluginID, p.ServerID, p.ID)
	if _, ok := r.pages[key]; ok {
		return errors.New("page already registered")
	}
	if p.Actions == nil {
		p.Actions = map[string]PageAction{}
	}
	r.pages[key] = p
	return nil
}

// List returns registered pages for one plugin, or every page when pluginID is
// empty. Pages registered by a running instance carry its server identity.
func (r *UIRegistry) List(pluginID string) []Page {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Page, 0, len(r.pages))
	for _, p := range r.pages {
		if pluginID == "" || p.PluginID == pluginID {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].PluginID != out[j].PluginID {
			return out[i].PluginID < out[j].PluginID
		}
		if out[i].ID != out[j].ID {
			return out[i].ID < out[j].ID
		}
		return out[i].ServerID < out[j].ServerID
	})
	return out
}

// ListForServer returns the pages visible to a server: pages registered by that
// server's instances plus server-independent (empty ServerID) pages.
func (r *UIRegistry) ListForServer(serverID string) []Page {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Page, 0, len(r.pages))
	for _, p := range r.pages {
		if p.ServerID == "" || p.ServerID == serverID {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].PluginID != out[j].PluginID {
			return out[i].PluginID < out[j].PluginID
		}
		if out[i].ID != out[j].ID {
			return out[i].ID < out[j].ID
		}
		return out[i].ServerID < out[j].ServerID
	})
	return out
}

func (r *UIRegistry) Get(pluginID, pageID string) (Page, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if p, ok := r.pages[pageKey(pluginID, "", pageID)]; ok {
		return p, nil
	}
	return Page{}, errors.New("page not found")
}

// GetForServer resolves a page for exactly one server scope. A server-scoped
// page only matches its own server; a global page matches any server.
func (r *UIRegistry) GetForServer(pluginID, pageID, serverID string) (Page, error) {
	if serverID == "" {
		return Page{}, errors.New("page lookup requires a server identity")
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if p, ok := r.pages[pageKey(pluginID, serverID, pageID)]; ok {
		return p, nil
	}
	if p, ok := r.pages[pageKey(pluginID, "", pageID)]; ok {
		return p, nil
	}
	return Page{}, errors.New("page not found")
}

func (r *UIRegistry) Load(ctx context.Context, pluginID, pageID string, req PageRequest) (any, error) {
	p, err := r.Get(pluginID, pageID)
	if err != nil {
		return nil, err
	}
	return loadPage(ctx, p, req)
}

func (r *UIRegistry) LoadForServer(ctx context.Context, pluginID, pageID, serverID string, req PageRequest) (any, error) {
	p, err := r.GetForServer(pluginID, pageID, serverID)
	if err != nil {
		return nil, err
	}
	if req.ServerID == "" {
		req.ServerID = serverID
	}
	if req.ServerID != serverID {
		return nil, errors.New("page request server identity mismatch")
	}
	return loadPage(ctx, p, req)
}

func loadPage(ctx context.Context, p Page, req PageRequest) (any, error) {
	if p.Load == nil {
		return map[string]any{}, nil
	}
	value, err := p.Load(ctx, req)
	if err != nil {
		return nil, err
	}
	return boundedResult(value)
}

func (r *UIRegistry) Invoke(ctx context.Context, pluginID, pageID, action string, req ActionRequest) (any, error) {
	p, err := r.Get(pluginID, pageID)
	if err != nil {
		return nil, err
	}
	return invokePage(ctx, p, action, req)
}

func (r *UIRegistry) InvokeForServer(ctx context.Context, pluginID, pageID, serverID, action string, req ActionRequest) (any, error) {
	p, err := r.GetForServer(pluginID, pageID, serverID)
	if err != nil {
		return nil, err
	}
	if req.ServerID == "" {
		req.ServerID = serverID
	}
	if req.ServerID != serverID {
		return nil, errors.New("page request server identity mismatch")
	}
	return invokePage(ctx, p, action, req)
}

func invokePage(ctx context.Context, p Page, action string, req ActionRequest) (any, error) {
	if err := validPageAction(action); err != nil {
		return nil, err
	}
	fn := p.Actions[action]
	if fn == nil {
		return nil, errors.New("page action not found")
	}
	if len(req.Input) > 256<<10 {
		return nil, errors.New("page action input exceeds 256 KiB")
	}
	if len(req.Input) > 0 && !json.Valid(req.Input) {
		return nil, errors.New("page action input must be valid JSON")
	}
	value, err := fn(ctx, req)
	if err != nil {
		return nil, err
	}
	return boundedResult(value)
}

func validPageAction(action string) error {
	if action == "" || len(action) > 64 {
		return errors.New("page action name is invalid")
	}
	for _, char := range action {
		if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '_' || char == '-') {
			return errors.New("page action name is invalid")
		}
	}
	return nil
}

// boundedResult makes every plugin return value JSON-serializable and bounded
// before it crosses into the API layer.
func boundedResult(value any) (any, error) {
	if value == nil {
		return map[string]any{}, nil
	}
	data, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("plugin result must be JSON serializable: %w", err)
	}
	if len(data) > 1<<20 {
		return nil, errors.New("plugin result exceeds 1 MiB")
	}
	var normalized any
	if err = json.Unmarshal(data, &normalized); err != nil {
		return nil, errors.New("plugin result must be JSON serializable")
	}
	return normalized, nil
}

func (r *UIRegistry) UnregisterPlugin(pluginID string) { r.UnregisterPluginServer(pluginID, "") }

func (r *UIRegistry) UnregisterPluginServer(pluginID, serverID string) {
	r.mu.Lock()
	for key, p := range r.pages {
		if p.PluginID != pluginID {
			continue
		}
		if serverID == "" || p.ServerID == serverID {
			delete(r.pages, key)
		}
	}
	r.mu.Unlock()
}
