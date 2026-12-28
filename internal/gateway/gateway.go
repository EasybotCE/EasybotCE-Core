// Package gateway owns the public sockets. Gate receives a complete handshake
// on the selected virtual host's proxy, including the original mod suffix.
package gateway

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/robinbraemer/event"
	"go.minekube.com/common/minecraft/component"
	"go.minekube.com/gate/pkg/edition/java/config"
	"go.minekube.com/gate/pkg/edition/java/proto/packet"
	"go.minekube.com/gate/pkg/edition/java/proto/util"
	"go.minekube.com/gate/pkg/edition/java/proto/version"
	"go.minekube.com/gate/pkg/edition/java/proxy"
)

type Target struct {
	Convert  bool   `json:"convert,omitempty"`
	Mode     string `json:"mode,omitempty"`
	Bind     string `json:"bind,omitempty"`
	Host     string `json:"host,omitempty"`
	Address  string `json:"address,omitempty"`
	Auth     string `json:"auth,omitempty"`
	Forward  string `json:"forward,omitempty"`
	Secret   string `json:"secret,omitempty"`
	Capture  *bool  `json:"capture,omitempty"`
	Protocol int    `json:"protocol,omitempty"`
}
type Route struct {
	Target
	ID, Server string
}
type Ban struct {
	Value  string `json:"value"`
	Server string `json:"server,omitempty"`
	Until  int64  `json:"until,omitempty"`
}
type Policy struct {
	Bodies   bool            `json:"bodies"`
	Channels []string        `json:"channels,omitempty"`
	Entries  map[string]bool `json:"entries,omitempty"`
	Invalid  int             `json:"invalid"`

	Bans        []Ban `json:"bans,omitempty"`
	Rate        int   `json:"rate"`
	Concurrent  int   `json:"concurrent"`
	BanSeconds  int   `json:"banSeconds"`
	Capture     bool  `json:"capture"`
	HistoryDays int   `json:"historyDays"`
	Hours       int   `json:"hours"`
	MiB         int   `json:"mib"`
	Count       int   `json:"count"`
	SessionMiB  int   `json:"sessionMiB"`
}

func Defaults() Policy {
	return Policy{Rate: 60, Concurrent: 20, BanSeconds: 60, HistoryDays: 30, Hours: 24, MiB: 1024, Count: 1000, SessionMiB: 64}
}

type Session struct {
	ID, Route, Server, Bind, IP, Name, Identity, Reason string
	Protocol                                            int
	Start                                               time.Time
	End                                                 *time.Time
	Up, Down                                            int64
	PingMS                                              int64
	Capture                                             bool
}
type Risk struct {
	IP, Reason, Server string
	At                 time.Time
	Until              int64
}
type Stats struct {
	Components map[string]string
	Listeners  map[string]string
	Sessions   []Session
	Risks      []Risk
	Bytes      map[string][2]int64
	Warning    string
}
type conn struct {
	net.Conn
	read          io.Reader
	up, down      atomic.Int64
	session       Session
	capturePolicy Policy
	player        proxy.Player
}

func (c *conn) Read(b []byte) (int, error) { n, e := c.read.Read(b); c.up.Add(int64(n)); return n, e }
func (c *conn) Write(b []byte) (int, error) {
	n, e := c.Conn.Write(b)
	c.down.Add(int64(n))
	return n, e
}

type backend struct {
	d *destination
	Route
	p *proxy.Proxy
}
type window struct {
	since                  time.Time
	count, active, invalid int
	until                  int64
}
type Manager struct {
	root          string
	apply         sync.Mutex
	mu            sync.Mutex
	sockets       map[string]net.Listener
	mapping       map[string]map[string]*backend
	active        map[string]*conn
	windows       map[string]*window
	policy        Policy
	stats         Stats
	closed        bool
	viaBinaryPath string
	slots         chan struct{}
	history       chan Session
	done          chan struct{}
	persist       func(Session, Policy) error
}

func New(save func(Session, Policy) error, roots ...string) *Manager {
	m := &Manager{sockets: map[string]net.Listener{}, mapping: map[string]map[string]*backend{}, active: map[string]*conn{}, windows: map[string]*window{}, stats: Stats{Listeners: map[string]string{}, Bytes: map[string][2]int64{}}, slots: make(chan struct{}, 512), history: make(chan Session, 512), done: make(chan struct{}), persist: save}
	if len(roots) > 0 {
		m.root = roots[0]
	}
	go func() {
		defer close(m.done)
		for s := range m.history {
			m.mu.Lock()
			p := m.policy
			m.mu.Unlock()
			if save != nil && save(s, p) != nil {
				m.mu.Lock()
				m.stats.Warning = "会话记录写入失败"
				m.mu.Unlock()
			}
		}
	}()
	return m
}
func supported(v int) bool { return v >= 47 && version.Protocol(v).Supported() }
func Versions() map[int]string {
	out := map[int]string{}
	for _, v := range version.SupportedVersions {
		if supported(int(v.Protocol)) {
			out[int(v.Protocol)] = v.String()
		}
	}
	return out
}
func Validate(routes []Route, p Policy) error {
	if p.Invalid < 0 || p.Rate < 0 || p.Concurrent < 0 || p.BanSeconds < 0 || p.BanSeconds > 86400 || p.HistoryDays < 1 || p.HistoryDays > 3650 || p.Hours < 1 || p.Hours > 8760 || p.MiB < 1 || p.MiB > 1048576 || p.Count < 1 || p.Count > 100000 || p.SessionMiB < 1 || p.SessionMiB > p.MiB {
		return errors.New("风控阈值或保留上限无效")
	}
	for _, b := range p.Bans {
		_, a := netip.ParseAddr(b.Value)
		_, c := netip.ParsePrefix(b.Value)
		mode, id, _ := strings.Cut(b.Value, ":")
		if a != nil && c != nil && ((mode != "online" && mode != "offline") || uuid.Validate(id) != nil) {
			return errors.New("封禁目标需要 IP、CIDR 或带认证域的 UUID")
		}
	}
	seen := map[string]bool{}
	auth := map[string]string{}
	identities := map[string]string{}
	for _, v := range routes {
		host, port, e := net.SplitHostPort(v.Address)
		n, _ := strconv.Atoi(port)
		if e != nil || host == "" || n < 1 || n > 65535 || strings.ContainsAny(host, " /\\\x00") {
			return errors.New("目标地址必须为主机:端口")
		}
		if v.Mode == "direct" {
			if seen["direct/"+v.Server] {
				return errors.New("重复直连")
			}
			seen["direct/"+v.Server] = true
			continue
		}
		a, e := netip.ParseAddrPort(v.Bind)
		if v.Mode != "proxy" || e != nil || a.Port() == 0 || a.String() != v.Bind {
			return errors.New("监听入口必须为 IP:端口")
		}
		if v.Auth != "online" && v.Auth != "offline" || auth[v.Bind] != "" && auth[v.Bind] != v.Auth {
			return errors.New("同一入口须使用相同的认证模式")
		}
		if old := identities[v.Server]; old != "" && old != v.Auth {
			return errors.New("同一后端不能混用正版与离线身份")
		}
		identities[v.Server] = v.Auth
		auth[v.Bind] = v.Auth
		if v.Forward != "legacy" && v.Forward != "velocity" || v.Forward == "velocity" && (len(strings.TrimSpace(v.Secret)) < 16 || len(v.Secret) > 512) {
			return errors.New("请选择转发协议，Velocity 密钥至少 16 字节")
		}
		if v.Protocol != 0 && !supported(v.Protocol) {
			return errors.New("不支持该后端协议")
		}
		if len(v.Host) > 253 || strings.ContainsAny(v.Host, " /:*\x00") || seen[v.Bind+"/"+v.Host] {
			return errors.New("重复或无效域名，每个入口仅允许一个默认目标")
		}
		seen[v.Bind+"/"+v.Host] = true
	}
	return nil
}
func local(ip net.IP) bool {
	if ip.IsLoopback() || ip.IsUnspecified() {
		return true
	}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
			return true
		}
	}
	return false
}
func (m *Manager) prepare(v Route, binds map[string]bool) (*backend, error) {
	addr, e := net.ResolveTCPAddr("tcp", v.Address)
	if e != nil {
		return nil, fmt.Errorf("无法解析目标 %s", v.Address)
	}
	for b := range binds {
		a, _ := netip.ParseAddrPort(b)
		if int(a.Port()) == addr.Port && local(addr.IP) {
			return nil, errors.New("目标地址会形成网关回环")
		}
	}
	c := config.DefaultConfig
	c.Bind = v.Bind
	c.BuiltinCommands = false
	c.OnlineMode = v.Auth == "online"
	c.ForceKeyAuthentication = c.OnlineMode
	c.Forwarding.Mode = config.ForwardingMode(v.Forward)
	c.Forwarding.VelocitySecret = v.Secret
	c.Try = []string{"target"}
	c.Servers = map[string]string{"target": addr.String()}
	em := event.New()
	p, e := proxy.New(proxy.Options{Config: &c, EventMgr: em})
	if e != nil {
		return nil, e
	}
	d := &destination{ServerInfo: proxy.NewServerInfo("target", addr), owner: m, route: v}
	if _, e = p.Register(d); e != nil {
		return nil, e
	}
	event.Subscribe(em, 0, func(e *proxy.LoginEvent) {
		pl := e.Player()
		identity := v.Auth + ":" + pl.ID().String()
		m.mu.Lock()
		defer m.mu.Unlock()
		for _, x := range m.active {
			if x.RemoteAddr().String() != pl.RemoteAddr().String() || x.session.Route != v.ID {
				continue
			}
			x.player = pl
			x.session.Name = pl.Username()
			x.session.Identity = identity
			if m.banned(v.Server, x.session.IP, identity) {
				x.session.Reason = "玩家已封禁"
				m.risk(x.session.IP, v.Server, x.session.Reason, 0)
				e.Deny(&component.Text{Content: "Access denied"})
			}
			return
		}
		e.Deny(&component.Text{Content: "Session expired"})
	})
	return &backend{d, v, p}, nil
}

// Apply pre-binds new sockets, then commits the revision and swaps the dispatch
// table. Existing clients retain their original proxy until disconnect.
func (m *Manager) Apply(routes []Route, policy Policy, restore bool, commit func() error) error {
	m.apply.Lock()
	defer m.apply.Unlock()
	if m.closed {
		return errors.New("网关已关闭")
	}
	if err := Validate(routes, policy); err != nil {
		return err
	}
	binds := map[string]bool{}
	for _, v := range routes {
		if v.Mode == "proxy" {
			binds[v.Bind] = true
		}
	}
	table := map[string]map[string]*backend{}
	pending := map[string]net.Listener{}
	status := map[string]string{}
	defer func() {
		for _, l := range pending {
			l.Close()
		}
	}()
	for _, v := range routes {
		if v.Mode != "proxy" {
			continue
		}
		b, e := m.prepare(v, binds)
		if e != nil {
			if restore {
				status[v.Bind+"/"+v.Host] = e.Error()
				continue
			}
			return e
		}
		if table[v.Bind] == nil {
			table[v.Bind] = map[string]*backend{}
		}
		table[v.Bind][v.Host] = b
	}
	for k := range table {
		status[k] = "监听中"
		if m.sockets[k] != nil {
			continue
		}
		l, e := net.Listen("tcp", k)
		if e != nil {
			if restore {
				status[k] = e.Error()
				continue
			}
			return e
		}
		pending[k] = l
	}
	if commit != nil {
		if e := commit(); e != nil {
			return e
		}
	}
	m.mu.Lock()
	for _, targets := range m.mapping {
		for _, b := range targets {
			b.d.release()
		}
	}
	for _, targets := range table {
		for _, b := range targets {
			b.d.startWithBinary(m.viaBinaryPath)
		}
	}
	m.policy, m.mapping, m.stats.Listeners = policy, table, status
	if m.root != "" {
		go m.prune(policy)
	}
	for k, l := range m.sockets {
		if table[k] == nil {
			l.Close()
			delete(m.sockets, k)
		}
	}
	for k, l := range pending {
		m.sockets[k] = l
		go m.serve(k, l)
	}
	pending = nil
	m.mu.Unlock()
	return nil
}
func (m *Manager) serve(bind string, l net.Listener) {
	for {
		client, e := l.Accept()
		if e != nil {
			return
		}
		select {
		case m.slots <- struct{}{}:
			go m.accept(bind, client)
		default:
			client.Close()
		}
	}
}
func (m *Manager) banned(server, ip, id string) bool {
	a, _ := netip.ParseAddr(ip)
	for _, b := range m.policy.Bans {
		if b.Server != "" && b.Server != server || b.Until != 0 && b.Until <= time.Now().Unix() {
			continue
		}
		cidr, _ := netip.ParsePrefix(b.Value)
		if b.Value == ip || b.Value == id || cidr.Contains(a) {
			return true
		}
	}
	return false
}
func (m *Manager) risk(ip, server, reason string, until int64) {
	a := append([]Risk{{ip, reason, server, time.Now().UTC(), until}}, m.stats.Risks...)
	m.stats.Risks = a[:min(len(a), 200)]
}
func (m *Manager) accept(bind string, raw net.Conn) {
	defer func() { raw.Close(); <-m.slots }()
	ip, _, _ := net.SplitHostPort(raw.RemoteAddr().String())
	now := time.Now().UTC()
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	w := m.windows[ip]
	if w == nil {
		if len(m.windows) >= 4096 {
			for k, x := range m.windows {
				if x.active == 0 && x.until <= now.Unix() && now.Sub(x.since) > time.Minute {
					delete(m.windows, k)
				}
			}
		}
		if len(m.windows) >= 8192 {
			m.mu.Unlock()
			return
		}
		w = &window{}
		m.windows[ip] = w
	}
	if now.Sub(w.since) >= time.Minute {
		w.invalid = 0
		w.count = 0
		w.since = now
	}
	w.count++
	if m.banned("", ip, "") || w.until > now.Unix() {
		m.risk(ip, "", "来源已封禁", w.until)
		m.mu.Unlock()
		return
	}
	p := m.policy
	if p.Rate > 0 && w.count > p.Rate || p.Concurrent > 0 && w.active >= p.Concurrent {
		w.until = now.Unix() + int64(p.BanSeconds)
		m.risk(ip, "", "超过频率或并发上限", w.until)
		m.mu.Unlock()
		return
	}
	w.active++
	s := Session{ID: uuid.NewString(), Bind: bind, IP: ip, Start: now, PingMS: -1}
	c := &conn{Conn: raw, session: s}
	m.active[s.ID] = c
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		w.active--
		delete(m.active, s.ID)
		t := time.Now().UTC()
		c.session.End = &t
		c.session.Up, c.session.Down = c.up.Load(), c.down.Load()
		id := c.session.Route
		if id != "" {
			v := m.stats.Bytes[id]
			m.stats.Bytes[id] = [2]int64{v[0] + c.session.Up, v[1] + c.session.Down}
		}
		if c.session.Reason == "" {
			c.session.Reason = "连接已关闭"
		}
		if !m.closed {
			select {
			case m.history <- c.session:
			default:
				m.stats.Warning = "会话队列已满"
			}
		}
	}()
	raw.SetReadDeadline(now.Add(5 * time.Second))
	var buf bytes.Buffer
	h, e := handshake(io.TeeReader(raw, &buf))
	m.mu.Lock()
	if e != nil {
		w.invalid++
		if p.Invalid > 0 && w.invalid >= p.Invalid {
			w.until = now.Unix() + int64(p.BanSeconds)
		}
		c.session.Reason = "无效握手"
		m.risk(ip, "", c.session.Reason, 0)
		m.mu.Unlock()
		return
	}
	host, _, _ := strings.Cut(h.ServerAddress, "\x00")
	host, _, _ = strings.Cut(host, "?")
	targets := m.mapping[bind]
	b := targets[strings.TrimSuffix(strings.ToLower(host), ".")]
	if b == nil && m.stats.Listeners[bind+"/"+strings.TrimSuffix(strings.ToLower(host), ".")] == "" {
		b = targets[""]
	}
	c.session.Protocol = h.ProtocolVersion
	switch {
	case b == nil:
		c.session.Reason = "未匹配域名"
	case m.banned(b.Server, ip, ""):
		c.session.Reason = "服务器范围封禁"
	case b.Convert && (b.d.via.Load() == nil || !b.d.via.Load().Healthy()):
		c.session.Reason = "转换组件不可用"
	case b.Convert && strings.Contains(h.ServerAddress, "\x00"):
		c.session.Reason = "暂未验证该加载器的跨版本组合"
	case h.NextStatus != 1 && (!supported(h.ProtocolVersion) || !b.Convert && b.Protocol != 0 && b.Protocol != h.ProtocolVersion || b.Forward == "velocity" && h.ProtocolVersion < 393):
		c.session.Reason = "不支持该协议或缺少转换组件"
	default:
		b.d.users.Add(1)
		defer b.d.release()
		c.session.Route, c.session.Server = b.ID, b.Server
		c.session.Capture = m.policy.Capture
		c.capturePolicy = m.policy
		if on, ok := m.policy.Entries[bind]; ok {
			c.session.Capture = on
		}
		if b.Capture != nil {
			c.session.Capture = *b.Capture
		}
	}
	if c.session.Reason != "" {
		m.risk(ip, "", c.session.Reason, 0)
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
	raw.SetReadDeadline(time.Time{})
	c.read = io.MultiReader(&buf, raw)
	b.p.HandleConn(c)
}
func handshake(r io.Reader) (packet.Handshake, error) {
	var h packet.Handshake
	size, e := util.ReadVarInt(r)
	if e != nil || size < 1 || size > 8192 {
		return h, errors.New("invalid length")
	}
	data := make([]byte, size)
	if _, e = io.ReadFull(r, data); e != nil {
		return h, e
	}
	rd := bytes.NewReader(data[1:])
	if data[0] != 0 || h.Decode(nil, rd) != nil || rd.Len() != 0 || h.NextStatus < 1 || h.NextStatus > 3 {
		return h, errors.New("invalid handshake")
	}

	return h, nil
}
func (m *Manager) Snapshot() Stats {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.stats
	out.Components = map[string]string{}
	for _, targets := range m.mapping {
		for _, b := range targets {
			if b.Convert {
				out.Components[b.ID] = b.d.health()
			}
		}
	}
	out.Bytes = map[string][2]int64{}
	for k, v := range m.stats.Bytes {
		out.Bytes[k] = v
	}
	for _, c := range m.active {
		s := c.session
		s.Up, s.Down = c.up.Load(), c.down.Load()
		if c.player != nil {
			if ping := c.player.Ping(); ping > 0 {
				s.PingMS = ping.Milliseconds()
			}
		}
		out.Sessions = append(out.Sessions, s)
		if s.Route != "" {
			v := out.Bytes[s.Route]
			out.Bytes[s.Route] = [2]int64{v[0] + s.Up, v[1] + s.Down}
		}
	}
	return out
}
func (m *Manager) Disconnect(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c := m.active[id]; c != nil {
		c.session.Reason = "管理员断开"
		c.Close()
		return true
	}
	return false
}
func (m *Manager) Close() {
	m.apply.Lock()
	defer m.apply.Unlock()
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	for _, targets := range m.mapping {
		for _, b := range targets {
			b.d.release()
		}
	}
	for _, l := range m.sockets {
		l.Close()
	}
	for _, c := range m.active {
		c.Close()
	}
	close(m.history)
	m.mu.Unlock()
	select {
	case <-m.done:
	case <-time.After(2 * time.Second):
	}
}
