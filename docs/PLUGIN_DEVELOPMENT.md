# 插件开发指南

本文面向插件作者，说明 EasyBot Core 插件包结构、宿主 API、权限模型与调试方式。契约字段以 [ASSET_RUNTIME.md](ASSET_RUNTIME.md) 为准。

## 插件包结构

插件可以是目录、ZIP，或带清单元数据的单个 `.js` 文件。

```
my-plugin/
  manifest.json
  main.js
  lib/helper.js
```

```json
{
  "schemaVersion": 1,
  "id": "welcome_bot",
  "name": "入服欢迎",
  "version": "1.0.0",
  "author": "your-name",
  "entry": "main.js",
  "apiVersion": 1,
  "permissions": ["log", "events", "storage", "command"],
  "dependencies": [
    { "id": "core_utils", "version": "^1.2.0", "required": true }
  ],
  "configSchema": {
    "type": "object",
    "properties": { "template": { "type": "string", "title": "欢迎语" } }
  }
}
```

单文件插件在文件头部声明清单：

```js
// easybot-manifest: {"schemaVersion":1,"id":"single","name":"单文件插件","version":"1.0.0"}
module.exports = { loaded: true }
```

约束：

- `id` 仅小写英文字母、数字与下划线，且需以字母开头。
- `apiVersion` 必须为 `1`，其他值安装时拒绝。
- 依赖必须已安装且满足版本约束，否则安装被拒绝；支持 `=`、`>`、`>=`、`<`、`<=`、`^`、`~`。
- 同一 ID 重复安装默认拒绝，升级必须显式声明升级意图且版本必须更高。
- 升级不会自动新增权限：新权限需要管理员在服务器绑定中重新授予。

## 运行模型

- 每个「插件 + 服务器」组合拥有一个独立 Goja VM；同一插件在两个服务器上是两个隔离实例。
- 入口以 CommonJS 模块加载，支持 `module.exports`、`__dirname` 与相对 `require`。
- `require` 被限制在安装目录内，`..`、绝对路径与目录逃逸会被拒绝。
- 每次进入脚本（入口、事件、页面加载、页面动作、命令）都受统一执行超时约束，并且对同一实例串行。
- 连续失败达到阈值会触发熔断，该服务器绑定被撤销；管理员可在服务器工作台重新授权启动。
- 这是同进程隔离，不是操作系统级沙箱，也不提供 OS 级内存限制。不要执行不受信任的第三方代码。

## 权限

清单 `permissions` 只是声明。实际能力取决于该服务器绑定授予的子集——声明与授予的交集才会暴露给脚本。

| 权限 | 接口 | 说明 |
| --- | --- | --- |
| `log` | `logger.debug/info/warn/error` | 每分钟最多 100 条，每条最多 8192 字节 |
| `logs` | `logs.query(options)` | 只读查询当前服务器日志（持久化与内存缓冲合并）；支持级别、组件、关键词、请求 ID、RFC3339 时间范围、分页；`serverId` 参数被忽略并强制使用当前服务器 |
| `events` | `on(event, callback, priority)`, `off(id)` | 订阅服务器事件，必须有服务器身份 |
| `config` | `config.get(key)`, `config.set(key, value)` | 绑定配置命名空间，`configSchema` 提供默认值 |
| `storage` | `storage.get/set/delete` | 插件+服务器私有存储，原子写入，配额受限 |
| `http` | `http.get(url)`, `http.request(method, url, body)` | 默认全部拒绝，仅放行绑定授予的主机 |
| `ui` | `registerPage(id, title, schema, options)` | 注册控制台页面，按服务器隔离 |
| `command` | `registerCommand(id, keyword, options)` | 注册聊天命令 |
| `player` | `player.online()`, `player.trigger(platform, account)` | 只读在线玩家与绑定玩家 |
| `binding` | `binding.isBound(platform, account)` | 只读绑定状态 |
| `query` | `query.server(key)` | 只读 `serverName`/`onlineCount`/`onlinePlayers` |
| `route` | `route.list()` | 只读当前服务器参与（作为来源或目标）的消息连接和玩家连接配置；不含网关密钥 |
| `server` | `server.status()`、`start()`、`stop()`、`restart()`、`console(cmd)`、`sendChat(text)`、`runCommand(player, cmd)`、`backup()`、`backups()`、`restore(file)`、`config()`、`updateConfig(options)`、`upgrade(core, minecraftVersion, versionId)`、`delete(options)`、`install(options)`、`files(path?)`、`readFile(path)`、`writeFile(path, content)`、`modules(kind)`、`setModuleEnabled(kind, name, enabled)`、`deleteModule(kind, name)`、`bridge(refresh?)`、`lockBackup(name, locked)`、`deleteBackup(name)`、`setBackupRetention(days)` | 只作用于插件所在服务器（`install` 创建新托管服务器）；本机启停/备份/恢复/升级/删除异步受理，`config/updateConfig` 读写托管运行配置，安装返回 `jobId/serverId`；托管文件、模块与备份管理仅限本机托管服务器，`bridge` 返回只读 Bridge 聚合快照 |
| `adapter` | `adapter.list()`、`groups(adapterId)`、`members(adapterId, groupId)`、`send(adapterId, peerType, peerId, text)`、`sendMarkdown(adapterId, peerType, peerId, content, reference)`、`sendMedia(adapterId, peerType, peerId, fileInfo, reference)`、`sendCard(adapterId, peerType, peerId, card, reference)`、`uploadMedia(adapterId, peerType, peerId, fileType, url)`、`qq(adapterId, action, params)`、`recall(adapterId, peerType, peerId, messageId)`、`info(adapterId, targetType, targetId)`、`friends(adapterId)`、`onebot(adapterId, action, params)`、`start(adapterId)`、`stop(adapterId)`、`restart(adapterId)`、`test(adapterId)` | 仅限与当前服务器已关联（linked）的适配器与会话；OneBot 动作有白名单；`qq` 为 QQ 官方 Bot 高级管理动作（QQ 群管理、Markdown 素材、频道成员/权限/表情表态/私信/Embed/Ark/媒体上传）；启停/重启异步受理，`test` 同步返回测试结果 |

未授予的接口以惰性桩安装：调用不会抛错也不会产生效果，因此探测可选能力的插件不会在加载期崩溃。

插件只能访问自己所在服务器的数据和配置。所有查询使用运行时注入的服务器身份，脚本不能指定其他服务器。

## 事件

```js
on('server.player.join', function (event) {
  logger.info('玩家进入', event.payload.playerName)
  return true          // 返回 true 表示取消后续处理器
}, 10)                 // 可选优先级，越大越先执行
```

事件信封包含 `id`、`type`、`serverId`、`occurredAt`、`source`、`actor`、`payload`、`requestId`。

当前发布的事件：`bridge.connected`、`bridge.disconnected`、`server.chat`、`server.player.join`、`server.player.leave`、`adapter.message.received`、`adapter.notice.received`、`adapter.request.received`、`route.applied`、`server.process.started`、`server.process.stopped`、`server.process.failed`、`command.before_execute`、`command.after_execute`。

- `adapter.notice.received` / `adapter.request.received` 来自 OneBot 11 的群/私聊通知与请求事件，以及 QQ 官方 Bot 的群通知/入群申请；携带解析后的字段和可选的原始 `raw`（QQ 群事件包含 `group_openid`、成员/操作者、`join_request_id`、验证消息等）。原始 JSON 超过 32 KiB、格式无效或使序列化后的事件超过 65,535 字节时，仅投递解析字段。收件箱在消费确认后清空事件正文。通知和请求只投递给与对应会话关联且启用的服务器。它们不进入命令、消息转发或 AI 对话链路。
- `route.applied` 在路由拓扑成功应用后向变更前后两份拓扑涉及的每台服务器各发送一次，包括失去最后一条连接的服务器，负载包含 `revision` 与 `connections` 数量；插件收到后可按需重新调用 `route.list()`。
- `server.process.started` / `stopped` / `failed` 来自本机托管进程，负载包含 `state`、`pid`、`error`、`at`；`failed` 表示非零退出或启动后的异常退出。

- 投递要求事件带可信服务器身份；无服务器身份的事件不会投递给插件。
- 每个插件+服务器最多 128 个订阅。
- 处理器抛错会被隔离并计入熔断计数，不影响其他插件。

## 命令

```js
registerCommand('ping', 'ping', {
  match: 'exact',            // exact 或 regex
  prefix: '/',               // 命令前缀，留空表示匹配整条消息
  permission: 'all',         // all、admin、owner
  alias: ['pong'], // 最多 16 个别名，单个不超过 64 个 UTF-8 字节
  handler: function (input) {
    return 'pong: ' + input.args.join(' ')
  }
})
```

- `prefix` 会在匹配前剥离，缺省为空表示不需要前缀；与数据库命令使用同一前缀语义。
- 命令在数据库命令之前匹配；同一服务器上第一个匹配的插件命令会执行。
- 返回字符串会作为回复发送；返回其他类型只记录在事件与日志中，不会进入聊天。
- 每个插件+服务器最多 32 个命令。
- 插件停用或禁用后，命令注册同时撤销。

## 页面

```js
registerPage('status', '运行状态', {
  type: 'object',
  fields: [
    { name: 'note', type: 'string', label: '备注', default: 'hello' }
  ]
}, {
  menu: '扩展',
  load: function (req) {
    return { serverId: req.serverId, note: storage.get('note') }
  },
  actions: {
    save: function (req) {
      storage.set('note', req.input)
      return { saved: req.input }
    }
  }
})
```

- 页面按服务器隔离，只有该服务器实例运行时才可访问。
- `schema` 用 `fields` 数组或 JSON Schema `properties` 描述表单，支持 `string`、`boolean`、`number`、`integer`、`select`。
- `load` 与 `actions` 都受执行超时约束，返回值必须是可 JSON 序列化的值且不超过 1 MiB。
- 页面动作的 `input` 是前端提交的 JSON；`serverId` 由宿主注入，脚本不能改写。

## 网络

```js
var response = http.get('https://api.example.com/status')
logger.info(response.status, response.body)
```

- 即使授予了 `http` 权限，也必须由管理员在绑定中填写主机白名单；空白名单等于全部拒绝。
- 只允许 `http`/`https`，拒绝带凭据的 URL、私网与回环地址、非公网 DNS 解析结果。
- 仅允许默认端口 HTTP 80 和 HTTPS 443。重定向目标也必须命中白名单，禁止 HTTPS 降级到 HTTP，第三次重定向会被拒绝。
- 响应体上限 2 MiB，请求超时 10 秒。

## 配置与存储

- `config` 读取绑定配置与 `configSchema` 默认值，写入落在绑定命名空间。
- `storage` 是插件私有数据，按「插件 + 服务器」分开存储，原子写入。
- 存储键最多 128 字节，单值最多 64 KiB，键数量上限 256，总配额 1 MiB。
- 卸载插件时其数据目录一并删除。

## 日志查询

`logs` 权限提供只读日志查询，固定按插件运行所在服务器过滤；脚本传入的 `serverId` 不会生效。未授予权限时 `logs.query` 为惰性桩，返回空页。

```js
var page = logs.query({
  levels: ['warn', 'error'],   // 也可用 level: 'warn' 或逗号分隔字符串
  component: 'bridge',         // 日志来源，可选
  query: '连接失败',            // 关键词（也可用 q）
  requestId: 'req-1',          // 请求 ID，可选
  from: '2027-01-01T00:00:00Z', // RFC3339，可选
  to: '2027-01-02T00:00:00Z',   // RFC3339，可选
  limit: 50,                   // 默认 100，范围 1–200
  offset: 0                    // 非负整数
})
// => { items: [{ id, time, level, source, message, requestId? }], total, limit, offset }
```

- 级别仅接受 `debug`、`info`、`warn`、`error`；`query` 与 `q` 同时出现时优先 `query`。
- 结果合并已持久化日志与尚在内存缓冲中的日志；日志按 Core 现有规则脱敏，但可能包含当前服务器相关上下文，仍应仅向可信插件授予 `logs`。
- 参数非法（未知级别、超出范围的 limit、非 RFC3339 时间、from 晚于 to 等）会返回错误，不会静默忽略。

## 路由、服务器生命周期与 QQ/OneBot 管理

以下接口均绑定插件运行所在服务器的身份，脚本不能传入其他服务器 ID，也不返回凭据或网关密钥。未授予对应权限时安装惰性桩（返回空数组或无效果），不会在加载期抛错。

```js
// route 权限：当前服务器作为来源或目标的连接（消息/玩家），不含网关密钥。
var routes = route.list()

// server 权限：状态查询与受控操作。本机托管服务器使用进程控制台；
// 远程接入服务器只能通过 Bridge 发送聊天或执行指令。
var status = server.status()             // {serverId,name,enabled,managed,bridge?,instance?}
server.start()                           // 仅托管服务器，异步受理 {accepted:true,async:true}
server.stop()
server.restart()
server.console('list')                   // 托管：写入进程 stdin；远程：Bridge RUN_COMMAND（控制台身份）
server.sendChat('来自插件的公告')         // Bridge SEND_TO_CHAT
server.runCommand('Alice', 'say hi')     // Bridge RUN_COMMAND，指定玩家/控制台
server.backup()                          // 仅托管服务器，异步停服备份 {accepted:true,async:true}
server.backups()                         // [{name,locked,size,createdAt}]
server.restore('20260101T...Z.zip')      // 仅托管服务器，异步恢复备份（需服务已停止/由恢复流程停止）
server.config()                          // 托管运行配置：core、minecraftVersion、minMemoryMb、maxMemoryMb、jvmArgs 等
server.updateConfig({minMemoryMb: 1024, maxMemoryMb: 4096, jvmArgs: ['-Dfile.encoding=UTF-8']}) // 返回新配置与 requiresRestart:true
server.upgrade('paper', '1.21.4', '1.21.4-build-id') // 按上游版本目录中的构建 ID 异步升级
server.delete({deleteFiles: false})      // 异步删除当前托管服务器；deleteFiles=true 同时删除目录
server.install({                         // 创建并启动新的托管安装任务，返回 {jobId, serverId}
  name: '新服务器', subdirectory: 'new-server', core: 'paper', minecraftVersion: '1.21.4',
  version: { id: '...', core: 'paper', minecraftVersion: '1.21.4', downloadUrl: 'https://...' },
  javaVendor: 'temurin', minMemoryMb: 1024, maxMemoryMb: 4096, jvmArgs: [], eulaAccepted: true
})
// 以下仅本机托管服务器可用；路径相对服务器根目录，文件读写与模块变更需重启服务端生效。
server.files('')                         // {path, entries:[{name,path,isDir,size,modifiedAt}]}，省略参数为根目录
server.readFile('server.properties')     // {path,size,content,modifiedAt}，仅文本配置文件，≤512 KiB
server.writeFile('server.properties', 'difficulty=hard') // 原子写入文本配置文件
server.modules('plugins')                // [{name,directory,enabled,size,modifiedAt,meta?}]；Fabric/Forge/Quilt 等用 'mods'
server.setModuleEnabled('plugins', 'Demo.jar', false)     // 通过 .disabled 后缀禁用
server.deleteModule('plugins', 'Old.jar')                 // 删除单个 jar/zip 文件
server.bridge(true)                      // 只读 Bridge 聚合快照；true 强制刷新，省略或 false 使用短期缓存
server.lockBackup('20260101T000000Z.zip', true) // 锁定/解除锁定备份，锁定后拒绝删除
server.deleteBackup('20260101T000000Z.zip')     // 删除未锁定备份
server.setBackupRetention(5)             // 备份保留数量，1–100

// adapter 权限：仅限与当前服务器已建立关联的适配器与会话。
var adapters = adapter.list()            // [{id,name,type,enabled,status?}]，type 为 Onebot11/QQBot
adapter.groups(adapterId)                // 平台群/频道目录（qqbot 仅频道列表）
adapter.members(adapterId, groupId)      // 仅 group 会话，需该群关联当前服务器
adapter.send(adapterId, 'group', groupId, '消息') // 返回平台消息 ID
adapter.recall(adapterId, 'group', groupId, messageId)
adapter.info(adapterId, 'group', groupId) // 另支持 guild、channel（QQ 官方 Bot）
adapter.friends(adapterId)               // 仅 OneBot 11
adapter.onebot(adapterId, 'get_status', {}) // 白名单动作，仅 OneBot 11
adapter.start(adapterId)                 // 异步启动/恢复连接 {accepted:true,async:true}
adapter.stop(adapterId)                  // 异步停止
adapter.restart(adapterId)               // 异步重启
adapter.test(adapterId)                  // 同步验证连接参数与鉴权
adapter.sendMarkdown(adapterId, 'group', groupId, '# 标题', reference?)   // QQ 官方 Bot，msg_type=2
adapter.sendMedia(adapterId, 'group', groupId, fileInfo, reference?)      // QQ 官方 Bot，msg_type=7
adapter.sendCard(adapterId, 'group', groupId, {type:'tuwen', content:{...}}, reference?) // msg_type=8
adapter.uploadMedia(adapterId, 'group', groupId, 1, 'https://example.com/a.png') // URL 上传返回 {fileInfo,fileUuid,ttl}
adapter.qq(adapterId, 'guildMembers', {guildId: 'g1', limit: 100}) // QQ 官方 Bot 高级动作，见下
adapter.qq(adapterId, 'groupBotState', {groupId: groupId})         // 群机器人状态/权限
adapter.qq(adapterId, 'groupJoinRequests', {groupId: groupId, limit: 20}) // 入群申请列表
adapter.qq(adapterId, 'approveGroupJoinRequest', {groupId: groupId, memberOpenid: memberId, op: 'approve', joinRequestId: 'jr1'})
adapter.qq(adapterId, 'joinApprovalStrategies', {limit: 20}) // 入群自动审批策略列表
adapter.qq(adapterId, 'createJoinApprovalStrategy', {groupOpenids: [groupId], isEnable: 'on', remark: '自动审批'})
adapter.qq(adapterId, 'updateJoinApprovalStrategy', {strategyId: 'st1', isEnable: 'off'})
adapter.qq(adapterId, 'updateJoinApprovalWhitelist', {strategyId: 'st1', op: 'add', whitelistUsers: ['123456789']})
adapter.qq(adapterId, 'groupBlacklist', {groupId: groupId})       // 群黑名单（平台内邀）
adapter.qq(adapterId, 'getGroupRestrictChatSetting', {groupId: groupId}) // 群禁言状态
adapter.qq(adapterId, 'setGroupRestrictChatSetting', {groupId: groupId, members: [{op: 'add', memberOpenId: memberId, muteExpireAt: '2027-01-02T00:00:00+08:00'}]})
adapter.qq(adapterId, 'uploadMarkdownImage', {fileName: 'a.png', dataBase64: '...'}) // 返回 {imageId,url,ttl,previewUrl}，url 可写入 Markdown
adapter.qq(adapterId, 'markdownImages', {cursor: ''})
adapter.qq(adapterId, 'deleteMarkdownImage', {imageId: 'img1'})
```

- `server.start/stop/restart/backup/restore/upgrade/delete` 与 `adapter.start/stop/restart` 返回 `accepted: true` 表示请求已提交到后台，不代表操作完成；请随后用 `server.status()` / `adapter.list()` 轮询，或订阅 `server.process.*` 事件。异步操作失败写入 Core 日志。远程接入服务器或未启用服务器会被立即拒绝。
- `server.config` / `server.updateConfig` 读写托管服务器内存范围（512–262144 MiB）与 JVM 参数（最多 64 项、单项 ≤200 字节、不含换行/NUL），保存后提示需重启生效；不返回 Bridge token 或绝对路径。
- `server.upgrade` 按 `(core, minecraftVersion, versionId)` 在上游版本目录中解析构建并执行升级，仅支持可直接替换 server.jar 的核心。Quilt、Forge、NeoForge 和脚本型实例会在停服前拒绝升级。版本解析与升级在后台完成，失败写入 Core 日志。`server.install` 需要提供完整 `version` 对象（含 `id`/`core`/`minecraftVersion`/`downloadUrl`），下载地址仍受核心上游域名限制，调用同步返回 `jobId` 与 `serverId`。
- `server.delete` 仅适用于本机托管服务器；`deleteFiles: true` 会删除服务器目录，属于高风险操作，仅授予 `server` 权限的插件可调用。
- `server.backups` 与 `server.restore` 仅限本机托管服务器；恢复前会校验备份文件存在且为单个 `.zip` 文件名。备份与恢复会先停止服务器，可能耗时较长。
- `server.files`、`readFile`、`writeFile`、`modules`、`setModuleEnabled`、`deleteModule`、`lockBackup`、`deleteBackup`、`setBackupRetention` 仅适用于本机托管服务器，远程接入会立即拒绝。文件路径拒绝 `..`、绝对路径、盘符、空字节与符号链接；只能编辑白名单文本扩展名（`.yml/.yaml/.json/.toml/.properties/.txt/.conf/.cfg/.ini/.md/.log/.sh/.bat/.cmd/.env/.xml`），读取与写入上限 512 KiB，内容必须为 UTF-8。模块操作仅接受 `plugins`/`mods` 与 `.jar`/`.zip`（含 `.disabled`），通过改名启停，不修改文件内容；模块上传仍只通过管理 HTTP API/工作台。
- `server.bridge(refresh?)` 对远程与托管服务器均可用，返回与 `/api/v1/servers/{serverId}/bridge` 相同的只读聚合快照（连接、能力、画像、扩展、玩家），不包含 Bridge token；`refresh: true` 会触发上游只读查询，受插件 VM 2 秒执行超时约束，慢服可能超时，建议优先使用缓存读取。
- `server.lockBackup`、`deleteBackup`、`setBackupRetention` 仅限本机托管服务器；备份名必须是单个 `.zip` 文件名，已锁定备份拒绝删除，保留数量范围 1–100。
- `server` 权限允许修改当前服务器目录文件与删除服务器目录，属于高权限；请仅在信任插件且逐项授权后启用。
- `adapter.test` 同步返回测试结果，受插件 VM 执行超时（默认 2 秒）约束，网络较慢时可能超时。
- `server.console` 在托管服务器上要求进程正在运行；在远程服务器上通过 Bridge 执行，等待插件回执。单条指令最多 1000 字节且不能包含换行。
- `adapter.list` 只列出至少有一条会话关联到当前服务器的适配器；`groups`、`friends`、`info`（guild/channel）以及适配器连接控制要求适配器已关联当前服务器；`members`、`send`、`sendMarkdown`、`sendMedia`、`sendCard`、`uploadMedia`、`recall` 以及 `info`（group）还要求目标群/会话本身关联当前服务器。
- `sendMarkdown`/`sendMedia`/`sendCard`/`uploadMedia` 仅支持 QQ 官方 Bot；`sendMedia`、`sendCard`、`uploadMedia` 仅支持群聊/单聊，`sendMarkdown` 另支持频道。`uploadMedia` 当前只支持公网 URL 上传，返回 `fileInfo` 供 `sendMedia` 使用；`sendCard` 校验 `tuwen` 卡片的标题/描述/https 链接限制。群与单聊上传的文件不可跨场景使用。
- `adapter.qq(adapterId, action, params)` 支持 QQ 官方 Bot 高级动作：QQ 群管理 `groupBotState`、`groupAnnounces`、`groupJoinRequests`、`approveGroupJoinRequest`、`joinApprovalStrategies`、`createJoinApprovalStrategy`、`updateJoinApprovalStrategy`、`deleteJoinApprovalStrategy`、`executeJoinApprovalStrategy`、`updateJoinApprovalWhitelist`、`groupBlacklist`、`modifyGroupBlacklist`、`getGroupRestrictChatSetting`、`setGroupRestrictChatSetting`；Markdown 素材 `uploadMarkdownImage`、`markdownImages`、`deleteMarkdownImage`；以及频道/私信/媒体 `guildMembers`、`guildMember`、`getChannelPermissions`、`setChannelPermissions`、`addReaction`、`removeReaction`、`reactionUsers`、`createDM`、`sendDM`、`deleteDM`、`sendEmbed`、`sendArk`、`sendMediaUrl`、`uploadMediaUrl`、`uploadMediaBinary`、`uploadMediaChunked`。参数与结果字段见 [API 手册](API_CALLS.md) 的 `/adapter/{id}/qq`；参数带 `peerType`+`peerId` 时还要求该会话关联当前服务器。当前阶段仅将 QQ 群机器人与 Markdown 素材纳入验收范围，频道能力不作为本阶段验收范围。
- OneBot 11 白名单动作：`get_login_info`、`get_status`、`get_version_info`、`get_group_list`、`get_group_info`、`get_group_member_list`、`get_group_member_info`、`get_friend_list`、`get_stranger_info`、`send_group_msg`、`send_private_msg`、`send_msg`、`delete_msg`、`set_group_ban`、`set_group_kick`、`set_friend_add_request`、`set_group_add_request`。其他动作会被拒绝。
- 所有接口都受插件 VM 单次执行超时（默认 2 秒）约束；耗时较长的平台请求可能超时失败，服务器与适配器的连接控制已改为异步受理以避免阻塞。
- 仍未向插件开放路由拓扑写入/校验/应用、网关会话控制、远程地址或市场安装（当前无市场和受信任来源配置）；这些能力仍通过管理 HTTP API 完成。`extensions` 等插件实现状态与真实平台权限仍需按前述边界验证。

## 调试

1. 导入插件后，在服务器工作台选中该插件，勾选所需权限、填写网络白名单与配置，点击「保存授权并启用」。
2. 在插件详情查看声明的权限、依赖、配置 schema、当前事件订阅与最近日志。
3. 触发对应事件或命令后，回到详情核对日志与订阅。
4. 出现故障隔离时，详情与服务器工作台会显示失败次数与原因；确认修复后点击「重新授权启动」。

日志会脱敏常见凭据，默认不记录消息正文。

## 已知限制

- 不兼容 V8 私有宿主对象与 ES Module 动态导入语义。
- 不支持 `.ezbot` 加密归档；格式与密钥来源未确认。
- 不支持未经验证的远程插件市场。
- 同进程运行时不能防御恶意代码的 CPU 或内存耗尽，仅能强制超时、限制数据配额并熔断；生产环境不要加载来源不明的插件。
