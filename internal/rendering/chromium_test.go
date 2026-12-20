package rendering

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type fakeFileInfo struct{ dir bool }

func (f fakeFileInfo) Name() string       { return "browser" }
func (f fakeFileInfo) Size() int64        { return 1 }
func (f fakeFileInfo) Mode() os.FileMode  { return 0755 }
func (f fakeFileInfo) ModTime() time.Time { return time.Time{} }
func (f fakeFileInfo) IsDir() bool        { return f.dir }
func (f fakeFileInfo) Sys() any           { return nil }

func TestDetectChromiumWithPrioritizesEnvAndWindowsStandardPaths(t *testing.T) {
	edge := filepath.Join(`C:\Program Files (x86)`, `Microsoft\Edge\Application\msedge.exe`)
	chrome := filepath.Join(`C:\Program Files`, `Google\Chrome\Application\chrome.exe`)

	getenv := func(files map[string]string) func(string) string {
		return func(key string) string { return files[key] }
	}
	statFrom := func(existing map[string]bool) func(string) (os.FileInfo, error) {
		return func(path string) (os.FileInfo, error) {
			if existing[path] {
				return fakeFileInfo{}, nil
			}
			return nil, os.ErrNotExist
		}
	}
	noLookPath := func(string) (string, error) { return "", errors.New("not on PATH") }

	t.Run("prefers EASYBOT_CHROMIUM when valid file", func(t *testing.T) {
		custom := `D:\Tools\chromium.exe`
		got := detectChromiumWith(
			"windows",
			getenv(map[string]string{"EASYBOT_CHROMIUM": custom, "ProgramFiles": `C:\Program Files`}),
			noLookPath,
			statFrom(map[string]bool{custom: true, chrome: true}),
		)
		if got != custom {
			t.Fatalf("got %q, want %q", got, custom)
		}
	})

	t.Run("falls back to standard Windows Edge path when not on PATH", func(t *testing.T) {
		got := detectChromiumWith(
			"windows",
			getenv(map[string]string{"ProgramFiles(x86)": `C:\Program Files (x86)`}),
			noLookPath,
			statFrom(map[string]bool{edge: true}),
		)
		if got != edge {
			t.Fatalf("got %q, want %q", got, edge)
		}
	})

	t.Run("prefers Chrome over Edge when both standard paths exist", func(t *testing.T) {
		got := detectChromiumWith(
			"windows",
			getenv(map[string]string{
				"ProgramFiles":      `C:\Program Files`,
				"ProgramFiles(x86)": `C:\Program Files (x86)`,
			}),
			noLookPath,
			statFrom(map[string]bool{edge: true, chrome: true}),
		)
		if got != chrome {
			t.Fatalf("got %q, want %q", got, chrome)
		}
	})
}

func TestChromiumExecutableSelectionReportsSourceAndFallsBack(t *testing.T) {
	valid := filepath.Join(t.TempDir(), "browser.exe")
	managed := filepath.Join(t.TempDir(), "managed.exe")
	stat := func(path string) (os.FileInfo, error) {
		if path == valid || path == managed || path == "system-browser" {
			return fakeFileInfo{}, nil
		}
		return nil, os.ErrNotExist
	}
	system := func() string { return "system-browser" }
	if got, source := selectChromiumExecutable("  "+valid+"  ", managed, stat, system); got != valid || source != "configured" {
		t.Fatalf("configured executable = %q (%s), want %q (configured)", got, source, valid)
	}
	if got, source := selectChromiumExecutable("  C:\\missing\\browser.exe  ", managed, stat, system); got != "system-browser" || source != "system" {
		t.Fatalf("system fallback = %q (%s), want system-browser (system)", got, source)
	}
	if got, source := selectChromiumExecutable("   ", managed, stat, func() string { return "" }); got != managed || source != "managed" {
		t.Fatalf("managed fallback = %q (%s), want %q (managed)", got, source, managed)
	}
	if got, source := selectChromiumExecutable("   ", "", stat, func() string { return "" }); got != "" || source != "" {
		t.Fatalf("missing executable = %q (%s), want no selection", got, source)
	}
}

func TestProbeProfileUsesUniqueChildOfConfiguredProfile(t *testing.T) {
	base := filepath.Join(t.TempDir(), "configured-profile")
	first, err := newProbeProfile(base)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(first)
	second, err := newProbeProfile(base)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(second)
	if filepath.Dir(first) != base || filepath.Dir(second) != base || first == second {
		t.Fatalf("probe profiles must be unique children of configured profile: %q, %q", first, second)
	}
}
