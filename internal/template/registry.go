package template

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

type registryData struct {
	Templates map[string]Installed `json:"templates"`
	Bindings  map[string]Binding   `json:"bindings"`
}

// FileRepository is a small durable registry for global assets and server bindings.
// It is intentionally independent from the application store so bootstrap/API layers can adapt it.
type FileRepository struct {
	path string
	mu   sync.Mutex
}

func NewFileRepository(path string) (*FileRepository, error) {
	r := &FileRepository{path: path}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if err := r.write(registryData{Templates: map[string]Installed{}, Bindings: map[string]Binding{}}); err != nil {
			return nil, err
		}
	}
	return r, nil
}
func (r *FileRepository) read() (registryData, error) {
	b, err := os.ReadFile(r.path)
	if err != nil {
		return registryData{}, err
	}
	var d registryData
	if err = json.Unmarshal(b, &d); err != nil {
		return registryData{}, fmt.Errorf("template registry: %w", err)
	}
	if d.Templates == nil {
		d.Templates = map[string]Installed{}
	}
	if d.Bindings == nil {
		d.Bindings = map[string]Binding{}
	}
	return d, nil
}
func (r *FileRepository) write(d registryData) error {
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	tmp := r.path + ".tmp"
	if err = os.WriteFile(tmp, append(b, '\n'), 0600); err != nil {
		return err
	}
	if err = os.Rename(tmp, r.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
func (r *FileRepository) mutate(fn func(*registryData) error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, err := r.read()
	if err != nil {
		return err
	}
	if err = fn(&d); err != nil {
		return err
	}
	return r.write(d)
}
func (r *FileRepository) Save(_ context.Context, v Installed) error {
	return r.mutate(func(d *registryData) error { d.Templates[v.Manifest.ID] = v; return nil })
}
func (r *FileRepository) Get(_ context.Context, id string) (Installed, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, e := r.read()
	if e != nil {
		return Installed{}, e
	}
	v, ok := d.Templates[id]
	if !ok {
		return Installed{}, os.ErrNotExist
	}
	return v, nil
}
func (r *FileRepository) List(_ context.Context) ([]Installed, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, e := r.read()
	if e != nil {
		return nil, e
	}
	out := make([]Installed, 0, len(d.Templates))
	for _, v := range d.Templates {
		out = append(out, v)
	}
	Sorted(out)
	return out, nil
}
func (r *FileRepository) Delete(_ context.Context, id string) error {
	return r.mutate(func(d *registryData) error {
		if _, ok := d.Templates[id]; !ok {
			return os.ErrNotExist
		}
		delete(d.Templates, id)
		for key, b := range d.Bindings {
			if b.TemplateID == id {
				delete(d.Bindings, key)
			}
		}
		return nil
	})
}
func bindingKey(server, id string) string { return server + "\x00" + id }
func (r *FileRepository) SaveBinding(_ context.Context, b Binding) error {
	return r.mutate(func(d *registryData) error { d.Bindings[bindingKey(b.ServerID, b.TemplateID)] = b; return nil })
}
func (r *FileRepository) GetBinding(_ context.Context, server, id string) (Binding, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, e := r.read()
	if e != nil {
		return Binding{}, e
	}
	v, ok := d.Bindings[bindingKey(server, id)]
	if !ok {
		return Binding{}, os.ErrNotExist
	}
	return v, nil
}
func (r *FileRepository) ListBindings(_ context.Context, server string) ([]Binding, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, e := r.read()
	if e != nil {
		return nil, e
	}
	out := []Binding{}
	for _, b := range d.Bindings {
		if b.ServerID == server {
			out = append(out, b)
		}
	}
	return out, nil
}
func (r *FileRepository) DeleteBinding(_ context.Context, server, id string) error {
	return r.mutate(func(d *registryData) error { delete(d.Bindings, bindingKey(server, id)); return nil })
}
