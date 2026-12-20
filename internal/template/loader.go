package template

import (
	"archive/zip"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	MaxArchiveBytes  int64 = 64 << 20
	MaxExpandedBytes int64 = 256 << 20
	MaxFileBytes     int64 = 32 << 20
	MaxFiles               = 4096
)

type Source struct {
	Directory string
	ZIP       io.ReaderAt
	ZIPSize   int64
}
type Loaded struct {
	Manifest Manifest
	Files    map[string][]byte
}

func LoadDirectory(root string) (Loaded, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return Loaded{}, err
	}
	info, err := os.Lstat(root)
	if err != nil {
		return Loaded{}, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return Loaded{}, fmt.Errorf("template source must be a real directory")
	}
	result := Loaded{Files: map[string][]byte{}}
	total := int64(0)
	count := 0
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink is not allowed: %s", rel)
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("non-regular file is not allowed: %s", rel)
		}
		key := filepath.ToSlash(rel)
		if strings.HasPrefix(key, "../") {
			return fmt.Errorf("unsafe path: %s", key)
		}
		if strings.EqualFold(key, "manifest.json") {
			b, e := readLimitedFile(p, 1<<20)
			if e != nil {
				return e
			}
			result.Manifest, e = DecodeManifest(strings.NewReader(string(b)))
			return e
		}
		b, e := readLimitedFile(p, MaxFileBytes)
		if e != nil {
			return e
		}
		total += int64(len(b))
		count++
		if total > MaxExpandedBytes || count > MaxFiles {
			return fmt.Errorf("template exceeds resource limits")
		}
		result.Files[key] = b
		return nil
	})
	if err != nil {
		return Loaded{}, err
	}
	if result.Manifest.ID == "" {
		return Loaded{}, fmt.Errorf("manifest.json is required")
	}
	if err := validateItems(result.Manifest, result.Files); err != nil {
		return Loaded{}, err
	}
	if err := validateResources(result.Files); err != nil {
		return Loaded{}, err
	}
	return result, nil
}
func LoadZIP(reader io.ReaderAt, size int64) (Loaded, error) {
	if size <= 0 || size > MaxArchiveBytes {
		return Loaded{}, fmt.Errorf("ZIP size is outside allowed limits")
	}
	zr, err := zip.NewReader(reader, size)
	if err != nil {
		return Loaded{}, fmt.Errorf("invalid ZIP: %w", err)
	}
	out := Loaded{Files: map[string][]byte{}}
	var total uint64
	manifestFound := false
	seenEntries := make(map[string]string, len(zr.File))
	if len(zr.File) > MaxFiles {
		return Loaded{}, fmt.Errorf("too many ZIP entries")
	}
	for _, f := range zr.File {
		n := strings.TrimSuffix(f.Name, "/")
		if n == "" {
			continue
		}
		if err := validateArchivePath(n); err != nil {
			return Loaded{}, fmt.Errorf("ZIP entry %q: %w", f.Name, err)
		}
		canonical := strings.ToLower(path.Clean(n))
		if prior, exists := seenEntries[canonical]; exists {
			return Loaded{}, fmt.Errorf("duplicate ZIP entry %q conflicts with %q", n, prior)
		}
		seenEntries[canonical] = n
		mode := f.Mode()
		if mode&os.ModeSymlink != 0 || (!f.FileInfo().IsDir() && !mode.IsRegular()) {
			return Loaded{}, fmt.Errorf("ZIP special file is not allowed: %s", f.Name)
		}
		if f.FileInfo().IsDir() {
			continue
		}
		if f.UncompressedSize64 > uint64(MaxFileBytes) {
			return Loaded{}, fmt.Errorf("ZIP entry too large: %s", n)
		}
		total += f.UncompressedSize64
		if total > uint64(MaxExpandedBytes) {
			return Loaded{}, fmt.Errorf("ZIP expanded size exceeds limit")
		}
		rc, e := f.Open()
		if e != nil {
			return Loaded{}, e
		}
		b, e := io.ReadAll(io.LimitReader(rc, MaxFileBytes+1))
		ce := rc.Close()
		if e != nil {
			return Loaded{}, e
		}
		if ce != nil {
			return Loaded{}, ce
		}
		if int64(len(b)) > MaxFileBytes {
			return Loaded{}, fmt.Errorf("ZIP entry too large: %s", n)
		}
		if strings.EqualFold(n, "manifest.json") {
			if manifestFound {
				return Loaded{}, fmt.Errorf("duplicate manifest.json")
			}
			manifestFound = true
			out.Manifest, e = DecodeManifest(strings.NewReader(string(b)))
			if e != nil {
				return Loaded{}, e
			}
			continue
		}
		out.Files[n] = b
	}
	if !manifestFound {
		return Loaded{}, fmt.Errorf("manifest.json is required")
	}
	if err := validateItems(out.Manifest, out.Files); err != nil {
		return Loaded{}, err
	}
	if err := validateResources(out.Files); err != nil {
		return Loaded{}, err
	}
	return out, nil
}
func validateArchivePath(n string) error {
	if strings.Contains(n, "\\") || strings.HasPrefix(n, "/") || pathHasDotDot(n) || filepath.VolumeName(n) != "" {
		return fmt.Errorf("unsafe path")
	}
	return nil
}
func pathHasDotDot(n string) bool {
	for _, part := range strings.Split(n, "/") {
		if part == ".." || part == "." || part == "" {
			return true
		}
	}
	return false
}
func readLimitedFile(p string, max int64) ([]byte, error) {
	f, e := os.Open(p)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, max+1))
	if e != nil {
		return nil, e
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("file too large: %s", p)
	}
	return b, nil
}
func validateItems(m Manifest, files map[string][]byte) error {
	for _, it := range m.Items {
		if _, ok := files[it.Path]; !ok {
			return fmt.Errorf("item %q path %q does not exist", it.Key, it.Path)
		}
	}
	return nil
}
