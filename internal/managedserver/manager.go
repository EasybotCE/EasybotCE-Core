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
	root      string
	repo      Repository
	jobStore  JobStore
	catalog   *Catalog
	logger    *slog.Logger
	mu        sync.Mutex
	jobs      map[string]*Job
	jobCancel map[string]context.CancelFunc
	jobInputs map[string]InstallRequest
	jobDirs   map[string]string
	process   map[string]*managedProcess
	lines     map[string][]string
	observer  ProcessObserver
}

type managedProcess struct {
	cmd   *exec.Cmd
	input io.WriteCloser
	done  chan error
	state string
	error string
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
	req.Server.ID = ""
	req.Server.Detail = marshalManagedDetail(req)
	req.Server.Enabled = true
	saved, err := m.repo.Save(parent, req.Server)
	if err != nil {
		return Job{}, err
	}
	dir := filepath.Join(m.root, filepath.FromSlash(req.Subdirectory))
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
	m.mu.Lock()
	job := m.jobs[id]
	req, ok := m.jobInputs[id]
	dir := m.jobDirs[id]
	if job == nil || !ok || job.State != "failed" && job.State != "cancelled" {
		m.mu.Unlock()
		return Job{}, errors.New("任务当前不能重试")
	}
	if cancel := m.jobCancel[id]; cancel != nil {
		cancel()
	}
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
			cmd := exec.CommandContext(ctx, javaPath, "-jar", artifactPath, "--installServer")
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
	req.Server.Detail = marshalDetail(detail)
	if _, err = m.repo.Save(context.Background(), req.Server); err != nil {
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

func (m *Manager) Start(ctx context.Context, id string) error {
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
	p := &managedProcess{cmd: cmd, input: input, done: make(chan error, 1), state: "running"}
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
		p.done <- e
		m.mu.Lock()
		p.state = "stopped"
		if e != nil {
			p.error = e.Error()
		}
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

func writeLaunchArguments(dir string, req InstallRequest) error {
	lines := []string{
		"# Managed by EasybotCE",
		"-Xms" + fmt.Sprint(req.MinMemory) + "M",
		"-Xmx" + fmt.Sprint(req.MaxMemory) + "M",
	}
	lines = append(lines, req.JVMArgs...)
	return os.WriteFile(filepath.Join(dir, "user_jvm_args.txt"), []byte(strings.Join(lines, "\n")+"\n"), 0600)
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
	m.mu.Unlock()
	if p == nil || p.state != "running" {
		return errors.New("本机托管服务器未运行")
	}
	_, err := io.WriteString(p.input, command+"\n")
	if err == nil {
		m.addLine(id, "> "+command)
	}
	return err
}

func (m *Manager) Stop(ctx context.Context, id string) error {
	m.mu.Lock()
	p := m.process[id]
	m.mu.Unlock()
	if p == nil || p.state != "running" {
		return nil
	}
	_, _ = io.WriteString(p.input, "stop\n")
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	select {
	case <-p.done:
		return nil
	case <-ctx.Done():
		_ = p.cmd.Process.Kill()
		<-p.done
		return ctx.Err()
	case <-timer.C:
		_ = p.cmd.Process.Kill()
		<-p.done
		return nil
	}
}
func (m *Manager) Restart(ctx context.Context, id string) error {
	if err := m.Stop(ctx, id); err != nil {
		return err
	}
	return m.Start(ctx, id)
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
	if err := m.Stop(ctx, id); err != nil {
		return "", err
	}
	record, err := m.repo.Get(ctx, "servers", id)
	if err != nil {
		return "", err
	}
	d := parseManaged(record.Detail)
	dir, err := m.resolve(d.Directory)
	if err != nil {
		return "", err
	}
	backupDir := filepath.Join(m.root, "backups", id)
	if err = os.MkdirAll(backupDir, 0700); err != nil {
		return "", err
	}
	name := time.Now().UTC().Format("20060102T150405Z") + ".zip"
	f, err := os.Create(filepath.Join(backupDir, name))
	if err != nil {
		return "", err
	}
	zw := zip.NewWriter(f)
	err = filepath.WalkDir(dir, func(path string, entry os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if entry.IsDir() {
			return nil
		}
		rel, e := filepath.Rel(dir, path)
		if e != nil {
			return e
		}
		h, e := zip.FileInfoHeader(mustInfo(entry, path))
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
	retention := parseManaged(record.Detail).BackupRetention
	if retention <= 0 {
		retention = 10
	}
	items, _ := m.BackupDetails(id)
	kept := 0
	for _, item := range items {
		if item.Locked {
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
	detail.BackupRetention = retention
	record.Detail = marshalDetail(detail)
	_, err = m.repo.Save(ctx, record)
	return err
}

func (m *Manager) Upgrade(ctx context.Context, id string, version Version) error {
	if version.Download == "" {
		return errors.New("升级版本缺少下载地址")
	}
	if err := m.Stop(ctx, id); err != nil {
		return err
	}
	if _, err := m.Backup(ctx, id); err != nil {
		return fmt.Errorf("升级前备份失败: %w", err)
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
	detail.MinecraftVersion = version.Minecraft
	record.Detail = marshalDetail(detail)
	_, err = m.repo.Save(ctx, record)
	return err
}

func (m *Manager) Delete(ctx context.Context, id string, removeFiles bool) error {
	if err := m.Stop(ctx, id); err != nil {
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
	if removeFiles {
		dir, e := m.resolve(d.Directory)
		if e != nil {
			return e
		}
		if filepath.Clean(dir) == filepath.Clean(m.root) {
			return errors.New("拒绝删除托管服务器根目录")
		}
		if e = os.RemoveAll(dir); e != nil {
			return e
		}
	}
	return m.repo.Delete(ctx, "servers", id)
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

func marshalDetail(d detail) string { b, _ := json.Marshal(d); return string(b) }
func (m *Manager) resolve(rel string) (string, error) {
	if !safeSubdir(rel) {
		return "", errors.New("托管目录不安全")
	}
	root, err := filepath.EvalSymlinks(m.root)
	if err != nil {
		return "", err
	}
	path := filepath.Join(root, filepath.FromSlash(rel))
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(strings.ToLower(abs+string(os.PathSeparator)), strings.ToLower(root+string(os.PathSeparator))) {
		return "", errors.New("托管目录越界")
	}
	return abs, nil
}
func safeSubdir(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || filepath.IsAbs(s) || strings.Contains(s, "\\") || strings.Contains(s, ":") {
		return false
	}
	for _, part := range strings.Split(s, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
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
func mustInfo(entry os.DirEntry, path string) os.FileInfo {
	info, _ := entry.Info()
	if info == nil {
		info, _ = os.Stat(path)
	}
	return info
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
	pluginDir := "plugins"
	if req.Core == "fabric" || req.Core == "forge" || req.Core == "neoforge" || req.Core == "quilt" {
		pluginDir = "mods"
	}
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

func resolveBridgeArtifact(ctx context.Context, core, minecraft string) (string, error) {
	core = strings.ToLower(strings.TrimSpace(core))
	if core == "paper" || core == "purpur" || core == "leaf" {
		return "https://files.inectar.cn/d/easybot_bukkit/EasyBot-2.4.0.jar", nil
	}
	if core == "velocity" {
		return "https://files.inectar.cn/d/easybot_velocity/EasyBot-VelocityNext-1.3.0.jar", nil
	}
	if core == "quilt" {
		core = "fabric"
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
	return nil
}

func newServerToken() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (m *Manager) Restore(ctx context.Context, id, name string) error {
	if err := m.Stop(ctx, id); err != nil {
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
	dir, err := m.resolve(d.Directory)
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
	old := dir + ".restore-old"
	_ = os.RemoveAll(old)
	if err = os.Rename(dir, old); err != nil {
		return err
	}
	if err = os.Rename(stage, dir); err != nil {
		_ = os.Rename(old, dir)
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
