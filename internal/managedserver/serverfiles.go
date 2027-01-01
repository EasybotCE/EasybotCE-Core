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
	"unicode/utf8"
)

const (
	maxServerFileBytes = 512 << 10
	// maxServerFileEdit 是允许在线编辑的文本扩展名；其他文件只能通过上传接口
	// 放入 plugins/mods 目录，避免把二进制文件写入编辑器或泄露到页面。
)

var editableServerFileExt = map[string]bool{
	".yml": true, ".yaml": true, ".json": true, ".toml": true, ".properties": true,
	".txt": true, ".conf": true, ".cfg": true, ".ini": true, ".md": true, ".log": true,
	".sh": true, ".bat": true, ".cmd": true, ".env": true, ".xml": true,
}

// ServerFileEntry 描述托管服务器目录下的一个条目。Path 使用 / 分隔并相对
// 服务器根目录，可直接作为后续列表/读取接口的 path 参数。
type ServerFileEntry struct {
	Name     string    `json:"name"`
	Path     string    `json:"path"`
	IsDir    bool      `json:"isDir"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modifiedAt"`
}

type ServerFileList struct {
	Path    string            `json:"path"`
	Entries []ServerFileEntry `json:"entries"`
}

type ServerFileContent struct {
	Path     string    `json:"path"`
	Size     int64     `json:"size"`
	Content  string    `json:"content"`
	Modified time.Time `json:"modifiedAt"`
}

// cleanServerRelPath 校验并规范化相对服务器根目录的路径。空路径表示根目录。
func cleanServerRelPath(raw string, allowRoot bool) (string, error) {
	raw = strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	if raw == "" {
		if allowRoot {
			return "", nil
		}
		return "", errors.New("文件路径不能为空")
	}
	if strings.HasPrefix(raw, "/") || len(raw) > 512 || strings.ContainsAny(raw, "\x00:") {
		return "", errors.New("文件路径无效")
	}
	parts := strings.Split(raw, "/")
	clean := make([]string, 0, len(parts))
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return "", errors.New("文件路径不能包含越界片段")
		}
		clean = append(clean, part)
	}
	return strings.Join(clean, "/"), nil
}

func editableServerFile(name string) bool {
	return editableServerFileExt[strings.ToLower(filepath.Ext(name))]
}

// serverRoot 返回托管服务器的根目录；远程接入服务器没有本机目录。
func (m *Manager) serverRoot(ctx context.Context, id string) (string, detail, error) {
	record, err := m.repo.Get(ctx, "servers", id)
	if err != nil {
		return "", detail{}, err
	}
	d := parseManaged(record.Detail)
	if d.Mode != "managed" {
		return "", detail{}, errors.New("远程接入服务器没有本机服务器目录")
	}
	dir, err := m.resolve(d.Directory)
	if err != nil {
		return "", detail{}, err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", detail{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return "", detail{}, errors.New("服务器目录不可用")
	}
	return dir, d, nil
}

// safeServerPath 逐段检查路径组件，拒绝符号链接与重解析点，并确认目标仍位于
// 服务器根目录内。
func safeServerPath(root, rel string, allowRoot bool) (string, error) {
	rel, err := cleanServerRelPath(rel, allowRoot)
	if err != nil {
		return "", err
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	if rel == "" {
		return rootAbs, nil
	}
	path := rootAbs
	for _, part := range strings.Split(rel, "/") {
		path = filepath.Join(path, part)
		info, statErr := os.Lstat(path)
		if statErr != nil {
			if errors.Is(statErr, os.ErrNotExist) {
				// 允许写入新文件，但父目录必须已经存在且通过检查。
				if part != strings.Split(rel, "/")[len(strings.Split(rel, "/"))-1] {
					return "", errors.New("父目录不存在")
				}
				return path, nil
			}
			return "", statErr
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("不允许访问符号链接")
		}
	}
	relCheck, err := filepath.Rel(rootAbs, path)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(os.PathSeparator)) || filepath.IsAbs(relCheck) {
		return "", errors.New("文件路径越界")
	}
	return path, nil
}

// ListServerFiles 列出服务器目录下的文件与子目录。符号链接条目被跳过。
func (m *Manager) ListServerFiles(ctx context.Context, id, relPath string) (ServerFileList, error) {
	root, _, err := m.serverRoot(ctx, id)
	if err != nil {
		return ServerFileList{}, err
	}
	rel, err := cleanServerRelPath(relPath, true)
	if err != nil {
		return ServerFileList{}, err
	}
	dir, err := safeServerPath(root, rel, true)
	if err != nil {
		return ServerFileList{}, err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return ServerFileList{}, err
	}
	if !info.IsDir() {
		return ServerFileList{}, errors.New("目标不是目录")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ServerFileList{}, err
	}
	out := ServerFileList{Path: rel, Entries: make([]ServerFileEntry, 0, len(entries))}
	for _, entry := range entries {
		name := entry.Name()
		full := filepath.Join(dir, name)
		info, err := os.Lstat(full)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		child := name
		if rel != "" {
			child = rel + "/" + name
		}
		out.Entries = append(out.Entries, ServerFileEntry{Name: name, Path: child, IsDir: info.IsDir(), Size: info.Size(), Modified: info.ModTime().UTC()})
	}
	sort.Slice(out.Entries, func(i, j int) bool {
		if out.Entries[i].IsDir != out.Entries[j].IsDir {
			return out.Entries[i].IsDir
		}
		return strings.ToLower(out.Entries[i].Name) < strings.ToLower(out.Entries[j].Name)
	})
	return out, nil
}

// ReadServerFile 读取一个允许编辑的文本配置文件，限制 512 KiB 且拒绝二进制/非
// UTF-8 内容与符号链接。
func (m *Manager) ReadServerFile(ctx context.Context, id, relPath string) (ServerFileContent, error) {
	root, _, err := m.serverRoot(ctx, id)
	if err != nil {
		return ServerFileContent{}, err
	}
	rel, err := cleanServerRelPath(relPath, false)
	if err != nil {
		return ServerFileContent{}, err
	}
	if !editableServerFile(rel) {
		return ServerFileContent{}, errors.New("仅支持读取文本配置文件")
	}
	path, err := safeServerPath(root, rel, false)
	if err != nil {
		return ServerFileContent{}, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return ServerFileContent{}, err
	}
	if !info.Mode().IsRegular() {
		return ServerFileContent{}, errors.New("目标不是普通文件")
	}
	if info.Size() > maxServerFileBytes {
		return ServerFileContent{}, errors.New("文件超过 512 KiB，无法在线编辑")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ServerFileContent{}, err
	}
	if !utf8.Valid(data) || strings.ContainsRune(string(data), 0) {
		return ServerFileContent{}, errors.New("文件不是 UTF-8 文本，无法在线编辑")
	}
	return ServerFileContent{Path: rel, Size: int64(len(data)), Content: string(data), Modified: info.ModTime().UTC()}, nil
}

// WriteServerFile 原子写入一个已存在或新建的文本配置文件。先写同目录临时文件，
// 成功后重命名替换，避免留下半截文件。
func (m *Manager) WriteServerFile(ctx context.Context, id, relPath, content string) (ServerFileContent, error) {
	root, _, err := m.serverRoot(ctx, id)
	if err != nil {
		return ServerFileContent{}, err
	}
	rel, err := cleanServerRelPath(relPath, false)
	if err != nil {
		return ServerFileContent{}, err
	}
	if !editableServerFile(rel) {
		return ServerFileContent{}, errors.New("仅支持编辑文本配置文件")
	}
	if len(content) > maxServerFileBytes {
		return ServerFileContent{}, errors.New("文件内容超过 512 KiB")
	}
	if !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
		return ServerFileContent{}, errors.New("文件内容必须是 UTF-8 文本")
	}
	path, err := safeServerPath(root, rel, false)
	if err != nil {
		return ServerFileContent{}, err
	}
	parent := filepath.Dir(path)
	parentInfo, err := os.Lstat(parent)
	if err != nil || parentInfo.Mode()&os.ModeSymlink != 0 || !parentInfo.IsDir() {
		return ServerFileContent{}, errors.New("父目录不存在或不可用")
	}
	mode := os.FileMode(0600)
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return ServerFileContent{}, errors.New("目标不是普通文件")
		}
		mode = info.Mode().Perm()
	} else if !errors.Is(err, os.ErrNotExist) {
		return ServerFileContent{}, err
	}
	tmp, err := os.CreateTemp(parent, ".easybot-edit-*.tmp")
	if err != nil {
		return ServerFileContent{}, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	written, writeErr := io.WriteString(tmp, content)
	if writeErr == nil && written != len(content) {
		writeErr = io.ErrShortWrite
	}
	if writeErr == nil {
		writeErr = tmp.Sync()
	}
	closeErr := tmp.Close()
	if writeErr == nil {
		writeErr = closeErr
	}
	if writeErr != nil {
		return ServerFileContent{}, writeErr
	}
	_ = os.Chmod(tmpName, mode)
	if err := os.Rename(tmpName, path); err != nil {
		return ServerFileContent{}, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return ServerFileContent{}, err
	}
	return ServerFileContent{Path: rel, Size: int64(len(content)), Content: content, Modified: info.ModTime().UTC()}, nil
}
