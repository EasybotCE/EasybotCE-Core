package rendering

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Release hashes computed from the corresponding chrome-for-testing-public
// archives on storage.googleapis.com. Only fetch these exact files at runtime.
const chromeVersion = "159.0.8154.112"

type release struct {
	platform string
	size     int64
	hash     string
}

var builds = map[string]release{
	"windows/amd64": {"win64", 130120919, "7AD3B156FFC0C19E6CB6ECB2767C00B4D97496425D1792688E1A98BED58E8CCD"},
	"windows/386":   {"win32", 119836995, "05114B94562F38218FCF7FC85FF58F88228F123C73680366206074F2B13DAD92"},
	"linux/amd64":   {"linux64", 131970436, "698E182D4E1144476A76E1453057A7CD8B4A5532270FF8813942DF620B02A802"},
	"darwin/arm64":  {"mac-arm64", 105866992, "8F64B835CBC04AB0A6F6CF014FCF5B1ACD97BC386045E96D5E3D8FDDC9714A54"},
	"darwin/amd64":  {"mac-x64", 112225692, "07DEEEE4D25BD2E561F7C5C215DD777E0D691F2088956F73D473323A8D3075A8"},
}

func target() release { return builds[runtime.GOOS+"/"+runtime.GOARCH] }
func (b release) executable(dir string) string {
	name := "chrome-headless-shell"
	if strings.HasPrefix(b.platform, "win") {
		name += ".exe"
	}
	return filepath.Join(dir, "chrome-headless-shell-"+b.platform, name)
}
func (r *ChromiumRenderer) executable() string {
	path, _ := r.executableSelection()
	return path
}

func (r *ChromiumRenderer) executableSelection() (string, string) {
	managed := ""
	if r.cfg.ManagedDir != "" && target().platform != "" {
		managed = target().executable(filepath.Join(r.cfg.ManagedDir, chromeVersion))
	}
	return selectChromiumExecutable(r.cfg.Executable, managed, os.Stat, detectChromium)
}

func selectChromiumExecutable(configured, managed string, stat func(string) (os.FileInfo, error), system func() string) (string, string) {
	if path := strings.TrimSpace(configured); path != "" {
		if st, err := stat(path); err == nil && st.Mode().IsRegular() {
			return path, "configured"
		}
	}
	if path := system(); path != "" {
		if st, err := stat(path); err == nil && st.Mode().IsRegular() {
			return path, "system"
		}
	}
	if managed != "" {
		if st, err := stat(managed); err == nil && st.Mode().IsRegular() {
			return managed, "managed"
		}
	}
	return "", ""
}

type DownloadStatus struct {
	State string `json:"state"`
	Total int64  `json:"total"`
	Bytes int64  `json:"bytes"`
	Speed int64  `json:"speed"`
	Error string `json:"error,omitempty"`
}
type Download struct {
	parent   context.Context
	dir, url string
	build    release
	probe    func(context.Context, string) error
	mu       sync.Mutex
	status   DownloadStatus
	cancel   context.CancelFunc
	done     chan struct{}
	closed   bool
}

func NewDownload(parent context.Context, dir string, r *ChromiumRenderer) *Download {
	b := target()
	d := &Download{parent: parent, dir: dir, build: b, url: "https://registry.npmmirror.com/-/binary/chrome-for-testing/" + chromeVersion + "/" + b.platform + "/chrome-headless-shell-" + b.platform + ".zip"}
	d.status = DownloadStatus{State: "idle", Total: b.size}
	installed := b.executable(filepath.Join(dir, chromeVersion))
	if st, err := os.Stat(installed); b.platform != "" && err == nil && st.Mode().IsRegular() {
		d.status.State = "ready"
		d.status.Bytes = b.size
	} else if st, err := os.Stat(d.partial()); err == nil {
		d.status.Bytes = st.Size()
		d.status.State = "paused"
	}
	d.probe = func(ctx context.Context, path string) error {
		cfg := r.cfg
		cfg.Executable = path
		candidate := NewChromiumRenderer(cfg)
		defer candidate.Close()
		if result := candidate.Probe(ctx); !result.Available {
			return fmt.Errorf("Chromium probe: %s", result.Error)
		}
		return nil
	}
	return d
}
func (d *Download) partial() string {
	return filepath.Join(d.dir, chromeVersion+"-"+d.build.platform+".part")
}
func (d *Download) installed() bool {
	if d.build.platform == "" {
		return false
	}
	st, err := os.Stat(d.build.executable(filepath.Join(d.dir, chromeVersion)))
	return err == nil && st.Mode().IsRegular()
}

func (d *Download) refreshInstalledLocked() {
	if d.cancel != nil || d.status.State != "ready" || d.installed() {
		return
	}
	d.status.State = "idle"
	d.status.Bytes = 0
	if st, err := os.Stat(d.partial()); err == nil {
		d.status.State = "paused"
		d.status.Bytes = st.Size()
	}
}

func (d *Download) Status() DownloadStatus {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.refreshInstalledLocked()
	return d.status
}
func (d *Download) Cancel() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cancel != nil {
		d.cancel()
	}
}
func (d *Download) Close() {
	d.mu.Lock()
	d.closed = true
	done := d.done
	d.mu.Unlock()
	d.Cancel()
	if done != nil {
		<-done
	}
}
func (d *Download) Start() error {
	return d.StartRepair(false)
}

// StartRepair replaces an existing managed browser only after the caller has
// confirmed that the selected managed executable failed its runtime probe.
func (d *Download) StartRepair(repair bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed || d.cancel != nil {
		return errors.New("download unavailable or already running")
	}
	if d.installed() {
		if !repair {
			d.status.State = "ready"
			d.status.Bytes = d.build.size
			return errors.New("Chromium is already installed")
		}
	} else if repair {
		return errors.New("managed Chromium installation is missing")
	}
	if d.status.State == "ready" {
		d.status.State = "idle"
		d.status.Bytes = 0
	}
	if d.build.platform == "" {
		return errors.New("no Chrome for Testing build for this platform")
	}
	ctx, cancel := context.WithCancel(d.parent)
	d.cancel = cancel
	d.done = make(chan struct{})
	d.status.State = "downloading"
	d.status.Error = ""
	go func() {
		err := d.install(ctx)
		d.mu.Lock()
		defer d.mu.Unlock()
		defer close(d.done)
		d.status.Speed = 0
		switch {
		case err == nil:
			d.status.State = "ready"
		case ctx.Err() != nil:
			d.status.State = "paused"
		default:
			d.status.State = "failed"
			d.status.Error = err.Error()
		}
		cancel()
		d.cancel = nil
	}()
	return nil
}
func (d *Download) install(ctx context.Context) error {
	if err := os.MkdirAll(d.dir, 0700); err != nil {
		return err
	}
	path := d.partial()
	if err := d.fetch(ctx, path); err != nil {
		return err
	}
	d.mu.Lock()
	d.status.State = "verifying"
	d.status.Speed = 0
	d.mu.Unlock()
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(h, f)
	f.Close()
	if err != nil {
		return err
	}
	if n != d.build.size || !strings.EqualFold(fmt.Sprintf("%x", h.Sum(nil)), d.build.hash) {
		if err := os.Remove(path); err != nil {
			return err
		}
		d.mu.Lock()
		d.status.Bytes = 0
		d.mu.Unlock()
		return errors.New("Chromium archive SHA-256 mismatch")
	}
	stage, err := os.MkdirTemp(d.dir, "install-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err := extractChrome(ctx, path, stage); err != nil {
		return err
	}
	if err := d.probe(ctx, d.build.executable(stage)); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	final := filepath.Join(d.dir, chromeVersion)
	// On Windows, Chrome's child processes can briefly retain a handle
	// after the probe closes. Never publish until the full tree can move.
	if err := d.publish(stage, final, ctx); err != nil {
		return err
	}
	_ = os.Remove(path)
	return nil
}

func (d *Download) publish(stage, final string, ctx context.Context) error {
	backup := ""
	if _, err := os.Lstat(final); err == nil {
		backup, err = os.MkdirTemp(d.dir, "chromium-backup-")
		if err != nil {
			return err
		}
		if err = os.Remove(backup); err != nil {
			return err
		}
		if err = os.Rename(final, backup); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	var err error
	for attempt := 0; ; attempt++ {
		err = os.Rename(stage, final)
		if err == nil {
			if backup != "" {
				_ = os.RemoveAll(backup)
			}
			return nil
		}
		if runtime.GOOS != "windows" || !errors.Is(err, os.ErrPermission) || attempt >= 40 {
			break
		}
		select {
		case <-ctx.Done():
			err = ctx.Err()
		case <-time.After(125 * time.Millisecond):
		}
		if ctx.Err() != nil {
			break
		}
	}
	if backup != "" {
		if restoreErr := os.Rename(backup, final); restoreErr != nil {
			return fmt.Errorf("publish Chromium: %w (restore previous installation: %v)", err, restoreErr)
		}
	}
	return err
}

func (d *Download) fetch(ctx context.Context, path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	start, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	if start >= d.build.size {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.url, nil)
	if err != nil {
		return err
	}
	if start > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", start))
	}
	client := &http.Client{Timeout: 30 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || len(via) > 6 {
			return errors.New("invalid mirror redirect")
		}
		return nil
	}}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		if start > 0 {
			if err = f.Truncate(0); err != nil {
				return err
			}
			if _, err = f.Seek(0, io.SeekStart); err != nil {
				return err
			}
			start = 0
		}
	case http.StatusPartialContent:
		if resp.Header.Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", start, d.build.size-1, d.build.size) {
			return errors.New("invalid download range")
		}
	default:
		return fmt.Errorf("mirror: HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength >= 0 && resp.ContentLength != d.build.size-start {
		return errors.New("unexpected download size")
	}
	buf := make([]byte, 128<<10)
	written, mark, at := start, start, time.Now()
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if written+int64(n) > d.build.size {
				return errors.New("download too large")
			}
			if _, err = f.Write(buf[:n]); err != nil {
				return err
			}
			written += int64(n)
			d.mu.Lock()
			d.status.Bytes = written
			if elapsed := time.Since(at).Seconds(); elapsed >= 0.4 {
				d.status.Speed = int64(float64(written-mark) / elapsed)
				at = time.Now()
				mark = written
			}
			d.mu.Unlock()
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	if written != d.build.size {
		return io.ErrUnexpectedEOF
	}
	return f.Sync()
}

func extractChrome(ctx context.Context, path, stage string) error {
	z, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer z.Close()
	budget := int64(1 << 30)
	for _, entry := range z.File {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		name := filepath.FromSlash(entry.Name)
		if !filepath.IsLocal(name) {
			return errors.New("unsafe archive path")
		}
		if entry.FileInfo().IsDir() {
			continue
		}
		if !entry.Mode().IsRegular() || entry.UncompressedSize64 > uint64(budget) {
			return errors.New("invalid archive entry")
		}
		out := filepath.Join(stage, name)
		if err := os.MkdirAll(filepath.Dir(out), 0700); err != nil {
			return err
		}
		src, err := entry.Open()
		if err != nil {
			return err
		}
		dst, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600|entry.Mode().Perm()&0100)
		if err != nil {
			src.Close()
			return err
		}
		n, err := io.Copy(dst, io.LimitReader(src, budget+1))
		src.Close()
		closeErr := dst.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		budget -= n
		if budget < 0 {
			return errors.New("archive too large")
		}
	}
	return nil
}
