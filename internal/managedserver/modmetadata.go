package managedserver

import (
	"archive/zip"
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
)

// ModuleMetadata 是从插件/模组包内声明文件提取的只读元数据。解析失败时保持
// nil，不影响文件列表与启停操作；字段以各加载器常见声明为准，不从文件名猜测。
type ModuleMetadata struct {
	ID           string   `json:"id,omitempty"`
	Name         string   `json:"name,omitempty"`
	Version      string   `json:"version,omitempty"`
	Description  string   `json:"description,omitempty"`
	Authors      []string `json:"authors,omitempty"`
	Dependencies []string `json:"dependencies,omitempty"`
	Source       string   `json:"source,omitempty"`
}

const maxModuleMetadataBytes = 256 << 10

func readZipMetadata(file *zip.File) ([]byte, error) {
	if file.UncompressedSize64 > maxModuleMetadataBytes {
		return nil, io.ErrShortBuffer
	}
	reader, err := file.Open()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	return io.ReadAll(io.LimitReader(reader, maxModuleMetadataBytes))
}

// moduleMetadata 打开 jar/zip 并读取 plugin.yml、paper-plugin.yml、velocity-plugin.json、
// fabric.mod.json、quilt.mod.json 或 mods.toml 中的基础元数据。仅解析安全上限内的
// 声明文件，不执行其中任何内容。
func moduleMetadata(path string) *ModuleMetadata {
	reader, err := zip.OpenReader(path)
	if err != nil {
		return nil
	}
	defer reader.Close()
	for _, file := range reader.File {
		base := strings.ToLower(filepath.Base(file.Name))
		var meta *ModuleMetadata
		switch base {
		case "plugin.yml", "paper-plugin.yml":
			data, err := readZipMetadata(file)
			if err != nil {
				continue
			}
			meta = parsePluginYAML(data)
			if meta != nil {
				meta.Source = base
			}
		case "velocity-plugin.json":
			data, err := readZipMetadata(file)
			if err != nil {
				continue
			}
			meta = parseVelocityJSON(data)
		case "fabric.mod.json":
			data, err := readZipMetadata(file)
			if err != nil {
				continue
			}
			meta = parseFabricJSON(data)
		case "quilt.mod.json":
			data, err := readZipMetadata(file)
			if err != nil {
				continue
			}
			meta = parseQuiltJSON(data)
		case "mods.toml":
			data, err := readZipMetadata(file)
			if err != nil {
				continue
			}
			meta = parseForgeTOML(data)
		}
		if meta != nil && (meta.Name != "" || meta.ID != "" || meta.Version != "") {
			return meta
		}
	}
	return nil
}

func yamlList(value string) []string {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, "[") && strings.HasSuffix(value, "]") {
		value = strings.TrimSuffix(strings.TrimPrefix(value, "["), "]")
	}
	result := []string{}
	for _, item := range strings.Split(value, ",") {
		item = strings.Trim(strings.TrimSpace(item), `"'`)
		if item != "" {
			result = append(result, item)
		}
	}
	return result
}

// parsePluginYAML 解析 Bukkit/Paper 插件声明中的常用顶层字段；不支持完整 YAML。
func parsePluginYAML(data []byte) *ModuleMetadata {
	meta := &ModuleMetadata{}
	section := ""
	for _, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		indented := strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")
		trimmed := strings.TrimSpace(line)
		if indented {
			if strings.HasPrefix(trimmed, "-") && len(meta.Authors)+len(meta.Dependencies) < 128 {
				item := strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "-")), `"'`)
				if item == "" {
					continue
				}
				switch section {
				case "authors", "author":
					meta.Authors = append(meta.Authors, item)
				case "depend", "softdepend", "dependencies":
					meta.Dependencies = append(meta.Dependencies, item)
				}
			}
			continue
		}
		key, value, ok := strings.Cut(trimmed, ":")
		if !ok {
			section = ""
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.TrimSpace(value)
		value = strings.Trim(value, `"'`)
		section = ""
		if value == "" {
			section = key
			continue
		}
		switch key {
		case "id":
			meta.ID = value
		case "name":
			meta.Name = value
		case "version":
			meta.Version = value
		case "description":
			meta.Description = value
		case "author", "authors":
			if strings.HasPrefix(strings.TrimSpace(value), "[") || strings.Contains(value, ",") {
				meta.Authors = append(meta.Authors, yamlList(value)...)
			} else {
				meta.Authors = append(meta.Authors, value)
			}
		case "depend", "softdepend":
			meta.Dependencies = append(meta.Dependencies, yamlList(value)...)
		}
	}
	if meta.ID == "" {
		meta.ID = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(meta.Name), " ", "_"))
	}
	return meta
}

func jsonStrings(value any) []string {
	out := []string{}
	switch typed := value.(type) {
	case string:
		if typed != "" {
			out = append(out, typed)
		}
	case []any:
		for _, item := range typed {
			switch entry := item.(type) {
			case string:
				if entry != "" {
					out = append(out, entry)
				}
			case map[string]any:
				if name, ok := entry["name"].(string); ok && name != "" {
					out = append(out, name)
				} else if id, ok := entry["id"].(string); ok && id != "" {
					out = append(out, id)
				}
			}
		}
	}
	return out
}

func jsonDependencyKeys(value any) []string {
	deps := []string{}
	switch typed := value.(type) {
	case map[string]any:
		for key := range typed {
			if key != "" {
				deps = append(deps, key)
			}
		}
	case []any:
		for _, item := range typed {
			if entry, ok := item.(map[string]any); ok {
				if id, ok := entry["id"].(string); ok && id != "" {
					deps = append(deps, id)
				} else if id, ok := entry["modId"].(string); ok && id != "" {
					deps = append(deps, id)
				}
			}
		}
	}
	return deps
}

func parseFabricJSON(data []byte) *ModuleMetadata {
	var document map[string]any
	if json.Unmarshal(data, &document) != nil {
		return nil
	}
	meta := &ModuleMetadata{Source: "fabric.mod.json"}
	meta.ID, _ = document["id"].(string)
	meta.Name, _ = document["name"].(string)
	meta.Version, _ = document["version"].(string)
	meta.Description, _ = document["description"].(string)
	meta.Authors = jsonStrings(document["authors"])
	meta.Dependencies = jsonDependencyKeys(document["depends"])
	if meta.Name == "" {
		meta.Name = meta.ID
	}
	return meta
}

func parseQuiltJSON(data []byte) *ModuleMetadata {
	var document map[string]any
	if json.Unmarshal(data, &document) != nil {
		return nil
	}
	loader, _ := document["quilt_loader"].(map[string]any)
	if loader == nil {
		return nil
	}
	meta := &ModuleMetadata{Source: "quilt.mod.json"}
	meta.ID, _ = loader["id"].(string)
	meta.Version, _ = loader["version"].(string)
	if metadata, ok := loader["metadata"].(map[string]any); ok {
		meta.Name, _ = metadata["name"].(string)
		meta.Description, _ = metadata["description"].(string)
		meta.Authors = jsonStrings(metadata["contributors"])
	}
	meta.Dependencies = jsonDependencyKeys(loader["depends"])
	if meta.Name == "" {
		meta.Name = meta.ID
	}
	return meta
}

func parseVelocityJSON(data []byte) *ModuleMetadata {
	var document map[string]any
	if json.Unmarshal(data, &document) != nil {
		return nil
	}
	meta := &ModuleMetadata{Source: "velocity-plugin.json"}
	meta.ID, _ = document["id"].(string)
	meta.Name, _ = document["name"].(string)
	meta.Version, _ = document["version"].(string)
	meta.Description, _ = document["description"].(string)
	meta.Authors = jsonStrings(document["authors"])
	meta.Dependencies = jsonDependencyKeys(document["dependencies"])
	if meta.Name == "" {
		meta.Name = meta.ID
	}
	return meta
}

// parseForgeTOML 解析 Forge/NeoForge mods.toml 的基础字段；只读取顶层与
// [[dependencies.*]] 段的 modId，不做完整 TOML 解析。
func parseForgeTOML(data []byte) *ModuleMetadata {
	meta := &ModuleMetadata{Source: "mods.toml"}
	inDependencies := false
	for _, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[[dependencies") {
			inDependencies = true
			continue
		}
		if strings.HasPrefix(line, "[[") || strings.HasPrefix(line, "[") {
			inDependencies = false
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		switch key {
		case "modId":
			if inDependencies {
				if value != "" && value != meta.ID {
					meta.Dependencies = append(meta.Dependencies, value)
				}
			} else if meta.ID == "" {
				meta.ID = value
			}
		case "displayName":
			if meta.Name == "" {
				meta.Name = value
			}
		case "version":
			if meta.Version == "" {
				meta.Version = value
			}
		case "description":
			if meta.Description == "" {
				meta.Description = value
			}
		case "authors":
			if len(meta.Authors) == 0 && value != "" {
				meta.Authors = yamlList(value)
			}
		}
	}
	if meta.Name == "" {
		meta.Name = meta.ID
	}
	return meta
}
