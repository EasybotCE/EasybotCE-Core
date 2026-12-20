package config

import (
	"bytes"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	_ "modernc.org/sqlite"
)

type fileConfig struct {
	Server struct {
		Address      string `json:"address"`
		AllowedHosts string `json:"allowedHosts"`
		TLS          struct {
			Certificate string `json:"certificate"`
			PrivateKey  string `json:"privateKey"`
		} `json:"tls"`
	} `json:"server"`
	Bridge struct {
		Address        string `json:"address"`
		MaxConnections int    `json:"maxConnections,omitempty"`
		TLS            struct {
			Certificate string `json:"certificate"`
			PrivateKey  string `json:"privateKey"`
		} `json:"tls"`
	} `json:"bridge"`
	Database struct {
		URL        string `json:"url"`
		SQLitePath string `json:"sqlitePath"`
		Confirmed  bool   `json:"confirmed,omitempty"`
		Create     bool   `json:"create,omitempty"`
	} `json:"database"`
	Auth struct {
		Password string `json:"password"`
	} `json:"auth"`
	Logging struct {
		Level string `json:"level"`
	} `json:"logging"`
}

type Settings struct {
	Path, Address, Certificate, PrivateKey, Database, SQLitePath, AllowedHosts string
	BridgeMaxConnections                                                       int
	BridgeAddress, Password                                                    string
	BridgeCertificate, BridgePrivateKey                                        string
	LogLevel                                                                   slog.Level
	// Create reports that the configured SQLite file is missing and
	// database.create=true allows Core to initialize it on this launch.
	Create bool
}

func defaults() fileConfig {
	var value fileConfig
	value.Server.Address = "0.0.0.0:5001"
	value.Server.AllowedHosts = "*"
	value.Bridge.Address = "0.0.0.0:26991"
	value.Database.SQLitePath = "appdata/easybot.db"
	value.Logging.Level = "debug"
	return value
}

// BaseDirectory always refers to the executable, never to the shell's working
// directory. IDE/go run builds therefore use their temporary binary directory;
// developers can opt into a persistent location with EASYBOT_CONFIG.
func BaseDirectory() (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Dir(executable), nil
}

func Load() (Settings, bool, error) {
	dir, err := BaseDirectory()
	if err != nil {
		return Settings{}, false, err
	}
	return LoadFile(configPath(dir, os.Getenv("EASYBOT_CONFIG")))
}

func configPath(executableDirectory, configured string) string {
	if configured == "" {
		return filepath.Join(executableDirectory, "config.json")
	}
	if filepath.IsAbs(configured) {
		return configured
	}
	return filepath.Join(executableDirectory, configured)
}

// LoadFile loads the Go-native config.json format. On first launch it creates
// the file and stores a randomly generated 12-digit administrator password.
func LoadFile(path string) (Settings, bool, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return Settings{}, false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return Settings{}, false, err
	}
	created := false
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		data = []byte("{}")
		created = true
	} else if err != nil {
		return Settings{}, false, err
	}
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		return Settings{}, created, fmt.Errorf("config.json 格式错误: %w", err)
	}
	for _, legacy := range []string{"Kestrel", "Serilog", "ServerOptions", "AllowedHosts"} {
		if _, exists := keys[legacy]; exists {
			return Settings{}, created, fmt.Errorf("检测到旧版 .NET 配置字段 %q；请迁移到 config.json 的 server/bridge/database/auth/logging 结构", legacy)
		}
	}
	value := defaults()
	if err := json.Unmarshal(data, &value); err != nil {
		return Settings{}, created, fmt.Errorf("config.json 格式错误: %w", err)
	}
	base := filepath.Dir(path)
	resolve := func(name string) string {
		if name == "" || filepath.IsAbs(name) {
			return name
		}
		return filepath.Join(base, name)
	}
	fileSQLite := value.Database.URL == "" && os.Getenv("EASYBOT_DATABASE") == "" && os.Getenv("EASYBOT_SQLITE_PATH") == ""
	clearedCreate := false
	if fileSQLite && (value.Database.Confirmed || value.Database.Create) {
		target := resolve(value.Database.SQLitePath)
		if strings.TrimSpace(value.Database.SQLitePath) == "" {
			return Settings{}, false, fmt.Errorf("%s: database.sqlitePath 不能为空", path)
		}
		creating := value.Database.Create
		// Validate the target with the switch as configured. Clearing `create`
		// first would skip the header check for an existing file and let a typo
		// point Core at an unrelated file.
		if err := checkSQLiteTarget(target, creating); err != nil {
			candidates, _ := defaultSQLiteCandidates(base)
			hint := ""
			if os.IsNotExist(err) {
				hint = "。如确需新建空库，请先备份数据并设置 database.create=true"
			}
			return Settings{}, false, fmt.Errorf("%s: SQLite 数据库 %q 不可用: %w。默认位置候选库: %q，请核对 database.sqlitePath%s", path, target, err, candidates, hint)
		}
		if creating {
			if info, statErr := os.Stat(target); statErr == nil && info.Mode().IsRegular() {
				// Creation has already happened, so the switch has done its job.
				// Keep the confirmed flag: without it, removing `create` would also
				// remove the "confirmed database must exist" guard and a later loss
				// could silently create an empty database.
				value.Database.Create = false
				value.Database.Confirmed = true
				clearedCreate = true
			}
		}
	}
	// A packaged config can already have a user-supplied password. Never
	// infer database selection from authentication state.
	selected := false
	if fileSQLite && value.Database == defaults().Database {
		legacy, detectErr := detectLegacySQLitePath(base)
		if detectErr != nil {
			return Settings{}, false, fmt.Errorf("%s: %w", path, detectErr)
		}
		if legacy != "" {
			current := filepath.Join(base, value.Database.SQLitePath)
			if legacy != current {
				if _, statErr := os.Stat(current); !os.IsNotExist(statErr) {
					return Settings{}, false, fmt.Errorf("%s: 检测到多个数据库，请备份后选择 %q 或 %q，设置 database.sqlitePath 和 database.confirmed=true", path, current, legacy)
				}
				value.Database.SQLitePath = legacy
			}
			selected = true
		}
	}
	generatedPassword := false
	if strings.TrimSpace(value.Auth.Password) == "" {
		value.Auth.Password, err = newDefaultPassword()
		if err != nil {
			return Settings{}, created, err
		}
		generatedPassword = true
	}
	if selected || generatedPassword || clearedCreate {
		// Generating a password precedes database creation on a fresh install.
		if selected {
			value.Database.Confirmed = true
		}
		encoded, marshalErr := marshalConfig(data, value)
		if marshalErr != nil {
			return Settings{}, created, marshalErr
		}
		if err := writeConfig(path, append(encoded, '\n')); err != nil {
			// Clearing `create` is only a convenience. A read-only config
			// directory must not turn an otherwise valid database into a startup
			// failure; the switch is retried on the next writable start.
			if selected || generatedPassword {
				return Settings{}, created, err
			}
			// Surface the unsaved switch: until it is written back, a later
			// missing database may still be recreated.
			slog.Default().Warn("无法写回 database.create，请手动移除该字段", "path", path, "error", err)
		}
	}
	address, err := normalizeAddress(value.Server.Address, "管理服务")
	if err != nil {
		return Settings{}, created || generatedPassword, err
	}
	if value.Bridge.MaxConnections < 0 {
		return Settings{}, false, fmt.Errorf("bridge.maxConnections 不能为负数")
	}
	bridgeAddress, err := normalizeAddress(value.Bridge.Address, "Bridge")
	if err != nil {
		return Settings{}, created || generatedPassword, err
	}
	certificate, privateKey := resolve(value.Server.TLS.Certificate), resolve(value.Server.TLS.PrivateKey)
	if err := ValidateListener(address, certificate, privateKey); err != nil {
		return Settings{}, created || generatedPassword, err
	}
	bridgeCertificate, bridgePrivateKey := resolve(value.Bridge.TLS.Certificate), resolve(value.Bridge.TLS.PrivateKey)
	if err := ValidateListener(bridgeAddress, bridgeCertificate, bridgePrivateKey); err != nil {
		return Settings{}, created || generatedPassword, fmt.Errorf("Bridge TLS: %w", err)
	}
	level, err := parseLogLevel(value.Logging.Level)
	if err != nil {
		return Settings{}, created || generatedPassword, err
	}
	database, sqlitePath := value.Database.URL, resolve(value.Database.SQLitePath)
	for name, target := range map[string]*string{
		"EASYBOT_ADDR": &address, "EASYBOT_DATABASE": &database,
		"EASYBOT_SQLITE_PATH": &sqlitePath, "EASYBOT_TLS_CERT": &certificate,
		"EASYBOT_TLS_KEY": &privateKey, "EASYBOT_ALLOWED_HOSTS": &value.Server.AllowedHosts,
	} {
		if env, ok := os.LookupEnv(name); ok {
			if env == "" && (name == "EASYBOT_DATABASE" || name == "EASYBOT_SQLITE_PATH") {
				continue
			}
			*target = env
		}
	}
	sqlitePath, certificate, privateKey = resolve(sqlitePath), resolve(certificate), resolve(privateKey)
	if err := ValidateListener(address, certificate, privateKey); err != nil {
		return Settings{}, created || generatedPassword, err
	}
	return Settings{
		Path: path, Address: address, BridgeAddress: bridgeAddress, BridgeMaxConnections: value.Bridge.MaxConnections,
		Certificate: certificate, PrivateKey: privateKey,
		BridgeCertificate: bridgeCertificate, BridgePrivateKey: bridgePrivateKey,
		Database: database, SQLitePath: sqlitePath, AllowedHosts: value.Server.AllowedHosts,
		Password: value.Auth.Password, LogLevel: level, Create: fileSQLite && value.Database.Create,
	}, created || generatedPassword, nil
}

func checkSQLiteFile(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("需要普通文件")
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	return file.Close()
}

// checkSQLiteTarget validates a SQLite target before the store opens it. When
// create is allowed the missing file is acceptable if its parent directory can
// be written, and an existing non-empty file must already be a SQLite database
// so a typo cannot silently reuse an unrelated file.
func checkSQLiteTarget(path string, create bool) error {
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		if !create {
			return err
		}
		return writableDirectory(filepath.Dir(path))
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("需要普通文件")
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	if !create || info.Size() == 0 {
		return nil
	}
	header := make([]byte, 16)
	if _, err := io.ReadFull(file, header); err != nil {
		return fmt.Errorf("读取 SQLite 文件头失败: %w", err)
	}
	if string(header) != "SQLite format 3\x00" {
		return fmt.Errorf("已存在的文件不是 SQLite 数据库")
	}
	return nil
}

// writableDirectory checks the nearest existing ancestor so a missing parent
// directory is accepted only when Core can create it later.
func writableDirectory(path string) error {
	dir := path
	for {
		if info, err := os.Stat(dir); err == nil {
			if !info.IsDir() {
				return fmt.Errorf("%q 不是目录", dir)
			}
			probe, err := os.CreateTemp(dir, ".easybot-write-check-*")
			if err != nil {
				return fmt.Errorf("目录 %q 不可写: %w", dir, err)
			}
			name := probe.Name()
			_ = probe.Close()
			_ = os.Remove(name)
			return nil
		} else if !os.IsNotExist(err) {
			return err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return fmt.Errorf("无法定位可写目录: %q", path)
		}
		dir = parent
	}
}

func defaultSQLiteCandidates(base string) ([]string, error) {
	var candidates []string
	for _, name := range []string{"easybot.db", "EasybotCE.db"} {
		path := filepath.Join(base, "appdata", name)
		if _, err := os.Stat(path); err == nil {
			candidates = append(candidates, path)
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}
	return candidates, nil
}

// detectLegacySQLitePath avoids silently creating an empty database beside a
// legacy EasybotCE installation. It only selects a path when the existing
// legacy config or the documented legacy default identifies an existing file.
func detectLegacySQLitePath(base string) (string, error) {
	manual := fmt.Errorf("无法确认旧 EasybotCE 数据库。请备份数据，创建或编辑上述配置文件，设置 database.sqlitePath 和 database.confirmed=true，或设置 database.url。也可指定 EASYBOT_SQLITE_PATH 或 EASYBOT_DATABASE 后启动")
	data, err := os.ReadFile(filepath.Join(base, "appsettings.json"))
	var candidates []string
	switch {
	case err == nil:
		var old fileConfig
		if json.Unmarshal(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}), &old) != nil || old.Database.URL != "" || strings.TrimSpace(old.Database.SQLitePath) == "" {
			return "", manual
		}
		candidates = []string{old.Database.SQLitePath}
	case os.IsNotExist(err):
		candidates, err = defaultSQLiteCandidates(base)
		if err != nil {
			return "", err
		}
		if len(candidates) == 0 {
			return "", nil
		}
	default:
		return "", err
	}
	if len(candidates) != 1 {
		return "", fmt.Errorf("候选库: %q。%w", candidates, manual)
	}
	path := candidates[0]
	if !filepath.IsAbs(path) {
		path = filepath.Join(base, path)
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", manual
	}
	// Only a Core database can be selected automatically. Never migrate an
	// arbitrary SQLite file just because it was mentioned by appsettings.json.
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "mode=ro"}
	if !strings.HasPrefix(u.Path, "/") {
		u.Path = "/" + u.Path
	}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return "", manual
	}
	defer db.Close()
	var version int
	if db.QueryRow("SELECT MAX(version) FROM schema_migrations LEFT JOIN (SELECT kind,detail FROM records LIMIT 0) AS core ON 1=0").Scan(&version) != nil || version < 1 {
		return "", manual
	}
	return path, nil
}

func normalizeAddress(address, name string) (string, error) {
	if _, _, err := net.SplitHostPort(address); err != nil {
		return "", fmt.Errorf("%s address must be host:port: %w", name, err)
	}
	return address, nil
}

// managedConfigSchema mirrors fileConfig's JSON shape. Write-back needs it to
// tell a managed field that this version omitted (such as create:false) apart
// from an unknown key that must be preserved.
var managedConfigSchema = configSchema(reflect.TypeOf(fileConfig{}))

func configSchema(t reflect.Type) map[string]any {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	schema := map[string]any{}
	if t.Kind() != reflect.Struct {
		return schema
	}
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		name := strings.Split(field.Tag.Get("json"), ",")[0]
		if name == "" || name == "-" {
			continue
		}
		fieldType := field.Type
		for fieldType.Kind() == reflect.Pointer {
			fieldType = fieldType.Elem()
		}
		if fieldType.Kind() == reflect.Struct {
			schema[name] = configSchema(fieldType)
		} else {
			schema[name] = nil
		}
	}
	return schema
}

// marshalConfig renders the managed fields while keeping keys this version
// does not know. Creating the file, selecting a legacy database or clearing
// database.create must not silently drop user additions or settings written by
// a newer build.
func marshalConfig(original []byte, value fileConfig) ([]byte, error) {
	managed, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var known map[string]json.RawMessage
	if err := json.Unmarshal(managed, &known); err != nil {
		return nil, err
	}
	merged := known
	if trimmed := bytes.TrimSpace(original); len(trimmed) > 0 {
		var existing map[string]json.RawMessage
		if err := json.Unmarshal(trimmed, &existing); err != nil {
			return nil, err
		}
		merged = mergeConfigObject(existing, known, managedConfigSchema)
	}
	return json.MarshalIndent(merged, "", "  ")
}

// mergeConfigObject keeps unknown keys from base and overlays the managed
// values from update. Nested objects are merged so a future database or server
// field survives too.
func mergeConfigObject(base, update map[string]json.RawMessage, schema map[string]any) map[string]json.RawMessage {
	merged := make(map[string]json.RawMessage, len(base)+len(update))
	for key, raw := range base {
		nested, managed := schema[key]
		updateRaw, present := update[key]
		if present {
			if managed && nested != nil && isJSONObject(raw) && isJSONObject(updateRaw) {
				var baseObject, updateObject map[string]json.RawMessage
				if json.Unmarshal(raw, &baseObject) == nil && json.Unmarshal(updateRaw, &updateObject) == nil {
					if child, ok := nested.(map[string]any); ok {
						if encoded, err := json.Marshal(mergeConfigObject(baseObject, updateObject, child)); err == nil {
							merged[key] = encoded
							continue
						}
					}
				}
			}
			merged[key] = updateRaw
			continue
		}
		if managed {
			// This version omitted the managed field (omitempty), so drop the
			// stale value instead of resurrecting it.
			continue
		}
		merged[key] = raw
	}
	for key, raw := range update {
		if _, ok := merged[key]; !ok {
			merged[key] = raw
		}
	}
	return merged
}

func isJSONObject(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && trimmed[0] == '{'
}

func writeConfig(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE, 0600)
	if err != nil {
		return err
	}
	// The portable package contains an existing, normally 0644 template.
	// Restrict that file before writing a generated plaintext password; the
	// mode passed to OpenFile only applies when creating a new file.
	if err := file.Chmod(0600); err != nil {
		file.Close()
		return err
	}
	if err := file.Truncate(0); err != nil {
		file.Close()
		return err
	}
	_, writeErr := file.Write(data)
	if writeErr == nil {
		writeErr = file.Sync()
	}
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}

func newDefaultPassword() (string, error) {
	var password strings.Builder
	for i := 0; i < 12; i++ {
		digit, err := rand.Int(rand.Reader, big.NewInt(10))
		if err != nil {
			return "", err
		}
		password.WriteByte(byte('0' + digit.Int64()))
	}
	return password.String(), nil
}

func parseLogLevel(value string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "debug":
		return slog.LevelDebug, nil
	case "info", "information":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("unsupported logging.level %q", value)
	}
}

func AllowedHost(host, patterns string) bool {
	if parsed, _, err := net.SplitHostPort(host); err == nil {
		host = parsed
	}
	host = strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
	if patterns == "" {
		return true
	}
	for _, pattern := range strings.Split(strings.ToLower(patterns), ";") {
		pattern = strings.Trim(strings.TrimSpace(pattern), "[]")
		if pattern == "*" || host == pattern || (strings.HasPrefix(pattern, "*.") && strings.HasSuffix(host, pattern[1:])) {
			return true
		}
	}
	return false
}
