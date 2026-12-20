package rendering

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func awaitDownload(t *testing.T, d *Download) DownloadStatus {
	t.Helper()
	select {
	case <-d.done:
		return d.Status()
	case <-time.After(3 * time.Minute):
		t.Fatal("download timeout")
	}
	return DownloadStatus{}
}
func TestDownloadAcrossRestarts(t *testing.T) {
	b := target()
	if b.platform == "" {
		t.Skip("no managed build on this platform")
	}
	dir := t.TempDir()
	d := NewDownload(t.Context(), dir, nil)
	if err := os.WriteFile(d.partial(), []byte("part"), 0600); err != nil {
		t.Fatal(err)
	}
	d.Close()
	paused := NewDownload(t.Context(), dir, nil)
	if got := paused.Status(); got.State != "paused" || got.Bytes != 4 {
		t.Fatal(got)
	}
	paused.Close()
	// A crash between publishing the installation and cleaning up the
	// archive must not prompt another download.
	path := b.executable(filepath.Join(dir, chromeVersion))
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("installed"), 0700); err != nil {
		t.Fatal(err)
	}
	installed := NewDownload(t.Context(), dir, nil)
	defer installed.Close()
	if got := installed.Status(); got.State != "ready" || got.Bytes != b.size {
		t.Fatal(got)
	}
	if err := installed.Start(); err == nil {
		t.Fatal("accepted a duplicate installation")
	}
}

func TestDownloadRepairsMissingExecutableAndReplacesInstallationSafely(t *testing.T) {
	dir := t.TempDir()
	d := NewDownload(t.Context(), dir, nil)
	defer d.Close()
	d.build = release{"test", 0, ""}
	final := filepath.Join(dir, chromeVersion)
	oldExecutable := d.build.executable(final)
	if err := os.MkdirAll(filepath.Dir(oldExecutable), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldExecutable, []byte("old"), 0700); err != nil {
		t.Fatal(err)
	}
	d.status.State = "ready"
	d.status.Bytes = 10
	if got := d.Status(); got.State != "ready" {
		t.Fatalf("healthy install lost ready state: %#v", got)
	}
	if err := os.Remove(oldExecutable); err != nil {
		t.Fatal(err)
	}
	if got := d.Status(); got.State != "idle" || got.Bytes != 0 {
		t.Fatalf("missing executable remained ready: %#v", got)
	}

	var archive bytes.Buffer
	z := zip.NewWriter(&archive)
	entry, err := z.Create("chrome-headless-shell-test/chrome-headless-shell")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write([]byte("new")); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	data := archive.Bytes()
	d.build.size = int64(len(data))
	d.build.hash = fmt.Sprintf("%x", sha256.Sum256(data))
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(data) }))
	defer mirror.Close()
	d.url = mirror.URL
	d.probe = func(_ context.Context, path string) error {
		_, err := os.Stat(path)
		return err
	}
	if err := d.Start(); err != nil {
		t.Fatalf("missing executable should allow reinstall: %v", err)
	}
	if got := awaitDownload(t, d); got.State != "ready" {
		t.Fatalf("reinstall failed: %#v", got)
	}
	if content, err := os.ReadFile(d.build.executable(final)); err != nil || string(content) != "new" {
		t.Fatalf("new executable not published: %q, %v", content, err)
	}
}

func TestRepairProbeFailureKeepsExistingManagedInstall(t *testing.T) {
	dir := t.TempDir()
	d := NewDownload(t.Context(), dir, nil)
	defer d.Close()
	d.build = release{"test", 0, ""}
	final := filepath.Join(dir, chromeVersion)
	oldExecutable := d.build.executable(final)
	if err := os.MkdirAll(filepath.Dir(oldExecutable), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldExecutable, []byte("working tree must survive"), 0700); err != nil {
		t.Fatal(err)
	}

	var archive bytes.Buffer
	z := zip.NewWriter(&archive)
	entry, err := z.Create("chrome-headless-shell-test/chrome-headless-shell")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write([]byte("replacement")); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	data := archive.Bytes()
	d.build.size = int64(len(data))
	d.build.hash = fmt.Sprintf("%x", sha256.Sum256(data))
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(data) }))
	defer mirror.Close()
	d.url = mirror.URL
	d.probe = func(context.Context, string) error { return fmt.Errorf("simulated browser launch failure") }
	if err := d.StartRepair(true); err != nil {
		t.Fatalf("repair request rejected: %v", err)
	}
	if got := awaitDownload(t, d); got.State != "failed" {
		t.Fatalf("failed repair state = %#v", got)
	}
	if content, err := os.ReadFile(oldExecutable); err != nil || string(content) != "working tree must survive" {
		t.Fatalf("failed repair changed previous installation: %q, %v", content, err)
	}
}

func TestPublishFailureRestoresPreviousInstallation(t *testing.T) {
	dir := t.TempDir()
	d := NewDownload(t.Context(), dir, nil)
	defer d.Close()
	final := filepath.Join(dir, chromeVersion)
	if err := os.MkdirAll(final, 0700); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(final, "old")
	if err := os.WriteFile(old, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := d.publish(filepath.Join(dir, "missing-stage"), final, t.Context()); err == nil {
		t.Fatal("publish unexpectedly succeeded")
	}
	if content, err := os.ReadFile(old); err != nil || string(content) != "keep" {
		t.Fatalf("previous installation was not restored: %q, %v", content, err)
	}
}

func TestDownloadResume(t *testing.T) {
	var buff bytes.Buffer
	z := zip.NewWriter(&buff)
	entry, err := z.Create("chrome-headless-shell-win64/chrome-headless-shell.exe")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = entry.Write([]byte("test binary")); err != nil {
		t.Fatal(err)
	}
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
	data := buff.Bytes()
	var calls atomic.Int32
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			w.Header().Set("Content-Length", fmt.Sprint(len(data)))
			w.Write(data[:23])
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		default:
			if r.Header.Get("Range") != "bytes=23-" {
				t.Error("unexpected range", r.Header.Get("Range"))
			}
			w.Header().Set("Content-Range", fmt.Sprintf("bytes 23-%d/%d", len(data)-1, len(data)))
			w.WriteHeader(206)
			w.Write(data[23:])
		}
	}))
	defer mirror.Close()
	d := NewDownload(t.Context(), t.TempDir(), nil)
	defer d.Close()
	d.build = release{"win64", int64(len(data)), fmt.Sprintf("%x", sha256.Sum256(data))}
	d.url = mirror.URL
	d.probe = func(_ context.Context, path string) error { _, err := os.Stat(path); return err }
	if err = d.Start(); err != nil {
		t.Fatal(err)
	}
	if err = d.Start(); err == nil {
		t.Fatal("accepted concurrent downloads")
	}
	deadline := time.Now().Add(3 * time.Second)
	for d.Status().Bytes != 23 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	d.Cancel()
	if s := awaitDownload(t, d); s.State != "paused" || s.Bytes != 23 {
		t.Fatal(s)
	}
	if err = d.Start(); err != nil {
		t.Fatal(err)
	}
	if s := awaitDownload(t, d); s.State != "ready" {
		t.Fatal(s)
	}
	if _, err = os.Stat(d.build.executable(filepath.Join(d.dir, chromeVersion))); err != nil {
		t.Fatal(err)
	}
}
func TestInvalidArchiveNotPublished(t *testing.T) {
	for _, test := range []string{"hash", "zip", "traversal", "probe"} {
		t.Run(test, func(t *testing.T) {
			var buf bytes.Buffer
			z := zip.NewWriter(&buf)
			name := "file"
			if test == "traversal" {
				name = "../escaped"
			}
			if _, err := z.Create(name); err != nil {
				t.Fatal(err)
			}
			if err := z.Close(); err != nil {
				t.Fatal(err)
			}
			if test == "zip" {
				buf.Reset()
				buf.WriteString("invalid")
			}
			d := NewDownload(t.Context(), t.TempDir(), nil)
			defer d.Close()
			d.build = release{"test", int64(buf.Len()), fmt.Sprintf("%x", sha256.Sum256(buf.Bytes()))}
			if test == "hash" {
				d.build.hash = "bad"
			}
			d.probe = func(context.Context, string) error {
				if test != "probe" {
					t.Error("unexpected probe")
				}
				return fmt.Errorf("probe error")
			}
			if err := os.WriteFile(d.partial(), buf.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
			if err := d.Start(); err != nil {
				t.Fatal(err)
			}
			if s := awaitDownload(t, d); s.State != "failed" || s.Error == "" {
				t.Fatal(s)
			}
			for _, path := range []string{"escaped", chromeVersion} {
				if _, err := os.Stat(filepath.Join(d.dir, path)); !os.IsNotExist(err) {
					t.Fatalf("%s published", path)
				}
			}
		})
	}
}
func TestMirrorDownload(t *testing.T) {
	if os.Getenv("EASYBOT_TEST_BROWSER_DOWNLOAD") != "1" {
		t.Skip("set EASYBOT_TEST_BROWSER_DOWNLOAD=1 to download and launch Chrome for Testing")
	}
	r := NewChromiumRenderer(ChromiumConfig{ManagedDir: t.TempDir()})
	defer r.Close()
	d := NewDownload(t.Context(), r.cfg.ManagedDir, r)
	defer d.Close()
	if err := d.Start(); err != nil {
		t.Fatal(err)
	}
	if s := awaitDownload(t, d); s.State != "ready" {
		t.Fatal(s)
	}
	if _, err := os.Stat(d.build.executable(filepath.Join(d.dir, chromeVersion))); err != nil {
		t.Fatal(err)
	}
}
