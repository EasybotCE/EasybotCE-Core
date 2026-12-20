# Bridge 聚合快照 API

状态：已实现，并通过 Go 单元测试与本地 WebSocket 模拟验证。真实 Minecraft 插件、账号及公网部署仍需环境验收。

## 请求与边界

```http
GET /api/v1/servers/{serverId}/bridge
GET /api/v1/servers/{serverId}/bridge?refresh=1
```

接口使用管理会话鉴权，服务器归属只取路径参数。`refresh=1`、`true` 或 `yes` 强制刷新已完成的 RPC 缓存，不重复发起正在进行的同类查询。响应包含 `Cache-Control: no-store`，浏览器不缓存凭据相关页面请求。

| 情况 | HTTP 状态 | 行为 |
| --- | --- | --- |
| 未登录 | 401 | 拒绝读取 |
| 服务器不存在 | 404 | 返回服务器不存在错误 |
| 在线、离线或子块查询失败 | 200 | 用连接和子块状态表达结果 |
| 数据读取或快照装配失败 | 500 | 返回管理 API 错误 |

离线不等于 HTTP 请求失败，子块超时也不提升成整页错误。命令执行、模拟、诊断、绑定挑战与审计仍使用各自服务器作用域接口。

## 顶层结构

| 字段 | 内容 |
| --- | --- |
| `serverId` | 路径中的服务器 ID |
| `generatedAt` | 本次快照装配时间，UTC RFC3339 |
| `refresh` | 本次是否指定强制刷新 |
| `listener` | Core 实际监听地址、协议与插件配置模板 |
| `connection` | 已认证 Bridge 会话状态 |
| `capabilities` | 插件 identify 声明的能力；缺失为未知 |
| `profile` | `GET_SERVER_INFO` 公开字段 |
| `extensions` | `GET_EXTENSIONS` 返回的扩展 |
| `installedPlugins` | 游戏插件列表查询的支持状态 |
| `players` | 已知在线人数和独立取得的完整玩家列表 |

### listener

```json
{
  "state": "ready",
  "listenAddress": "0.0.0.0:26991",
  "publicTemplate": "ws://<core-host>:26991/bridge",
  "scheme": "ws",
  "path": "/bridge",
  "isWildcard": true,
  "error": null
}
```

bootstrap 注入实际绑定地址及 TLS 状态。TLS 对应 `wss`。模板保留 `<core-host>`，由用户填写游戏服务器可访问的 Core 主机；不使用浏览器 `Host`、通配地址或回环地址猜测公网入口。没有 listener 时为 `unavailable`；地址解析失败附带安全错误消息。

服务器记录的 `address` 用于身份条，不参与 Bridge 拨号或在线判定。插件主动连接 Core。

### connection

使用 Bridge 运行时的 `Status`：`serverId`、`serverName`、`state`、`protocolVersion`、`onlinePlayers`、`playersKnown`，在线时还可能包含 `connectionId`、`pluginVersion`、`serverDescription`、`remoteAddr`、`connectedAt`、`lastSeenAt`、`capabilities`、`lastError`。可选字段未取得时省略。

`state` 为 `online`、`offline` 或 `unavailable`。`onlinePlayers: 0` 只有配合 `playersKnown: true` 才代表已知的零人。玩家增减事件不能独自证明人数完整；完整的 `SERVER_STATE_CHANGED` 玩家快照才把此标记设为真。

### capabilities

```json
{"state":"unknown","items":[],"source":"plugin_identify","error":null}
```

identify 未声明能力时是 `unknown`，不推断为不支持，也不阻止三个基础只读查询。声明的能力转为 `{id,label,state:"supported",source:"plugin_identify"}`；此处表示插件声明，不是运行效果实测。离线时使用连接状态。

### profile、extensions 与 installedPlugins

三个子块共用结构：

```json
{"state":"ready","data":null,"items":[],"source":"GET_EXTENSIONS","error":null,"updatedAt":"2026-12-06T08:00:00Z"}
```

| 字段 | 语义 |
| --- | --- |
| `state` | `ready`、`unknown`、`unsupported`、`offline`、`unavailable`、`timeout` 或 `error`，依子块适用 |
| `data` | 画像对象；其他子块为 `null` |
| `items` | 扩展等列表；成功空结果为 `[]`，失败也必须结合 `state` 判断 |
| `source` | RPC 名称或 `protocol_review` |
| `error` | 安全错误说明；无错误为 `null`，不转发插件原始错误文本 |
| `updatedAt` | 成功查询时间；未取得结果为 `null` |

`profile.data` 仅允许已核对的公开字段：`server_name`、`server_version`、`plugin_version`、`is_command_supported`、`is_papi_supported`、`has_geyser`、`has_floodgate`、`has_skins_restorer`、`is_online_mode`、`debug`、`sync_message_mode`，以及 Legacy 别名 `command_supported`、`papi_supported`、`online_mode`。保留原字段名和布尔 `false`，缺失键不补默认值。前端显示“未上报”。未知画像字段不会透传，避免意外暴露插件凭据。

`extensions.items` 来自 `extensions` 字典或数组。字典按键排序后转换为数组，空字典是合法空结果。插件条目可能包含 `name`、`description`、`author`、`version`、`required_plugins`、`identifier`、`rpc`；`rpc` 可以缺失。

**已核对的游戏插件没有入站 `GET_INSTALLED_PLUGIN` 处理器。** 在线快照将 `installedPlugins.state` 设为 `unsupported`、`source` 设为 `protocol_review`；不发出该 RPC。离线或查询期间断线时该块跟随连接状态。插件向 Core 发起的 `INSTALLED_PLUGIN` 用于查询 Core 扩展，方向和对象不同，不能反向复用。页面保留独立支持状态，不假装已取得游戏插件列表。

### players

```json
{
  "state": "ready",
  "summary": {"online": 2, "listKnown": true},
  "items": [{"player_name":"Alice","player_uuid":"...","bedrock":false}],
  "source": "PLAYER_LIST",
  "error": null
}
```

- `PLAYER_LIST` 回执的字段为 `list`，不是 `players` 或 `count`。
- 成功取得完整列表时，`items` 为数组、`listKnown` 为 `true`，人数取数组长度。成功的空列表才显示“当前没有在线玩家”。
- 列表不可用时 `items: null`、`listKnown: false`。如果 Bridge 已知人数，仍可保留 `SERVER_STATE` 来源的人数；否则 `online: null`。
- `SERVER_STATE_CHANGED` 提供的基础快照不冒充包含 IP、皮肤等字段的完整 `PLAYER_LIST` 对象。

## RPC、缓存与连接隔离

在线时并发查询 `GET_SERVER_INFO`、`GET_EXTENSIONS`、`PLAYER_LIST`，每个 RPC 最多等待 2 秒，各子块独立失败。已认证的 Bridge 会话使用独立 callback ID，插件以 `op: 5`（`CALLBACK`）关联响应。业务字段放在回执顶层。原版协议不传递能力列表，管理接口用 `protocolVersion: 1` 标识该协议。

缓存按服务器 ID、连接 ID、RPC 操作隔离，保存 10 秒。同一键的进行中查询合并；`refresh` 绕过已完成缓存。请求取消不留下可复用的失败缓存。重连使用新连接 ID，过期旧缓存会被清理。装配结束再次核对连接：如果连接已变更或离线，丢弃旧连接结果，不把上一会话的数据展示为当前状态。

Bridge 只读查询入口限制为上述三种操作，拒绝 `RUN_COMMAND`、`SYNC_SETTINGS_UPDATED` 和未实现的插件列表查询。聚合接口不包含令牌、认证 proof 或命令执行能力，不恢复旧 token-only 握手。

## 协议核对与验证

参考仓库 `Easybot/` 仅用于字段和方向核对：LegacyForge `BridgeClient.java`，MCDR 的 `get_server_info.py`、`rpc_handlers.py`、`player_list.py`、`websocket/context.py`，以及 Recovered Bridge 模块。参考源码和 DLL 不作为本功能交付物。

自动化覆盖见：

- `internal/application/bridge_snapshots_test.go`：缓存、强制刷新、并发合并、重连、多服务器隔离、超时、未知能力、字段白名单、空玩家与未知人数、错误脱敏。
- `internal/api/bridge_snapshot_test.go`：会话鉴权、404、离线响应、实际 listener、Host 不可信和 no-store。
- `internal/bridge/snapshot_query_test.go`：本地 WebSocket 原版 Bridge RPC、callback 关联、操作白名单、服务器隔离及取消清理。

上述验证证明 Core 的契约和模拟协议行为。指定插件的实际握手、回执、游戏内消息，以及公网 TLS 仍需真实环境验证。
