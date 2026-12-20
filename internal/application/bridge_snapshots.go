package application

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sort"
	"strings"
	"sync"
	"time"

	"easybot/internal/bridge"
)

// BridgeListener describes the listener actually bound by bootstrap, never browser input.
type BridgeListener struct {
	State          string  `json:"state"`
	ListenAddress  string  `json:"listenAddress"`
	PublicTemplate string  `json:"publicTemplate"`
	Scheme         string  `json:"scheme"`
	Path           string  `json:"path"`
	IsWildcard     bool    `json:"isWildcard"`
	Error          *string `json:"error"`
}

func NewBridgeListener(address string, tls bool) BridgeListener {
	result := BridgeListener{State: "unavailable", Scheme: "ws", Path: "/bridge"}
	if tls {
		result.Scheme = "wss"
	}
	if address == "" {
		return result
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		message := "Bridge 监听地址无效"
		result.Error = &message
		return result
	}
	result.State, result.ListenAddress = "ready", address
	ip := net.ParseIP(host)
	result.IsWildcard = host == "" || (ip != nil && ip.IsUnspecified())
	// A bound private/loopback address is not evidence of a public deployment address.
	result.PublicTemplate = result.Scheme + "://" + net.JoinHostPort("<core-host>", port) + result.Path
	return result
}

type SnapshotRuntime interface {
	Status(string) (bridge.Status, error)
	Query(context.Context, string, string) ([]byte, error)
}
type SnapshotBlock struct {
	State     string         `json:"state"`
	Data      map[string]any `json:"data"`
	Items     []any          `json:"items"`
	Source    string         `json:"source"`
	Error     *string        `json:"error"`
	UpdatedAt *time.Time     `json:"updatedAt"`
}
type SnapshotCapability struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	State  string `json:"state"`
	Source string `json:"source"`
}
type SnapshotCapabilities struct {
	State  string               `json:"state"`
	Items  []SnapshotCapability `json:"items"`
	Source string               `json:"source"`
	Error  *string              `json:"error"`
}
type SnapshotPlayers struct {
	State   string `json:"state"`
	Summary struct {
		Online    *int `json:"online"`
		ListKnown bool `json:"listKnown"`
	} `json:"summary"`
	Items  []any   `json:"items"`
	Source string  `json:"source"`
	Error  *string `json:"error"`
}
type BridgeSnapshot struct {
	ServerID         string               `json:"serverId"`
	GeneratedAt      time.Time            `json:"generatedAt"`
	Refresh          bool                 `json:"refresh"`
	Listener         BridgeListener       `json:"listener"`
	Connection       bridge.Status        `json:"connection"`
	Capabilities     SnapshotCapabilities `json:"capabilities"`
	Profile          SnapshotBlock        `json:"profile"`
	Extensions       SnapshotBlock        `json:"extensions"`
	InstalledPlugins SnapshotBlock        `json:"installedPlugins"`
	Players          SnapshotPlayers      `json:"players"`
}
type snapshotCacheEntry struct {
	ready   chan struct{}
	block   SnapshotBlock
	expires time.Time
}
type BridgeSnapshots struct {
	repository RecordRepository
	runtime    SnapshotRuntime
	listener   BridgeListener
	mu         sync.Mutex
	cache      map[string]*snapshotCacheEntry
	ttl        time.Duration
	timeout    time.Duration
}

func NewBridgeSnapshots(repository RecordRepository, runtime SnapshotRuntime, listener BridgeListener) *BridgeSnapshots {
	return &BridgeSnapshots{repository: repository, runtime: runtime, listener: listener, cache: make(map[string]*snapshotCacheEntry), ttl: 10 * time.Second, timeout: 2 * time.Second}
}

// Read assembles independent, read-only observations. A failed RPC never hides other cards.
func (s *BridgeSnapshots) Read(ctx context.Context, id string, refresh bool) (BridgeSnapshot, error) {
	record, err := s.repository.Get(ctx, "servers", id)
	if err != nil {
		return BridgeSnapshot{}, err
	}
	result := BridgeSnapshot{ServerID: id, GeneratedAt: time.Now().UTC(), Refresh: refresh, Listener: s.listener,
		Connection:   bridge.Status{ServerID: id, ServerName: record.Name, State: "unavailable"},
		Capabilities: SnapshotCapabilities{State: "unavailable", Items: []SnapshotCapability{}, Source: "plugin_identify"}}
	if s.runtime != nil {
		result.Connection, err = s.runtime.Status(id)
		if err != nil {
			return BridgeSnapshot{}, err
		}
	}
	state := result.Connection.State
	result.Capabilities.State = state
	result.Profile = emptySnapshotBlock(state, "GET_SERVER_INFO")
	result.Extensions = emptySnapshotBlock(state, "GET_EXTENSIONS")
	result.InstalledPlugins = emptySnapshotBlock(state, "GET_INSTALLED_PLUGIN")
	result.Players = SnapshotPlayers{State: state, Source: "SERVER_STATE"}
	if state != "online" {
		return result, nil
	}
	result.Capabilities.State = "unknown"
	if len(result.Connection.Capabilities) > 0 {
		result.Capabilities.State = "ready"
	}
	for _, capability := range result.Connection.Capabilities {
		result.Capabilities.Items = append(result.Capabilities.Items, SnapshotCapability{ID: capability, Label: capability, State: "supported", Source: "plugin_identify"})
	}
	if result.Connection.PlayersKnown {
		count := result.Connection.OnlinePlayers
		result.Players.Summary.Online = &count
	}
	// Existing plugins do not expose an inbound installed-plugin query.
	result.InstalledPlugins = emptySnapshotBlock("unsupported", "protocol_review")
	var playerBlock SnapshotBlock
	var wait sync.WaitGroup
	for _, job := range []struct {
		op   string
		dest *SnapshotBlock
	}{
		{"GET_SERVER_INFO", &result.Profile}, {"GET_EXTENSIONS", &result.Extensions},
		{"PLAYER_LIST", &playerBlock},
	} {
		wait.Add(1)
		go func(op string, dest *SnapshotBlock) {
			defer wait.Done()
			*dest = s.query(ctx, id, result.Connection.ConnectionID, op, refresh)
		}(job.op, job.dest)
	}
	wait.Wait()
	result.Players.State, result.Players.Error = playerBlock.State, playerBlock.Error
	if playerBlock.State == "ready" {
		result.Players.Items = playerBlock.Items
		result.Players.Summary.ListKnown = true
		count := len(playerBlock.Items)
		result.Players.Summary.Online = &count
		result.Players.Source = "PLAYER_LIST"
	}
	// Do not return cached online data if the connection changed during RPC assembly.
	current, err := s.runtime.Status(id)
	if err != nil {
		return BridgeSnapshot{}, err
	}
	if current.State != "online" || current.ConnectionID != result.Connection.ConnectionID {
		result.Connection = current
		result.Capabilities.State = current.State
		result.Capabilities.Items = []SnapshotCapability{}
		result.Profile = emptySnapshotBlock(current.State, "GET_SERVER_INFO")
		result.Extensions = emptySnapshotBlock(current.State, "GET_EXTENSIONS")
		result.InstalledPlugins = emptySnapshotBlock(current.State, "GET_INSTALLED_PLUGIN")
		result.Players = SnapshotPlayers{State: current.State, Source: "SERVER_STATE"}
	}
	return result, nil
}
func emptySnapshotBlock(state, source string) SnapshotBlock {
	return SnapshotBlock{State: state, Source: source, Items: []any{}}
}
func (s *BridgeSnapshots) query(ctx context.Context, id, connection, operation string, refresh bool) SnapshotBlock {
	key := id + "/" + connection + "/" + operation
	s.mu.Lock()
	entry := s.cache[key]
	if entry != nil && (entry.expires.IsZero() || (!refresh && time.Now().Before(entry.expires))) {
		s.mu.Unlock()
		select {
		case <-entry.ready:
			return entry.block
		case <-ctx.Done():
			return failedSnapshotBlock(operation, ctx.Err())
		}
	}
	// Evict expired observations, including those from superseded connections.
	for key, cached := range s.cache {
		if !cached.expires.IsZero() && time.Now().After(cached.expires) {
			delete(s.cache, key)
		}
	}
	entry = &snapshotCacheEntry{ready: make(chan struct{})}
	s.cache[key] = entry
	s.mu.Unlock()
	rpcCtx, cancel := context.WithTimeout(ctx, s.timeout)
	raw, err := s.runtime.Query(rpcCtx, id, operation)
	cancel()
	block := decodeSnapshotBlock(operation, raw, err)
	s.mu.Lock()
	entry.block = block
	entry.expires = time.Now().Add(s.ttl)
	// A cancelled HTTP request should not poison subsequent readers.
	if ctx.Err() != nil {
		delete(s.cache, key)
	}
	close(entry.ready)
	s.mu.Unlock()
	return block
}
func failedSnapshotBlock(operation string, err error) SnapshotBlock {
	block := emptySnapshotBlock("error", operation)
	message := "插件查询失败"
	if errors.Is(err, context.DeadlineExceeded) {
		message = "插件查询超时"
		block.State = "timeout"
	}
	if errors.Is(err, context.Canceled) {
		message = "查询已取消"
	}
	if errors.Is(err, bridge.ErrServerOffline) {
		message = "插件已离线"
		block.State = "offline"
	}
	block.Error = &message
	return block
}
func decodeSnapshotBlock(operation string, raw []byte, err error) SnapshotBlock {
	if err != nil {
		return failedSnapshotBlock(operation, err)
	}
	var data map[string]any
	if json.Unmarshal(raw, &data) != nil || data == nil {
		return failedSnapshotBlock(operation, errors.New("invalid callback"))
	}
	if success, ok := data["success"].(bool); ok && !success {
		return failedSnapshotBlock(operation, errors.New("plugin rejected query"))
	}
	block := emptySnapshotBlock("ready", operation)
	now := time.Now().UTC()
	block.UpdatedAt = &now
	switch operation {
	case "GET_SERVER_INFO":
		// Only expose known public fields: unexpected plugin fields may include secrets.
		block.Data = make(map[string]any)
		for _, key := range []string{"server_name", "server_version", "plugin_version", "command_supported", "papi_supported", "has_geyser", "has_floodgate", "has_skins_restorer", "online_mode", "is_command_supported", "is_papi_supported", "is_online_mode", "debug", "sync_message_mode"} {
			if value, ok := data[key]; ok {
				block.Data[key] = value
			}
		}
		if len(block.Data) == 0 {
			return failedSnapshotBlock(operation, errors.New("missing profile"))
		}
	case "GET_EXTENSIONS":
		items, ok := data["extensions"]
		if !ok {
			return failedSnapshotBlock(operation, errors.New("missing extensions"))
		}
		switch values := items.(type) {
		case map[string]any:
			keys := make([]string, 0, len(values))
			for key := range values {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				block.Items = append(block.Items, values[key])
			}
		case []any:
			block.Items = values
		default:
			return failedSnapshotBlock(operation, errors.New("invalid extensions"))
		}
	case "PLAYER_LIST":
		values, ok := data["list"].([]any)
		if !ok {
			return failedSnapshotBlock(operation, errors.New("invalid list"))
		}
		block.Items = values
	}
	return block
}

// ParseSnapshotRefresh accepts the documented explicit refresh values.
func ParseSnapshotRefresh(value string) bool {
	switch strings.ToLower(value) {
	case "1", "true", "yes":
		return true
	}
	return false
}
