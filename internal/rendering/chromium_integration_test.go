package rendering

import (
	"bytes"
	"context"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// TestChromiumRenderIntegration is enabled by setting EASYBOT_CHROMIUM to a
// locally installed Chrome or Edge executable. CI without a browser skips it.
//
// EASYBOT_CHROMIUM_PROFILE optionally sets the parent of the test's private
// profile on hosts whose system temp is not writable by the browser.
//
// EASYBOT_CHROMIUM_NO_SANDBOX=1 disables the browser sandbox for hosts where the
// sandboxed renderer cannot start and the DevTools socket never becomes
// reachable. It stays opt-in so the default renderer keeps the sandbox.
func TestChromiumRenderIntegration(t *testing.T) {
	executable := os.Getenv("EASYBOT_CHROMIUM")
	if executable == "" {
		t.Skip("set EASYBOT_CHROMIUM to run the real browser integration test")
	}
	root := t.TempDir()
	page := `<!doctype html><html><body style="margin:0;background:#fff"><div id="result" style="width:320px;height:180px;background:#2458a6;color:white;font:24px sans-serif">Easybot template render</div><script>document.getElementById("result").style.background=window.__EASYBOT_CONTEXT__.serverName==='context-ready'?'#00ff00':'#ff0000';</script></body></html>`
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte(page), 0600); err != nil {
		t.Fatal(err)
	}
	base := os.Getenv("EASYBOT_CHROMIUM_PROFILE")
	if base == "" {
		base = root
	}
	profile, err := newProbeProfile(base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := removeProbeProfile(profile); err != nil {
			t.Errorf("remove Chromium test profile: %v", err)
		}
	})
	renderer := NewChromiumRenderer(ChromiumConfig{
		Executable:     executable,
		MaxConcurrent:  1,
		DefaultTimeout: 20 * time.Second,
		UserDataDir:    profile,
		ArtifactDir:    filepath.Join(root, "artifacts"),
		NoSandbox:      os.Getenv("EASYBOT_CHROMIUM_NO_SANDBOX") == "1",
	})
	defer renderer.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	status := renderer.Probe(ctx)
	if !status.Available {
		t.Fatalf("configured browser unavailable: %s", status.Error)
	}
	started := time.Now()
	request := RenderRequest{
		TemplateRoot:  root,
		ItemPath:      "index.html",
		Width:         320,
		Height:        180,
		AllowNoServer: true,
		Context:       RenderContext{ServerName: "context-ready"},
		Timeout:       20 * time.Second,
		TemplateID:    "integration",
		ItemKey:       "index.html",
	}
	result, err := renderer.Render(ctx, request)
	if err != nil {
		t.Fatalf("render failed: %v", err)
	}
	if len(result.PNG) < 8 || string(result.PNG[:8]) != "\x89PNG\r\n\x1a\n" {
		t.Fatalf("renderer returned invalid PNG (%d bytes)", len(result.PNG))
	}
	image, err := png.Decode(bytes.NewReader(result.PNG))
	if err != nil {
		t.Fatalf("decode rendered PNG: %v", err)
	}
	r, g, b, _ := image.At(300, 160).RGBA()
	if g < 0xf000 || r > 0x1000 || b > 0x1000 {
		t.Fatalf("template entry/context did not render, pixel=%04x/%04x/%04x", r, g, b)
	}
	if result.JobID == "" {
		t.Fatal("render result omitted its diagnostic job id")
	}
	// The job must be retrievable and its PNG readable through the controlled path.
	job, err := renderer.Jobs().GetJob(context.Background(), result.JobID)
	if err != nil {
		t.Fatalf("render job %q missing: %v", result.JobID, err)
	}
	if job.Status != "completed" || job.ItemKey != "index.html" || job.Duration <= 0 {
		t.Fatalf("unexpected render job: %#v", job)
	}
	jobImage, err := renderer.Jobs().OpenJobImage(context.Background(), result.JobID)
	if err != nil {
		t.Fatalf("open job image: %v", err)
	}
	defer jobImage.Close()
	buf := make([]byte, 8)
	if _, err := jobImage.Read(buf); err != nil || string(buf) != "\x89PNG\r\n\x1a\n" {
		t.Fatalf("job image is not a PNG: %v", err)
	}
	t.Logf("real Chromium render: job=%s size=%d duration=%s elapsed=%s", result.JobID, len(result.PNG), job.Duration, time.Since(started))
	browser := renderer.allocCtx
	process := chromedp.FromContext(browser).Browser.Process()
	if process == nil {
		t.Fatal("missing test browser process")
	}
	if err := process.Kill(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-browser.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("browser disconnect not detected")
	}
	if status := renderer.Probe(ctx); !status.Available {
		t.Fatal(status.Error)
	}
	recovered, err := renderer.Render(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	screenshot, err := png.Decode(bytes.NewReader(recovered.PNG))
	if err != nil {
		t.Fatal(err)
	}
	r, g, b, _ = screenshot.At(300, 160).RGBA()
	if g < 0xf000 || r > 0x1000 || b > 0x1000 {
		t.Fatal("template failed to recover")
	}
	restarted := renderer.allocCtx
	renderer.Close()
	if restarted.Err() == nil {
		t.Fatal("restarted browser context still active after Close")
	}
}

func TestTemplateServerServesIndexWithoutRedirect(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte("<h1>ok</h1>"), 0600); err != nil {
		t.Fatal(err)
	}
	server, err := newTemplateServer(root)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	response, err := http.Get(server.URL + "/index.html")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status=%d, want 200", response.StatusCode)
	}
}
