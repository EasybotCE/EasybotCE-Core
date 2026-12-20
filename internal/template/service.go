package template

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"easybot/internal/rendering"
	"github.com/google/uuid"
)

type Installed struct {
	Manifest    Manifest      `json:"manifest"`
	Root        string        `json:"root"`
	InstalledAt time.Time     `json:"installedAt"`
	UpdatedAt   time.Time     `json:"updatedAt"`
	Draft       *DraftVersion `json:"draft,omitempty"`
	Versions    []Version     `json:"versions,omitempty"`
}

// DraftVersion is a staged template that is not yet live. Publishing it replaces
// the current manifest and archives the previously published version.
type DraftVersion struct {
	Manifest  Manifest  `json:"manifest"`
	Root      string    `json:"root"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Version is a previously published template kept for rollback. Content lives in
// its own directory so a rollback is a rename rather than a re-import.
type Version struct {
	ID         string    `json:"id"`
	Version    string    `json:"version"`
	Manifest   Manifest  `json:"manifest"`
	Root       string    `json:"root"`
	ArchivedAt time.Time `json:"archivedAt"`
}
type Binding struct {
	ServerID   string         `json:"serverId"`
	TemplateID string         `json:"templateId"`
	Enabled    bool           `json:"enabled"`
	Settings   map[string]any `json:"settings,omitempty"`
	UpdatedAt  time.Time      `json:"updatedAt"`
}
type Repository interface {
	Save(context.Context, Installed) error
	Get(context.Context, string) (Installed, error)
	List(context.Context) ([]Installed, error)
	Delete(context.Context, string) error
	SaveBinding(context.Context, Binding) error
	GetBinding(context.Context, string, string) (Binding, error)
	ListBindings(context.Context, string) ([]Binding, error)
	DeleteBinding(context.Context, string, string) error
}
type Service struct {
	root string
	repo Repository
	mu   sync.Mutex
}

func NewService(root string, repo Repository) *Service                   { return &Service{root: root, repo: repo} }
func (s *Service) List(ctx context.Context) ([]Installed, error)         { return s.repo.List(ctx) }
func (s *Service) Get(ctx context.Context, id string) (Installed, error) { return s.repo.Get(ctx, id) }
func (s *Service) InstallDirectory(ctx context.Context, source string) (Installed, error) {
	loaded, err := LoadDirectory(source)
	if err != nil {
		return Installed{}, err
	}
	return s.install(ctx, loaded)
}
func (s *Service) InstallZIP(ctx context.Context, r io.ReaderAt, size int64) (Installed, error) {
	loaded, err := LoadZIP(r, size)
	if err != nil {
		return Installed{}, err
	}
	return s.install(ctx, loaded)
}

// Render resolves an installed item, checks its server binding and no_server policy,
// then holds the service lock for the full render so installation cannot swap its files.
func (s *Service) Render(ctx context.Context, renderer rendering.Renderer, serverID, templateID, itemKey string, renderContext rendering.RenderContext) (rendering.RenderResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	installed, err := s.repo.Get(ctx, templateID)
	if err != nil {
		return rendering.RenderResult{}, err
	}
	var item *Item
	for i := range installed.Manifest.Items {
		if installed.Manifest.Items[i].Key == itemKey {
			item = &installed.Manifest.Items[i]
			break
		}
	}
	if item == nil {
		return rendering.RenderResult{}, fmt.Errorf("template item %q not found", itemKey)
	}
	if item.NoServer {
		// no_server opts out of binding requirements only; it never allows a
		// caller to spoof or mix server identities. Either both are absent or both match.
		if serverID == "" {
			if renderContext.ServerID != "" {
				return rendering.RenderResult{}, fmt.Errorf("render context server identity mismatch")
			}
		} else if renderContext.ServerID != serverID {
			return rendering.RenderResult{}, fmt.Errorf("render context server identity mismatch")
		}
	} else {
		if serverID == "" || renderContext.ServerID != serverID {
			return rendering.RenderResult{}, fmt.Errorf("render context server identity mismatch")
		}
		binding, e := s.repo.GetBinding(ctx, serverID, templateID)
		if e != nil {
			return rendering.RenderResult{}, fmt.Errorf("template is not enabled for server")
		}
		if !binding.Enabled {
			return rendering.RenderResult{}, fmt.Errorf("template is disabled for server")
		}
		if len(binding.Settings) > 0 {
			if renderContext.Values == nil {
				renderContext.Values = map[string]string{}
			}
			for k, v := range binding.Settings {
				if _, exists := renderContext.Values[k]; !exists {
					renderContext.Values[k] = fmt.Sprint(v)
				}
			}
		}
	}
	root, err := filepath.Abs(installed.Root)
	if err != nil {
		return rendering.RenderResult{}, err
	}
	expected, err := filepath.Abs(filepath.Join(s.root, templateID))
	if err != nil {
		return rendering.RenderResult{}, err
	}
	if root != expected {
		return rendering.RenderResult{}, fmt.Errorf("template root is outside asset directory")
	}
	return renderer.Render(ctx, rendering.RenderRequest{TemplateRoot: root, ItemPath: item.Path, Width: item.Width, Height: item.Height, AllowNoServer: item.NoServer, Context: renderContext, ServerID: serverID, TemplateID: templateID, ItemKey: itemKey})
}
func (s *Service) install(ctx context.Context, l Loaded) (Installed, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.root, 0700); err != nil {
		return Installed{}, err
	}
	dest := filepath.Join(s.root, l.Manifest.ID)
	tmp, err := os.MkdirTemp(s.root, ".install-")
	if err != nil {
		return Installed{}, err
	}
	defer os.RemoveAll(tmp)
	for n, b := range l.Files {
		if err := validateArchivePath(n); err != nil {
			return Installed{}, err
		}
		p := filepath.Join(tmp, filepath.FromSlash(n))
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			return Installed{}, err
		}
		if err := os.WriteFile(p, b, 0600); err != nil {
			return Installed{}, err
		}
	}
	data, err := json.MarshalIndent(l.Manifest, "", "  ")
	if err != nil {
		return Installed{}, err
	}
	if err = os.WriteFile(filepath.Join(tmp, "manifest.json"), data, 0600); err != nil {
		return Installed{}, err
	}
	old, _ := s.repo.Get(ctx, l.Manifest.ID)
	now := time.Now().UTC()
	created := old.InstalledAt
	if created.IsZero() {
		created = now
	}
	item := Installed{Manifest: l.Manifest, Root: dest, InstalledAt: created, UpdatedAt: now, Versions: old.Versions, Draft: old.Draft}

	// Republishing over an existing template archives the outgoing version so it
	// can be rolled back. The archive is a rename, not a copy.
	archiveRoot := ""
	hadCurrent := false
	if _, e := os.Stat(dest); e == nil {
		hadCurrent = true
		archiveRoot = filepath.Join(s.root, versionDirName(l.Manifest.ID, old.Manifest.Version))
		_ = os.RemoveAll(archiveRoot)
		if err = os.Rename(dest, archiveRoot); err != nil {
			return Installed{}, err
		}
	}
	if err = os.Rename(tmp, dest); err != nil {
		if hadCurrent {
			_ = os.Rename(archiveRoot, dest)
		}
		return Installed{}, err
	}
	if hadCurrent {
		versions := append(append([]Version(nil), old.Versions...), Version{ID: uuid.NewString(), Version: old.Manifest.Version, Manifest: old.Manifest, Root: archiveRoot, ArchivedAt: now})
		pruned, removed := pruneVersions(versions, maxTemplateVersions)
		item.Versions = pruned
		for _, root := range removed {
			_ = os.RemoveAll(root)
		}
	}
	if err = s.repo.Save(ctx, item); err != nil {
		_ = os.RemoveAll(dest)
		if hadCurrent {
			_ = os.Rename(archiveRoot, dest)
		}
		return Installed{}, err
	}
	return item, nil
}
func (s *Service) Delete(ctx context.Context, id string) error {
	if !idPattern.MatchString(id) {
		return fmt.Errorf("invalid template id")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	item, err := s.repo.Get(ctx, id)
	if err != nil {
		return err
	}
	dest := filepath.Join(s.root, id)
	trash := filepath.Join(s.root, ".delete-"+id+"-"+fmt.Sprint(time.Now().UnixNano()))
	if err := os.Rename(dest, trash); err != nil {
		return fmt.Errorf("stage template files for deletion: %w", err)
	}
	if err := s.repo.Delete(ctx, id); err != nil {
		_ = os.Rename(trash, dest)
		return err
	}
	// Remove auxiliary content (staged draft and archived versions) once the
	// registry entry is gone. A failure here must not resurrect the template.
	if item.Draft != nil && item.Draft.Root != "" {
		_ = os.RemoveAll(item.Draft.Root)
	}
	for _, version := range item.Versions {
		if version.Root != "" {
			_ = os.RemoveAll(version.Root)
		}
	}
	if err := os.RemoveAll(trash); err != nil {
		// Restore metadata and files if physical cleanup failed, keeping deletion atomic.
		_ = s.repo.Save(ctx, item)
		_ = os.Rename(trash, dest)
		return fmt.Errorf("remove template files: %w", err)
	}
	return nil
}
func (s *Service) Reload(ctx context.Context, id string) (Installed, error) {
	item, err := s.repo.Get(ctx, id)
	if err != nil {
		return Installed{}, err
	}
	return s.InstallDirectory(ctx, item.Root)
}
func (s *Service) SetBinding(ctx context.Context, b Binding) (Binding, error) {
	if b.ServerID == "" || !idPattern.MatchString(b.TemplateID) {
		return Binding{}, fmt.Errorf("invalid server or template id")
	}
	if _, err := s.repo.Get(ctx, b.TemplateID); err != nil {
		return Binding{}, err
	}
	b.UpdatedAt = time.Now().UTC()
	if err := s.repo.SaveBinding(ctx, b); err != nil {
		return Binding{}, err
	}
	return b, nil
}
func (s *Service) ListBindings(ctx context.Context, serverID string) ([]Binding, error) {
	return s.repo.ListBindings(ctx, serverID)
}
func (s *Service) RemoveBinding(ctx context.Context, serverID, id string) error {
	return s.repo.DeleteBinding(ctx, serverID, id)
}
func NewID() (string, error) {
	var b [8]byte
	if _, e := rand.Read(b[:]); e != nil {
		return "", e
	}
	return hex.EncodeToString(b[:]), nil
}
func Sorted(items []Installed) {
	sort.Slice(items, func(i, j int) bool { return items[i].Manifest.ID < items[j].Manifest.ID })
}
