package template

import (
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
)

const SchemaVersion = 1

var idPattern = regexp.MustCompile(`^[a-z0-9_-]+$`)
var versionPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$`)

type Manifest struct {
	SchemaVersion int    `json:"schemaVersion"`
	ID            string `json:"id"`
	Name          string `json:"name"`
	Version       string `json:"version"`
	Author        string `json:"author,omitempty"`
	Description   string `json:"description,omitempty"`
	Items         []Item `json:"items"`
}
type Item struct {
	Key      string         `json:"key"`
	Name     string         `json:"name"`
	Path     string         `json:"path"`
	Width    int            `json:"width,omitempty"`
	Height   int            `json:"height,omitempty"`
	NoServer bool           `json:"no_server,omitempty"`
	Settings map[string]any `json:"settings,omitempty"`
}

func DecodeManifest(r io.Reader) (Manifest, error) {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	var m Manifest
	if err := dec.Decode(&m); err != nil {
		return m, fmt.Errorf("manifest.json: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return m, fmt.Errorf("manifest.json: trailing data")
	}
	return m, m.Validate()
}
func (m Manifest) Validate() error {
	if m.SchemaVersion != SchemaVersion {
		return fmt.Errorf("schemaVersion must be %d", SchemaVersion)
	}
	if !idPattern.MatchString(m.ID) {
		return fmt.Errorf("invalid template id %q", m.ID)
	}
	if strings.TrimSpace(m.Name) == "" {
		return fmt.Errorf("name is required")
	}
	if !versionPattern.MatchString(m.Version) {
		return fmt.Errorf("invalid semver version %q", m.Version)
	}
	if len(m.Items) == 0 {
		return fmt.Errorf("at least one item is required")
	}
	seen := map[string]bool{}
	for _, it := range m.Items {
		if !idPattern.MatchString(it.Key) {
			return fmt.Errorf("invalid item key %q", it.Key)
		}
		if seen[it.Key] {
			return fmt.Errorf("duplicate item key %q", it.Key)
		}
		seen[it.Key] = true
		if strings.TrimSpace(it.Name) == "" {
			return fmt.Errorf("item %q name is required", it.Key)
		}
		if err := validateRelativePath(it.Path); err != nil {
			return fmt.Errorf("item %q path: %w", it.Key, err)
		}
		if it.Width < 0 || it.Height < 0 || it.Width > 8192 || it.Height > 8192 {
			return fmt.Errorf("item %q dimensions out of range", it.Key)
		}
	}
	return nil
}
