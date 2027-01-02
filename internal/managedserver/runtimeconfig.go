package managedserver

import (
	"context"
	"errors"
	"strings"
)

// RuntimeConfig 是托管服务器可对插件暴露的运行配置视图，不含 Bridge token 或
// 文件系统绝对路径等敏感信息。
type RuntimeConfig struct {
	Mode             string   `json:"mode"`
	Core             string   `json:"core"`
	MinecraftVersion string   `json:"minecraftVersion"`
	MinMemoryMB      int      `json:"minMemoryMb"`
	MaxMemoryMB      int      `json:"maxMemoryMb"`
	JVMArgs          []string `json:"jvmArgs"`
	JavaVendor       string   `json:"javaVendor,omitempty"`
	EULAAccepted     bool     `json:"eulaAccepted"`
	BackupRetention  int      `json:"backupRetention,omitempty"`
	LaunchScript     string   `json:"launchScript,omitempty"`
}

func runtimeConfigFromDetail(d detail) RuntimeConfig {
	jvmArgs := append([]string(nil), d.JVMArgs...)
	if jvmArgs == nil {
		jvmArgs = []string{}
	}
	return RuntimeConfig{
		Mode: d.Mode, Core: d.Core, MinecraftVersion: d.MinecraftVersion,
		MinMemoryMB: d.MinMemory, MaxMemoryMB: d.MaxMemory, JVMArgs: jvmArgs,
		JavaVendor: d.JavaVendor, EULAAccepted: d.EULAAccepted,
		BackupRetention: d.BackupRetention, LaunchScript: d.LaunchScript,
	}
}

// RuntimeConfig 返回托管服务器的运行配置；远程接入服务器或不存在时返回错误。
func (m *Manager) RuntimeConfig(ctx context.Context, id string) (RuntimeConfig, error) {
	record, err := m.repo.Get(ctx, "servers", id)
	if err != nil {
		return RuntimeConfig{}, err
	}
	d := parseManaged(record.Detail)
	if d.Mode != "managed" {
		return RuntimeConfig{}, errors.New("远程接入服务器没有本机运行配置")
	}
	return runtimeConfigFromDetail(d), nil
}

// UpdateRuntimeConfig 修改内存范围与 JVM 参数；写入持久化配置，重启托管进程后
// 生效。内存范围 512 MiB–256 GiB，JVM 参数最多 64 项、单项不超过 200 字节且不能
// 包含换行/NUL。已在运行的进程不受影响，调用方需提示管理员重启。
func (m *Manager) UpdateRuntimeConfig(ctx context.Context, id string, minMemoryMB, maxMemoryMB int, jvmArgs []string) (RuntimeConfig, error) {
	if minMemoryMB < 512 || maxMemoryMB < minMemoryMB || maxMemoryMB > 262144 {
		return RuntimeConfig{}, errors.New("内存范围无效：最小 512 MiB，最大不超过 262144 MiB")
	}
	if len(jvmArgs) > 64 {
		return RuntimeConfig{}, errors.New("JVM 参数最多 64 项")
	}
	cleanArgs := make([]string, 0, len(jvmArgs))
	for _, arg := range jvmArgs {
		arg = strings.TrimSpace(arg)
		if arg == "" {
			continue
		}
		if len(arg) > 200 || strings.ContainsAny(arg, "\r\n\x00") {
			return RuntimeConfig{}, errors.New("JVM 参数单项必须不超过 200 字节且不能包含换行或 NUL")
		}
		cleanArgs = append(cleanArgs, arg)
	}
	record, err := m.repo.Get(ctx, "servers", id)
	if err != nil {
		return RuntimeConfig{}, err
	}
	d := parseManaged(record.Detail)
	if d.Mode != "managed" {
		return RuntimeConfig{}, errors.New("远程接入服务器没有本机运行配置")
	}
	d.MinMemory, d.MaxMemory, d.JVMArgs = minMemoryMB, maxMemoryMB, cleanArgs
	if err := m.updateFields(ctx, id, map[string]any{
		"minMemoryMb": minMemoryMB, "maxMemoryMb": maxMemoryMB, "jvmArgs": cleanArgs,
	}); err != nil {
		return RuntimeConfig{}, err
	}
	return runtimeConfigFromDetail(d), nil
}

// UpgradeToVersion 从核心的上游版本目录解析出匹配的构建后执行升级。目录请求在
// 调用方上下文中完成；core/minecraftVersion 为空时使用服务器当前记录。
func (m *Manager) UpgradeToVersion(ctx context.Context, id, core, minecraftVersion, versionID string) error {
	record, err := m.repo.Get(ctx, "servers", id)
	if err != nil {
		return err
	}
	d := parseManaged(record.Detail)
	if d.Mode != "managed" {
		return errors.New("远程接入服务器不能使用本机进程管理")
	}
	core = strings.TrimSpace(core)
	if core == "" {
		core = d.Core
	}
	minecraftVersion = strings.TrimSpace(minecraftVersion)
	if minecraftVersion == "" {
		minecraftVersion = d.MinecraftVersion
	}
	if !strings.EqualFold(core, d.Core) {
		return errors.New("升级版本与托管服务器核心不匹配")
	}
	if strings.TrimSpace(versionID) == "" {
		return errors.New("缺少升级版本 ID")
	}
	if err := checkJarUpgrade(d, false); err != nil {
		return err
	}
	versions, err := m.catalog.Versions(ctx, core, minecraftVersion)
	if err != nil {
		return err
	}
	for _, version := range versions {
		if version.ID != versionID {
			continue
		}
		if version.Core != d.Core || version.Minecraft != minecraftVersion {
			return errors.New("升级版本与服务器核心或 Minecraft 版本不匹配")
		}
		return m.Upgrade(ctx, id, version)
	}
	return errors.New("上游版本目录中未找到该构建，可能已撤下或版本已变化")
}
