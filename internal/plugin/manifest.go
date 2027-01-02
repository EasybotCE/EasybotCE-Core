package plugin

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

const ManifestFile = "manifest.json"
const APIVersion = 1

var (
	pluginIDPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	semverPattern   = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$`)
)

type Dependency struct {
	ID       string `json:"id"`
	Version  string `json:"version,omitempty"`
	Required bool   `json:"required,omitempty"`
}

type Manifest struct {
	SchemaVersion int             `json:"schemaVersion"`
	ID            string          `json:"id"`
	Name          string          `json:"name"`
	Version       string          `json:"version"`
	Author        string          `json:"author,omitempty"`
	Description   string          `json:"description,omitempty"`
	Entry         string          `json:"entry"`
	Dependencies  []Dependency    `json:"dependencies,omitempty"`
	Permissions   []string        `json:"permissions,omitempty"`
	APIVersion    int             `json:"apiVersion,omitempty"`
	ConfigSchema  json.RawMessage `json:"configSchema,omitempty"`
}

func (m *Manifest) Validate() error {
	if m.SchemaVersion != 1 {
		return fmt.Errorf("schemaVersion must be 1")
	}
	if !pluginIDPattern.MatchString(m.ID) {
		return fmt.Errorf("invalid plugin id %q", m.ID)
	}
	if strings.TrimSpace(m.Name) == "" {
		return fmt.Errorf("plugin name is required")
	}
	if !semverPattern.MatchString(m.Version) {
		return fmt.Errorf("invalid semantic version %q", m.Version)
	}
	if m.Entry == "" || strings.Contains(m.Entry, "\\") || strings.HasPrefix(m.Entry, "/") || strings.Contains(m.Entry, "..") {
		return fmt.Errorf("invalid entry path")
	}
	if m.APIVersion == 0 {
		m.APIVersion = APIVersion
	}
	if m.APIVersion != APIVersion {
		return fmt.Errorf("unsupported apiVersion %d", m.APIVersion)
	}
	seen := map[string]bool{m.ID: true}
	for _, d := range m.Dependencies {
		if !pluginIDPattern.MatchString(d.ID) {
			return fmt.Errorf("invalid dependency id %q", d.ID)
		}
		if seen[d.ID] {
			return fmt.Errorf("duplicate or cyclic self dependency %q", d.ID)
		}
		if d.Version != "" {
			if _, err := parseVersionConstraint(d.Version); err != nil {
				return fmt.Errorf("invalid dependency version constraint %q", d.Version)
			}
		}
		seen[d.ID] = true
	}
	granted := map[string]bool{}
	for _, permission := range m.Permissions {
		if !SupportedPermission(permission) {
			return fmt.Errorf("unsupported permission %q", permission)
		}
		if granted[permission] {
			return fmt.Errorf("duplicate permission %q", permission)
		}
		granted[permission] = true
	}
	if len(m.ConfigSchema) > 0 {
		if len(m.ConfigSchema) > 64<<10 || !json.Valid(m.ConfigSchema) {
			return fmt.Errorf("configSchema must be valid JSON within 64 KiB")
		}
	}
	return nil
}

// SupportedPermissions lists the host APIs Core actually implements. A manifest
// declaration never grants access by itself; each server binding must grant it.
var SupportedPermissions = []string{"config", "events", "http", "log", "logs", "storage", "ui", "command", "player", "binding", "query", "route", "server", "adapter"}

func SupportedPermission(permission string) bool {
	for _, supported := range SupportedPermissions {
		if permission == supported {
			return true
		}
	}
	return false
}

type versionConstraint struct {
	op    string
	major int
	minor int
	patch int
}

func parseVersion(raw string) ([3]int, bool) {
	var out [3]int
	core := raw
	if index := strings.IndexAny(core, "-+"); index >= 0 {
		core = core[:index]
	}
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return out, false
	}
	for index, part := range parts {
		if part == "" || len(part) > 9 || (len(part) > 1 && part[0] == '0') {
			return out, false
		}
		value := 0
		for _, char := range part {
			if char < '0' || char > '9' {
				return out, false
			}
			value = value*10 + int(char-'0')
		}
		out[index] = value
	}
	return out, true
}

func compareVersionValues(a, b [3]int) int {
	for index := 0; index < 3; index++ {
		if a[index] != b[index] {
			if a[index] < b[index] {
				return -1
			}
			return 1
		}
	}
	return 0
}

func compareVersions(left, right string) int {
	a, ok := parseVersion(left)
	if !ok {
		return 0
	}
	b, ok := parseVersion(right)
	if !ok {
		return 0
	}
	return compareVersionValues(a, b)
}

func parseVersionConstraint(raw string) (versionConstraint, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "*" {
		return versionConstraint{op: "any"}, nil
	}
	constraint := versionConstraint{op: "="}
	for _, prefix := range []string{">=", "<=", ">", "<", "=", "^", "~"} {
		if strings.HasPrefix(raw, prefix) {
			constraint.op = prefix
			raw = strings.TrimSpace(raw[len(prefix):])
			break
		}
	}
	value, ok := parseVersion(raw)
	if !ok {
		return versionConstraint{}, fmt.Errorf("invalid version %q", raw)
	}
	constraint.major, constraint.minor, constraint.patch = value[0], value[1], value[2]
	return constraint, nil
}

// versionMatches implements the dependency constraint subset Core documents:
// exact, comparison operators, caret and tilde ranges.
func versionMatches(version, constraint string) bool {
	parsed, err := parseVersionConstraint(constraint)
	if err != nil {
		return false
	}
	target, ok := parseVersion(version)
	if !ok {
		return false
	}
	value := [3]int{parsed.major, parsed.minor, parsed.patch}
	switch parsed.op {
	case "any":
		return true
	case "=":
		return compareVersionValues(target, value) == 0
	case ">":
		return compareVersionValues(target, value) > 0
	case ">=":
		return compareVersionValues(target, value) >= 0
	case "<":
		return compareVersionValues(target, value) < 0
	case "<=":
		return compareVersionValues(target, value) <= 0
	case "^":
		if compareVersionValues(target, value) < 0 {
			return false
		}
		if value[0] > 0 {
			return target[0] == value[0]
		}
		if value[1] > 0 {
			return target[0] == value[0] && target[1] == value[1]
		}
		return target[0] == value[0] && target[1] == value[1] && target[2] == value[2]
	case "~":
		return target[0] == value[0] && target[1] == value[1] && compareVersionValues(target, value) >= 0
	}
	return false
}
