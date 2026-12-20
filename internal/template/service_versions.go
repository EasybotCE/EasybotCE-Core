package template

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
)

// maxTemplateVersions bounds archived versions per template so rollback history
// cannot grow without limit.
const maxTemplateVersions = 5

func draftDirName(root, id string) string { return filepath.Join(root, id+".draft") }

func versionDirName(id, version string) string {
	return fmt.Sprintf("%s.v%s-%d", id, version, time.Now().UnixNano())
}

// pruneVersions keeps the newest max versions and returns the removed roots so
// the caller can delete their directories.
func pruneVersions(versions []Version, max int) ([]Version, []string) {
	if max <= 0 {
		max = maxTemplateVersions
	}
	if len(versions) <= max {
		return versions, nil
	}
	removed := make([]string, 0, len(versions)-max)
	for _, version := range versions[:len(versions)-max] {
		if version.Root != "" {
			removed = append(removed, version.Root)
		}
	}
	return append([]Version(nil), versions[len(versions)-max:]...), removed
}

// stageLoaded writes loaded files plus a normalized manifest into a fresh
// directory under root. The caller renames or removes it.
func stageLoaded(root string, l Loaded) (string, error) {
	tmp, err := os.MkdirTemp(root, ".stage-")
	if err != nil {
		return "", err
	}
	fail := func(err error) (string, error) {
		_ = os.RemoveAll(tmp)
		return "", err
	}
	for name, data := range l.Files {
		if err := validateArchivePath(name); err != nil {
			return fail(err)
		}
		target := filepath.Join(tmp, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return fail(err)
		}
		if err := os.WriteFile(target, data, 0600); err != nil {
			return fail(err)
		}
	}
	manifest, err := json.MarshalIndent(l.Manifest, "", "  ")
	if err != nil {
		return fail(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "manifest.json"), manifest, 0600); err != nil {
		return fail(err)
	}
	return tmp, nil
}

// SaveDraft stages a new template revision without making it live. The draft is
// bound to an existing template so a publish always has a prior version.
func (s *Service) SaveDraft(ctx context.Context, l Loaded) (Installed, error) {
	if !idPattern.MatchString(l.Manifest.ID) {
		return Installed{}, fmt.Errorf("invalid template id")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.root, 0700); err != nil {
		return Installed{}, err
	}
	current, err := s.repo.Get(ctx, l.Manifest.ID)
	if err != nil {
		return Installed{}, err
	}
	staged, err := stageLoaded(s.root, l)
	if err != nil {
		return Installed{}, err
	}
	draftRoot := draftDirName(s.root, l.Manifest.ID)
	if err := os.RemoveAll(draftRoot); err != nil {
		_ = os.RemoveAll(staged)
		return Installed{}, err
	}
	if err := os.Rename(staged, draftRoot); err != nil {
		_ = os.RemoveAll(staged)
		return Installed{}, err
	}
	previous := current.Draft
	current.Draft = &DraftVersion{Manifest: l.Manifest, Root: draftRoot, UpdatedAt: time.Now().UTC()}
	current.UpdatedAt = time.Now().UTC()
	if err := s.repo.Save(ctx, current); err != nil {
		current.Draft = previous
		_ = os.RemoveAll(draftRoot)
		return Installed{}, err
	}
	return current, nil
}

// PublishDraft promotes the staged draft to the live template and archives the
// version it replaces.
func (s *Service) PublishDraft(ctx context.Context, id string) (Installed, error) {
	if !idPattern.MatchString(id) {
		return Installed{}, fmt.Errorf("invalid template id")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.repo.Get(ctx, id)
	if err != nil {
		return Installed{}, err
	}
	if current.Draft == nil {
		return Installed{}, fmt.Errorf("template has no draft to publish")
	}
	dest := filepath.Join(s.root, id)
	now := time.Now().UTC()
	item := current
	item.Manifest = current.Draft.Manifest
	item.Root = dest
	item.UpdatedAt = now
	item.Draft = nil
	archiveRoot := ""
	hadCurrent := false
	if _, statErr := os.Stat(dest); statErr == nil {
		hadCurrent = true
		archiveRoot = filepath.Join(s.root, versionDirName(id, current.Manifest.Version))
		_ = os.RemoveAll(archiveRoot)
		if err := os.Rename(dest, archiveRoot); err != nil {
			return Installed{}, err
		}
	}
	if err := os.Rename(current.Draft.Root, dest); err != nil {
		if hadCurrent {
			_ = os.Rename(archiveRoot, dest)
		}
		return Installed{}, err
	}
	if hadCurrent {
		versions := append(append([]Version(nil), current.Versions...), Version{ID: uuid.NewString(), Version: current.Manifest.Version, Manifest: current.Manifest, Root: archiveRoot, ArchivedAt: now})
		pruned, removed := pruneVersions(versions, maxTemplateVersions)
		item.Versions = pruned
		for _, root := range removed {
			_ = os.RemoveAll(root)
		}
	}
	if err := s.repo.Save(ctx, item); err != nil {
		_ = os.RemoveAll(dest)
		if hadCurrent {
			_ = os.Rename(archiveRoot, dest)
		}
		return Installed{}, err
	}
	return item, nil
}

// DiscardDraft removes a staged draft and leaves the live template untouched.
func (s *Service) DiscardDraft(ctx context.Context, id string) error {
	if !idPattern.MatchString(id) {
		return fmt.Errorf("invalid template id")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.repo.Get(ctx, id)
	if err != nil {
		return err
	}
	if current.Draft == nil {
		return nil
	}
	_ = os.RemoveAll(current.Draft.Root)
	current.Draft = nil
	current.UpdatedAt = time.Now().UTC()
	return s.repo.Save(ctx, current)
}

// Rollback promotes a previously archived version back to live, archiving the
// current version so the rollback itself is reversible.
func (s *Service) Rollback(ctx context.Context, id, version string) (Installed, error) {
	if !idPattern.MatchString(id) {
		return Installed{}, fmt.Errorf("invalid template id")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.repo.Get(ctx, id)
	if err != nil {
		return Installed{}, err
	}
	var target *Version
	remaining := make([]Version, 0, len(current.Versions))
	for _, item := range current.Versions {
		if item.ID == version {
			picked := item
			target = &picked
			continue
		}
		remaining = append(remaining, item)
	}
	if target == nil {
		return Installed{}, fmt.Errorf("revision %q is not available", version)
	}
	dest := filepath.Join(s.root, id)
	now := time.Now().UTC()
	item := current
	item.Manifest = target.Manifest
	item.Root = dest
	item.UpdatedAt = now
	archiveRoot := ""
	hadCurrent := false
	if _, statErr := os.Stat(dest); statErr == nil {
		hadCurrent = true
		archiveRoot = filepath.Join(s.root, versionDirName(id, current.Manifest.Version))
		_ = os.RemoveAll(archiveRoot)
		if err := os.Rename(dest, archiveRoot); err != nil {
			return Installed{}, err
		}
	}
	if err := os.Rename(target.Root, dest); err != nil {
		if hadCurrent {
			_ = os.Rename(archiveRoot, dest)
		}
		return Installed{}, err
	}
	if hadCurrent {
		remaining = append(remaining, Version{ID: uuid.NewString(), Version: current.Manifest.Version, Manifest: current.Manifest, Root: archiveRoot, ArchivedAt: now})
	}
	pruned, removed := pruneVersions(remaining, maxTemplateVersions)
	item.Versions = pruned
	for _, root := range removed {
		_ = os.RemoveAll(root)
	}
	if err := s.repo.Save(ctx, item); err != nil {
		_ = os.RemoveAll(dest)
		if hadCurrent {
			_ = os.Rename(archiveRoot, dest)
		}
		return Installed{}, err
	}
	return item, nil
}

// SaveDraftZIP stages a draft from a ZIP upload. The loader validates the archive
// and the embedded resources before the draft is written.
func (s *Service) SaveDraftZIP(ctx context.Context, reader io.ReaderAt, size int64) (Installed, error) {
	loaded, err := LoadZIP(reader, size)
	if err != nil {
		return Installed{}, err
	}
	return s.SaveDraft(ctx, loaded)
}

// SaveDesign stages a visually authored design as a draft template. The design
// is compiled through the same loader and validation path as an imported
// archive, so a saved design cannot bypass resource or path checks.
func (s *Service) SaveDesign(ctx context.Context, design Design) (Installed, error) {
	loaded, err := CompileDesign(design)
	if err != nil {
		return Installed{}, err
	}
	return s.SaveDraft(ctx, loaded)
}

// ListVersions returns the archived versions available for rollback.
func (s *Service) ListVersions(ctx context.Context, id string) ([]Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, err := s.repo.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	changed := false
	for i := range item.Versions {
		if item.Versions[i].ID == "" {
			item.Versions[i].ID = uuid.NewString()
			changed = true
		}
	}
	if changed {
		if err := s.repo.Save(ctx, item); err != nil {
			return nil, err
		}
	}
	if item.Versions == nil {
		return []Version{}, nil
	}
	return item.Versions, nil
}
