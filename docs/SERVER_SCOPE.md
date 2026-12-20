# 服务器优先管理：数据契约与当前实现

> 当前管理台使用 [ADR 0006](adr/0006-console-information-architecture.md) 的九项导航。服务器工作台管理单服配置，群聊详情管理成员，互通管理消息关系，数据中心提供跨服只读查询。

Bridge 在线状态来自当前进程的连接。未上报玩家列表时在线状态未知。自动化测试使用模拟客户端，真实 Minecraft 插件和社交平台需要单独验收。

## 数据归属与运行规则

- 适配器、平台发现的群和频道独立存在；适配器侧只保存发现与会话基本资料（适配器、会话类型、会话 ID、名称、更新时间），不保存启用、命令开关或允许命令，群聊保留策略由独立接口管理。`server_social_groups` 维护服务器与会话的多对多关联，每条关联独立保存 `enabled`、`commandsEnabled` 和 `allowedCommands`。
- 命令与命令身份使用记录顶层的 `serverId`，不能在更新时转移归属。命令只能引用同一服务器的身份；会话允许列表只能引用当前服务器的命令。
- 一个群、频道或私聊可关联多台服务器。每个服务器关联分别保存会话启用、命令启用与允许命令，不同服务器之间互不覆盖。
- Bridge 事件由已认证连接确定服务器 ID；运行时仅读取该服务器下已启用的配置，并确认事件会话已关联到该服务器。禁用服务器或关联时不执行命令；不回退全局命令。
- 既有 sync-rules 的双向聊天转发也检查目标服务器及其启用关联；只配置旧规则而未关联的服务器不会收发。聊天转发不要求开启命令消费。
- 命令按服务器范围查询，用户冷却、会话冷却及每分钟限额互相独立。执行审计写入 `serverId`，跨服务器查询不会混入其他服务器的数据。
- 绑定挑战、绑定记录、玩家进入校验与 Bridge 账号查询都带服务器归属。一个账号在每台服务器的绑定上限独立设置，默认 2，可设置范围 1–32。
- 群内绑定根据验证码的服务器检查当前适配器、会话类型、会话 ID 的启用关联；不依赖该群的命令消费方。共享群可以完成另一台关联服务器的绑定，关闭命令开关也不阻止合法绑定。未关联、禁用关联、禁用服务器、过期或重复验证码均不能确认绑定。
- 管理员确认绑定是受管理会话保护的显式操作，按路由服务器校验验证码；该操作不将管理员输入的群 ID 当作真实平台事件。
- 删除服务器会清理其会话关联、绑定策略、命令与身份、绑定和未完成挑战，保留审计；删除适配器也清理其服务器会话关联。删除被允许列表引用的命令仍返回 409，需先移除引用。

数据库当前版本为 21。版本 19 移除旧社交账号唯一限制，版本 20 增加查询索引，版本 21 修复残留的双列唯一限制并增加按服更新时间索引。版本 18 增加 `workspace_state` 和 `workspace_audit`，保留原有绑定、会话关联和互通记录。版本 13 增加服务器归属和会话/绑定策略表；14 将玩家平台唯一性改为每服务器唯一；15 曾增加会话唯一命令消费方索引；16 移除此限制，允许共享会话各自在服务器范围内配置；17 删除适配器侧的会话启用、命令开关、允许列表和群启用凭据表，适配器目录只保留发现与会话基本资料。旧全局命令不会自动分配或执行。管理员可在目标服务器的命令页查看、编辑并确认迁入，默认停用。已归属记录不可转移。放弃迁移需要确认，操作保留审计，详见[迁移接口](API_CALLS.md#旧命令迁移)。

已移除的旧路径：`PUT /api/v1/social/groups/{adapterId}/{peerType}/{peerId}` 不再注册，群内 @机器人 发送“启用”也不再切换任何开关；群与频道必须先由适配器发现，再在服务器详情建立并启用关联。

## 服务器记录与 Bridge 接入

- 服务器记录保存游戏服务器名称、`address`、启用状态、绑定验证和拒绝提示等管理信息。
- `address` 是服务器身份和备注字段，不参与 Bridge 连接状态判断，也不是 EasybotCE 的拨号目标。
- EasybotCE 是 Bridge 服务端，Minecraft 插件主动连接 Core。Bridge 监听地址、端口、TLS 和路径是 Core 全局配置，不写入服务器记录。
- 服务器记录中的 Bridge token 用于插件认证；每台服务器各自生成独立令牌，列表与详情响应不回显，页面通过“查看当前令牌”显式读取，也可轮换。
- Bridge 在线、离线、未运行时分别表达为实际连接状态；不能仅凭 `enabled` 推断在线。

## 现有 HTTP 接口

所有接口使用管理会话 Cookie。下列 `{serverId}` 都必须是已有服务器；不存在时返回 404。请求体的服务器 ID 不覆盖路由归属。

| 方法与路径 | 行为 |
| --- | --- |
| `GET /api/v1/servers` | 服务器记录列表，每条附带 `bridge` 实时状态；没有 Bridge 运行时则状态为 `unavailable` |
| `GET /api/v1/servers/{serverId}` | 服务器详情及 Bridge 状态 |
| `PUT /api/v1/servers/{serverId}` | 更新当前服务器的名称、detail 和 enabled；省略 token 保留已有值 |
| `GET /api/v1/servers/{serverId}/token` | 读取当前服务器令牌；历史记录缺令牌时就地补齐，不轮换、不断开会话 |
| `POST /api/v1/servers/{serverId}/token` | 轮换 Bridge token 并断开当前会话 |
| `GET /api/v1/servers/{serverId}/groups` | 平台已发现会话及当前服务器的独立关联设置，也返回已关联私聊 |
| `PUT /api/v1/servers/{serverId}/groups/{adapterId}/{peerType}/{peerId}` | 保存关联、会话开关及允许命令；`linked:false` 解除关联 |
| `PUT /api/v1/servers/{serverId}/private-accounts/{adapterId}/{accountId}` | 用 `{"enabled":true}` 关联并启用私聊命令；false 停用 |
| `GET/POST /api/v1/servers/{serverId}/commands` | 查询或创建当前服务器的命令 |
| `GET/PUT/DELETE /api/v1/servers/{serverId}/commands/{id}` | 查询、修改或删除命令；不允许操作其他服务器的命令 |
| `GET/POST /api/v1/servers/{serverId}/records/{kind}` | 当前服务器的 `commands` 或 `command-identities` 列表/创建 |
| `GET/PUT/DELETE /api/v1/servers/{serverId}/records/{kind}/{id}` | 当前服务器的命令或身份记录读写 |
| `POST /api/v1/servers/{serverId}/commands/{id}/simulate` | 对已保存命令进行只读模拟，直接接收规范化事件 |
| `POST /api/v1/servers/{serverId}/commands/validate` | 校验 `{ "detail": "文本命令 JSON 字符串" }`，不保存 |
| `POST /api/v1/servers/{serverId}/commands/simulate` | 已保存命令或草稿模拟 |
| `POST /api/v1/servers/{serverId}/commands/diagnose` | 诊断当前服务器的命令及匹配冲突 |
| `GET /api/v1/servers/{serverId}/commands/audit` | 当前服务器最近 200 条命令审计 |
| `GET /api/v1/servers/{serverId}/bindings` | 当前服务器的绑定列表 |
| `POST /api/v1/servers/{serverId}/bindings/challenges` | 创建挑战，请求包含 `playerUuid`，可选 lifetimeSeconds/maxAttempts |
| `POST /api/v1/servers/{serverId}/bindings/confirm` | 管理员确认该服务器挑战，包含 code/platformType/accountId，可选 displayName |
| `DELETE /api/v1/servers/{serverId}/bindings/{id}` | 仅解除当前服务器的绑定 |
| `GET /api/v1/servers/{serverId}/bindings/audit` | 当前服务器的绑定审计 |
| `GET/PUT /api/v1/servers/{serverId}/bindings/settings` | 读取或保存 `{ "maxPlayersPerAccount": 2 }`；1–32 有效，小于 1 时恢复默认 2，大于 32 时使用 32 |

工作台补充路由见 [API 说明](API_CALLS.md)。命令的 `conversations` 按 `adapterId`、`peerType`、`peerId` 三元组限定关联会话。按服设置支持 `requireBinding`、`lifetimeSeconds`（60 至 1800）、`maxAttempts`（1 至 10）、`kickMessage` 及四种结果提示。名单以 UUID 或 `name:玩家名` 标识，忽略已过期的项，黑名单优先。

解除关联会中断该关系的消息转发，引用本服的保留策略在重新关联或修订前无法执行。原规则与策略仍保留。`onebot11` 与 `qq` 统一为数字 QQ 身份。`qqbot` 使用 OpenID，不能用数字 QQ 号替代。平台未知的记录不自动分配。

当前快照路由

| 方法与路径 | 状态 | 说明 |
| --- | --- | --- |
| `GET /api/v1/servers/{serverId}/bridge` | 已实现 | Bridge 聚合快照；契约见 [API Bridge 快照](API_BRIDGE_SNAPSHOT.md) |

关联示例：

```json
{
  "linked": true,
  "enabled": true,
  "commandsEnabled": true,
  "allowedCommands": ["当前服务器的命令 ID"]
}
```

空允许列表表示允许当前服务器所有符合自身权限和范围的命令。平台目录仍通过 `GET /api/v1/social/groups?adapterId=...` 发现；该目录不是服务器命令配置的来源。群与频道必须先由平台发现/观测；私聊可直接建立关联。

旧全局命令校验/模拟/诊断/审计、通用记录接口中的命令和身份读写，以及旧全局绑定接口返回 410；调用方应改用上述服务器路径。

## 验证范围

HTTP/SQLite 回归覆盖两台服务器共用群、跨服务器读写/身份/绑定拒绝、伪造事件归属、私聊无发现记录、缺少服务器、旧入口停用、限额/冷却/审计隔离、共享群独立验证码确认和父记录删除清理。Bridge 验证使用本地协议客户端，平台发送使用模拟 HTTP/事件。

模拟与诊断不发送、不写执行审计、不消耗冷却，也不读取另一实时实例的内存限流状态；它们验证静态配置、关联、权限、参数和匹配结果。

MySQL/PostgreSQL 合约通过 `EASYBOT_TEST_DATABASE_DSN` 选择专用测试库，未配置时明确跳过。真实 QQ/OneBot 账号、Minecraft 插件和游戏服互通不由这些自动化结果证明，仍需各自验收。