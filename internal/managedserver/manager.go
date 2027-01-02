package managedserver

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"easybot/internal/model"
)

type Repository interface {
	Get(context.Context, string, string) (model.Record, error)
	List(context.Context, string) ([]model.Record, error)
	Save(context.Context, model.Record) (model.Record, error)
	CheckServerRoutes(context.Context, string) error
	UpdateServerDetail(context.Context, string, func(string) (string, error)) error
	Delete(context.Context, string, string) error
}

type JobStore interface {
	SaveManagedJob(context.Context, model.ManagedJobRecord) error
	GetManagedJob(context.Context, string) (model.ManagedJobRecord, error)
	ListManagedJobs(context.Context, int) ([]model.ManagedJobRecord, error)
	DeleteManagedJob(context.Context, string) error
}

type Job struct {
	ID        string    `json:"id"`
	ServerID  string    `json:"serverId"`
	State     string    `json:"state"`
	Stage     string    `json:"stage"`
	Progress  int       `json:"progress"`
	Message   string    `json:"message"`
	Error     string    `json:"error,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type Instance struct {
	ServerID         string   `json:"serverId"`
	Mode             string   `json:"mode"`
	BridgeState      string   `json:"bridgeState"`
	State            string   `json:"state"`
	Directory        string   `json:"directory"`
	Core             string   `json:"core"`
	MinecraftVersion string   `json:"minecraftVersion"`
	PID              int      `json:"pid,omitempty"`
	Console          []string `json:"console"`
	EULAAccepted     bool     `json:"eulaAccepted"`
	Error            string   `json:"error,omitempty"`
}

type BackupInfo struct {
	Name      string    `json:"name"`
	Locked    bool      `json:"locked"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"createdAt"`
}

type Manager struct {
	root       string
	repo       Repository
	jobStore   JobStore
	catalog    *Catalog
	logger     *slog.Logger
	operations sync.Map   // server ID -> completion channel of the current lifecycle operation
	dirMu      sync.Mutex // serializes directory reservations, retries and removal
	mu         sync.Mutex
	jobs       map[string]*Job
	jobCancel  map[string]context.CancelFunc
	jobInputs  map[string]InstallRequest
	jobDirs    map[string]string
	process    map[string]*managedProcess
	lines      map[string][]string
	observer   ProcessObserver
}

type managedProcess struct {
	cmd      *exec.Cmd
	input    io.WriteCloser
	done     chan struct{}
	stopOnce sync.Once
	state    string
	error    string
}

func New(root string, repo Repository, logger *slog.Logger) (*Manager, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	m := &Manager{root: root, repo: repo, catalog: NewCatalog(), logger: logger, jobs: map[string]*Job{}, jobCancel: map[string]context.CancelFunc{}, jobInputs: map[string]InstallRequest{}, jobDirs: map[string]string{}, process: map[string]*managedProcess{}, lines: map[string][]string{}}
	if js, ok := repo.(JobStore); ok {
		m.jobStore = js
		if err := m.loadJobs(context.Background()); err != nil && logger != nil {
			logger.Warn("托管任务历史加载失败", "error", err)
		}
	}
	return m, nil
}

func (m *Manager) Catalog() *Catalog { return m.catalog }

func (m *Manager) StartInstall(parent context.Context, req InstallRequest) (Job, error) {
	if req.Server.Name == "" || req.Server.Kind != "servers" {
		return Job{}, errors.New("服务器名称不能为空")
	}
	if !req.EULAAccepted {
		return Job{}, errors.New("安装前必须明确接受 Minecraft EULA")
	}
	if !safeSubdir(req.Subdirectory) {
		return Job{}, errors.New("安装目录必须是 appdata/servers 下的安全子目录")
	}
	if req.Version.Download == "" || req.Version.Core != req.Core || req.Version.Minecraft != req.MinecraftVersion {
		return Job{}, errors.New("核心版本与下载信息不匹配")
	}
	if req.MinMemory < 512 || req.MaxMemory < req.MinMemory || req.MaxMemory > 262144 {
		return Job{}, errors.New("内存范围无效")
	}
	m.dirMu.Lock()
	defer m.dirMu.Unlock()
	dir, err := m.exclusiveDir(parent, "", req.Subdirectory)
	if err != nil {
		return Job{}, err
	}
	req.Server.ID = ""
	req.Server.Detail = marshalManagedDetail(req)
	req.Server.Enabled = true
	saved, err := m.repo.Save(parent, req.Server)
	if err != nil {
		return Job{}, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		_ = m.repo.Delete(context.Background(), "servers", saved.ID)
		return Job{}, err
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		_ = m.repo.Delete(context.Background(), "servers", saved.ID)
		return Job{}, errors.New("安装目录必须为空")
	}
	job := Job{ID: randomID(), ServerID: saved.ID, State: "queued", Stage: "waiting", Message: "等待下载", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	// The HTTP request ends after returning the task ID. The task lifetime is
	// owned by the Core process and can still be cancelled through its API.
	ctx, cancel := context.WithCancel(context.Background())
	m.mu.Lock()
	m.jobs[job.ID] = &job
	m.jobCancel[job.ID] = cancel
	req.Server = saved
	m.jobInputs[job.ID] = req
	m.jobDirs[job.ID] = dir
	m.mu.Unlock()
	m.persistJob(job, req, dir)
	go m.install(ctx, job.ID, dir, req)
	return job, nil
}

func (m *Manager) RetryJob(id string) (Job, error) {
	m.dirMu.Lock()
	defer m.dirMu.Unlock()
	m.mu.Lock()
	job := m.jobs[id]
	req, ok := m.jobInputs[id]
	if job == nil || !ok || job.State != "failed" && job.State != "cancelled" {
		m.mu.Unlock()
		return Job{}, errors.New("任务当前不能重试")
	}
	m.mu.Unlock()
	release, err := m.reserve(job.ServerID)
	if err != nil {
		return Job{}, err
	}
	defer release()
	dir, err := m.exclusiveDir(context.Background(), job.ServerID, req.Subdirectory)
	if err != nil {
		return Job{}, err
	}
	m.mu.Lock()
	m.jobDirs[id] = dir
	ctx, cancel := context.WithCancel(context.Background())
	m.jobCancel[id] = cancel
	job.State = "queued"
	job.Progress = 0
	job.Error = ""
	job.Message = "等待重试"
	job.Stage = "waiting"
	job.UpdatedAt = time.Now().UTC()
	copy := *job
	m.mu.Unlock()
	m.persistJob(copy, req, dir)
	go m.install(ctx, id, dir, req)
	return copy, nil
}

type InstallRequest struct {
	Server           model.Record `json:"server"`
	Core             string       `json:"core"`
	MinecraftVersion string       `json:"minecraftVersion"`
	Version          Version      `json:"version"`
	Subdirectory     string       `json:"subdirectory"`
	Vendor           string       `json:"javaVendor"`
	MinMemory        int          `json:"minMemoryMb"`
	MaxMemory        int          `json:"maxMemoryMb"`
	JVMArgs          []string     `json:"jvmArgs"`
	EULAAccepted     bool         `json:"eulaAccepted"`
}

func (m *Manager) install(ctx context.Context, id, dir string, req InstallRequest) {
	update := func(stage, message string, progress int) {
		m.mu.Lock()
		if j := m.jobs[id]; j != nil {
			j.Stage = stage
			j.Message = message
			j.Progress = progress
			j.State = "running"
			j.UpdatedAt = time.Now().UTC()
			copy := *j
			m.mu.Unlock()
			m.persistJob(copy, req, dir)
			return
		}
		m.mu.Unlock()
	}
	update("download", "正在下载 "+req.Core+" "+req.Version.ID, 5)
	artifactName := "server.jar"
	if req.Version.Installer {
		switch strings.ToLower(req.Core) {
		case "quilt":
			artifactName = "quilt-installer.jar"
		case "forge":
			artifactName = "forge-installer.jar"
		case "neoforge":
			artifactName = "neoforge-installer.jar"
		default:
			artifactName = "core-installer.jar"
		}
	}
	artifactPath := filepath.Join(dir, artifactName)
	_ = os.Remove(artifactPath)
	tmp, err := os.CreateTemp(dir, ".core-*.part")
	digest := sha256.New()
	if err == nil {
		err = download(ctx, req.Version.Download, io.MultiWriter(tmp, digest), func(n, total int64) {
			p := 5
			if total > 0 {
				p = 5 + int(float64(n)/float64(total)*80)
			}
			update("download", fmt.Sprintf("已下载 %s", humanBytes(n)), p)
		})
		_ = tmp.Close()
	}
	if err == nil {
		if req.Version.SHA256 != "" && !strings.EqualFold(hex.EncodeToString(digest.Sum(nil)), req.Version.SHA256) {
			err = errors.New("核心下载校验失败")
		}
	}
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		err = os.Rename(tmp.Name(), artifactPath)
	}
	if err != nil {
		if tmp != nil {
			_ = os.Remove(tmp.Name())
		}
		m.finishJob(id, err)
		return
	}
	update("configure", "正在写入 EULA 和启动配置", 90)
	if err = os.WriteFile(filepath.Join(dir, "eula.txt"), []byte("# By changing the setting below to TRUE you are indicating your agreement to the EULA (https://aka.ms/MinecraftEULA).\neula=true\n"), 0600); err == nil {
		err = os.WriteFile(filepath.Join(dir, "server.properties"), []byte("enable-rcon=false\n"), 0600)
	}
	if err != nil {
		m.finishJob(id, err)
		return
	}
	update("runtime", "正在准备 Java 运行时", 94)
	javaPath, err := m.ensureJava(ctx, req.Vendor, req.MinecraftVersion)
	if err != nil {
		m.finishJob(id, err)
		return
	}
	launchScript := ""
	if req.Version.Installer {
		switch strings.ToLower(req.Core) {
		case "quilt":
			update("configure", "正在使用 Quilt Installer 生成服务端文件", 91)
			cmd := exec.CommandContext(ctx, javaPath, "-jar", artifactPath, "install", "server", req.MinecraftVersion, req.Version.ID, "--install-dir="+dir, "--download-server")
			output, runErr := cmd.CombinedOutput()
			if runErr != nil {
				err = fmt.Errorf("Quilt Installer 执行失败: %w: %s", runErr, strings.TrimSpace(string(output)))
			}
			if err == nil {
				if _, statErr := os.Stat(filepath.Join(dir, "server.jar")); statErr != nil {
					err = fmt.Errorf("Quilt Installer 未生成 server.jar: %w", statErr)
				}
			}
		case "forge", "neoforge":
			update("configure", "正在使用 "+req.Core+" Installer 安装服务端", 91)
			cmd := forgeInstallCommand(ctx, javaPath, artifactPath, dir)
			output, runErr := cmd.CombinedOutput()
			if runErr != nil {
				err = fmt.Errorf("%s Installer 执行失败: %w: %s", req.Core, runErr, strings.TrimSpace(string(output)))
			} else {
				launchScript = findLaunchScript(dir)
				if launchScript == "" {
					err = fmt.Errorf("%s Installer 未生成 run.bat 或 run.sh", req.Core)
				} else if argsErr := writeLaunchArguments(dir, req); argsErr != nil {
					err = fmt.Errorf("写入 %s 启动参数失败: %w", req.Core, argsErr)
				}
			}
		default:
			err = fmt.Errorf("不支持的安装器核心: %s", req.Core)
		}
		_ = os.Remove(artifactPath)
		if err != nil {
			m.finishJob(id, err)
			return
		}
	}
	detail := parseManaged(req.Server.Detail)
	detail.JavaPath = javaPath
	detail.LaunchScript = launchScript
	bridgeInstalled, err := m.deployBridge(ctx, dir, req, detail.BridgeToken)
	if err != nil {
		m.finishJob(id, err)
		return
	}
	if bridgeInstalled {
		detail.BridgeState = "installed"
	} else {
		detail.BridgeState = "not_available"
	}
	if err = m.updateFields(ctx, req.Server.ID, map[string]any{
		"javaPath": javaPath, "launchScript": launchScript, "bridgeState": detail.BridgeState,
	}); err != nil {
		m.finishJob(id, err)
		return
	}
	m.mu.Lock()
	if j := m.jobs[id]; j != nil {
		j.State = "completed"
		j.Stage = "complete"
		j.Progress = 100
		if bridgeInstalled {
			j.Message = "安装完成，Bridge 已部署。"
		} else {
			j.Message = "安装完成。当前核心没有可用 Bridge 制品，已降级为普通托管。"
		}
		j.UpdatedAt = time.Now().UTC()
		copy := *j
		delete(m.jobCancel, id)
		m.mu.Unlock()
		m.persistJob(copy, req, dir)
		return
	}
	m.mu.Unlock()
}

func (m *Manager) finishJob(id string, err error) {
	m.mu.Lock()
	if j := m.jobs[id]; j != nil {
		if errors.Is(err, context.Canceled) {
			j.State = "cancelled"
			j.Message = "已取消"
		} else {
			j.State = "failed"
			j.Error = err.Error()
			j.Message = "安装失败"
		}
		j.UpdatedAt = time.Now().UTC()
		copy := *j
		req := m.jobInputs[id]
		dir := m.jobDirs[id]
		delete(m.jobCancel, id)
		m.mu.Unlock()
		m.persistJob(copy, req, dir)
		return
	}
	delete(m.jobCancel, id)
	m.mu.Unlock()
}

func (m *Manager) Job(id string) (Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j := m.jobs[id]
	if j == nil {
		return Job{}, os.ErrNotExist
	}
	return *j, nil
}

type jobPayload struct {
	Request   InstallRequest `json:"request"`
	Directory string         `json:"directory"`
}

func (m *Manager) persistJob(job Job, req InstallRequest, dir string) {
	if m.jobStore == nil {
		return
	}
	payload, err := json.Marshal(jobPayload{Request: req, Directory: dir})
	if err != nil {
		return
	}
	_ = m.jobStore.SaveManagedJob(context.Background(), model.ManagedJobRecord{
		ID: job.ID, ServerID: job.ServerID, State: job.State, Stage: job.Stage,
		Progress: job.Progress, Message: job.Message, Error: job.Error,
		Payload: string(payload), CreatedAt: job.CreatedAt, UpdatedAt: job.UpdatedAt,
	})
}

func (m *Manager) loadJobs(ctx context.Context) error {
	items, err := m.jobStore.ListManagedJobs(ctx, 200)
	if err != nil {
		return err
	}
	for _, item := range items {
		job := Job{ID: item.ID, ServerID: item.ServerID, State: item.State, Stage: item.Stage, Progress: item.Progress, Message: item.Message, Error: item.Error, CreatedAt: item.CreatedAt, UpdatedAt: item.UpdatedAt}
		var payload jobPayload
		if err := json.Unmarshal([]byte(item.Payload), &payload); err == nil {
			m.jobInputs[job.ID] = payload.Request
			m.jobDirs[job.ID] = payload.Directory
		}
		if job.State == "queued" || job.State == "running" {
			job.State = "failed"
			job.Error = "Core 重启时任务已中断，请重试"
			job.Message = "任务未完成"
			job.UpdatedAt = time.Now().UTC()
			m.persistJob(job, payload.Request, payload.Directory)
		}
		m.jobs[job.ID] = &job
	}
	return nil
}
func (m *Manager) CancelJob(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cancel := m.jobCancel[id]
	if cancel == nil {
		return errors.New("该任务不能取消")
	}
	cancel()
	return nil
}

func (m *Manager) List() ([]Instance, error) {
	items, err := m.repo.List(context.Background(), "servers")
	if err != nil {
		return nil, err
	}
	out := []Instance{}
	for _, item := range items {
		d := parseManaged(item.Detail)
		if d.Mode != "managed" {
			continue
		}
		m.mu.Lock()
		p := m.process[item.ID]
		lines := append([]string(nil), m.lines[item.ID]...)
		state := "stopped"
		pid := 0
		exitError := ""
		if p != nil {
			state = p.state
			if p.cmd.Process != nil {
				pid = p.cmd.Process.Pid
			}
			exitError = p.error
		}
		m.mu.Unlock()
		rel := d.Directory
		out = append(out, Instance{ServerID: item.ID, Mode: d.Mode, BridgeState: d.BridgeState, State: state, Directory: rel, Core: d.Core, MinecraftVersion: d.MinecraftVersion, PID: pid, Console: lines, EULAAccepted: d.EULAAccepted, Error: exitError})
	}
	return out, nil
}

// Reserve before looking up the instance. Compound operations call the private
// helpers so the reservation spans stop, file replacement and restart.
func (m *Manager) reserve(id string) (func(), error) {
	done := make(chan struct{})
	if _, busy := m.operations.LoadOrStore(id, done); busy {
		return nil, errors.New("服务器正在执行其他操作，请稍后重试")
	}
	return func() {
		m.operations.Delete(id)
		close(done)
	}, nil
}

func (m *Manager) Start(ctx context.Context, id string) error {
	release, err := m.reserve(id)
	if err != nil {
		return err
	}
	defer release()
	return m.start(ctx, id)
}

func (m *Manager) start(ctx context.Context, id string) error {
	if m.installing(id) {
		return errors.New("服务器安装尚未结束")
	}
	record, err := m.repo.Get(ctx, "servers", id)
	if err != nil {
		return err
	}
	d := parseManaged(record.Detail)
	if d.Mode != "managed" {
		return errors.New("远程接入服务器不能使用本机进程管理")
	}
	if !d.EULAAccepted {
		return errors.New("启动前必须接受 EULA")
	}
	dir, err := m.resolve(d.Directory)
	if err != nil {
		return err
	}
	if d.LaunchScript == "" {
		jar := filepath.Join(dir, "server.jar")
		if _, err = os.Stat(jar); err != nil {
			return fmt.Errorf("服务端核心文件不存在: %w", err)
		}
	} else if !safeLaunchScript(d.LaunchScript) {
		return errors.New("托管启动脚本路径无效")
	} else if _, err = os.Stat(filepath.Join(dir, d.LaunchScript)); err != nil {
		return fmt.Errorf("托管启动脚本不存在: %w", err)
	}
	m.mu.Lock()
	if p := m.process[id]; p != nil && p.state == "running" {
		m.mu.Unlock()
		return errors.New("服务器已在运行")
	}
	m.mu.Unlock()
	java := d.JavaPath
	if java == "" {
		java = systemJava()
		if java == "" {
			return errors.New("未找到 Java 运行时，请重新安装并选择受支持的发行版")
		}
	}
	var command string
	var args []string
	if d.LaunchScript != "" {
		if strings.EqualFold(filepath.Ext(d.LaunchScript), ".bat") {
			command = "cmd.exe"
			args = []string{"/d", "/c", d.LaunchScript + " nogui"}
		} else {
			command = "sh"
			args = []string{d.LaunchScript, "nogui"}
		}
	} else {
		command = java
		args = []string{"-Xms" + fmt.Sprint(d.MinMemory) + "M", "-Xmx" + fmt.Sprint(d.MaxMemory) + "M"}
		args = append(args, d.JVMArgs...)
		args = append(args, "-jar", "server.jar", "nogui")
	}
	cmd := exec.CommandContext(context.WithoutCancel(ctx), command, args...)
	cmd.Dir = dir
	if d.LaunchScript != "" {
		if err := prepareScriptLaunch(cmd, java, d); err != nil {
			return fmt.Errorf("写入启动参数失败: %w", err)
		}
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	input, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	p := &managedProcess{cmd: cmd, input: input, done: make(chan struct{}), state: "running"}
	m.mu.Lock()
	m.process[id] = p
	observer := m.observer
	m.mu.Unlock()
	if observer != nil {
		observer(ProcessEvent{ServerID: id, State: "started", PID: cmd.Process.Pid, At: time.Now().UTC()})
	}
	go m.readOutput(id, stdout)
	go m.readOutput(id, stderr)
	go func() {
		e := cmd.Wait()
		m.mu.Lock()
		p.state = "stopped"
		if e != nil {
			p.error = e.Error()
		}
		close(p.done)
		observer := m.observer
		m.mu.Unlock()
		if e != nil && m.logger != nil {
			m.logger.Error("托管 Minecraft 进程退出", "server_id", id, "error", e)
		}
		if observer != nil {
			event := ProcessEvent{ServerID: id, State: "stopped", At: time.Now().UTC()}
			if e != nil {
				event.State = "failed"
				event.Error = e.Error()
			}
			observer(event)
		}
	}()
	return nil
}

// Forge and NeoForge installers resolve their default server target and
// auxiliary files relative to the process working directory.
func forgeInstallCommand(ctx context.Context, javaPath, artifactPath, dir string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, javaPath, "-jar", artifactPath, "--installServer")
	cmd.Dir = dir
	return cmd
}

func findLaunchScript(dir string) string {
	if runtime.GOOS == "windows" {
		for _, name := range []string{"run.bat", "run.sh"} {
			if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
				return name
			}
		}
		return ""
	}
	for _, name := range []string{"run.sh", "run.bat"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return name
		}
	}
	return ""
}

func safeLaunchScript(name string) bool {
	return name == "run.bat" || name == "run.sh"
}

func prepareScriptLaunch(cmd *exec.Cmd, java string, d detail) error {
	bin := filepath.Dir(java)
	// Resolve the script's bare "java" to the selected runtime, without
	// modifying the environment of Core or any other server.
	cmd.Env = append(cmd.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if strings.EqualFold(filepath.Base(bin), "bin") {
		cmd.Env = append(cmd.Env, "JAVA_HOME="+filepath.Dir(bin))
	}
	return writeLaunchArguments(cmd.Dir, InstallRequest{
		MinMemory: d.MinMemory, MaxMemory: d.MaxMemory, JVMArgs: d.JVMArgs,
	})
}

func writeLaunchArguments(dir string, req InstallRequest) error {
	lines := []string{
		"# Managed by EasybotCE",
		"-Xms" + fmt.Sprint(req.MinMemory) + "M",
		"-Xmx" + fmt.Sprint(req.MaxMemory) + "M",
	}
	for _, arg := range req.JVMArgs {
		if strings.ContainsAny(arg, "\r\n\x00") {
			return errors.New("JVM 参数不能包含换行或 NUL")
		}
		if strings.ContainsAny(arg, " \t#\"'\\") {
			arg = "\"" + strings.NewReplacer("\\", "\\\\", "\"", "\\\"").Replace(arg) + "\""
		}
		lines = append(lines, arg)
	}
	f, err := os.CreateTemp(dir, ".jvm-args-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(strings.Join(lines, "\n") + "\n")
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), filepath.Join(dir, "user_jvm_args.txt"))
}

func (m *Manager) readOutput(id string, r io.Reader) {
	buf := make([]byte, 2048)
	var pending string
	for {
		n, e := r.Read(buf)
		if n > 0 {
			pending += string(buf[:n])
			for {
				i := strings.IndexByte(pending, '\n')
				if i < 0 {
					break
				}
				m.addLine(id, strings.TrimRight(pending[:i], "\r"))
				pending = pending[i+1:]
			}
			if len(pending) > 4096 {
				m.addLine(id, pending)
				pending = ""
			}
		}
		if e != nil {
			if pending != "" {
				m.addLine(id, pending)
			}
			return
		}
	}
}
func (m *Manager) addLine(id, line string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lines[id] = append(m.lines[id], line)
	if len(m.lines[id]) > 500 {
		m.lines[id] = append([]string(nil), m.lines[id][len(m.lines[id])-500:]...)
	}
}
func (m *Manager) Command(id, command string) error {
	command = strings.TrimSpace(command)
	if command == "" || strings.ContainsAny(command, "\r\n") || len(command) > 1000 {
		return errors.New("无效控制台指令")
	}
	m.mu.Lock()
	p := m.process[id]
	running := p != nil && p.state == "running"
	m.mu.Unlock()
	if !running {
		return errors.New("本机托管服务器未运行")
	}
	_, err := io.WriteString(p.input, command+"\n")
	if err == nil {
		m.addLine(id, "> "+command)
	}
	return err
}

func (m *Manager) Stop(ctx context.Context, id string) error {
	// Let a concurrent start finish registering its process. Concurrent stops
	// share the same exit and can still be cancelled while waiting.
	for {
		release, err := m.reserve(id)
		if err == nil {
			defer release()
			return m.stop(ctx, id)
		}
		if pending, ok := m.operations.Load(id); ok {
			select {
			case <-pending.(chan struct{}):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
}

func (m *Manager) stop(ctx context.Context, id string) error {
	m.mu.Lock()
	p := m.process[id]
	running := p != nil && p.state == "running"
	m.mu.Unlock()
	if !running {
		return nil
	}
	// A full stdin pipe must not prevent the timeout from being observed.
	p.stopOnce.Do(func() {
		go func() { _, _ = io.WriteString(p.input, "stop\n") }()
	})
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	var reason error
	select {
	case <-p.done:
		return nil
	case <-ctx.Done():
		reason = ctx.Err()
	case <-timer.C:
	}
	if err := p.cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	select {
	case <-p.done:
		return reason
	case <-time.After(5 * time.Second):
		return errors.New("进程尚未确认退出，已中止操作")
	}
}

func (m *Manager) Restart(ctx context.Context, id string) error {
	release, err := m.reserve(id)
	if err != nil {
		return err
	}
	defer release()
	if err := m.stop(ctx, id); err != nil {
		return err
	}
	return m.start(ctx, id)
}

// Shutdown stops every locally managed process before Core exits. Managed
// servers intentionally do not restart automatically on the next Core start.
func (m *Manager) Shutdown(ctx context.Context) {
	m.mu.Lock()
	ids := make([]string, 0, len(m.process))
	for id, p := range m.process {
		if p != nil && p.state == "running" {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		if err := m.Stop(ctx, id); err != nil && m.logger != nil {
			m.logger.Warn("托管服务器停服超时", "server_id", id, "error", err)
		}
	}
}

func (m *Manager) Backup(ctx context.Context, id string) (string, error) {
	release, err := m.reserve(id)
	if err != nil {
		return "", err
	}
	defer release()
	return m.backup(ctx, id)
}

func (m *Manager) backup(ctx context.Context, id string) (string, error) {
	if err := m.stop(ctx, id); err != nil {
		return "", err
	}
	record, err := m.repo.Get(ctx, "servers", id)
	if err != nil {
		return "", err
	}
	d := parseManaged(record.Detail)
	if d.Mode != "managed" || m.installing(id) {
		return "", errors.New("只能备份已完成安装的托管服务器")
	}
	dir, err := m.resolve(d.Directory)
	if err != nil {
		return "", err
	}
	backupDir := filepath.Join(m.root, "backups", id)
	if err = os.MkdirAll(backupDir, 0700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(backupDir, ".backup-*.tmp")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	zw := zip.NewWriter(f)
	err = filepath.WalkDir(dir, func(path string, entry os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if e := ctx.Err(); e != nil {
			return e
		}
		if entry.IsDir() {
			return nil
		}
		rel, e := filepath.Rel(dir, path)
		if e != nil {
			return e
		}
		info, e := entry.Info()
		if e != nil {
			return e
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("无法备份非普通文件 %s", rel)
		}
		h, e := zip.FileInfoHeader(info)
		if e != nil {
			return e
		}
		h.Name = filepath.ToSlash(rel)
		w, e := zw.CreateHeader(h)
		if e != nil {
			return e
		}
		src, e := os.Open(path)
		if e != nil {
			return e
		}
		defer src.Close()
		_, e = io.Copy(w, src)
		return e
	})
	closeErr := zw.Close()
	fileErr := f.Close()
	if err != nil {
		return "", err
	}
	if closeErr != nil {
		return "", closeErr
	}
	if fileErr != nil {
		return "", fileErr
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	// Keep lexical order for retention, even for multiple archives in one second.
	name := time.Now().UTC().Format("20060102T150405.000000000Z") + "-" + randomID() + ".zip"
	target := filepath.Join(backupDir, name)
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		return "", errors.New("备份文件名冲突或路径不可用")
	}
	if err := os.Rename(f.Name(), target); err != nil {
		return "", err
	}
	retention := d.BackupRetention
	if retention <= 0 {
		retention = 10
	}
	items, _ := m.BackupDetails(id)
	kept := 1
	for _, item := range items {
		if item.Locked || item.Name == name {
			continue
		}
		kept++
		if kept > retention {
			_ = os.Remove(filepath.Join(backupDir, item.Name))
		}
	}
	return filepath.Join("backups", id, name), nil
}

func (m *Manager) BackupDetails(id string) ([]BackupInfo, error) {
	names, err := m.BackupList(id)
	if err != nil {
		return nil, err
	}
	out := make([]BackupInfo, 0, len(names))
	for _, name := range names {
		info, err := os.Stat(filepath.Join(m.root, "backups", id, name))
		if err != nil {
			return nil, err
		}
		_, lockErr := os.Stat(filepath.Join(m.root, "backups", id, name+".locked"))
		out = append(out, BackupInfo{Name: name, Locked: lockErr == nil, Size: info.Size(), CreatedAt: info.ModTime().UTC()})
	}
	return out, nil
}

func (m *Manager) LockBackup(id, name string, locked bool) error {
	path, err := m.BackupPath(id, name)
	if err != nil {
		return err
	}
	marker := path + ".locked"
	if locked {
		f, err := os.OpenFile(marker, os.O_CREATE|os.O_WRONLY, 0600)
		if err == nil {
			err = f.Close()
		}
		return err
	}
	if err := os.Remove(marker); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (m *Manager) DeleteBackup(id, name string) error {
	path, err := m.BackupPath(id, name)
	if err != nil {
		return err
	}
	if _, err := os.Stat(path + ".locked"); err == nil {
		return errors.New("重要备份已锁定，请先解除锁定")
	}
	return os.Remove(path)
}

func (m *Manager) SetBackupRetention(ctx context.Context, id string, retention int) error {
	if retention < 1 || retention > 100 {
		return errors.New("备份保留数量必须在 1 到 100 之间")
	}
	record, err := m.repo.Get(ctx, "servers", id)
	if err != nil {
		return err
	}
	detail := parseManaged(record.Detail)
	if detail.Mode != "managed" {
		return errors.New("远程服务器没有本地备份策略")
	}
	return m.updateFields(ctx, id, map[string]any{"backupRetention": retention})
}

func checkJarUpgrade(d detail, installer bool) error {
	// HTTP clients can omit the installer flag. Also check the installed core.
	switch strings.ToLower(strings.TrimSpace(d.Core)) {
	case "quilt", "forge", "neoforge":
		installer = true
	}
	if installer || d.LaunchScript != "" {
		return errors.New("安装器或脚本型核心不支持直接替换 server.jar，请使用对应安装器升级")
	}
	return nil
}

func (m *Manager) Upgrade(ctx context.Context, id string, version Version) error {
	release, err := m.reserve(id)
	if err != nil {
		return err
	}
	defer release()
	if version.Download == "" {
		return errors.New("升级版本缺少下载地址")
	}
	record, err := m.repo.Get(ctx, "servers", id)
	if err != nil {
		return err
	}
	detail := parseManaged(record.Detail)
	if detail.Mode != "managed" || detail.Core != version.Core {
		return errors.New("升级版本与托管服务器核心不匹配")
	}
	dir, err := m.resolve(detail.Directory)
	if err != nil {
		return err
	}
	if err := checkJarUpgrade(detail, version.Installer); err != nil {
		return err
	}
	// Backup already stops the process. Do it only after validating the target.
	if _, err := m.backup(ctx, id); err != nil {
		return fmt.Errorf("升级前备份失败: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".core-upgrade-*.part")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	digest := sha256.New()
	if err = download(ctx, version.Download, io.MultiWriter(tmp, digest), nil); err == nil {
		err = tmp.Close()
	} else {
		_ = tmp.Close()
	}
	defer os.Remove(tmpName)
	if err != nil {
		return err
	}
	if version.SHA256 != "" && !strings.EqualFold(hex.EncodeToString(digest.Sum(nil)), version.SHA256) {
		return errors.New("升级核心下载校验失败")
	}
	old := filepath.Join(dir, "server.jar.old")
	_ = os.Remove(old)
	if err = os.Rename(filepath.Join(dir, "server.jar"), old); err != nil {
		return err
	}
	if err = os.Rename(tmpName, filepath.Join(dir, "server.jar")); err != nil {
		_ = os.Rename(old, filepath.Join(dir, "server.jar"))
		return err
	}
	_ = os.Remove(old)
	return m.updateFields(ctx, id, map[string]any{"minecraftVersion": version.Minecraft})
}

func (m *Manager) Delete(ctx context.Context, id string, removeFiles bool) error {
	release, err := m.reserve(id)
	if err != nil {
		return err
	}
	defer release()
	m.dirMu.Lock()
	defer m.dirMu.Unlock()
	if m.installing(id) {
		return errors.New("请先取消安装并等待任务结束")
	}
	if err := m.repo.CheckServerRoutes(ctx, id); err != nil {
		return err
	}
	if err := m.stop(ctx, id); err != nil {
		return err
	}
	record, err := m.repo.Get(ctx, "servers", id)
	if err != nil {
		return err
	}
	d := parseManaged(record.Detail)
	if d.Mode != "managed" {
		return errors.New("远程服务器请使用现有删除操作")
	}
	var dir string
	if removeFiles {
		dir, err = m.exclusiveDir(ctx, id, d.Directory)
		if err != nil {
			return err
		}
		if filepath.Clean(dir) == filepath.Clean(m.root) {
			return errors.New("拒绝删除托管服务器根目录")
		}
	}
	// Only remove files after the transactional dependency check has committed.
	if err := m.repo.Delete(ctx, "servers", id); err != nil {
		return err
	}
	if removeFiles {
		if err := os.RemoveAll(dir); err != nil {
			return fmt.Errorf("服务器记录已删除，目录清理失败: %w", err)
		}
	}
	return nil
}

type detail struct {
	Mode             string   `json:"mode"`
	Directory        string   `json:"directory"`
	Core             string   `json:"core"`
	MinecraftVersion string   `json:"minecraftVersion"`
	EULAAccepted     bool     `json:"eulaAccepted"`
	MinMemory        int      `json:"minMemoryMb"`
	MaxMemory        int      `json:"maxMemoryMb"`
	JVMArgs          []string `json:"jvmArgs"`
	JavaPath         string   `json:"javaPath"`
	JavaVendor       string   `json:"javaVendor"`
	LaunchScript     string   `json:"launchScript,omitempty"`
	BridgeToken      string   `json:"token,omitempty"`
	BridgeState      string   `json:"bridgeState"`
	BackupRetention  int      `json:"backupRetention"`
}

func parseManaged(raw string) detail { var d detail; _ = jsonUnmarshal([]byte(raw), &d); return d }
func marshalManagedDetail(req InstallRequest) string {
	token, _ := newServerToken()
	d := detail{Mode: "managed", Directory: req.Subdirectory, Core: req.Core, MinecraftVersion: req.MinecraftVersion, EULAAccepted: req.EULAAccepted, MinMemory: req.MinMemory, MaxMemory: req.MaxMemory, JVMArgs: req.JVMArgs, JavaVendor: req.Vendor, BridgeToken: token, BridgeState: "pending", BackupRetention: 10}
	b, _ := jsonMarshal(d)
	return string(b)
}

// Merge only fields owned by this operation into the latest locked record.
func (m *Manager) updateFields(ctx context.Context, id string, changes map[string]any) error {
	return m.repo.UpdateServerDetail(ctx, id, func(raw string) (string, error) {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal([]byte(raw), &fields); err != nil {
			return "", err
		}
		if parseManaged(raw).Mode != "managed" {
			return "", errors.New("不是托管服务器")
		}
		for key, value := range changes {
			data, err := json.Marshal(value)
			if err != nil {
				return "", err
			}
			fields[key] = data
		}
		merged, err := json.Marshal(fields)
		return string(merged), err
	})
}

func (m *Manager) resolve(rel string) (string, error) {
	if !safeSubdir(rel) {
		return "", errors.New("托管目录不安全")
	}
	root, err := filepath.EvalSymlinks(m.root)
	if err != nil {
		return "", err
	}
	path := root
	for _, part := range strings.Split(rel, "/") {
		path = filepath.Join(path, part)
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("托管路径必须是普通目录")
		}
	}
	return path, nil
}

func safeSubdir(s string) bool {
	if s == "" || !filepath.IsLocal(s) || strings.ContainsAny(s, "\\:") {
		return false
	}
	parts := strings.Split(s, "/")
	if strings.EqualFold(parts[0], "backups") || strings.EqualFold(parts[0], "java") {
		return false
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || strings.TrimSpace(part) != part || strings.HasSuffix(part, ".") {
			return false
		}
	}
	return true
}

func (m *Manager) installing(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key := range m.jobCancel {
		if j := m.jobs[key]; j != nil && j.ServerID == id {
			return true
		}
	}
	return false
}

// Caller holds dirMu. The server record reserves the path before the job starts.
func (m *Manager) exclusiveDir(ctx context.Context, id, rel string) (string, error) {
	dir, err := m.resolve(rel)
	if err != nil {
		return "", err
	}
	if id != "" && m.installing(id) {
		return "", errors.New("服务器安装尚未结束")
	}
	records, err := m.repo.List(ctx, "servers")
	if err != nil {
		return "", err
	}
	found := id == ""
	key := strings.ToLower(rel) + "/"
	for _, rec := range records {
		d := parseManaged(rec.Detail)
		if d.Mode != "managed" {
			continue
		}
		if rec.ID == id && id != "" {
			found = d.Directory == rel
			continue
		}
		other := strings.ToLower(d.Directory) + "/"
		if strings.HasPrefix(key, other) || strings.HasPrefix(other, key) {
			return "", errors.New("托管目录不能与其他实例相同或相互嵌套")
		}
	}
	if !found {
		return "", errors.New("原托管实例已删除或目录已变化")
	}
	return dir, nil
}

func randomID() string {
	var b [12]byte
	if _, e := rand.Read(b[:]); e != nil {
		return fmt.Sprint(time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}
func humanBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f MiB", float64(n)/1048576)
}
func (m *Manager) BackupList(id string) ([]string, error) {
	dir := filepath.Join(m.root, "backups", id)
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".zip") {
			out = append(out, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(out)))
	return out, nil
}
func (m *Manager) BackupPath(id, name string) (string, error) {
	if filepath.Base(name) != name || !strings.HasSuffix(name, ".zip") {
		return "", errors.New("invalid backup name")
	}
	path := filepath.Join(m.root, "backups", id, name)
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", errors.New("backup path is a directory")
	}
	return path, nil
}
func validateZipPaths(files []*zip.File) error {
	for _, f := range files {
		name := filepath.Clean(filepath.FromSlash(f.Name))
		if filepath.IsAbs(name) || name == ".." || strings.HasPrefix(name, ".."+string(os.PathSeparator)) {
			return errors.New("备份包含越界路径")
		}
	}
	return nil
}

type artifactEntry struct {
	Name  string `json:"name"`
	IsDir bool   `json:"is_dir"`
}

func (m *Manager) deployBridge(ctx context.Context, dir string, req InstallRequest, token string) (bool, error) {
	artifact, err := resolveBridgeArtifact(ctx, req.Core, req.MinecraftVersion)
	if err != nil {
		return false, err
	}
	if artifact == "" {
		return false, nil
	}
	pluginDir := DefaultModuleDirectory(req.Core)
	if err := os.MkdirAll(filepath.Join(dir, pluginDir), 0700); err != nil {
		return false, err
	}
	tmp, err := os.CreateTemp(filepath.Join(dir, pluginDir), ".easybot-bridge-*.part")
	if err != nil {
		return false, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := download(ctx, artifact, tmp, nil); err != nil {
		_ = tmp.Close()
		return false, fmt.Errorf("Bridge 制品下载失败: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	name := filepath.Base(artifact)
	name, err = url.PathUnescape(name)
	if err != nil || name == "." || name == ".." || strings.ContainsAny(name, `/\\`) {
		return false, errors.New("Bridge 制品文件名无效")
	}
	if err := os.Rename(tmpName, filepath.Join(dir, pluginDir, name)); err != nil {
		return false, err
	}
	if err := writeBridgeConfig(dir, req.Core, token); err != nil {
		return false, err
	}
	return true, nil
}

func bridgeCore(core string) string {
	core = strings.ToLower(strings.TrimSpace(core))
	if core == "quilt" {
		return "fabric"
	}
	return core
}

func resolveBridgeArtifact(ctx context.Context, core, minecraft string) (string, error) {
	core = bridgeCore(core)
	if core == "paper" || core == "purpur" || core == "leaf" {
		return "https://files.inectar.cn/d/easybot_bukkit/EasyBot-2.4.0.jar", nil
	}
	if core == "velocity" {
		return "https://files.inectar.cn/d/easybot_velocity/EasyBot-VelocityNext-1.3.0.jar", nil
	}
	if core == "bungeecord" {
		return "", nil
	}
	if core != "fabric" && core != "forge" && core != "neoforge" {
		return "", fmt.Errorf("当前核心没有可部署的 EasyBot Bridge 制品: %s", core)
	}
	path := "/easybot_mods/" + core + "/0.3.3"
	body, _ := json.Marshal(map[string]any{"path": path, "password": "", "page": 1, "per_page": 100, "order": "name", "refresh": false})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://files.inectar.cn/api/fs/list", strings.NewReader(string(body)))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("Bridge 制品目录请求失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Bridge 制品目录返回 HTTP %d", resp.StatusCode)
	}
	var result struct {
		Data struct {
			Content []artifactEntry `json:"content"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&result); err != nil {
		return "", fmt.Errorf("Bridge 制品目录响应无效: %w", err)
	}
	needle := "mc" + minecraft
	for _, item := range result.Data.Content {
		if !item.IsDir && strings.HasSuffix(strings.ToLower(item.Name), ".jar") && strings.Contains(item.Name, needle) {
			return "https://files.inectar.cn/d" + path + "/" + url.PathEscape(item.Name), nil
		}
	}
	return "", fmt.Errorf("Bridge 制品目录中没有匹配 Minecraft %s 的 %s 制品", minecraft, core)
}

func writeBridgeConfig(dir, core, token string) error {
	core = bridgeCore(core)
	url := os.Getenv("EASYBOT_BRIDGE_URL")
	if url == "" {
		url = "ws://127.0.0.1:26991/bridge"
	}
	if core == "paper" || core == "purpur" || core == "leaf" {
		config := "service:\n  url: \"" + url + "\"\n  token: \"" + token + "\"\n"
		path := filepath.Join(dir, "plugins", "EasyBot", "config.yml")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		return os.WriteFile(path, []byte(config), 0600)
	}
	if core == "fabric" || core == "forge" || core == "neoforge" {
		config, _ := json.MarshalIndent(map[string]any{"token": token, "ws": url}, "", "  ")
		path := filepath.Join(dir, "config", "easybot", "config.json")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		return os.WriteFile(path, append(config, '\n'), 0600)
	}
	if core == "velocity" {
		config, _ := json.MarshalIndent(map[string]any{"token": token, "ws": url}, "", "  ")
		path := filepath.Join(dir, "plugins", "easybotvelocity", "config.json")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		return os.WriteFile(path, append(config, '\n'), 0600)
	}
	return fmt.Errorf("不支持的 Bridge 配置类型: %s", core)
}

func newServerToken() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (m *Manager) Restore(ctx context.Context, id, name string) error {
	release, err := m.reserve(id)
	if err != nil {
		return err
	}
	defer release()
	if err := m.stop(ctx, id); err != nil {
		return err
	}
	backup, err := m.BackupPath(id, name)
	if err != nil {
		return err
	}
	record, err := m.repo.Get(ctx, "servers", id)
	if err != nil {
		return err
	}
	d := parseManaged(record.Detail)
	m.dirMu.Lock()
	defer m.dirMu.Unlock()
	dir, err := m.exclusiveDir(ctx, id, d.Directory)
	if err != nil {
		return err
	}
	zr, err := zip.OpenReader(backup)
	if err != nil {
		return err
	}
	defer zr.Close()
	if err = validateZipPaths(zr.File); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(filepath.Dir(dir), ".restore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	for _, f := range zr.File {
		target := filepath.Join(stage, filepath.FromSlash(f.Name))
		if f.FileInfo().IsDir() {
			if err = os.MkdirAll(target, 0700); err != nil {
				return err
			}
			continue
		}
		if err = os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return err
		}
		src, e := f.Open()
		if e != nil {
			return e
		}
		dst, e := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			src.Close()
			return e
		}
		_, copyErr := io.Copy(dst, src)
		src.Close()
		closeErr := dst.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return replaceServerDirectory(dir, stage)
}

func replaceServerDirectory(dir, stage string) error {
	rollback, err := os.MkdirTemp(filepath.Dir(dir), ".rollback-")
	if err != nil {
		return err
	}
	// Remove an empty container only. A failed rollback must retain the old data.
	defer os.Remove(rollback)
	old := filepath.Join(rollback, "original")
	if err = os.Rename(dir, old); err != nil {
		return err
	}
	if err = os.Rename(stage, dir); err != nil {
		if undo := os.Rename(old, dir); undo != nil {
			return fmt.Errorf("恢复失败 (%v)，原始数据保留在 %s，回滚错误: %w", err, old, undo)
		}
		return err
	}
	return os.RemoveAll(old)
}

func jsonUnmarshal(data []byte, value any) error { return json.Unmarshal(data, value) }
func jsonMarshal(value any) ([]byte, error)      { return json.Marshal(value) }
func download(ctx context.Context, raw string, dst io.Writer, progress func(int64, int64)) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || !trustedHost(strings.ToLower(u.Hostname())) {
		return errors.New("核心下载地址不在允许的官方上游域名内")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "EasybotCE-Core")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("核心下载返回 HTTP %d", resp.StatusCode)
	}
	buf := make([]byte, 64*1024)
	var total int64
	for {
		n, e := resp.Body.Read(buf)
		if n > 0 {
			written, we := dst.Write(buf[:n])
			total += int64(written)
			if we != nil {
				return we
			}
			if written != n {
				return io.ErrShortWrite
			}
			if progress != nil {
				progress(total, resp.ContentLength)
			}
		}
		if e == io.EOF {
			return nil
		}
		if e != nil {
			return e
		}
	}
}
func trustedHost(host string) bool {
	for _, allowed := range []string{"api.papermc.io", "fill.papermc.io", "fill-data.papermc.io", "meta.fabricmc.net", "meta.quiltmc.org", "maven.quiltmc.org", "api.purpurmc.org", "api.leafmc.one", "dl-data.leafmc.one", "api.adoptium.net", "maven.minecraftforge.net", "maven.neoforged.net", "ci.md-5.net", "files.minecraftforge.net", "files.inectar.cn", "github.com", "objects.githubusercontent.com", "aka.ms"} {
		if host == allowed || strings.HasSuffix(host, "."+allowed) {
			return true
		}
	}
	return false
}
