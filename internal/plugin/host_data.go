package plugin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"unicode/utf8"
)

// mergeConfigSchemaDefaults applies object property defaults from a plugin's
// manifest before the server binding overrides them. It intentionally handles
// the object/property subset exposed by the configuration editor.
func mergeConfigSchemaDefaults(schema, configured json.RawMessage) json.RawMessage {
	var document struct {
		Properties map[string]struct {
			Default json.RawMessage `json:"default"`
		} `json:"properties"`
	}
	values := map[string]json.RawMessage{}
	if len(configured) > 0 && (json.Unmarshal(configured, &values) != nil || values == nil) {
		return configured
	}
	if json.Unmarshal(schema, &document) != nil {
		return configured
	}
	for key, property := range document.Properties {
		if _, exists := values[key]; !exists && len(property.Default) > 0 && json.Valid(property.Default) {
			values[key] = property.Default
		}
	}
	encoded, err := json.Marshal(values)
	if err != nil {
		return configured
	}
	return encoded
}

// JSONData is a bounded, atomic plugin/server namespace. It lives separately
// from the installation registry so manager writes cannot replace plugin data.
type JSONData struct {
	path     string
	limit    int
	mu       sync.Mutex
	defaults map[string]json.RawMessage
}

func NewHostData(root, pluginID, serverID string, config json.RawMessage) (ConfigAPI, StorageAPI, error) {
	if pluginID == "" || serverID == "" {
		return nil, nil, errors.New("plugin data requires plugin and server identities")
	}
	var defaults map[string]json.RawMessage
	if len(config) > 0 && string(config) != "null" {
		if err := json.Unmarshal(config, &defaults); err != nil {
			return nil, nil, errors.New("plugin config must be an object")
		}
	}
	identity, _ := json.Marshal([]string{pluginID, serverID})
	hash := sha256.Sum256(identity)
	dir := filepath.Join(root, hex.EncodeToString(hash[:]))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, nil, err
	}
	return &JSONData{path: filepath.Join(dir, "config.json"), limit: 256 << 10, defaults: defaults}, &JSONData{path: filepath.Join(dir, "storage.json"), limit: 1 << 20}, nil
}

func validateDataKey(key string) error {
	if key == "" || len(key) > 128 || !utf8.ValidString(key) {
		return errors.New("plugin key must contain 1–128 UTF-8 bytes")
	}
	return nil
}

func (d *JSONData) read(ctx context.Context) (map[string]json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	file, err := os.Open(d.path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]json.RawMessage{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := ioReadLimited(file, int64(d.limit))
	if err != nil {
		return nil, err
	}
	var values map[string]json.RawMessage
	if err = json.Unmarshal(data, &values); err != nil {
		return nil, err
	}
	if values == nil {
		values = map[string]json.RawMessage{}
	}
	return values, nil
}

func (d *JSONData) Get(ctx context.Context, key string) (json.RawMessage, error) {
	if err := validateDataKey(key); err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	values, err := d.read(ctx)
	if err != nil {
		return nil, err
	}
	value, exists := values[key]
	if !exists {
		value, exists = d.defaults[key]
	}
	if !exists {
		return nil, os.ErrNotExist
	}
	return append(json.RawMessage(nil), value...), nil
}

func (d *JSONData) Set(ctx context.Context, key string, value json.RawMessage) error {
	if err := validateDataKey(key); err != nil {
		return err
	}
	if len(value) > 64<<10 || !json.Valid(value) {
		return errors.New("plugin value must be JSON within 64 KiB")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	values, err := d.read(ctx)
	if err != nil {
		return err
	}
	values[key] = append(json.RawMessage(nil), value...)
	if len(values) > 256 {
		return errors.New("plugin key count exceeds 256")
	}
	return d.save(ctx, values)
}

func (d *JSONData) Delete(ctx context.Context, key string) error {
	if err := validateDataKey(key); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	values, err := d.read(ctx)
	if err != nil {
		return err
	}
	delete(values, key)
	return d.save(ctx, values)
}

func (d *JSONData) save(ctx context.Context, values map[string]json.RawMessage) error {
	data, err := json.Marshal(values)
	if err != nil {
		return err
	}
	if len(data) > d.limit {
		return errors.New("plugin data quota exceeded")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(d.path), ".data-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err = tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return os.Rename(name, d.path)
}
