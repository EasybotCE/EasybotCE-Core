# 图片模板与脚本插件契约

## 清单 v1

Core 原生清单使用 UTF-8 JSON，文件名为 `manifest.json`。`schemaVersion` 为整数 `1`。安装 ID 采用清单 `id`，升级应保持 ID，服务器配置按 ID 关联。`version` 使用 SemVer，`name` 必填，`author` 和 `description` 可选。Core 插件 ID 仅接受小写英文字母和下划线。模板 ID 和子模板 key 使用小写字母、数字、连字符和下划线，禁止路径分隔符。安装格式为目录或 ZIP，插件也可接受带清单元数据的单个 JS 文件。

### 模板清单

| 字段 | 含义 |
| --- | --- |
| `schemaVersion` | 固定 `1` |
| `id`, `name`, `version`, `author`, `description` | 资源标识与展示信息 |
| `items[]` | 子模板集合，至少一项 |
| `items[].key`, `name` | 子模板唯一键与显示名，`key` 需匹配 `^[a-z0-9_-]+$` |
| `items[].path` | 相对 HTML 入口路径，禁止 `..` 与绝对路径 |
| `items[].width`, `height` | Chromium 视口尺寸，`0` 表示使用默认，上限 8192 |
| `items[].no_server` | 允许无服务器上下文预览；服务器触发时仍要求绑定 |
| `items[].settings` | JSON 对象，渲染时作为变量默认值 |

模板资源校验在安装时执行：字体按扩展名校验魔数（`ttf`/`otf`/`woff`/`woff2`，单个上限 8 MiB）；图片解码校验格式与尺寸（`png`/`jpeg`/`gif`/`webp`，单边上限 8192，单个上限 8 MiB）；SVG 禁止 `<script>`、`foreignObject`、`iframe`、`object`、`embed`、`javascript:` 与事件属性；`bmp`/`tiff`/`ico` 与音视频格式被拒绝。不支持资源不会被静默替换为其他格式。

### 插件清单

| 字段 | 含义 |
| --- | --- |
| `entry` | 资源内相对 JavaScript 入口 |
| `dependencies[]` | 依赖 `id`、版本约束、`required` 标记；支持 `=`、`>`、`>=`、`<`、`<=`、`^`、`~` |
| `permissions[]` | 声明需要的能力，见下表 |
| `apiVersion` | 宿主 API 版本，当前固定 `1`，其他值安装时拒绝 |
| `configSchema` | 可选 JSON 对象，上限 64 KiB |

声明权限**不等于**授予权限：每个服务器绑定必须逐项授予，运行时只暴露声明与授予的交集。未授予的宿主 API 以惰性桩安装，插件探测可选能力不会在加载期崩溃，但调用不会产生效果。

| 权限 | 宿主接口 | 说明 |
| --- | --- | --- |
| `log` | `logger.debug/info/warn/error` | 每分钟最多 100 条、每条最多 8192 字节 |
| `logs` | `logs.query(options)` | 只读查询当前服务器日志（持久化与内存缓冲合并）；`serverId` 强制使用当前服务器，支持级别/组件/关键词/请求 ID/RFC3339 时间范围/分页 |
| `events` | `on(event, cb, priority)`, `off(id)` | 订阅服务器事件，必须有服务器身份 |
| `config` | `config.get/set` | 绑定配置命名空间，含 `configSchema` 默认值 |
| `storage` | `storage.get/set/delete` | 插件+服务器私有存储，原子写入、配额受限 |
| `http` | `http.get`, `http.request` | 默认全部拒绝；仅放行绑定授予的主机白名单 |
| `ui` | `registerPage(id, title, schema, opts)` | 注册控制台页面，按服务器隔离 |
| `command` | `registerCommand(id, keyword, opts)` | 注册聊天命令，支持精确/正则与权限 |
| `player` | `player.online()`, `player.trigger(platform, account)` | 只读在线玩家与绑定玩家 |
| `binding` | `binding.isBound(platform, account)` | 只读绑定状态 |
| `query` | `query.server(key)` | 只读 `serverName`/`onlineCount`/`onlinePlayers`，未知键拒绝 |
| `route` | `route.list()` | 只读当前服务器作为来源或目标的连接配置；移除网关密钥 |
| `server` | `server.status()`、`start()`、`stop()`、`restart()`、`console(cmd)`、`sendChat(text)`、`runCommand(player, cmd)`、`backup()`、`backups()`、`restore(file)`、`config()`、`updateConfig(options)`、`upgrade(core, version, versionId)`、`delete(options)`、`install(options)`、`files(path?)`、`readFile(path)`、`writeFile(path, content)`、`modules(kind)`、`setModuleEnabled(kind, name, enabled)`、`deleteModule(kind, name)`、`bridge(refresh?)`、`lockBackup(name, locked)`、`deleteBackup(name)`、`setBackupRetention(days)` | 仅作用于当前服务器（`install` 创建新托管服务器）；本机进程启停/备份/恢复/升级/删除异步受理，配置读写与安装任务创建同步返回；托管文件/模块/备份管理仅限托管服务器，`bridge` 为只读 Bridge 聚合快照；进程事件见 `server.process.*` |
| `adapter` | `adapter.list()`、`groups()`、`members()`、`send()`、`sendMarkdown()`、`sendMedia()`、`sendCard()`、`uploadMedia()`、`qq()`、`recall()`、`info()`、`friends()`、`onebot()`、`start()`、`stop()`、`restart()`、`test()` | 仅限与当前服务器关联的 QQ 官方 Bot / OneBot 11 适配器与会话；OneBot 动作有白名单、QQ 高级动作见 `qq`；扩展消息、媒体上传及频道管理仅 QQ 官方 Bot |

## 运行环境与所有权

资源安装目录使用可执行文件旁的 `appdata/`。保留全局安装状态与服务器独立启停、配置覆盖。Bridge 事件的服务器 ID 取自已认证会话。宿主查询和动作使用事件当前的服务器身份。服务器资源授权由 Core 检查，模板或插件内容提供的服务器标识不具备授权效力。

图片运行时选用 chromedp，优先使用显式配置的 Chromium 可执行路径或探测系统浏览器。发布包默认不随附浏览器。浏览器缺失时主程序可启动，预览返回运行时不可用，不返回伪成功。渲染器支持配置 `UserDataDir`（Chromium profile 目录）、`ArtifactDir`（渲染产物目录）与 `NoSandbox`（默认关闭）；受限 Windows 或容器环境无法启动带沙箱的渲染进程时，才显式开启 `NoSandbox`。

插件运行时选用 Goja，每个插件+服务器组合一个独立 VM。入口调用串行并受执行超时约束，`require` 限定在安装目录内，连续失败触发熔断并撤销该服务器绑定。Goja 同进程运行不是操作系统级沙箱。

## 兼容与验证矩阵

| 能力 | 当前状态 |
| --- | --- |
| 原生清单与所有权 | 已实现并由安装校验执行 |
| 模板目录/ZIP 安装、服务器绑定、预览与命令动作 | 已实现 |
| 模板资源校验（字体/图片/SVG/格式） | 已实现 |
| 模板版本归档、草稿、发布、回滚 | 已实现 |
| 模板可视化编辑器（图层/属性/变量/画布预览） | 已实现，仅受控图层类型与白名单变量 |
| Chromium 渲染 | **真实环境验证**已通过本机 Edge 和 Linux CI Chrome 集成测试，覆盖入口像素、上下文与进程退出后恢复。集成测试在 Linux 构建任务中以 `continue-on-error` 步骤执行，失败不阻断整体工作流。缺少 Chrome 时告警并跳过，需查看该步骤确认实际运行结果 |
| 渲染诊断（任务 ID、失败请求、控制台日志、熔断） | 已实现 |
| 插件目录/ZIP/单文件安装、依赖校验、显式升级 | 已实现 |
| 插件生命周期与逐服务器授权 | 已实现；绑定授予权限、网络白名单与配置 |
| 插件事件总线与命令注册 | 已实现；命令系统在数据库命令前匹配执行插件命令 |
| 插件宿主 API（十四项权限，含日志查询、路由、服务器生命周期/托管文件与 QQ/OneBot 管理） | 已实现，见上表；`server`/`adapter` 连接控制异步受理，远程接入服务器仅支持状态/聊天/指令/只读 Bridge 快照；托管进程事件与路由应用事件会发布给插件 |
| 插件 schema 页面与动作 | 已实现，按服务器隔离 |
| 插件运行时 | **模拟验证**：内联 JavaScript 夹具覆盖安装、授权、命令、事件、页面、存储和服务器隔离；真实插件包待验收 |
| 适配器图片投递 | 已实现结构化 OneBot 图片段；真实平台送达未验证 |
| V8 私有 API、ES Module 动态导入、加密包 | 暂不支持 |
| `.ezimg`、`.ezbot` 加密归档 | 暂不支持，格式与密钥来源未确认 |
| 未知远程市场 | 暂不支持 |

按 P1 模板资源、P2 浏览器、P3 命令和回复实施模板功能。P4 插件运行时可与模板并行，P5 依赖 P4。P6 完成跨阶段安全、诊断、真实环境验收及发布文档。文档发布（模板开发、插件开发、管理员 API）仍在进行中。
