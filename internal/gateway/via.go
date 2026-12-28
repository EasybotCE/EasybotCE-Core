package gateway

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"go.minekube.com/gate/pkg/edition/java/proxy"
	"go.minekube.com/vialite"
)

const viaVersion = "v0.3.14"

var hashes = map[string]string{
	"vialite-linux-amd64":       "2fa4032c6013d1846ae662064fa8a2dc72ac84f5dbc4ecde0ca874e6c42fc003",
	"vialite-linux-arm64":       "84c70621b3bef1e8c73d078fcdd50f55a0966bcc9485b1f57f73817d222e876e",
	"vialite-windows-amd64.exe": "38954cc34ed6725a05b9430e4c991801c2d5a7fc629326d8b8d0bbddb05afb9b",
}
var installMu sync.Mutex

func viaBinary(ctx context.Context, root string) (string, error) {
	name := "vialite-" + runtime.GOOS + "-" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	digest := hashes[name]
	if digest == "" || root == "" {
		return "", errors.New("此平台暂无经校验的转换组件")
	}
	installMu.Lock()
	defer installMu.Unlock()
	dir := filepath.Join(root, "components", viaVersion)
	if e := os.MkdirAll(dir, 0700); e != nil {
		return "", e
	}
	path := filepath.Join(dir, name)
	if file, e := os.Open(path); e == nil {
		defer file.Close()
		h := sha256.New()
		if _, e = io.Copy(h, file); e != nil || fmt.Sprintf("%x", h.Sum(nil)) != digest {
			return "", errors.New("转换组件校验失败")
		}
		return path, nil
	}
	req, e := http.NewRequestWithContext(ctx, "GET", vialite.DefaultDownloadBase+"/"+viaVersion+"/"+name, nil)
	if e != nil {
		return "", e
	}
	resp, e := http.DefaultClient.Do(req)
	if e != nil {
		return "", e
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("vialite HTTP %d", resp.StatusCode)
	}
	f, e := os.CreateTemp(dir, "via-*")
	if e != nil {
		return "", e
	}
	defer os.Remove(f.Name())
	h := sha256.New()
	_, e = io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, 512<<20))
	info, statErr := f.Stat()
	ce := f.Close()
	got := fmt.Sprintf("%x", h.Sum(nil))
	if e != nil || ce != nil || statErr != nil || got != digest {
		return "", fmt.Errorf("下载校验失败: bytes=%d sha256=%s", info.Size(), got)
	}
	if e = os.Chmod(f.Name(), 0700); e != nil {
		return "", e
	}
	if e = os.Rename(f.Name(), path); e != nil {
		return "", e
	}
	return path, nil
}

type destination struct {
	proxy.ServerInfo
	owner  *Manager
	route  Route
	via    atomic.Pointer[vialite.Server]
	status atomic.Value
	stop   context.CancelFunc
	users  atomic.Int32
}

func (d *destination) start() { d.startWithBinary("") }
func (d *destination) startWithBinary(provided string) {
	d.users.Store(1)
	if !d.route.Convert {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.stop = cancel
	d.status.Store("vialite " + viaVersion + " · 准备中")
	go func() {
		timeout, end := context.WithTimeout(ctx, 2*time.Minute)
		path := provided
		var e error
		if path == "" {
			path, e = viaBinary(timeout, d.owner.root)
		}
		end()
		if e != nil {
			d.status.Store("转换组件下载或校验失败")
			return
		}
		mode := vialite.ForwardingLegacy
		if d.route.Forward == "velocity" {
			mode = vialite.ForwardingVelocity
		}
		s, e := vialite.New(vialite.Options{Mode: vialite.ModeSubprocess, BinaryPath: path, Version: viaVersion, Offline: true, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), ShutdownTimeout: 3 * time.Second, Backends: []vialite.Backend{{Name: "target", Address: d.Addr().String(), Detect: true, Forwarding: mode}}})
		if e != nil {
			d.status.Store("转换配置无效")
			return
		}
		d.via.Store(s)
		d.status.Store("vialite " + viaVersion + " · 启动中")
		_ = s.Start(ctx)
		d.status.Store("vialite 已停止")
	}()
}
func (d *destination) release() {
	if d.users.Add(-1) == 0 && d.stop != nil {
		d.stop()
	}
}
func (d *destination) health() string {
	if s := d.via.Load(); s != nil && s.Healthy() {
		return "vialite " + viaVersion + " · 就绪"
	}
	v, _ := d.status.Load().(string)
	return v
}
func (d *destination) Dial(ctx context.Context, pl proxy.Player) (net.Conn, error) {
	addr := d.Addr().String()
	if d.route.Convert {
		s := d.via.Load()
		if s == nil || !s.Healthy() {
			return nil, errors.New("converter unavailable")
		}
		a, e := s.BackendDialAddress("target")
		if e != nil {
			return nil, e
		}
		tcp, e := net.ResolveTCPAddr("tcp", a)
		if e != nil || !tcp.IP.IsLoopback() {
			return nil, errors.New("nonlocal converter")
		}
		addr = tcp.String()
	}
	raw, e := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", addr)
	d.owner.mu.Lock()
	defer d.owner.mu.Unlock()
	for _, x := range d.owner.active {
		if x.player == pl {
			if e != nil {
				x.session.Reason = "后端连接失败"
				d.owner.risk(x.session.IP, d.route.Server, x.session.Reason, 0)
			}
			if e == nil && x.session.Capture {
				return d.owner.observe(raw, x.session, x.capturePolicy), nil
			}
			break
		}
	}
	return raw, e
}
