package bridge

import (
	"context"
	"easybot/internal/model"
	"easybot/internal/store"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func adapterOf(t *testing.T, manager *Manager) string {
	t.Helper()
	items, err := manager.db.List(context.Background(), "adapters")
	if err != nil || len(items) != 1 {
		t.Fatalf("adapter fixture: %v %v", items, err)
	}
	return items[0].ID
}
func TestRevokedServerCannotReceive(t *testing.T) {
	for _, action := range []string{"disable", "delete", "token"} {
		t.Run(action, func(t *testing.T) {
			db, manager, _, _, id, ruleID := newTestStack(t)
			conn := dialPlugin(t, manager, testToken)
			ctx := context.Background()
			rec, err := db.Get(ctx, "servers", id)
			if err != nil {
				t.Fatal(err)
			}
			switch action {
			case "disable":
				rec.Enabled = false
				_, err = db.Save(ctx, rec)
			case "delete":
				if err = db.Delete(ctx, "routes", ruleID); err == nil {
					err = db.Delete(ctx, "servers", id)
				}
			case "token":
				rec.Detail = `{"token":"replacement"}`
				_, err = db.Save(ctx, rec)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := manager.SendToChat(id, "after revocation"); !errors.Is(err, ErrServerOffline) {
				t.Fatal(err)
			}
			_ = conn.SetReadDeadline(time.Now().Add(time.Second))
			var packet map[string]any
			if err := conn.ReadJSON(&packet); err == nil {
				t.Fatalf("revoked socket received packet: %v", packet)
			}
		})
	}
}

type failingRepository struct {
	Repository
	fail atomic.Bool
}

func (r *failingRepository) Get(ctx context.Context, kind, id string) (model.Record, error) {
	if r.fail.Load() {
		return model.Record{}, errors.New("database unavailable")
	}
	return r.Repository.Get(ctx, kind, id)
}
func TestPlayerJoinRejectsUnavailableOrMalformedBindingConfig(t *testing.T) {
	for _, mode := range []string{"database", "malformed"} {
		t.Run(mode, func(t *testing.T) {
			db, m, _, _, id, _ := newTestStack(t)
			repo := &failingRepository{Repository: db}
			m.db = repo
			conn := dialPlugin(t, m, testToken)
			if mode == "database" {
				repo.fail.Store(true)
			} else {
				rec, _ := db.Get(context.Background(), "servers", id)
				rec.Detail = `{`
				if _, err := db.Save(context.Background(), rec); err != nil {
					t.Fatal(err)
				}
			}
			packet, err := json.Marshal(map[string]any{"op": OpPacket, "exec_op": ExecPlayerJoin, "callback_id": "join", "player": map[string]string{"player_name": "Steve"}})
			if err != nil {
				t.Fatal(err)
			}
			m.handleFrame(m.session(id), packet)
			var reply map[string]any
			if err := conn.ReadJSON(&reply); err != nil {
				t.Fatal(err)
			}
			if reply["kick"] != true || reply["kick_message"] != "服务器绑定配置暂时不可用，请稍后重试。" {
				t.Fatalf("binding config failed open: %v", reply)
			}
		})
	}
}
func TestDisabledOrUnknownGroupCannotReceiveMinecraft(t *testing.T) {
	for _, mode := range []string{"disabled", "unknown"} {
		t.Run(mode, func(t *testing.T) {
			db, m, r, social, id, ruleID := newTestStack(t)
			ctx := context.Background()
			adapter := adapterOf(t, m)
			if mode == "disabled" {
				g, err := db.ServerSocialGroup(ctx, id, adapter, "group", "999")
				if err != nil {
					t.Fatal(err)
				}
				g.Enabled = false
				if err := db.SetServerSocialGroup(ctx, id, g); err != nil {
					t.Fatal(err)
				}
			} else {
				rule, _ := db.Get(ctx, "routes", ruleID)
				rule.Detail = `{"serverId":"` + id + `","adapterId":"` + adapter + `","groupId":"unknown"}`
				if _, err := db.Save(ctx, rule); err != nil {
					t.Fatal(err)
				}
			}
			r.OnMinecraftChat(id, SyncMessagePacket{Message: "private text"})
			if _, ok := social.last(); ok {
				t.Fatal("disabled or unknown group received chat")
			}
		})
	}
}
func TestTemplatePreservesPlaceholderTextInUserValues(t *testing.T) {
	for i := 0; i < 100; i++ {
		got := render("{content} {player} {unknown}", "", map[string]string{"content": "literal {player}", "player": "Steve"})
		if got != "literal {player} Steve {unknown}" {
			t.Fatal(got)
		}
	}
}

func TestAuthorizationSuspendedDuringStorageFailure(t *testing.T) {
	db, m, _, _, id, _ := newTestStack(t)
	repo := &failingRepository{Repository: db}
	m.db = repo
	dialPlugin(t, m, testToken)
	s := m.session(id)
	repo.fail.Store(true)
	if err := m.SendToChat(id, "unverified"); !errors.Is(err, ErrServerOffline) || !s.suspended.Load() {
		t.Fatal("unverified send permitted", err)
	}
	repo.fail.Store(false)
	if !m.sessionAuthorized(s) || s.suspended.Load() {
		t.Fatal("failed to resume")
	}
	repo.fail.Store(true)
	s.authMu.Lock()
	s.unavailableSince = time.Now().Add(-2 * authGrace)
	s.authMu.Unlock()
	if m.sessionAuthorized(s) {
		t.Fatal("allowed stale authorization")
	}
	m.Close()
	if m.Online(id) {
		t.Fatal("socket survived shutdown")
	}
}

type countingRepository struct {
	Repository
	reads atomic.Int32
}

func (r *countingRepository) ServerRevision() uint64 {
	return r.Repository.(revisionSource).ServerRevision()
}

func (r *countingRepository) Get(ctx context.Context, kind, id string) (model.Record, error) {
	r.reads.Add(1)
	return r.Repository.Get(ctx, kind, id)
}

func TestBridgeCachedAuthorization(t *testing.T) {
	db, m, _, _, id, _ := newTestStack(t)
	repo := &countingRepository{Repository: db}
	m.db = repo
	dialPlugin(t, m, testToken)
	before := repo.reads.Load()
	for range 10 {
		if err := m.SendToChat(id, "hello"); err != nil {
			t.Fatal(err)
		}
	}
	if got := repo.reads.Load() - before; got != 0 {
		t.Fatalf("%d extra reads", got)
	}
	if !m.sessionAuthorized(m.session(id)) || repo.reads.Load() != before+1 {
		t.Fatal("refresh did not revalidate")
	}
}

func TestSuspendedQueueDropAndShutdownTimeout(t *testing.T) {
	m := NewManager(nil, nil, Callbacks{})
	s := &session{serverID: "s"}
	m.sessions["s"] = s
	s.suspended.Store(true)
	m.enqueueSocial(s, func() { t.Error("suspended event ran") })
	deadline := time.Now().Add(time.Second)
	for {
		m.mu.RLock()
		_, running := m.queues["s"]
		status := m.statuses["s"]
		m.mu.RUnlock()
		if !running {
			if status.DroppedEvents != 1 {
				t.Fatal(status)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("suspended queue did not drain")
		}
		time.Sleep(time.Millisecond)
	}
	s.suspended.Store(false)
	started, release := make(chan struct{}), make(chan struct{})
	m.enqueueSocial(s, func() { close(started); <-release })
	<-started
	done := make(chan struct{})
	go func() { m.shutdown(10 * time.Millisecond); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		close(release)
		t.Fatal("shutdown blocked on callback")
	}
	select {
	case <-m.drained:
		close(release)
		t.Fatal("reported drained with callback still running")
	default:
	}
	close(release)
	select {
	case <-m.drained:
	case <-time.After(time.Second):
		t.Fatal("callback did not signal completion")
	}
}

func TestSignalDrainedIsIdempotent(t *testing.T) {
	m := NewManager(nil, nil, Callbacks{})
	m.mu.Lock()
	m.closed = true
	m.signalDrainedLocked()
	m.signalDrainedLocked()
	m.mu.Unlock()
	select {
	case <-m.drained:
	default:
		t.Fatal("drained was not signalled")
	}
}

type blockedSender struct{ started chan struct{} }

func (b blockedSender) Send(ctx context.Context, _, _, _, _ string) (string, error) {
	close(b.started)
	<-ctx.Done()
	return "", ctx.Err()
}

func TestCloseCancelsSocialSend(t *testing.T) {
	_, m, r, _, id, _ := newTestStack(t)
	b := blockedSender{make(chan struct{})}
	r.social = b
	dialPlugin(t, m, testToken)
	m.enqueueSocial(m.session(id), func() { r.OnMinecraftChat(id, SyncMessagePacket{Message: "hello"}) })
	select {
	case <-b.started:
	case <-time.After(2 * time.Second):
		t.Fatal("send did not start")
	}
	m.Close()
	m.Close()
	select {
	case <-m.drained:
	default:
		t.Fatal("active worker survived shutdown")
	}
}

type changingRepository struct {
	*countingRepository
	save   func(context.Context, model.Record) (model.Record, error)
	change atomic.Bool
}

func (r *changingRepository) Get(ctx context.Context, kind, id string) (model.Record, error) {
	record, err := r.countingRepository.Get(ctx, kind, id)
	if err == nil && r.change.Swap(false) {
		disabled := record
		disabled.Enabled = false
		_, err = r.save(ctx, disabled)
	}
	return record, err
}

func TestAuthorizationDiscardsReadRacingWithDisable(t *testing.T) {
	db, m, _, _, id, _ := newTestStack(t)
	repo := &changingRepository{countingRepository: &countingRepository{Repository: db}, save: db.Save}
	m.db = repo
	dialPlugin(t, m, testToken)
	repo.change.Store(true)
	if m.sessionAuthorized(m.session(id)) {
		t.Fatal("accepted stale authorization")
	}
	if err := m.SendToChat(id, "after disable"); !errors.Is(err, ErrServerOffline) {
		t.Fatal(err)
	}
}

type bumpingRepository struct {
	*countingRepository
	db       *store.Store
	serverID string
	left     atomic.Int32
}

func (r *bumpingRepository) Get(ctx context.Context, kind, id string) (model.Record, error) {
	record, err := r.countingRepository.Get(ctx, kind, id)
	if err == nil && kind == "servers" && id == r.serverID && r.left.Add(-1) >= 0 {
		if current, getErr := r.db.Get(ctx, "servers", r.serverID); getErr == nil {
			current.Name += "-edited"
			_, _ = r.db.Save(ctx, current)
		}
	}
	return record, err
}

// A concurrent configuration edit is retried on the next poll; it must not be
// mistaken for a storage outage that suspends the session.
func TestRevisionConflictDoesNotSuspendSession(t *testing.T) {
	db, m, _, _, id, _ := newTestStack(t)
	repo := &bumpingRepository{countingRepository: &countingRepository{Repository: db}, db: db, serverID: id}
	m.db = repo
	dialPlugin(t, m, testToken)
	repo.left.Store(2)
	s := m.session(id)
	if m.sessionAuthorized(s) {
		t.Fatal("accepted authorization racing with a configuration write")
	}
	if s.suspended.Load() {
		t.Fatal("revision conflict suspended the session")
	}
	if err := m.SendToChat(id, "still connected"); err != nil {
		t.Fatal(err)
	}
}
