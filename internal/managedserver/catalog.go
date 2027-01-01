package managedserver

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Core describes a family backed by a public upstream version API.
type Core struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Source string `json:"source"`
	URL    string `json:"url"`
}

type Version struct {
	ID        string `json:"id"`
	Core      string `json:"core"`
	Minecraft string `json:"minecraftVersion"`
	Build     string `json:"build,omitempty"`
	Channel   string `json:"channel,omitempty"`
	Stable    bool   `json:"stable"`
	Name      string `json:"name,omitempty"`
	Size      int64  `json:"size,omitempty"`
	Installer bool   `json:"installer,omitempty"`
	Download  string `json:"downloadUrl,omitempty"`
	SHA256    string `json:"sha256,omitempty"`
	Source    string `json:"source"`
}

type GameVersion struct {
	ID     string `json:"id"`
	Stable bool   `json:"stable"`
	Source string `json:"source"`
}

var cores = []Core{
	{ID: "paper", Name: "Paper", Kind: "plugin", Source: "PaperMC", URL: "https://fill.papermc.io/v3"},
	{ID: "velocity", Name: "Velocity", Kind: "proxy", Source: "PaperMC", URL: "https://fill.papermc.io/v3"},
	{ID: "fabric", Name: "Fabric", Kind: "mod", Source: "FabricMC", URL: "https://meta.fabricmc.net"},
	{ID: "quilt", Name: "Quilt", Kind: "mod", Source: "QuiltMC", URL: "https://meta.quiltmc.org"},
	{ID: "forge", Name: "Forge", Kind: "mod", Source: "Forge", URL: "https://files.minecraftforge.net"},
	{ID: "neoforge", Name: "NeoForge", Kind: "mod", Source: "NeoForged", URL: "https://maven.neoforged.net"},
	{ID: "purpur", Name: "Purpur", Kind: "plugin", Source: "PurpurMC", URL: "https://api.purpurmc.org"},
	{ID: "leaf", Name: "Leaf", Kind: "plugin", Source: "LeafMC", URL: "https://api.leafmc.one/v2"},
	{ID: "bungeecord", Name: "BungeeCord", Kind: "proxy", Source: "SpigotMC Jenkins", URL: "https://ci.md-5.net"},
}

func Cores() []Core { return append([]Core(nil), cores...) }

type Catalog struct{ client *http.Client }

func NewCatalog() *Catalog { return &Catalog{client: &http.Client{Timeout: 60 * time.Second}} }

func (c *Catalog) MinecraftVersions(ctx context.Context, core string) ([]GameVersion, error) {
	core = strings.ToLower(strings.TrimSpace(core))
	versions := make([]GameVersion, 0)
	add := func(id, source string, stable bool) {
		if id == "" {
			return
		}
		for _, item := range versions {
			if item.ID == id {
				return
			}
		}
		versions = append(versions, GameVersion{ID: id, Stable: stable, Source: source})
	}
	switch core {
	case "paper", "velocity":
		var data struct {
			Versions map[string][]string `json:"versions"`
		}
		endpoint := "https://fill.papermc.io/v3/projects/" + core
		if err := c.get(ctx, endpoint, &data); err != nil {
			return nil, err
		}
		for _, items := range data.Versions {
			for _, item := range items {
				add(item, "PaperMC", isStableVersion(item))
			}
		}
	case "fabric":
		var data []struct {
			Version string `json:"version"`
			Stable  bool   `json:"stable"`
		}
		if err := c.get(ctx, "https://meta.fabricmc.net/v2/versions/game", &data); err != nil {
			return nil, err
		}
		for _, item := range data {
			add(item.Version, "FabricMC", item.Stable)
		}
	case "quilt":
		var data []struct {
			Version string `json:"version"`
			Stable  bool   `json:"stable"`
		}
		if err := c.get(ctx, "https://meta.quiltmc.org/v3/versions/game", &data); err != nil {
			return nil, err
		}
		for _, item := range data {
			add(item.Version, "QuiltMC", item.Stable)
		}
	case "purpur":
		var data struct {
			Versions []string `json:"versions"`
		}
		if err := c.get(ctx, "https://api.purpurmc.org/v2/purpur", &data); err != nil {
			return nil, err
		}
		for _, item := range data.Versions {
			add(item, "PurpurMC", true)
		}
	case "leaf":
		var data struct {
			Versions []string `json:"versions"`
		}
		if err := c.get(ctx, "https://api.leafmc.one/v2/projects/leaf", &data); err != nil {
			return nil, err
		}
		for _, item := range data.Versions {
			add(item, "LeafMC", isStableVersion(item))
		}
	case "forge":
		var metadata struct {
			Versioning struct {
				Versions []string `xml:"versions>version"`
			} `xml:"versioning"`
		}
		if err := c.getXML(ctx, "https://maven.minecraftforge.net/net/minecraftforge/forge/maven-metadata.xml", &metadata); err != nil {
			return nil, err
		}
		for _, item := range metadata.Versioning.Versions {
			if game, _, ok := strings.Cut(item, "-"); ok {
				add(game, "MinecraftForge", true)
			}
		}
	case "neoforge":
		var metadata struct {
			Versioning struct {
				Versions []string `xml:"versions>version"`
			} `xml:"versioning"`
		}
		if err := c.getXML(ctx, "https://maven.neoforged.net/releases/net/neoforged/neoforge/maven-metadata.xml", &metadata); err != nil {
			return nil, err
		}
		for _, item := range metadata.Versioning.Versions {
			if game := neoForgeGameVersion(item); game != "" {
				add(game, "NeoForged", true)
			}
		}
	case "bungeecord":
		add("proxy", "SpigotMC Jenkins", true)
	default:
		return nil, fmt.Errorf("未知核心类型")
	}
	sort.Slice(versions, func(i, j int) bool { return versions[i].ID > versions[j].ID })
	return versions, nil
}

func isStableVersion(version string) bool {
	version = strings.ToLower(version)
	for _, marker := range []string{"-rc", "-pre", "-snapshot", "-beta", "-alpha"} {
		if strings.Contains(version, marker) {
			return false
		}
	}
	return true
}

func neoForgeGameVersion(version string) string {
	parts := strings.SplitN(version, ".", 3)
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return ""
	}
	if parts[0] == "1" {
		return parts[0] + "." + parts[1]
	}
	if len(parts[0]) >= 2 && parts[0] >= "26" {
		return parts[0] + "." + parts[1]
	}
	return "1." + parts[0] + "." + parts[1]
}

func (c *Catalog) Versions(ctx context.Context, core, minecraft string) ([]Version, error) {
	core, minecraft = strings.ToLower(strings.TrimSpace(core)), strings.TrimSpace(minecraft)
	if minecraft == "" || len(minecraft) > 32 {
		return nil, fmt.Errorf("请选择有效的 Minecraft 版本")
	}
	var out []Version
	switch core {
	case "paper", "velocity":
		project := core
		if project == "paper" {
			project = "paper"
		}
		var builds []struct {
			ID        int    `json:"id"`
			Channel   string `json:"channel"`
			Downloads map[string]struct {
				Name      string            `json:"name"`
				Size      int64             `json:"size"`
				Checksums map[string]string `json:"checksums"`
				URL       string            `json:"url"`
			} `json:"downloads"`
		}
		endpoint := "https://fill.papermc.io/v3/projects/" + project + "/versions/" + url.PathEscape(minecraft) + "/builds"
		if err := c.get(ctx, endpoint, &builds); err != nil {
			return nil, err
		}
		for _, build := range builds {
			file := build.Downloads["server:default"]
			if file.Name == "" || file.URL == "" {
				continue
			}
			out = append(out, Version{ID: fmt.Sprint(build.ID), Build: fmt.Sprint(build.ID), Channel: build.Channel, Stable: strings.EqualFold(build.Channel, "STABLE"), Core: core, Minecraft: minecraft, Source: "PaperMC", Name: file.Name, Size: file.Size, Download: file.URL, SHA256: file.Checksums["sha256"]})
		}
	case "fabric":
		var installers []struct {
			Version string `json:"version"`
			Stable  bool   `json:"stable"`
		}
		if err := c.get(ctx, "https://meta.fabricmc.net/v2/versions/installer", &installers); err != nil {
			return nil, err
		}
		installer := firstStableInstaller(installers)
		if installer == "" {
			return nil, errors.New("Fabric 官方目录没有可用的 installer")
		}
		endpoint := "https://meta.fabricmc.net/v2/versions/loader/" + url.PathEscape(minecraft)
		var loaders []struct {
			Loader struct {
				Version string `json:"version"`
				Stable  bool   `json:"stable"`
			} `json:"loader"`
			Installer struct {
				Version string `json:"version"`
			} `json:"installer"`
		}
		if err := c.get(ctx, endpoint, &loaders); err != nil {
			return nil, err
		}
		for _, v := range loaders {
			if v.Loader.Version != "" {
				out = append(out, Version{ID: v.Loader.Version, Build: v.Loader.Version, Stable: v.Loader.Stable, Core: core, Minecraft: minecraft, Source: "FabricMC", Name: "fabric-server-mc." + minecraft + "-loader." + v.Loader.Version + ".jar", Download: "https://meta.fabricmc.net/v2/versions/loader/" + url.PathEscape(minecraft) + "/" + url.PathEscape(v.Loader.Version) + "/" + url.PathEscape(installer) + "/server/jar"})
			}
		}
	case "quilt":
		var installers []struct {
			Version  string            `json:"version"`
			URL      string            `json:"url"`
			FileSize int64             `json:"file_size"`
			Hashes   map[string]string `json:"hashes"`
		}
		if err := c.get(ctx, "https://meta.quiltmc.org/v3/versions/installer", &installers); err != nil {
			return nil, err
		}
		if len(installers) == 0 || installers[0].Version == "" || installers[0].URL == "" {
			return nil, errors.New("Quilt 官方目录没有可用的 installer")
		}
		endpoint := "https://meta.quiltmc.org/v3/versions/loader/" + url.PathEscape(minecraft)
		var loaders []struct {
			Loader struct {
				Version string `json:"version"`
			} `json:"loader"`
			Installer struct {
				Version string `json:"version"`
			} `json:"installer"`
		}
		if err := c.get(ctx, endpoint, &loaders); err != nil {
			return nil, err
		}
		for _, v := range loaders {
			if v.Loader.Version != "" {
				installer := installers[0]
				out = append(out, Version{ID: v.Loader.Version, Build: v.Loader.Version, Stable: !strings.Contains(strings.ToLower(v.Loader.Version), "beta"), Core: core, Minecraft: minecraft, Source: "QuiltMC Installer", Name: "quilt-installer-" + installer.Version + ".jar", Size: installer.FileSize, Installer: true, Download: installer.URL, SHA256: installer.Hashes["sha256"]})
			}
		}
	case "purpur":
		endpoint := "https://api.purpurmc.org/v2/purpur/" + url.PathEscape(minecraft)
		var data struct {
			Builds struct {
				All []string `json:"all"`
			} `json:"builds"`
		}
		if err := c.get(ctx, endpoint, &data); err != nil {
			return nil, err
		}
		for _, build := range data.Builds.All {
			out = append(out, Version{ID: build, Build: build, Stable: true, Core: core, Minecraft: minecraft, Source: "PurpurMC", Name: "purpur-" + minecraft + "-" + build + ".jar", Download: endpoint + "/" + url.PathEscape(build) + "/download"})
		}
	case "leaf":
		endpoint := "https://api.leafmc.one/v2/projects/leaf/versions/" + url.PathEscape(minecraft) + "/builds"
		var data struct {
			Builds []struct {
				Build     uint64 `json:"build"`
				Channel   string `json:"channel"`
				Downloads struct {
					Primary *struct {
						Name   string `json:"name"`
						SHA256 string `json:"sha256"`
					} `json:"primary"`
				} `json:"downloads"`
			} `json:"builds"`
		}
		if err := c.get(ctx, endpoint, &data); err != nil {
			return nil, err
		}
		// Leaf 的 build 列表是旧在前；反向遍历后与 Paper 目录保持最新在前。
		for index := len(data.Builds) - 1; index >= 0; index-- {
			item := data.Builds[index]
			primary := item.Downloads.Primary
			if primary == nil || item.Build == 0 || primary.Name == "" ||
				strings.ContainsAny(primary.Name, `/\\`) || strings.ContainsRune(primary.Name, 0) {
				continue
			}
			build := fmt.Sprint(item.Build)
			out = append(out, Version{
				ID: build, Build: build, Channel: item.Channel,
				Stable: !strings.EqualFold(item.Channel, "experimental"),
				Core:   core, Minecraft: minecraft, Source: "LeafMC",
				Name: primary.Name,
				Download: "https://api.leafmc.one/v2/projects/leaf/versions/" + url.PathEscape(minecraft) +
					"/builds/" + url.PathEscape(build) + "/downloads/" + url.PathEscape(primary.Name),
				SHA256: primary.SHA256,
			})
		}
	case "forge":
		var metadata struct {
			Versioning struct {
				Versions []string `xml:"versions>version"`
			} `xml:"versioning"`
		}
		if err := c.getXML(ctx, "https://maven.minecraftforge.net/net/minecraftforge/forge/maven-metadata.xml", &metadata); err != nil {
			return nil, err
		}
		prefix := minecraft + "-"
		for _, item := range metadata.Versioning.Versions {
			if strings.HasPrefix(item, prefix) {
				out = append(out, Version{ID: item, Build: item, Stable: true, Core: core, Minecraft: minecraft, Source: "MinecraftForge", Name: "forge-" + item + "-installer.jar", Installer: true, Download: "https://maven.minecraftforge.net/net/minecraftforge/forge/" + url.PathEscape(item) + "/forge-" + url.PathEscape(item) + "-installer.jar"})
			}
		}
	case "neoforge":
		var metadata struct {
			Versioning struct {
				Versions []string `xml:"versions>version"`
			} `xml:"versioning"`
		}
		if err := c.getXML(ctx, "https://maven.neoforged.net/releases/net/neoforged/neoforge/maven-metadata.xml", &metadata); err != nil {
			return nil, err
		}
		// NeoForge's Maven metadata is authoritative for the build list. Its
		// version number encodes the Minecraft line, so expose those real builds
		// with the selected line attached for the installer request.
		for _, item := range metadata.Versioning.Versions {
			if item == "" || neoForgeGameVersion(item) != minecraft {
				continue
			}
			out = append(out, Version{ID: item, Build: item, Stable: !strings.Contains(strings.ToLower(item), "alpha") && !strings.Contains(strings.ToLower(item), "beta") && !strings.Contains(strings.ToLower(item), "snapshot"), Core: core, Minecraft: minecraft, Source: "NeoForged", Name: "neoforge-" + item + "-installer.jar", Installer: true, Download: "https://maven.neoforged.net/releases/net/neoforged/neoforge/" + url.PathEscape(item) + "/neoforge-" + url.PathEscape(item) + "-installer.jar"})
		}
	case "bungeecord":
		out = append(out, Version{ID: "latest", Build: "latest", Stable: true, Core: core, Minecraft: minecraft, Source: "SpigotMC Jenkins", Name: "BungeeCord.jar", Download: "https://ci.md-5.net/job/BungeeCord/lastSuccessfulBuild/artifact/bootstrap/target/BungeeCord.jar"})
	default:
		return nil, fmt.Errorf("未知核心类型")
	}
	// Keep the upstream order for builds. Fabric and Quilt already return the
	// newest loader first, while PaperMC and the Maven-backed catalogs return
	// their own build order. Re-sorting these identifiers lexicographically
	// would place 0.9.x ahead of 0.20.x and make the first visible choice stale.
	return out, nil
}

func firstStableInstaller(items []struct {
	Version string `json:"version"`
	Stable  bool   `json:"stable"`
}) string {
	for _, item := range items {
		if item.Stable && item.Version != "" {
			return item.Version
		}
	}
	if len(items) > 0 {
		return items[0].Version
	}
	return ""
}

func (c *Catalog) getXML(ctx context.Context, endpoint string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "EasybotCE-Core")
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("核心目录请求失败（%s）: %w", endpoint, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("核心目录返回 HTTP %d（%s）", resp.StatusCode, endpoint)
	}
	if err := xml.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(into); err != nil {
		return fmt.Errorf("核心目录响应无效（%s）: %w", endpoint, err)
	}
	return nil
}

func (c *Catalog) get(ctx context.Context, endpoint string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "EasybotCE-Core")
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("核心目录请求失败（%s）: %w", endpoint, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("核心目录返回 HTTP %d（%s）", resp.StatusCode, endpoint)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(into); err != nil {
		return fmt.Errorf("核心目录响应无效（%s）: %w", endpoint, err)
	}
	return nil
}
