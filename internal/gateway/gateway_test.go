package gateway

import (
	"bytes"
	"errors"
	"go.minekube.com/gate/pkg/edition/java/proto/packet"
	"go.minekube.com/gate/pkg/edition/java/proto/util"
	"go.minekube.com/gate/pkg/gate/proto"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

func free(t *testing.T) string {
	t.Helper()
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	return l.Addr().String()
}
func TestGatewayStatusAndRollback(t *testing.T) {
	m := New(nil)
	defer m.Close()
	v := Route{ID: "test", Server: "alpha", Target: Target{Mode: "proxy", Address: free(t), Bind: free(t), Auth: "offline", Forward: "legacy", Host: "game.test"}}
	if err := m.Apply([]Route{v}, Defaults(), false, nil); err != nil {
		t.Fatal(err)
	}
	if err := m.Apply(nil, Defaults(), false, func() error { return errors.New("db busy") }); err == nil {
		t.Fatal("uncommitted swap")
	}
	for _, host := range []string{"game.test", "unknown.test"} {
		c, e := net.DialTimeout("tcp", v.Bind, time.Second)
		if e != nil {
			t.Fatal(e)
		}
		c.SetDeadline(time.Now().Add(time.Second * 3))
		var buf, frame bytes.Buffer
		h := packet.Handshake{ProtocolVersion: 47, ServerAddress: host, Port: 25565, NextStatus: 1}
		buf.WriteByte(0)
		if e = h.Encode(nil, &buf); e != nil {
			t.Fatal(e)
		}
		util.WriteVarInt(&frame, buf.Len())
		frame.Write(buf.Bytes())
		frame.Write([]byte{1, 0})
		if _, e = c.Write(frame.Bytes()); e != nil {
			t.Fatal(e)
		}
		n, e := util.ReadVarInt(c)
		if host == "game.test" && (e != nil || n < 8) {
			t.Fatal(n, e)
		}
		if host != "game.test" && e == nil {
			t.Fatal("unknown domain accepted")
		}
		c.Close()
	}
	if err := m.Apply([]Route{v, v}, Defaults(), false, nil); err == nil {
		t.Fatal("duplicate target")
	}
	v.Address = v.Bind
	if err := m.Apply([]Route{v}, Defaults(), false, nil); err == nil {
		t.Fatal("loopback accepted")
	}
}

func TestLoginCaptureExcluded(t *testing.T) {
	d := decoder{protocol: 47}
	calls := 0
	emit := func(v frame) bool {
		calls++
		if bytes.Contains(v.Body, []byte("secret")) {
			t.Fatal("login leaked")
		}
		return true
	}
	for _, part := range []chunk{{proto.ServerBound, []byte{1, 0, 7, 0, 's', 'e'}}, {proto.ServerBound, []byte("cret")}, {proto.ClientBound, []byte{1, 2, 1, 0}}} {
		if !d.feed(part, emit) {
			t.Fatal("decoder rejected frame")
		}
	}
	if calls != 1 {
		t.Fatalf("expected one play frame, got %d", calls)
	}
}

func TestCaptureMarksPartialPacketAsIncomplete(t *testing.T) {
	d := decoder{protocol: 47}
	if !d.feed(chunk{dir: proto.ClientBound, data: []byte{5, 0}}, func(frame) bool { return true }) {
		t.Fatal("partial frame should wait for more bytes")
	}
	if !d.incomplete() {
		t.Fatal("partial frame was not retained as incomplete")
	}
	d.buffers[proto.ClientBound] = nil
	if d.incomplete() {
		t.Fatal("empty decoder reported an incomplete frame")
	}
}

func TestBanAndExportBoundary(t *testing.T) {
	m := New(nil, t.TempDir())
	defer m.Close()
	m.policy = Defaults()
	m.policy.Bans = []Ban{{Value: "192.0.2.0/24", Server: "alpha"}}
	if !m.banned("alpha", "192.0.2.1", "") || m.banned("beta", "192.0.2.1", "") {
		t.Fatal("scope")
	}
	if _, err := m.OpenCapture("../config.json"); err == nil {
		t.Fatal("accepted non-ID")
	}
}

func TestOfflinePlayerReachesBackend(t *testing.T) {
	listener, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	m := New(nil, t.TempDir())
	defer m.Close()
	v := Route{ID: "offline", Server: "alpha", Target: Target{Mode: "proxy", Address: listener.Addr().String(), Bind: free(t), Auth: "offline", Forward: "legacy"}}
	if err = m.Apply([]Route{v}, Defaults(), false, nil); err != nil {
		t.Fatal(err)
	}
	c, err := net.Dial("tcp", v.Bind)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	deadline := time.Now().Add(4 * time.Second)
	c.SetDeadline(deadline)
	listener.SetDeadline(deadline)
	var frame, body bytes.Buffer
	h := packet.Handshake{ProtocolVersion: 47, ServerAddress: "example.test", Port: 25565, NextStatus: 2}
	body.WriteByte(0)
	if err = h.Encode(nil, &body); err != nil {
		t.Fatal(err)
	}
	util.WriteVarInt(&frame, body.Len())
	frame.Write(body.Bytes())
	frame.Write([]byte{6, 0, 4, 'A', 'l', 'e', 'x'})
	if _, err = c.Write(frame.Bytes()); err != nil {
		t.Fatal(err)
	}
	peer, err := listener.Accept()
	if err != nil {
		t.Fatal(err, m.Snapshot())
	}
	defer peer.Close()
	peer.SetDeadline(deadline)
	forwarded, err := handshake(peer)
	if err != nil || !strings.Contains(forwarded.ServerAddress, "\x00127.0.0.1\x00") {
		t.Fatal(err, forwarded)
	}
	active := m.Snapshot().Sessions
	if len(active) != 1 || active[0].Name != "Alex" || !strings.HasPrefix(active[0].Identity, "offline:") {
		t.Fatal(active)
	}
	if !m.Disconnect(active[0].ID) {
		t.Fatal("disconnect")
	}
}

func TestViaRuntime(t *testing.T) {
	binary := os.Getenv("EASYBOT_VIA_BINARY")
	if binary == "" {
		t.Skip("set EASYBOT_VIA_BINARY to verified vialite v0.3.14")
	}
	dir := t.TempDir()
	m := New(nil, dir)
	m.viaBinaryPath = binary
	defer m.Close()
	v := Route{ID: "via", Server: "alpha", Target: Target{Mode: "proxy", Address: free(t), Bind: free(t), Auth: "offline", Forward: "legacy", Convert: true}}
	if e := m.Apply([]Route{v}, Defaults(), false, nil); e != nil {
		t.Fatal(e)
	}
	d := m.mapping[v.Bind][""].d
	for range 200 {
		if s := d.via.Load(); s != nil && s.Healthy() {
			addr, err := s.BackendDialAddress("target")
			if err != nil {
				t.Fatal(err)
			}
			t.Log(d.health(), addr)
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal(d.health())
}
