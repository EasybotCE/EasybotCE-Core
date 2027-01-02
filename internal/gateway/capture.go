package gateway

import (
	"bytes"
	"compress/zlib"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/shirou/gopsutil/v4/disk"
	"go.minekube.com/gate/pkg/edition/java/proto/packet"
	"go.minekube.com/gate/pkg/edition/java/proto/state"
	"go.minekube.com/gate/pkg/edition/java/proto/util"
	"go.minekube.com/gate/pkg/gate/proto"
)

// Capture at the Gate/backend boundary. No TLS/login transcript or original
// forwarding handshake is ever serialized. Unknown packet bodies fail closed.
type chunk struct {
	dir  proto.Direction
	data []byte
}
type tap struct {
	net.Conn
	queue   chan chunk
	stop    chan struct{}
	once    sync.Once
	dropped atomic.Bool
}

func (t *tap) offer(dir proto.Direction, b []byte) {
	if t.dropped.Load() || len(b) == 0 {
		return
	}
	if len(b) > 128<<10 {
		t.dropped.Store(true)
		return
	}
	select {
	case t.queue <- chunk{dir, bytes.Clone(b)}:
	default:
		t.dropped.Store(true)
	}
}
func (t *tap) Read(b []byte) (int, error) {
	n, e := t.Conn.Read(b)
	t.offer(proto.ClientBound, b[:n])
	return n, e
}
func (t *tap) Write(b []byte) (int, error) { t.offer(proto.ServerBound, b); return t.Conn.Write(b) }
func (t *tap) Close() error                { t.once.Do(func() { close(t.stop) }); return t.Conn.Close() }

var sensitive = regexp.MustCompile("(?i)(login|register|auth|token|key|password|secret|passwd|code|pin|验证码|登录|密码|绑定)")

type frame struct {
	Channel   string `json:",omitempty"`
	Text      string `json:",omitempty"`
	At        time.Time
	Direction string
	Size, ID  int
	Packet    string
	Body      []byte `json:",omitempty"`
}
type decoder struct {
	policy     Policy
	protocol   proto.Protocol
	buffers    map[proto.Direction][]byte
	phase      *state.Registry
	compressed bool
	ack        bool
}

func (d *decoder) feed(c chunk, emit func(frame) bool) bool {
	if d.buffers == nil {
		d.buffers = map[proto.Direction][]byte{}
		d.phase = state.Handshake
	}
	data := append(d.buffers[c.dir], c.data...)
	for len(data) > 0 {
		rd := bytes.NewReader(data)
		n, e := util.ReadVarInt(rd)
		if e != nil {
			if len(data) < 5 {
				break
			}
			return false
		}
		if n <= 0 || n > 2<<20 {
			return false
		}
		if rd.Len() < n {
			break
		}
		body := data[len(data)-rd.Len():][:n]
		data = data[len(data)-rd.Len()+n:]
		if d.compressed {
			b := bytes.NewReader(body)
			size, e := util.ReadVarInt(b)
			if e != nil || size < 0 || size > 8<<20 {
				return false
			}
			body = body[len(body)-b.Len():]
			if size > 0 {
				z, e := zlib.NewReader(b)
				if e != nil {
					return false
				}
				body, e = io.ReadAll(io.LimitReader(z, int64(size)+1))
				z.Close()
				if e != nil || len(body) != size {
					return false
				}
			}
		}
		id, e := util.ReadVarInt(bytes.NewReader(body))
		if e != nil {
			return false
		}
		registry := state.FromDirection(c.dir, d.phase, d.protocol)
		if registry == nil {
			return false
		}
		pkt := registry.CreatePacket(proto.PacketID(id))
		if d.phase == state.Handshake {
			d.phase = state.Login
			continue
		}
		if d.phase == state.Login {
			switch pkt.(type) {
			case *packet.SetCompression:
				d.compressed = true
			case *packet.ServerLoginSuccess:
				if d.protocol < 764 {
					d.phase = state.Play
				} else {
					d.ack = true
				}
			case *packet.LoginAcknowledged:
				if d.ack {
					d.phase = state.Config
				}
			}
			continue
		}
		name := fmt.Sprintf("%T", pkt)
		if name == "*config.FinishedUpdate" && c.dir == proto.ServerBound {
			d.phase = state.Play
		}
		dir := "down"
		if c.dir == proto.ServerBound {
			dir = "up"
		}
		f := frame{At: time.Now().UTC(), Direction: dir, Size: n, ID: id, Packet: name}
		if pkt == nil {
			f.Packet = "unparsed"
		}
		if _, ok := pkt.(*packet.KeepAlive); ok {
			f.Body = body
		}
		payload := bytes.NewReader(body)
		_, _ = util.ReadVarInt(payload)
		switch name {
		case "*plugin.Message":
			if channel, e := util.ReadStringMax(payload, 256); e == nil && !sensitive.MatchString(channel) {
				f.Channel = channel
				if channel == "minecraft:brand" || channel == "MC|Brand" {
					brand, e := util.ReadStringMax(payload, 256)
					if e == nil && !sensitive.MatchString(brand) && d.policy.Bodies {
						f.Text = brand
					}
				} else {
					f.Packet = "unparsed"
					if d.policy.Bodies && slices.Contains(d.policy.Channels, channel) && !strings.HasPrefix(channel, "velocity:") && !sensitive.Match(body) {
						f.Body = body[len(body)-payload.Len():]
					}
				}
			}
		case "*chat.LegacyChat", "*chat.KeyedPlayerChat", "*chat.SessionPlayerChat", "*chat.SessionPlayerCommand", "*chat.KeyedPlayerCommand", "*chat.UnsignedPlayerCommand":
			if d.policy.Bodies && c.dir == proto.ServerBound {
				text, e := util.ReadStringMax(payload, 2048)
				if e == nil && !sensitive.MatchString(text) {
					f.Text = text
				}
			}
		}
		if !emit(f) {
			return false
		}
	}
	d.buffers[c.dir] = data
	return true
}
func (d *decoder) incomplete() bool {
	for _, b := range d.buffers {
		if len(b) != 0 {
			return true
		}
	}
	return false
}
func (m *Manager) observe(raw net.Conn, s Session, p Policy) net.Conn {
	if m.root == "" {
		return raw
	}
	t := &tap{Conn: raw, stop: make(chan struct{}), queue: make(chan chunk, 32)}
	go m.record(t, s, p)
	return t
}
func (m *Manager) warnCapture() {
	m.mu.Lock()
	m.stats.Warning = "捕获已停止，请检查磁盘空间与写入权限"
	m.mu.Unlock()
}
func (m *Manager) record(t *tap, s Session, p Policy) {
	defer t.dropped.Store(true)
	dir := filepath.Join(m.root, "captures")
	if os.MkdirAll(dir, 0700) != nil {
		m.warnCapture()
		return
	}
	if u, e := disk.Usage(dir); e != nil || u.Free < 128<<20 {
		m.warnCapture()
		return
	}
	file, e := os.OpenFile(filepath.Join(dir, s.ID+".part"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		m.warnCapture()
		return
	}
	enc := json.NewEncoder(file)
	if enc.Encode(map[string]any{"session": s.ID, "route": s.Route, "server": s.Server, "protocol": s.Protocol, "bodies": p.Bodies, "scope": "Gate backend", "redaction": "authentication excluded; selective bodies; unknown channels restricted to explicit list"}) != nil {
		file.Close()
		m.warnCapture()
		return
	}
	var total int64
	var truncated bool
	defer func() {
		if enc.Encode(map[string]bool{"truncated": truncated, "dropped": t.dropped.Load()}) != nil || file.Sync() != nil {
			file.Close()
			m.warnCapture()
			return
		}
		if file.Close() != nil || os.Rename(file.Name(), filepath.Join(dir, s.ID+".ndjson")) != nil {
			m.warnCapture()
			return
		}
		m.prune(p)
	}()
	dec := decoder{policy: p, protocol: proto.Protocol(s.Protocol)}
	emit := func(v frame) bool {
		data, e := json.Marshal(v)
		if e != nil {
			return false
		}
		total += int64(len(data) + 1)
		if total+1024 > int64(p.SessionMiB)<<20 {
			truncated = true
			return false
		}
		if _, e = file.Write(append(data, '\n')); e != nil {
			m.warnCapture()
			return false
		}
		return true
	}
	for {
		var c chunk
		select {
		case c = <-t.queue:
		case <-t.stop:
			select {
			case c = <-t.queue:
			default:
				truncated = dec.incomplete()
				return
			}
		}
		if t.dropped.Load() {
			truncated = true
			return
		}
		if !dec.feed(c, emit) {
			truncated = true
			return
		}
	}
}

type Capture struct {
	ID    string
	Bytes int64
	At    time.Time
}

func (m *Manager) Captures() []Capture {
	var out []Capture
	if m.root == "" {
		return out
	}
	entries, _ := os.ReadDir(filepath.Join(m.root, "captures"))
	for _, f := range entries {
		name := f.Name()
		if len(name) != 43 || name[36:] != ".ndjson" || uuid.Validate(name[:36]) != nil || !f.Type().IsRegular() {
			continue
		}
		if info, e := f.Info(); e == nil {
			out = append(out, Capture{name[:36], info.Size(), info.ModTime()})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out
}
func (m *Manager) prune(p Policy) {
	var sum int64
	for i, v := range m.Captures() {
		sum += v.Bytes
		if i >= p.Count || sum > int64(p.MiB)<<20 || time.Since(v.At) > time.Duration(p.Hours)*time.Hour {
			_ = os.Remove(filepath.Join(m.root, "captures", v.ID+".ndjson"))
		}
	}
}
func (m *Manager) OpenCapture(id string) (*os.File, error) {
	if len(id) != 36 || uuid.Validate(id) != nil || m.root == "" {
		return nil, os.ErrNotExist
	}
	return os.OpenInRoot(filepath.Join(m.root, "captures"), id+".ndjson")
}
