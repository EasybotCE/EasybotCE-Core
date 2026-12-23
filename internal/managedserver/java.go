package managedserver

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

type javaAsset struct {
	Binary struct {
		Package struct {
			Link string `json:"link"`
			Name string `json:"name"`
		} `json:"package"`
	} `json:"binary"`
}

func javaMajor(version string) int {
	parts := strings.Split(strings.TrimPrefix(version, "v"), ".")
	if len(parts) >= 2 && parts[0] == "1" {
		n := 0
		fmt.Sscanf(parts[1], "%d", &n)
		if n < 17 {
			return 8
		}
		if n < 20 {
			return 17
		}
		if n == 20 && len(parts) > 1 {
			tail := 0
			if len(parts) > 2 {
				fmt.Sscanf(parts[2], "%d", &tail)
			}
			if tail < 5 {
				return 17
			}
		}
		return 21
	}
	return 21
}

func (m *Manager) ensureJava(ctx context.Context, vendor, minecraft string) (string, error) {
	if vendor == "" {
		vendor = "temurin"
	}
	vendor = strings.ToLower(strings.TrimSpace(vendor))
	if vendor != "temurin" && vendor != "microsoft" {
		return "", fmt.Errorf("不支持的 Java 发行版 %q", vendor)
	}
	major := javaMajor(minecraft)
	dir := filepath.Join(m.root, "java", fmt.Sprintf("%s-%d", vendor, major))
	candidate := filepath.Join(dir, "bin", "java")
	if runtime.GOOS == "windows" {
		candidate += ".exe"
	}
	if _, err := os.Stat(candidate); err == nil {
		return candidate, nil
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		return "", err
	}
	osName := map[string]string{"windows": "windows", "linux": "linux", "darwin": "mac"}[runtime.GOOS]
	arch := map[string]string{"amd64": "x64", "arm64": "aarch64", "386": "x32"}[runtime.GOARCH]
	if osName == "" || arch == "" {
		return "", errors.New("当前操作系统或架构没有 Java 下载映射")
	}
	link, err := javaDownloadLink(ctx, vendor, major, osName, arch)
	if err != nil {
		return "", err
	}
	parsedLink, parseErr := url.Parse(link)
	if parseErr != nil || parsedLink.Scheme != "https" || !trustedHost(parsedLink.Hostname()) {
		return "", errors.New("Java 下载地址不受信任")
	}
	tmp, err := os.CreateTemp(m.root, "java-*.archive")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err = download(ctx, link, tmp, nil); err != nil {
		tmp.Close()
		return "", err
	}
	if err = tmp.Close(); err != nil {
		return "", err
	}
	stage, err := os.MkdirTemp(filepath.Dir(dir), ".java-stage-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	if strings.HasSuffix(strings.ToLower(link), ".zip") {
		if err = extractJavaZip(tmpName, stage); err != nil {
			return "", err
		}
	} else if strings.HasSuffix(strings.ToLower(link), ".tar.gz") || strings.HasSuffix(strings.ToLower(link), ".tgz") {
		if err = extractJavaTarGz(tmpName, stage); err != nil {
			return "", err
		}
	} else {
		return "", errors.New("Java 上游返回了暂不支持的压缩格式")
	}
	root, err := findJavaRoot(stage)
	if err != nil {
		return "", err
	}
	old := dir + ".old"
	_ = os.RemoveAll(old)
	if _, err = os.Stat(dir); err == nil {
		if err = os.Rename(dir, old); err != nil {
			return "", err
		}
	}
	if err = os.Rename(root, dir); err != nil {
		_ = os.Rename(old, dir)
		return "", err
	}
	_ = os.RemoveAll(old)
	if _, err = os.Stat(candidate); err != nil {
		return "", fmt.Errorf("Java 安装后未找到可执行文件: %w", err)
	}
	return candidate, nil
}

func extractJavaTarGz(name, dest string) error {
	f, err := os.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		h, e := tr.Next()
		if e == io.EOF {
			break
		}
		if e != nil {
			return e
		}
		clean := filepath.Clean(filepath.FromSlash(h.Name))
		if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
			return errors.New("Java 压缩包包含越界路径")
		}
		target := filepath.Join(dest, clean)
		if h.FileInfo().IsDir() {
			if err = os.MkdirAll(target, 0700); err != nil {
				return err
			}
			continue
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		if err = os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return err
		}
		out, e := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
		if e != nil {
			return e
		}
		_, e = io.Copy(out, tr)
		ce := out.Close()
		if e == nil {
			e = ce
		}
		if e != nil {
			return e
		}
	}
	return nil
}

func extractJavaZip(name, dest string) error {
	z, err := zip.OpenReader(name)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, f := range z.File {
		name := filepath.Clean(filepath.FromSlash(f.Name))
		if filepath.IsAbs(name) || name == ".." || strings.HasPrefix(name, ".."+string(os.PathSeparator)) {
			return errors.New("Java 压缩包包含越界路径")
		}
		target := filepath.Join(dest, name)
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
		dst, e := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
		if e != nil {
			src.Close()
			return e
		}
		_, e = io.Copy(dst, src)
		src.Close()
		if ce := dst.Close(); e == nil {
			e = ce
		}
		if e != nil {
			return e
		}
	}
	return nil
}
func findJavaRoot(stage string) (string, error) {
	var found string
	err := filepath.WalkDir(stage, func(path string, e os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if found != "" {
			return filepath.SkipDir
		}
		if !e.IsDir() && (strings.EqualFold(e.Name(), "java.exe") || e.Name() == "java") {
			found = filepath.Dir(filepath.Dir(path))
			return filepath.SkipDir
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if found == "" {
		return "", errors.New("Java 压缩包中没有运行时")
	}
	return found, nil
}

func javaDownloadLink(ctx context.Context, vendor string, major int, osName, arch string) (string, error) {
	if vendor == "microsoft" {
		platform := map[string]string{"windows": "windows", "linux": "linux", "mac": "macos"}[osName]
		cpu := map[string]string{"x64": "x64", "aarch64": "aarch64", "x32": "x86"}[arch]
		if platform == "" || cpu == "" {
			return "", errors.New("当前操作系统或架构没有 Microsoft Java 下载映射")
		}
		ext := ".tar.gz"
		if platform == "windows" {
			ext = ".zip"
		}
		return fmt.Sprintf("https://aka.ms/download-jdk/microsoft-jdk-%d-%s-%s%s", major, platform, cpu, ext), nil
	}
	endpoint := fmt.Sprintf("https://api.adoptium.net/v3/assets/latest/%d/hotspot?architecture=%s&image_type=jre&os=%s&vendor=eclipse", major, arch, osName)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("Java 目录请求失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Java 目录返回 HTTP %d", resp.StatusCode)
	}
	var assets []javaAsset
	if err = json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&assets); err != nil || len(assets) == 0 || assets[0].Binary.Package.Link == "" {
		return "", errors.New("Java 上游没有可用运行时")
	}
	return assets[0].Binary.Package.Link, nil
}
func systemJava() string {
	if p, err := exec.LookPath("java"); err == nil {
		return p
	}
	return ""
}
