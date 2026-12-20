package application

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"easybot/internal/bridge"
)

type snapshotRuntimeFake struct {
	mu       sync.Mutex
	statuses map[string]bridge.Status
	calls    map[string]int
	query    func(context.Context, string, string) ([]byte, error)
}

func (f *snapshotRuntimeFake) Status(id string) (bridge.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.statuses[id], nil
}
func (f *snapshotRuntimeFake) Query(ctx context.Context, id, op string) ([]byte, error) {
	f.mu.Lock()
	f.calls[id+"/"+op]++
	f.mu.Unlock()
	if f.query != nil {
		return f.query(ctx, id, op)
	}
	switch op {
	case "GET_SERVER_INFO":
		return []byte(fmt.Sprintf(`{"server_name":%q,"is_command_supported":false,"token":"must-not-leak"}`, id)), nil
	case "GET_EXTENSIONS":
		return []byte(`{"extensions":{"demo":{"name":"Demo","identifier":"demo"}}}`), nil
	case "PLAYER_LIST":
		return []byte(`{"list":[]}`), nil
	}
	return nil, errors.New("unexpected RPC")
}
func newSnapshotFixture() (*BridgeSnapshots, *snapshotRuntimeFake) {
	repo := newRecordRepositoryFake()
	fake := &snapshotRuntimeFake{statuses: map[string]bridge.Status{}, calls: map[string]int{}}
	for _, id := range []string{"one", "two"} {
		repo.items[id] = Record{ID: id, Kind: "servers", Name: id}
		fake.statuses[id] = bridge.Status{ServerID: id, State: "online", ConnectionID: id + "-connection"}
	}
	return NewBridgeSnapshots(repo, fake, NewBridgeListener("[::]:26991", true)), fake
}
func TestBridgeSnapshotsCacheIsolationRefreshAndReconnect(t *testing.T) {
	service, fake := newSnapshotFixture()
	for _, id := range []string{"one", "two", "one"} {
		result, err := service.Read(context.Background(), id, false)
		if err != nil || result.Profile.Data["server_name"] != id {
			t.Fatalf("server %s: %+v %v", id, result, err)
		}
		if result.Profile.Data["is_command_supported"] != false || result.Profile.Data["token"] != nil {
			t.Fatal("profile lost false or leaked private fields", result.Profile)
		}
		if result.Players.Summary.Online == nil || *result.Players.Summary.Online != 0 || !result.Players.Summary.ListKnown {
			t.Fatal("valid empty list must be known zero", result.Players)
		}
		if result.InstalledPlugins.State != "unsupported" || result.Capabilities.State != "unknown" {
			t.Fatal("unsupported query and absent declaration must remain distinct", result)
		}
	}
	fake.mu.Lock()
	calls := fake.calls["one/GET_SERVER_INFO"]
	invalid := fake.calls["one/GET_INSTALLED_PLUGIN"]
	fake.mu.Unlock()
	if calls != 1 || invalid != 0 {
		t.Fatalf("cached calls=%d invalid calls=%d", calls, invalid)
	}
	if _, err := service.Read(context.Background(), "one", true); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	status := fake.statuses["one"]
	status.ConnectionID = "new-connection"
	fake.statuses["one"] = status
	fake.mu.Unlock()
	if _, err := service.Read(context.Background(), "one", false); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.calls["one/GET_SERVER_INFO"] != 3 || fake.calls["two/GET_SERVER_INFO"] != 1 {
		t.Fatal("refresh/reconnect polluted another server", fake.calls)
	}
}
func TestBridgeSnapshotsPartialFailureAndUnknownPlayers(t *testing.T) {
	service, fake := newSnapshotFixture()
	service.timeout = 20 * time.Millisecond
	fake.query = func(ctx context.Context, id, op string) ([]byte, error) {
		switch op {
		case "GET_SERVER_INFO":
			return []byte(`{"server_version":"1.21","is_online_mode":false}`), nil
		case "GET_EXTENSIONS":
			return []byte(`{"extensions":{}}`), nil
		default:
			<-ctx.Done()
			return nil, ctx.Err()
		}
	}
	result, err := service.Read(context.Background(), "one", false)
	if err != nil {
		t.Fatal(err)
	}
	if result.Profile.State != "ready" || result.Extensions.State != "ready" || result.Players.State != "timeout" || result.Players.Summary.Online != nil || result.Players.Items != nil {
		t.Fatalf("incorrect degradation: %+v", result)
	}
	// A later connection supplies an authoritative count but no full player list.
	fake.mu.Lock()
	status := fake.statuses["one"]
	status.ConnectionID = "with-count"
	status.PlayersKnown = true
	status.OnlinePlayers = 3
	fake.statuses["one"] = status
	fake.mu.Unlock()
	result, err = service.Read(context.Background(), "one", false)
	if err != nil || result.Players.Summary.Online == nil || *result.Players.Summary.Online != 3 || result.Players.Summary.ListKnown {
		t.Fatal(result.Players, err)
	}
}
func TestBridgeSnapshotsOfflineUnknownAndDisconnectedDuringQuery(t *testing.T) {
	service, fake := newSnapshotFixture()
	if _, err := service.Read(context.Background(), "missing", false); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("missing server", err)
	}
	fake.mu.Lock()
	fake.statuses["one"] = bridge.Status{ServerID: "one", State: "offline"}
	fake.mu.Unlock()
	result, err := service.Read(context.Background(), "one", false)
	if err != nil || result.Profile.State != "offline" || result.Players.Summary.Online != nil || len(fake.calls) != 0 {
		t.Fatal(result, err)
	}
	fake.query = func(_ context.Context, id, op string) ([]byte, error) {
		fake.mu.Lock()
		fake.statuses[id] = bridge.Status{ServerID: id, State: "offline"}
		fake.mu.Unlock()
		if op == "GET_SERVER_INFO" {
			return []byte(`{"server_name":"stale"}`), nil
		}
		if op == "GET_EXTENSIONS" {
			return []byte(`{"extensions":{}}`), nil
		}
		return []byte(`{"list":[]}`), nil
	}
	result, err = service.Read(context.Background(), "two", false)
	if err != nil || result.Connection.State != "offline" || result.Profile.Data != nil || result.Players.Summary.Online != nil {
		t.Fatal("stale connection data escaped", result, err)
	}
}
func TestBridgeSnapshotConcurrentReadersCoalesce(t *testing.T) {
	service, fake := newSnapshotFixture()
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := service.Read(context.Background(), "one", false); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	fake.mu.Lock()
	defer fake.mu.Unlock()
	for key, count := range fake.calls {
		if count != 1 {
			t.Fatalf("%s queried %d times", key, count)
		}
	}
}
func TestBridgeListenerUsesBoundEndpoint(t *testing.T) {
	listener := NewBridgeListener("[::]:32123", true)
	if listener.State != "ready" || !listener.IsWildcard || listener.PublicTemplate != "wss://<core-host>:32123/bridge" {
		t.Fatal(listener)
	}
	if NewBridgeListener("", false).State != "unavailable" || NewBridgeListener("invalid", false).Error == nil {
		t.Fatal("invalid listener treated as ready")
	}
}
func TestBridgeSnapshotRejectsMalformedAndSecretErrors(t *testing.T) {
	for _, test := range []struct{ op, raw string }{{"GET_SERVER_INFO", `{}`}, {"PLAYER_LIST", `{"list":null}`}, {"GET_EXTENSIONS", `{"extensions":"bad"}`}, {"GET_SERVER_INFO", `{"success":false,"error":"secret"}`}} {
		block := decodeSnapshotBlock(test.op, []byte(test.raw), nil)
		if block.State != "error" || block.Error == nil || strings.Contains(*block.Error, "secret") {
			t.Fatal(block)
		}
	}
}
