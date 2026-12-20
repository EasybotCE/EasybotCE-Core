# ADR 0002：Bridge 快照使用聚合边界

- 状态：已接受
- 日期：2026-12-06

## 背景

服务器详情需要同时呈现 Bridge 连接、插件画像、扩展能力和玩家摘要。分散查询会放大请求数；单一“大接口”又容易把命令审计、绑定记录和运行状态混在一起。插件离线时页面仍应可用，并显示每个子系统的可信状态。

## 决策

新增服务器作用域聚合快照：

```text
GET /api/v1/servers/{serverId}/bridge
```

返回独立子块：

- `listener`
- `connection`
- `capabilities`
- `profile`
- `extensions`
- `installedPlugins`
- `players`

规则：

- Bridge 离线返回 `200`，服务器不存在返回 `404`，快照自身装配失败才返回 `500`。
- 每个子块带独立 `state` 和 `error`，支持卡片级降级。
- 默认缓存 10 秒；`?refresh=1` 绕过缓存。
- 未知人数和不可用数据对象使用 `null`；画像缺失键不补默认值。成功空集合为 `[]`，并结合子块状态判断。
- `PLAYER_LIST` 完整对象不可用时 `players.items` 为 `null`。
- `extensions` 与 `installedPlugins` 分开。
- 命令执行结果、命令审计、绑定挑战和绑定记录不属于快照。

## 影响

- Bridge 运行时只读入口允许 `GET_SERVER_INFO`、`GET_EXTENSIONS`、`PLAYER_LIST`，独立处理失败、超时和空结果。
- 已核对游戏插件未提供入站 `GET_INSTALLED_PLUGIN`，该块显示不支持；插件发往 Core 的 `INSTALLED_PLUGIN` 不能反向复用。
- API 构造需要接收实际 Bridge 监听地址、TLS 和路径，而不是在处理器中硬编码。
- 前端不能因为单个子块失败而清空整页。
- 真实插件能力未验证前，页面只能显示“能力未知/等待上报”，不能据插件类型推断。

## 验收

- 离线、子块超时和字段缺失的响应有稳定契约。
- 对同一服务器的重复请求在 10 秒内命中缓存，`refresh=1` 绕过。
- 两个服务器共享会话时快照仍只读取路径服务器。
- Go 测试覆盖状态码、缓存、子块降级和数据边界。
## 实施结果

已由 application 聚合服务、服务器作用域 HTTP handler 和 Bridge 只读 RPC 实现。缓存、并发合并、重连隔离、鉴权、子块降级及 callback 行为已有自动化测试；真实插件互通仍待环境验收。精确响应以 [快照 API](../API_BRIDGE_SNAPSHOT.md) 为准。
