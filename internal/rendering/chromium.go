package rendering

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	cdppage "github.com/chromedp/cdproto/page"
	cdpruntime "github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

type ChromiumConfig struct {
	ManagedDir      string
	Executable      string
	MaxConcurrent   int
	DefaultTimeout  time.Duration
	ScreenshotDelay time.Duration
	// UserDataDir gives Chromium a writable profile location. When empty the
	// browser default (system temp) is used; deployments with restricted temp
	// directories should point this at the application data directory.
	UserDataDir string
	// ArtifactDir stores rendered PNGs for short-lived diagnostic retrieval.
	ArtifactDir string
	JobTTL      time.Duration
	// NoSandbox disables the browser process sandbox. Some restricted Windows
	// or container environments cannot start the sandboxed renderer, so the
	// browser starts but its DevTools websocket never becomes reachable. This is
	// opt-in: the default keeps the sandbox enabled.
	NoSandbox bool
}
type ChromiumRenderer struct {
	cfg         ChromiumConfig
	sem         chan struct{}
	jobs        *MemoryJobStore
	mu          sync.Mutex
	allocCtx    context.Context
	cancelAlloc context.CancelFunc
	status      RuntimeStatus
	failures    int
	openUntil   time.Time
}

const circuitFailureThreshold = 3

func NewChromiumRenderer(cfg ChromiumConfig) *ChromiumRenderer {
	if cfg.MaxConcurrent <= 0 {
		cfg.MaxConcurrent = 2
	}
	if cfg.DefaultTimeout <= 0 {
		cfg.DefaultTimeout = 30 * time.Second
	}
	return &ChromiumRenderer{cfg: cfg, sem: make(chan struct{}, cfg.MaxConcurrent), jobs: NewJobStore(cfg.ArtifactDir, cfg.JobTTL, 32)}
}

// Jobs exposes the short-lived render job store for diagnostics endpoints.
func (r *ChromiumRenderer) Jobs() *MemoryJobStore { return r.jobs }
func (r *ChromiumRenderer) jobByID(id string) (RenderJob, error) {
	return r.jobs.GetJob(context.Background(), id)
}
func (r *ChromiumRenderer) breakerOpen() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if time.Now().Before(r.openUntil) {
		return ErrCircuitOpen
	}
	return nil
}
func (r *ChromiumRenderer) recordResult(failed bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !failed {
		r.failures = 0
		return
	}
	r.failures++
	if r.failures >= circuitFailureThreshold {
		r.openUntil = time.Now().Add(30 * time.Second)
		r.failures = 0
	}
}
func (r *ChromiumRenderer) acquire(ctx context.Context) error {
	select {
	case r.sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (r *ChromiumRenderer) release() { <-r.sem }

// execOptions builds the shared browser flags. Supplying an explicit profile
// directory keeps chromedp from creating a runner directory under the system
// temp path, which may be unwritable for the browser process. On Windows, the
// crash reporter must be disabled so the browser never touches the desktop user's
// default Edge/Chrome profile; an already-running desktop instance would then
// also conflict with the renderer's profile lock.
func (r *ChromiumRenderer) execOptions(path string) ([]chromedp.ExecAllocatorOption, error) {
	return r.execOptionsWithProfile(path, r.cfg.UserDataDir)
}

func (r *ChromiumRenderer) execOptionsWithProfile(path, profile string) ([]chromedp.ExecAllocatorOption, error) {
	opts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	opts = append(opts, chromedp.ExecPath(path), chromedp.Flag("disable-gpu", true), chromedp.Flag("disable-extensions", true))
	opts = append(opts, chromedp.Flag("disable-crash-reporter", true), chromedp.Flag("no-crash-upload", true))
	if r.cfg.NoSandbox {
		opts = append(opts, chromedp.Flag("no-sandbox", true))
	}
	if profile != "" {
		if err := os.MkdirAll(profile, 0700); err != nil {
			return nil, fmt.Errorf("create Chromium profile directory: %w", err)
		}
		opts = append(opts, chromedp.UserDataDir(profile))
	}
	return opts, nil
}
func (r *ChromiumRenderer) allocator() (context.Context, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.allocCtx != nil {
		if r.allocCtx.Err() == nil {
			return r.allocCtx, nil
		}
		if r.cancelAlloc != nil {
			r.cancelAlloc()
		}
		r.allocCtx, r.cancelAlloc = nil, nil
	}
	path := r.executable()
	if path == "" {
		return nil, ErrUnavailable
	}
	opts, err := r.execOptions(path)
	if err != nil {
		return nil, err
	}
	allocator, cancel := chromedp.NewExecAllocator(context.Background(), opts...)
	browser, cancelBrowser := chromedp.NewContext(allocator)
	if err := chromedp.Run(browser); err != nil {
		cancelBrowser()
		cancel()
		return nil, fmt.Errorf("start Chromium browser: %w", err)
	}
	r.allocCtx = browser
	r.cancelAlloc = func() {
		closeChromium(browser, cancelBrowser)
		cancel()
	}
	return browser, nil
}

// Ask a live browser to flush its profile and stop its children before the
// allocator reaps it. Always fall back to cancellation on timeout or crash.
func closeChromium(browser context.Context, cancelBrowser context.CancelFunc) {
	defer cancelBrowser()
	if browser.Err() != nil || chromedp.FromContext(browser).Browser == nil {
		return
	}
	ctx, cancel := context.WithTimeout(browser, 2*time.Second)
	defer cancel()
	_ = chromedp.Cancel(ctx)
}

func (r *ChromiumRenderer) Close() {
	r.mu.Lock()
	if r.cancelAlloc != nil {
		r.cancelAlloc()
		r.cancelAlloc = nil
		r.allocCtx = nil
	}
	r.mu.Unlock()
}
func (r *ChromiumRenderer) Render(parent context.Context, req RenderRequest) (RenderResult, error) {
	started := time.Now()
	job := RenderJob{ID: newRenderID(), ServerID: req.ServerID, TemplateID: req.TemplateID, ItemKey: req.ItemKey, Status: "running", StartedAt: started.UTC(), Width: req.Width, Height: req.Height}
	if err := r.breakerOpen(); err != nil {
		job.Status, job.Error, job.FinishedAt = "failed", err.Error(), time.Now().UTC()
		job = r.jobs.Save(job, nil)
		return RenderResult{JobID: job.ID}, err
	}
	result, err := r.render(parent, req, started, &job)
	if err != nil {
		failed := !errors.Is(err, context.Canceled) && !errors.Is(err, ErrUnavailable)
		r.recordResult(failed)
		job.Status, job.Error, job.FinishedAt = "failed", err.Error(), time.Now().UTC()
		job.Duration = time.Since(started)
		job.FailedRequests = result.FailedRequests
		job.Logs = result.Logs
		saved := r.jobs.Save(job, nil)
		result.JobID = saved.ID
		return result, err
	}
	r.recordResult(false)
	job.Status, job.FinishedAt, job.Duration = "completed", time.Now().UTC(), time.Since(started)
	job.FailedRequests, job.Logs = result.FailedRequests, result.Logs
	saved := r.jobs.Save(job, result.PNG)
	result.JobID = saved.ID
	return result, nil
}

func (r *ChromiumRenderer) render(parent context.Context, req RenderRequest, started time.Time, job *RenderJob) (RenderResult, error) {
	if !req.AllowNoServer {
		if err := req.Context.Validate(); err != nil {
			return RenderResult{}, err
		}
	}
	if err := validateRequest(req); err != nil {
		return RenderResult{}, err
	}
	if err := r.acquire(parent); err != nil {
		return RenderResult{}, err
	}
	defer r.release()
	browser, err := r.allocator()
	if err != nil {
		return RenderResult{}, err
	}
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = r.cfg.DefaultTimeout
	}
	page, cancelPage := chromedp.NewContext(browser, chromedp.WithNewBrowserContext())
	defer cancelPage()
	ctx, cancel := context.WithTimeout(page, timeout)
	defer cancel()
	stopParent := make(chan struct{})
	defer close(stopParent)
	go func() {
		select {
		case <-parent.Done():
			cancel()
		case <-stopParent:
		}
	}()
	local, err := newTemplateServer(req.TemplateRoot)
	if err != nil {
		return RenderResult{}, err
	}
	defer local.Close()
	localURL := local.URL
	var failedMu sync.Mutex
	var failed []string
	var logsMu sync.Mutex
	var logs []string
	appendLog := func(line string) {
		logsMu.Lock()
		defer logsMu.Unlock()
		if len(logs) >= 100 {
			return
		}
		if len(line) > 4096 {
			line = line[:4096]
		}
		logs = append(logs, line)
	}
	chromedp.ListenTarget(page, func(ev any) {
		switch typed := ev.(type) {
		case *cdpruntime.EventConsoleAPICalled:
			parts := make([]string, 0, len(typed.Args))
			for _, arg := range typed.Args {
				if len(arg.Value) > 0 {
					parts = append(parts, string(arg.Value))
				} else {
					parts = append(parts, arg.Description)
				}
			}
			appendLog("console." + string(typed.Type) + ": " + strings.Join(parts, " "))
		case *cdpruntime.EventExceptionThrown:
			if typed.ExceptionDetails != nil && typed.ExceptionDetails.Exception != nil {
				appendLog("exception: " + typed.ExceptionDetails.Text + " " + typed.ExceptionDetails.Exception.Description)
			}
		}
	})
	chromedp.ListenTarget(page, func(ev any) {
		paused, ok := ev.(*fetch.EventRequestPaused)
		if !ok || paused.Request == nil {
			return
		}
		requestURL := paused.Request.URL
		allowed := requestURL == localURL || strings.HasPrefix(requestURL, localURL+"/")
		var action chromedp.Action = fetch.FailRequest(paused.RequestID, network.ErrorReasonBlockedByClient)
		if allowed {
			action = fetch.ContinueRequest(paused.RequestID)
		} else {
			failedMu.Lock()
			if len(failed) < 100 {
				if len(requestURL) > 4096 {
					requestURL = requestURL[:4096]
				}
				failed = append(failed, requestURL)
			}
			failedMu.Unlock()
		}
		go func() { _ = chromedp.Run(ctx, action) }()
	})
	ctxValue, err := json.Marshal(req.Context)
	if err != nil {
		return RenderResult{}, err
	}
	expr := "window.__EASYBOT_CONTEXT__=" + string(ctxValue) + ";"
	if err := chromedp.Run(ctx, chromedp.ActionFunc(func(ctx context.Context) error {
		_, err := cdppage.AddScriptToEvaluateOnNewDocument(expr).Do(ctx)
		return err
	})); err != nil {
		return RenderResult{}, fmt.Errorf("inject template context: %w", err)
	}
	actions := []chromedp.Action{cdpruntime.Enable(), fetch.Enable().WithPatterns([]*fetch.RequestPattern{{URLPattern: "*", RequestStage: fetch.RequestStageRequest}}), chromedp.EmulateViewport(int64(req.Width), int64(req.Height)), chromedp.Navigate(localURL + (&url.URL{Path: "/" + strings.TrimPrefix(filepath.ToSlash(req.ItemPath), "/")}).EscapedPath()), chromedp.WaitReady("body", chromedp.ByQuery)}
	delay := req.Wait
	if delay <= 0 {
		delay = r.cfg.ScreenshotDelay
	}
	if delay > 0 {
		actions = append(actions, chromedp.Sleep(delay))
	}
	var png []byte
	if req.FullPage {
		actions = append(actions, chromedp.FullScreenshot(&png, 100))
	} else {
		actions = append(actions, chromedp.CaptureScreenshot(&png))
	}
	if err := chromedp.Run(ctx, actions...); err != nil {
		failedMu.Lock()
		diagnostics := append([]string(nil), failed...)
		failedMu.Unlock()
		logsMu.Lock()
		consoleLogs := append([]string(nil), logs...)
		logsMu.Unlock()
		return RenderResult{Duration: time.Since(started), FailedRequests: diagnostics, Logs: consoleLogs}, fmt.Errorf("chromium render: %w", err)
	}
	failedMu.Lock()
	diagnostics := append([]string(nil), failed...)
	failedMu.Unlock()
	logsMu.Lock()
	consoleLogs := append([]string(nil), logs...)
	logsMu.Unlock()
	return RenderResult{PNG: png, Width: req.Width, Height: req.Height, Duration: time.Since(started), FailedRequests: diagnostics, Logs: consoleLogs}, nil
}
func validateRequest(req RenderRequest) error {
	if req.TemplateRoot == "" || req.ItemPath == "" {
		return errors.New("template root and item path are required")
	}
	root, err := filepath.Abs(req.TemplateRoot)
	if err != nil {
		return err
	}
	info, err := os.Stat(root)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("template root is not a directory")
	}
	entry := filepath.Join(root, filepath.FromSlash(req.ItemPath))
	abs, err := filepath.Abs(entry)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return errors.New("template path escapes root")
	}
	st, err := os.Lstat(abs)
	if err != nil {
		return err
	}
	if st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
		return errors.New("template item must be a regular file")
	}
	if req.Width <= 0 || req.Width > 8192 || req.Height <= 0 || req.Height > 8192 {
		return errors.New("invalid viewport dimensions")
	}
	return nil
}
func newTemplateServer(root string) (*httptest.Server, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if st, e := os.Stat(root); e != nil || !st.IsDir() {
		if e != nil {
			return nil, e
		}
		return nil, errors.New("template root is not a directory")
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; connect-src 'self'; img-src 'self' data:; object-src 'none'; frame-src 'none'; base-uri 'none'; form-action 'none'")
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" || strings.ContainsRune(name, 0) {
			http.NotFound(w, r)
			return
		}
		name, err := urlPathUnescape(name)
		if err != nil {
			http.Error(w, "bad path", 400)
			return
		}
		target := filepath.Join(root, filepath.FromSlash(name))
		abs, e := filepath.Abs(target)
		if e != nil {
			http.Error(w, "bad path", 400)
			return
		}
		rel, e := filepath.Rel(root, abs)
		if e != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			http.Error(w, "forbidden", 403)
			return
		}
		st, e := os.Lstat(abs)
		if e != nil || !st.Mode().IsRegular() || st.Mode()&os.ModeSymlink != 0 {
			http.NotFound(w, r)
			return
		}
		if typ := mime.TypeByExtension(filepath.Ext(abs)); typ != "" {
			w.Header().Set("Content-Type", typ)
		}
		file, err := os.Open(abs)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer file.Close()
		http.ServeContent(w, r, filepath.Base(abs), st.ModTime(), file)
	})
	return httptest.NewServer(handler), nil
}
func urlPathUnescape(v string) (string, error) {
	for strings.Contains(v, "%") {
		next, err := url.PathUnescape(v)
		if err != nil {
			return "", err
		}
		if next == v {
			break
		}
		v = next
	}
	if strings.Contains(v, "\\") || strings.HasPrefix(v, "/") {
		return "", errors.New("unsafe path")
	}
	for _, part := range strings.Split(v, "/") {
		if part == "" || part == "." || part == ".." {
			return "", errors.New("unsafe path")
		}
	}
	return v, nil
}
func (r *ChromiumRenderer) Probe(ctx context.Context) RuntimeStatus {
	checked := time.Now().UTC()
	path, source := r.executableSelection()
	st := RuntimeStatus{CheckedAt: checked, Executable: path, Source: source}
	if path == "" {
		st.Error = "Chromium executable not found"
		if configured := strings.TrimSpace(r.cfg.Executable); configured != "" {
			st.Error = fmt.Sprintf("configured Chromium executable %q was not found, and no system or managed browser is available", configured)
		}
		r.setStatus(st)
		return st
	}
	probeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	profile, err := newProbeProfile(r.cfg.UserDataDir)
	if err != nil {
		st.Error = fmt.Errorf("create Chromium probe profile: %w", err).Error()
		r.setStatus(st)
		return st
	}
	defer removeProbeProfile(profile)
	opts, err := r.execOptionsWithProfile(path, profile)
	if err != nil {
		st.Error = err.Error()
		r.setStatus(st)
		return st
	}
	alloc, cancelAlloc := chromedp.NewExecAllocator(probeCtx, opts...)
	defer cancelAlloc()
	page, cancelPage := chromedp.NewContext(alloc)
	defer closeChromium(page, cancelPage)
	if err := chromedp.Run(page, chromedp.Navigate("about:blank")); err != nil {
		st.Error = err.Error()
		r.setStatus(st)
		return st
	}
	isolated, cancelIsolated := chromedp.NewContext(page, chromedp.WithNewBrowserContext())
	defer cancelIsolated()
	if err := chromedp.Run(isolated, chromedp.Navigate("about:blank")); err != nil {
		st.Error = err.Error()
		r.setStatus(st)
		return st
	}
	st.Available = true
	r.setStatus(st)
	return st
}
func (r *ChromiumRenderer) setStatus(st RuntimeStatus) { r.mu.Lock(); r.status = st; r.mu.Unlock() }
func (r *ChromiumRenderer) Status() RuntimeStatus      { r.mu.Lock(); defer r.mu.Unlock(); return r.status }
func (r *ChromiumRenderer) executablePath() string {
	path, _ := r.executableSelection()
	return path
}

func newProbeProfile(base string) (string, error) {
	if base == "" {
		return os.MkdirTemp("", "easybot-chromium-probe-")
	}
	if err := os.MkdirAll(base, 0700); err != nil {
		return "", err
	}
	return os.MkdirTemp(base, ".easybot-chromium-probe-")
}

// Only for private directories returned by newProbeProfile. After Chrome
// exits, child processes can briefly create files or hold Windows file locks.
func removeProbeProfile(profile string) error {
	for delay := 10 * time.Millisecond; ; delay *= 2 {
		err := os.RemoveAll(profile)
		if err == nil || delay > time.Second {
			return err
		}
		// Go maps ENOTEMPTY to os.ErrExist. Windows also reports access
		// denied or sharing violations while Crashpad releases its files.
		if !errors.Is(err, os.ErrExist) && runtime.GOOS != "windows" {
			return err
		}
		time.Sleep(delay)
	}
}

func detectChromium() string {
	return detectChromiumWith(runtime.GOOS, os.Getenv, exec.LookPath, os.Stat)
}

func detectChromiumWith(
	goos string,
	getenv func(string) string,
	lookPath func(string) (string, error),
	stat func(string) (os.FileInfo, error),
) string {
	isFile := func(path string) bool {
		if path == "" {
			return false
		}
		st, err := stat(path)
		return err == nil && !st.IsDir()
	}
	if p := strings.TrimSpace(getenv("EASYBOT_CHROMIUM")); isFile(p) {
		return p
	}
	names := []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "microsoft-edge"}
	if goos == "windows" {
		names = []string{"chrome.exe", "msedge.exe", "chromium.exe"}
	}
	for _, name := range names {
		if p, err := lookPath(name); err == nil && isFile(p) {
			return p
		}
	}
	if goos == "windows" {
		for _, candidate := range windowsBrowserCandidates(getenv) {
			if isFile(candidate) {
				return candidate
			}
		}
	}
	if goos == "darwin" {
		for _, candidate := range []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
		} {
			if isFile(candidate) {
				return candidate
			}
		}
	}
	return ""
}

func windowsBrowserCandidates(getenv func(string) string) []string {
	var out []string
	appendRoot := func(envKey string, relPaths ...string) {
		base := strings.TrimSpace(getenv(envKey))
		if base == "" {
			return
		}
		for _, rel := range relPaths {
			out = append(out, filepath.Join(base, rel))
		}
	}
	appendRoot("ProgramFiles", `Google\Chrome\Application\chrome.exe`)
	appendRoot("ProgramFiles(x86)", `Google\Chrome\Application\chrome.exe`)
	appendRoot("LocalAppData", `Google\Chrome\Application\chrome.exe`)
	appendRoot("ProgramFiles(x86)", `Microsoft\Edge\Application\msedge.exe`)
	appendRoot("ProgramFiles", `Microsoft\Edge\Application\msedge.exe`)
	appendRoot("LocalAppData", `Microsoft\Edge\Application\msedge.exe`)
	appendRoot("LocalAppData", `Chromium\Application\chrome.exe`)
	appendRoot("ProgramFiles", `Chromium\Application\chrome.exe`)
	return out
}
