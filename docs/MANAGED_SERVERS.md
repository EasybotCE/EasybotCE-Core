# 本机托管服务器

服务器创建支持两种模式。

- **远程接入**保留 Bridge 插件或 Mod 的长连接，由外部 Minecraft 进程运行。
- **安装并托管**由 Core 在同一台机器的 `appdata/servers` 下创建目录、下载核心和 Java、管理进程，以及执行停服备份。

## 托管目录和任务

创建时只能填写 `appdata/servers` 下的相对安全子目录。安装任务使用后台任务 ID，状态写入 `managed_server_jobs` 表。Core 重启后未完成任务会标记为中断失败，管理员可以从页面重试。下载使用临时文件，完成后才替换 `server.jar`。

安装前必须确认 Minecraft EULA。首版运行时配置包括 Java 发行版、内存范围和高级 JVM 参数。Core 重启后不会自动启动托管服务器，进程崩溃后保持停止并在服务器工作台显示退出错误。

## 核心目录和 Bridge 制品

核心版本来自 PaperMC、FabricMC、QuiltMC、PurpurMC、LeafMC、MinecraftForge、NeoForged 和 BungeeCord 的上游目录。上游请求失败时页面显示真实错误，Core 不伪造版本。

Bridge 制品按照核心类型下载到运行目录。Bukkit 系列（Paper、Purpur、Leaf）放在 `plugins`，Fabric、Forge、NeoForge 和 Quilt 放在 `mods`，Velocity 放在 `plugins`。当前制品站为 `https://files.inectar.cn/`，运行时使用 `/d/` 下载地址，不把制品写入仓库。安装阶段会写入当前 Core 的 WebSocket 地址 `ws://127.0.0.1:26991/bridge` 和每台服务器独立的令牌。

当制品站没有所选 Minecraft 版本的匹配文件时，安装任务会失败并保留错误原因，避免把未兼容的插件静默装入服务器。BungeeCord 当前没有可用 Bridge 制品，安装会退化为普通本机托管，不建立长连接，也不会提供玩家事件、聊天、绑定和在线玩家等游戏内能力。页面会明确显示该状态。BungeeCord 仍可使用核心下载、Java 管理、启动、停止、重启、控制台、备份、恢复和删除。

## 生命周期和备份

启动、停止和重启操作作用于真实本机进程。停止先发送 `stop`，20 秒后仍未退出才结束进程。控制台直接读进程 stdout/stderr，并向 stdin 写入指令。stdin/stdout 只承载服务端控制台输入输出，不能可靠替代玩家进出、聊天、UUID、绑定、在线玩家、游戏事件或插件 RPC。上述游戏内能力由 Bridge 及对应核心的插件或 Mod 提供，因此本机进程管理和游戏事件面保持分层。

备份在停服后完整打包服务器目录，默认保留最近 10 份。页面支持修改保留数量、下载、恢复、锁定重要备份和删除未锁定备份。恢复先解压到临时目录，完成后再替换原目录。删除托管服务器时必须选择保留文件或永久删除目录。

## 插件与模组文件

托管服务器工作台提供 `plugins` / `mods` 目录的网页控制，用于查看、上传、启用/禁用和删除插件或模组文件（`GET/POST /api/v1/managed-servers/{serverId}/modules/{kind}`、`PUT .../{name}/enabled`、`DELETE .../{name}`）。

- 目录类型只接受 `plugins` 或 `mods`；设置页按核心类型默认选择，例如 Paper 为 `plugins`、Fabric 为 `mods`。
- 上传仅接受 `.jar`、`.zip` 及其 `.disabled` 形式，单个文件上限 128 MiB；先写入同目录临时文件，完成后原子替换。
- 列表会从 jar/zip 中的 `plugin.yml`、`paper-plugin.yml`、`velocity-plugin.json`、`fabric.mod.json`、`quilt.mod.json` 或 `META-INF/mods.toml` 解析只读元数据（`meta`：id/name/version/description/authors/dependencies/source），解析失败时省略；不执行包内内容，不解析 Mod 完整依赖约束或远程市场版本。
- 禁用通过把文件名改为 `<name>.disabled` 实现，不修改文件内容；启用恢复原文件名。
- 文件操作限定在该托管服务器的 `appdata/servers/<目录>/plugins|mods` 内，拒绝路径分隔符、目录穿越、符号链接和目录目标。远程接入服务器没有本机插件目录。
- 文件变更在服务器运行时也可以执行，但需要重启服务器后才会被服务端加载；页面会显示该提示。
- 不提供 Mod 依赖解析、版本升级回滚或从 URL/市场安装；此处仅管理文件本身。

## 服务器文件与配置编辑

托管服务器工作台提供“服务器文件”面板，可按服务器目录浏览并在线编辑文本配置文件（`GET /api/v1/managed-servers/{serverId}/files?path=` 列表、`GET .../files/content?path=` 读取、`PUT .../files/content` 写入）。

- 路径相对服务器根目录，拒绝 `..`、绝对路径、盘符、空字节与符号链接/重解析点；远程接入服务器没有本机目录。
- 仅支持 UTF-8 文本配置文件：`.yml`、`.yaml`、`.json`、`.toml`、`.properties`、`.txt`、`.conf`、`.cfg`、`.ini`、`.md`、`.log`、`.sh`、`.bat`、`.cmd`、`.env`、`.xml`；单个文件读取与写入上限 512 KiB，拒绝二进制或含 NUL 的内容。
- 写入先落同目录临时文件再原子替换；可更新已有文件或在已存在目录中新建文本文件。运行中也可编辑，但需要重启服务端后生效，页面会提示。
- 托管进程启动、正常退出与异常退出会通过插件事件 `server.process.started` / `server.process.stopped` / `server.process.failed` 发布（负载含 `state`、`pid`、`error`、`at`）。
- 插件 `server` 权限额外支持托管运行配置读写（`server.config/updateConfig`：内存范围与 JVM 参数，保存后需重启生效）、按上游版本目录解析的异步升级（`server.upgrade`）、异步删除（`server.delete`）与按给定版本对象启动安装任务（`server.install`，返回 `jobId/serverId`）；`server.install` 的版本对象需包含 `id/core/minecraftVersion/downloadUrl`，下载仍受核心上游域名限制。插件还可通过 `server.files/readFile/writeFile` 浏览与编辑当前托管服务器文本文件，通过 `server.modules/setModuleEnabled/deleteModule` 列表与启停/删除 `plugins`/`mods` 文件（沿用上表的路径、扩展名、大小与符号链接校验；模块上传仍仅通过管理 HTTP/工作台），通过 `server.lockBackup/deleteBackup/setBackupRetention` 管理备份，以及通过 `server.bridge` 读取当前服务器的只读 Bridge 聚合快照。远程接入服务器拒绝上述托管文件/模块/备份操作。

## 当前验证边界

- **已实现**：API 鉴权、目录安全校验、任务持久化、核心目录请求、Java 下载映射、真实进程生命周期、控制台、备份与删除保护、plugins/mods 文件查看/上传/启停/删除与 jar 元数据解析、服务器文件浏览与文本配置编辑、插件托管进程事件，托管运行配置/升级/删除/安装插件 API，插件侧托管文件/模块/备份管理与 Bridge 快照读取，以及日志页面快捷时间范围、自动刷新、多级别筛选、关键词高亮、SSE 实时流、筛选预设与后端 CSV 导出（最多 10000 条）。
- **模拟验证**：任务恢复、取消、失败重试、备份锁定、路径穿越、符号链接拒绝、扩展名与大小校验、模块启停与上传 API、jar 元数据解析、服务器文件读写与越界拒绝、进程观察者事件、运行配置更新与插件安装/删除/升级分发、插件侧文件/模块/备份作用域与 Bridge 快照由 Go 测试覆盖；日志筛选/导出/实时流/预设与模块面板由前端 Vitest 与 API 测试覆盖。
- **真实环境验证**：本地核心下载和 Bridge 制品下载需要在管理员选择的 Minecraft 版本、Java 和操作系统组合中运行一次完整安装；插件/模组文件变更与配置修改被真实服务端加载的效果需在游戏服确认；托管进程事件在真实服务端启动/停止下的插件接收需联调确认。
- **待实现**：BungeeCord Bridge 制品、Bridge 制品升级策略、Mod 依赖/版本信息解析、从远程地址或市场安装插件，以及不同 Minecraft 核心对 Java 主版本的更细粒度校验。
