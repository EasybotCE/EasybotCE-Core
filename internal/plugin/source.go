package plugin

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

type SourceKind string

const (
	SourceAuto      SourceKind = "auto"
	SourceDirectory SourceKind = "directory"
	SourceFile      SourceKind = "file"
	SourceZip       SourceKind = "zip"
)

type Source struct {
	Path    string
	Reader  io.Reader
	Name    string
	Kind    SourceKind
	Upgrade bool
}

type InstallLimits struct {
	MaxFileSize, MaxTotalSize int64
	MaxFiles                  int
}

func (l InstallLimits) withDefaults() InstallLimits {
	if l.MaxFileSize <= 0 {
		l.MaxFileSize = 16 << 20
	}
	if l.MaxTotalSize <= 0 {
		l.MaxTotalSize = 128 << 20
	}
	if l.MaxFiles <= 0 {
		l.MaxFiles = 4096
	}
	return l
}

type stagedSource struct {
	Root     string
	Kind     SourceKind
	cleanup  func()
	manifest Manifest
}

func stageSource(ctx context.Context, src Source, tmp string, limits InstallLimits) (stagedSource, error) {
	if err := ctx.Err(); err != nil {
		return stagedSource{}, err
	}
	limits = limits.withDefaults()
	if err := os.MkdirAll(tmp, 0700); err != nil {
		return stagedSource{}, err
	}
	work, err := os.MkdirTemp(tmp, "source-")
	if err != nil {
		return stagedSource{}, err
	}
	complete := false
	defer func() {
		if !complete {
			_ = os.RemoveAll(work)
		}
	}()
	tmp = work
	kind := src.Kind
	if kind == "" {
		kind = SourceAuto
	}
	path := src.Path
	var cleanup func() = func() { _ = os.RemoveAll(work) }
	if src.Reader != nil {
		name := filepath.Base(src.Name)
		if name == "." || name == "" {
			name = "plugin.js"
		}
		if err := validateName(name); err != nil {
			return stagedSource{}, err
		}
		path = filepath.Join(tmp, name)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return stagedSource{}, err
		}
		_, cpErr := copyLimited(f, src.Reader, limits.MaxTotalSize)
		closeErr := f.Close()
		if cpErr != nil {
			return stagedSource{}, cpErr
		}
		if closeErr != nil {
			return stagedSource{}, closeErr
		}
		cleanup = func() { _ = os.Remove(path) }
		if kind == SourceAuto {
			kind = SourceFile
		}
	}
	if path == "" {
		return stagedSource{}, errors.New("plugin source path or reader is required")
	}
	info, err := os.Stat(path)
	if err != nil {
		return stagedSource{}, err
	}
	if kind == SourceAuto {
		if info.IsDir() {
			kind = SourceDirectory
		} else if strings.EqualFold(filepath.Ext(path), ".zip") {
			kind = SourceZip
		} else {
			kind = SourceFile
		}
	}
	staged := stagedSource{Kind: kind, cleanup: cleanup}
	switch kind {
	case SourceDirectory:
		if !info.IsDir() {
			return stagedSource{}, errors.New("plugin source is not a directory")
		}
		root := filepath.Join(tmp, "directory")
		if err := copyTree(path, root, limits); err != nil {
			cleanup()
			return stagedSource{}, err
		}
		staged.Root = root
	case SourceZip:
		if info.IsDir() {
			return stagedSource{}, errors.New("plugin zip source is a directory")
		}
		root := filepath.Join(tmp, "zip")
		if err := extractZip(path, root, limits); err != nil {
			cleanup()
			return stagedSource{}, err
		}
		staged.Root = root
	case SourceFile:
		if info.IsDir() {
			return stagedSource{}, errors.New("plugin file source is a directory")
		}
		if info.Size() > limits.MaxFileSize {
			return stagedSource{}, fmt.Errorf("plugin file exceeds limit")
		}
		root := filepath.Join(tmp, "file")
		if err := os.MkdirAll(root, 0700); err != nil {
			return stagedSource{}, err
		}
		name := filepath.Base(path)
		if err := validateName(name); err != nil {
			return stagedSource{}, err
		}
		entry := filepath.Join(root, name)
		if err := copyRegular(path, entry, limits.MaxFileSize); err != nil {
			return stagedSource{}, err
		}
		staged.Root = root
		if strings.EqualFold(filepath.Ext(name), ".json") {
			return stagedSource{}, errors.New("plugin entry must be JavaScript")
		}
	default:
		return stagedSource{}, fmt.Errorf("unsupported source kind %q", kind)
	}
	m, err := readManifest(staged.Root)
	if err != nil && kind == SourceFile {
		// A single JS file may carry a JSON metadata comment.
		entries, readErr := os.ReadDir(staged.Root)
		if readErr != nil {
			return stagedSource{}, readErr
		}
		if len(entries) != 1 {
			return stagedSource{}, err
		}
		data, readErr := os.ReadFile(filepath.Join(staged.Root, entries[0].Name()))
		if readErr != nil {
			return stagedSource{}, readErr
		}
		m, readErr = manifestFromHeader(data, entries[0].Name())
		if readErr != nil {
			return stagedSource{}, err
		}
		mb, _ := json.MarshalIndent(m, "", "  ")
		if writeErr := os.WriteFile(filepath.Join(staged.Root, ManifestFile), append(mb, '\n'), 0600); writeErr != nil {
			return stagedSource{}, writeErr
		}
		err = nil
	}
	if err != nil {
		return stagedSource{}, err
	}
	if err := m.Validate(); err != nil {
		return stagedSource{}, err
	}
	entryPath, err := safeJoin(staged.Root, m.Entry)
	if err != nil {
		return stagedSource{}, err
	}
	entryInfo, err := os.Stat(entryPath)
	if err != nil || entryInfo.IsDir() {
		return stagedSource{}, fmt.Errorf("entry %q not found", m.Entry)
	}
	if entryInfo.Size() > limits.MaxFileSize {
		return stagedSource{}, errors.New("entry exceeds file limit")
	}
	staged.manifest = m
	complete = true
	return staged, nil
}

func readManifest(root string) (Manifest, error) {
	data, err := os.ReadFile(filepath.Join(root, ManifestFile))
	if err != nil {
		return Manifest{}, fmt.Errorf("read manifest: %w", err)
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, fmt.Errorf("parse manifest: %w", err)
	}
	return m, nil
}

func manifestFromHeader(data []byte, entry string) (Manifest, error) {
	s := bufio.NewScanner(bytes.NewReader(data))
	for i := 0; i < 32 && s.Scan(); i++ {
		line := strings.TrimSpace(s.Text())
		const prefix = "// easybot-manifest:"
		if strings.HasPrefix(line, prefix) {
			var m Manifest
			if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, prefix))), &m); err != nil {
				return Manifest{}, fmt.Errorf("parse single-file manifest: %w", err)
			}
			if m.Entry == "" {
				m.Entry = entry
			}
			return m, nil
		}
	}
	return Manifest{}, errors.New("manifest.json is required (or easybot-manifest header)")
}

func copyTree(src, dst string, limits InstallLimits) error {
	count, total := 0, int64(0)
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return os.MkdirAll(dst, 0700)
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink is not allowed: %s", rel)
		}
		target, err := safeJoin(dst, rel)
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(target, 0700)
		}
		count++
		if count > limits.MaxFiles {
			return errors.New("plugin has too many files")
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		if fi.Size() > limits.MaxFileSize {
			return fmt.Errorf("file %s exceeds limit", rel)
		}
		total += fi.Size()
		if total > limits.MaxTotalSize {
			return errors.New("plugin exceeds total size limit")
		}
		return copyRegular(path, target, limits.MaxFileSize)
	})
}
func extractZip(path, dst string, limits InstallLimits) error {
	r, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer r.Close()
	if len(r.File) > limits.MaxFiles {
		return errors.New("plugin has too many files")
	}
	var total int64
	seen := make(map[string]string, len(r.File))
	for _, f := range r.File {
		name := filepath.Clean(filepath.FromSlash(f.Name))
		if name == "." || name == ".." || filepath.IsAbs(name) || strings.HasPrefix(name, ".."+string(os.PathSeparator)) || strings.Contains(f.Name, "\\") || filepath.VolumeName(name) != "" {
			return fmt.Errorf("unsafe zip path %q", f.Name)
		}
		canonical := strings.ToLower(filepath.ToSlash(name))
		if prior, exists := seen[canonical]; exists {
			return fmt.Errorf("duplicate ZIP entry %q conflicts with %q", f.Name, prior)
		}
		seen[canonical] = f.Name
		target, err := safeJoin(dst, name)
		if err != nil {
			return err
		}
		if strings.HasSuffix(f.Name, "/") {
			if err := os.MkdirAll(target, 0700); err != nil {
				return err
			}
			continue
		}
		if f.UncompressedSize64 > uint64(limits.MaxFileSize) {
			return fmt.Errorf("file %s exceeds limit", f.Name)
		}
		total += int64(f.UncompressedSize64)
		if total > limits.MaxTotalSize {
			return errors.New("plugin exceeds total size limit")
		}
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return err
		}
		in, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
		if err != nil {
			in.Close()
			return err
		}
		_, cpErr := copyLimited(out, in, limits.MaxFileSize)
		in.Close()
		out.Close()
		if cpErr != nil {
			return cpErr
		}
	}
	return nil
}
func copyRegular(src, dst string, max int64) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, cpErr := copyLimited(out, in, max)
	closeErr := out.Close()
	if cpErr != nil {
		return cpErr
	}
	return closeErr
}
func copyLimited(dst io.Writer, src io.Reader, max int64) (int64, error) {
	n, err := io.CopyN(dst, src, max+1)
	if errors.Is(err, io.EOF) {
		return n, nil
	}
	if err == nil {
		return n, fmt.Errorf("file exceeds limit")
	}
	return n, err
}
func safeJoin(root, rel string) (string, error) {
	if filepath.IsAbs(rel) {
		return "", errors.New("absolute path is not allowed")
	}
	clean := filepath.Clean(rel)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
		return "", errors.New("path traversal is not allowed")
	}
	return filepath.Join(root, clean), nil
}
func validateName(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return fmt.Errorf("invalid source name")
	}
	return nil
}
