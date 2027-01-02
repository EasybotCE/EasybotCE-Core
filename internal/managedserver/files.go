package managedserver

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// 托管服务器插件/模组文件的目录类型。Bukkit 系列与 Velocity 使用 plugins，
// Fabric、Forge、NeoForge、Quilt 使用 mods。
const (
	ModulePlugins = "plugins"
	ModuleMods    = "mods"
)

// maxModuleUploadBytes 是单个插件/模组文件的上传上限，测试可临时调小。
var maxModuleUploadBytes int64 = 128 << 20

// ModuleFile 描述 plugins 或 mods 目录下的一个文件。禁用状态通过 .disabled
// 后缀表示，不修改文件内容。
type ModuleFile struct {
	Name      string          `json:"name"`
	Directory string          `json:"directory"`
	Enabled   bool            `json:"enabled"`
	Size      int64           `json:"size"`
	Modified  time.Time       `json:"modifiedAt"`
	Meta      *ModuleMetadata `json:"meta,omitempty"`
}

// DefaultModuleDirectory 返回该核心默认的插件/模组目录。
func DefaultModuleDirectory(core string) string {
	switch strings.ToLower(strings.TrimSpace(core)) {
	case "fabric", "forge", "neoforge", "quilt":
		return ModuleMods
	default:
		return ModulePlugins
	}
}

func validModuleKind(kind string) bool {
	return kind == ModulePlugins || kind == ModuleMods
}

// moduleBaseName 校验插件/模组文件名，拒绝路径分隔符、空名、点文件和未知扩展名。
// 允许 .jar、.zip 及其 .disabled 形式。
func moduleBaseName(name string) bool {
	if name == "" || name == "." || name == ".." || len(name) > 200 {
		return false
	}
	if filepath.Base(name) != name || strings.ContainsAny(name, `/\:`) || strings.ContainsRune(name, 0) {
		return false
	}
	lower := strings.ToLower(name)
	for _, suffix := range []string{".jar", ".zip", ".jar.disabled", ".zip.disabled"} {
		if strings.HasSuffix(lower, suffix) {
			return len(lower) > len(suffix)
		}
	}
	return false
}

func enabledModuleName(name string) (string, bool) {
	lower := strings.ToLower(name)
	for _, suffix := range []string{".jar.disabled", ".zip.disabled"} {
		if strings.HasSuffix(lower, suffix) {
			return name[:len(name)-len(".disabled")], true
		}
	}
	return name, false
}

// moduleDir 解析并校验某服务器的 plugins/mods 目录。目录必须位于该服务器的
// 托管目录内，且自身不能是符号链接。
func (m *Manager) moduleDir(ctx context.Context, id, kind string) (string, detail, error) {
	if !validModuleKind(kind) {
		return "", detail{}, errors.New("目录类型必须是 plugins 或 mods")
	}
	record, err := m.repo.Get(ctx, "servers", id)
	if err != nil {
		return "", detail{}, err
	}
	d := parseManaged(record.Detail)
	if d.Mode != "managed" {
		return "", detail{}, errors.New("远程接入服务器没有本机插件目录")
	}
	dir, err := m.resolve(d.Directory)
	if err != nil {
		return "", detail{}, err
	}
	moduleDir := filepath.Join(dir, kind)
	if err := m.prepareModuleDir(moduleDir); err != nil {
		return "", detail{}, err
	}
	return moduleDir, d, nil
}

// prepareModuleDir 只在目录不存在时创建，并拒绝符号链接形式的目录。
func (m *Manager) prepareModuleDir(moduleDir string) error {
	info, err := os.Lstat(moduleDir)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(moduleDir, 0700); err != nil {
			return err
		}
		info, err = os.Lstat(moduleDir)
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return errors.New("插件目录不能是符号链接")
	}
	if !info.IsDir() {
		return errors.New("插件目录路径不是目录")
	}
	return nil
}

// modulePath 返回目标文件的绝对路径；文件必须直接位于目录内且不是符号链接。
func modulePath(moduleDir, name string) (string, error) {
	if !moduleBaseName(name) {
		return "", errors.New("无效的插件文件名")
	}
	path := filepath.Join(moduleDir, filepath.FromSlash(name))
	rel, err := filepath.Rel(moduleDir, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return "", errors.New("插件文件越界")
	}
	return path, nil
}

// regularModule 校验目标存在、是普通文件且不是符号链接。
func regularModule(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("不允许操作符号链接文件")
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("目标不是普通文件")
	}
	return info, nil
}

// ListModules 列出 plugins 或 mods 目录中的插件/模组文件（忽略隐藏文件与临时文件）。
func (m *Manager) ListModules(ctx context.Context, id, kind string) ([]ModuleFile, error) {
	moduleDir, _, err := m.moduleDir(ctx, id, kind)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(moduleDir)
	if err != nil {
		return nil, err
	}
	out := make([]ModuleFile, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || !moduleBaseName(name) {
			continue
		}
		path := filepath.Join(moduleDir, name)
		info, err := os.Lstat(path)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			continue
		}
		_, disabled := enabledModuleName(name)
		out = append(out, ModuleFile{Name: name, Directory: kind, Enabled: !disabled, Size: info.Size(), Modified: info.ModTime().UTC(), Meta: moduleMetadata(path)})
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

// UploadModule 将上传内容原子写入 plugins 或 mods 目录。同名文件会被替换；
// 写入先落到同目录临时文件，完成后再重命名，避免留下半截文件。
func (m *Manager) UploadModule(ctx context.Context, id, kind, name string, reader io.Reader) (ModuleFile, error) {
	moduleDir, _, err := m.moduleDir(ctx, id, kind)
	if err != nil {
		return ModuleFile{}, err
	}
	if err := ctx.Err(); err != nil {
		return ModuleFile{}, err
	}
	// 上传文件名可能是浏览器提供的完整路径，只取基础名后再校验。
	name = filepath.Base(strings.ReplaceAll(name, `\`, "/"))
	if !moduleBaseName(name) {
		return ModuleFile{}, errors.New("仅支持 .jar/.zip 插件文件（或 .disabled 形式）")
	}
	path := filepath.Join(moduleDir, name)
	if _, err := os.Lstat(path); err == nil {
		// 同名文件将被替换；确认已有目标不是符号链接或目录。
		if _, err := regularModule(path); err != nil {
			return ModuleFile{}, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return ModuleFile{}, err
	}
	tmp, err := os.CreateTemp(moduleDir, ".easybot-module-*.part")
	if err != nil {
		return ModuleFile{}, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	written, copyErr := io.Copy(tmp, io.LimitReader(reader, maxModuleUploadBytes+1))
	if copyErr == nil && written > maxModuleUploadBytes {
		copyErr = errors.New("插件文件超过 128 MiB 上限")
	}
	if copyErr == nil {
		copyErr = tmp.Sync()
	}
	closeErr := tmp.Close()
	if copyErr == nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		return ModuleFile{}, copyErr
	}
	_ = os.Chmod(tmpName, 0600)
	if err := os.Rename(tmpName, path); err != nil {
		return ModuleFile{}, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return ModuleFile{}, err
	}
	_, disabled := enabledModuleName(name)
	return ModuleFile{Name: name, Directory: kind, Enabled: !disabled, Size: info.Size(), Modified: info.ModTime().UTC()}, nil
}

// SetModuleEnabled 通过重命名 .disabled 后缀启用或禁用插件；不修改文件内容。
func (m *Manager) SetModuleEnabled(ctx context.Context, id, kind, name string, enabled bool) (ModuleFile, error) {
	moduleDir, _, err := m.moduleDir(ctx, id, kind)
	if err != nil {
		return ModuleFile{}, err
	}
	src, err := modulePath(moduleDir, name)
	if err != nil {
		return ModuleFile{}, err
	}
	if _, err := regularModule(src); err != nil {
		return ModuleFile{}, err
	}
	base, _ := enabledModuleName(name)
	destName := base
	if !enabled {
		destName = base + ".disabled"
	}
	dest := filepath.Join(moduleDir, destName)
	if destName == name {
		info, err := os.Lstat(src)
		if err != nil {
			return ModuleFile{}, err
		}
		return ModuleFile{Name: name, Directory: kind, Enabled: enabled, Size: info.Size(), Modified: info.ModTime().UTC()}, nil
	}
	if _, err := os.Lstat(dest); err == nil {
		return ModuleFile{}, errors.New("目标文件已存在，无法重命名")
	} else if !errors.Is(err, os.ErrNotExist) {
		return ModuleFile{}, err
	}
	if err := os.Rename(src, dest); err != nil {
		return ModuleFile{}, err
	}
	info, err := os.Lstat(dest)
	if err != nil {
		return ModuleFile{}, err
	}
	return ModuleFile{Name: destName, Directory: kind, Enabled: enabled, Size: info.Size(), Modified: info.ModTime().UTC()}, nil
}

// DeleteModule 删除 plugins 或 mods 目录下的单个文件；拒绝删除目录或符号链接。
func (m *Manager) DeleteModule(ctx context.Context, id, kind, name string) error {
	moduleDir, _, err := m.moduleDir(ctx, id, kind)
	if err != nil {
		return err
	}
	path, err := modulePath(moduleDir, name)
	if err != nil {
		return err
	}
	if _, err := regularModule(path); err != nil {
		return err
	}
	return os.Remove(path)
}
