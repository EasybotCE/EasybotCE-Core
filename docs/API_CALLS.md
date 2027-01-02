# EasyBotCE API 调用手册

本文说明当前 Core 中可调用的管理 HTTP API，以及 Minecraft 插件连接 Core 所用的 EasyBot Bridge 1.7.x WebSocket 协议。接口说明以当前路由和运行时代码为准；不代表尚未实现的 Minecraft 插件本体，也不替代真实服务端互通验收。目标页面结构和 Bridge 聚合快照设计见 [WebUI 设计规格](WEBUI.md)、[API Bridge 快照](API_BRIDGE_SNAPSHOT.md) 与 [ADR 0001](adr/0001-server-detail-workspace.md)。聚合快照已实现，字段、缓存和插件查询支持边界以快照契约为准。

## 1. 地址与传输

| 服务 | 默认地址 | 用途 |
| --- | --- | --- |
| 管理 WebUI / HTTP API | `http://<core-host>:5001` | 管理登录、服务器与同步规则配置、状态查看 |
| Minecraft Bridge | `ws://<core-host>:26991/bridge` | Minecraft 插件与 Core 的长连接 |

配置文件中的 `server.address` 和 `bridge.address` 分别控制监听地址。Bridge TLS 独立于管理站点 TLS：配置 `bridge.tls.certificate` 与 `bridge.tls.privateKey` 后，插件使用 `wss://<core-host>:26991/bridge`。默认配置未启用 TLS；跨不可信网络连接必须使用 TLS，并通过防火墙限制可访问范围。`0.0.0.0` 是服务端绑定地址，不是客户端应连接的主机名。

管理 API 的 JSON 请求使用 `Content-Type: application/json`，请求体最大 1 MiB。除健康检查、登录和会话检查等明确公开的路径外，`/api/v1/*` 需要管理登录 cookie；Bridge 使用单独的服务器令牌，不使用管理 cookie。

写请求（POST、PUT、PATCH、DELETE）携带 Origin 时须与当前请求的协议、主机名和有效端口匹配。HTTP 80 和 HTTPS 443 可省略端口。反代可配置 `EASYBOT_PUBLIC_ORIGIN`，详见[部署说明](开发说明.md#反向代理)。来源不符返回 403。非空请求体须声明 JSON 类型；插件导入、模板 ZIP 导入、模板草稿上传、托管模块上传以及适配器媒体上传（`media-file`、`markdown-image`）使用带 boundary 的 multipart/form-data。类型错误返回 415。

启动横幅、`GET /api/v1/health` 返回的 `version` 与 `GET /api/v1/app/info` 的 `data.app.version` 共用带 v 前缀的版本号，开发默认值为 `v0.1.2-dev.0`。

## 2. 管理 API 登录

首次启动后，使用 `config.json` 中的 `auth.password` 登录。成功响应会设置 `HttpOnly`、`SameSite=Strict` 的 `easybot_session` cookie，有效期 7 天。建议让 HTTP 客户端自动保存并回送 cookie；当前 API 不接受 Bearer token 鉴权。

```sh
BASE=http://127.0.0.1:5001

curl -i -c cookies.txt \
  -H 'Content-Type: application/json' \
  -d '{"password":"<管理密码>"}' \
  "$BASE/api/v1/auth/login"

curl -b cookies.txt "$BASE/api/v1/auth/session"
```

成功登录返回 `200 {"authenticated":true}`。错误密码返回 `401`；同一来源在 5 分钟窗口内最多 10 次登录尝试，超限返回 `429` 和 `Retry-After`。退出使用 `POST /api/v1/auth/logout`，成功返回 `204`。

可匿名调用 `GET /api/v1/health`、`GET /api/v1/setup/status`、`GET /api/v1/auth/session` 和 `POST /api/v1/auth/login`。`GET /api/v1/app/info`、`GET /api/v1/dashboard/data` 及其余管理 API 均需 cookie。

## 3. Minecraft 服务端记录与令牌

Bridge 只接受已创建且 `enabled: true` 的 `servers` 记录。创建记录时，`detail` 是一个 JSON 字符串；Core 会为**每台服务器单独生成**一把随机 Bridge token，不同服务器之间的 token 互不相同。令牌不在服务器列表或详情响应中回显，需要通过令牌端点读取，分别填入插件的 `server_id` 与本地共享密钥配置。不要把 token 放入日志、聊天或公开问题报告。

```sh
curl -b cookies.txt -H 'Content-Type: application/json' \
  -d '{"kind":"servers","name":"生存服","detail":"{}","enabled":true}' \
  "$BASE/api/v1/records"
```

典型响应（时间和 ID 示例，`detail` 中不含 token）：

```json
{
  "id": "<server-record-id>",
  "kind": "servers",
  "name": "生存服",
  "detail": "{}",
  "enabled": true,
  "createdAt": "2026-01-01T00:00:00Z",
  "updatedAt": "2026-01-01T00:00:00Z"
}
```

注意：`detail` 的外层类型是字符串，字符串内容才是 JSON。更新服务器记录可使用 `PUT /api/v1/records/servers/{id}`，请求包含 `name`、`detail` 和 `enabled`。如果更新 detail 时省略 token，Core 会保留原 token；停用记录或更换 token 会撤销当前连接。

查看当前服务器令牌（只读，不轮换、不会断开连接）：

```sh
curl -b cookies.txt "$BASE/api/v1/servers/<server-record-id>/token"
```

返回 `200 {"serverId":"...","token":"<当前令牌>"}`，并带 `Cache-Control: no-store`。历史记录若缺少令牌，该端点会就地生成并保存，使每台服务器始终有独立令牌。管理员也可以轮换令牌：

```sh
curl -b cookies.txt -X POST "$BASE/api/v1/servers/<server-record-id>/token"
```

返回 `200 {"serverId":"...","token":"<新令牌>"}`。轮换成功后当前 Bridge 会话立即断开，插件必须改用新令牌重新连接。删除服务器前需先移除引用它的路由，包括已停用的连接。删除远程服务器记录使用 `DELETE /api/v1/records/servers/{id}`，同时关闭现有连接。托管服务器必须通过 `DELETE /api/v1/managed-servers/{serverId}` 删除，请求体包含 `{"confirm":true,"deleteFiles":false}`。管理器先停服，只有显式传入 `deleteFiles: true` 才会移除文件。

AI 模型配置拆分为供应商与模型两类记录，复用通用 records API。

- 供应商：`ai-providers` 类型（路径写法 `records?kind=ai-providers`、`records/ai-providers/{id}`）。`detail` 为 JSON 字符串，包含 `provider`（预置 `openrouter` / `gemini` / `xai` / `groq` / `mistral` / `together` / `volcengine` / `minimax` / `qianfan` / `stepfun` / `baichuan` / `fireworks` / `deepinfra` / `perplexity` / `cerebras` 或 `custom`，也兼容 `openai` / `kimi` / `deepseek` / `glm` / `qwen` / `siliconflow` 等其余合法标识）、`baseUrl`、`apiKey`、`apiKeyConfigured`、`clearApiKey`。`baseUrl` 必须是合法的 http(s) 基础地址，不接受查询参数、片段或用户信息；`custom` 仅支持以 `/v1` 结尾的 OpenAI 兼容基础路径（否则返回 400 提示“API 地址仅支持 OpenAI 兼容接口的基础路径（以 /v1 结尾）”），预置供应商按其兼容端点路径校验（如 `/v1`、`/v4`、`/v1beta/openai`、`/v2`、`/v3` 或无路径，格式无效时返回“API 地址格式无效”）。`apiKey` 只写入不回显：列表与创建/更新响应返回 `apiKeyConfigured` 且 `apiKey` 为空；更新时省略或留空 `apiKey` 会保留已保存密钥，传 `clearApiKey: true` 清除密钥。
- 模型：`ai-models` 类型（路径写法 `records?kind=ai-models`、`records/ai-models/{id}`）。`detail` 为 JSON 字符串，包含 `providerId`（引用 `ai-providers` 记录）、`model`、`systemPrompt`、`temperature`、`topP`、`topK`、`presencePenalty`、`frequencyPenalty`、`stream`、`timeoutSeconds`、`maxRetries`、`noRetryStatusCodes`、`maxTokens`。`providerId` 必须引用已存在的供应商，模型创建后不可修改所属供应商；五项采样参数逐项可选，值为 `null` 表示未启用（不随请求发送、使用提供商默认参数），启用项按各自范围校验；旧字段 `parametersEnabled` 不再使用并被忽略；`maxRetries` 为 `0` 时 `noRetryStatusCodes` 保存为空数组。供应商下仍有模型、或模型被 `ai-chats` 引用时，删除对应记录返回 400。仅保存配置，模型调用运行时尚未实现。
- 获取可用模型：`GET /api/v1/ai/providers/{id}/models` 使用该供应商已保存的 `baseUrl` 与 `apiKey` 在 Core 后端请求 `{baseUrl}/models`，返回 `200 {"models":["..."]}`（去重、排序）；密钥不会出现在响应中。供应商不存在返回 404；上游请求失败、超时或返回格式无效返回 502 `{"code":"ai_provider_error","message":"..."}`。

AI 对话按群聊配置复用通用 records API 的 `ai-chats` 类型（路径写法 `records?kind=ai-chats`、`records/ai-chats/{id}`）；启用的 Skill 使用 `ai-skills` 记录类型（`records?kind=ai-skills`）。`ai-chats` 的 `detail` 为 JSON 字符串，包含 `adapterId`、`peerType`（`group` / `channel`）、`peerId`、`modelId`（引用 `ai-models` 模型记录）、`systemPrompt`、`systemPromptMode`（`override` / `append`，默认 `append`）、`skills`（Skill 记录 ID 数组）、`messagePrefix`（不超过 30 字符且不含空白，可留空）、`maxContextRounds`（最大上下文轮数：`0` 表示每次对话都是新对话，`-1` 表示无上限，`1–100` 表示保留最近指定轮数，缺省保存为 `10`）以及可选的 `temperature`、`topP`、`topK`、`presencePenalty`、`frequencyPenalty`（仅覆盖项写入，缺失表示沿用模型配置）。同一适配器、会话类型与群号只允许一条 `ai-chats` 记录（并发保存也会被唯一约束拒绝）；`adapterId` 必须指向已存在的适配器，`modelId` 与 `skills` 必须引用已存在的记录，更新时不可修改所属群聊；删除适配器会同步清理该适配器下的 `ai-chats` 记录；被 `ai-chats` 引用的 `ai-models` / `ai-skills` 记录在解除引用前删除会返回 400（供应商下仍有模型时删除 `ai-providers` 同样返回 400）。该接口仅保存配置，模型调用与消息前缀触发运行时尚未实现。Skill 记录 `detail` 见下。

Skill 配置复用通用 records API 的 `ai-skills` 类型（路径写法 `records?kind=ai-skills`、`records/ai-skills/{id}`）。`detail` 为 JSON 字符串，包含 `description`（可选，不超过 500 字符）、`content`（必填，Markdown 正文，1–200000 字符，保存时统一换行为 `\n`）、`source`（`text` 直接粘贴 / `md` 上传 Markdown / `zip` 上传 zip 提取，默认 `text`）与可选的 `fileName`（上传时的原始文件名，不超过 255 字符）；记录 `name` 为 Skill 名称（必填，不超过 80 字符）。上传 `.md` / `.zip` 由管理台在前端解析：`.md` 直接读取并解析可选 YAML frontmatter（`name` / `description`）；`.zip` 自动读取其中的 `SKILL.md` 或最浅层 Markdown 文件，再提交提取后的文本（服务端不保存压缩包二进制）。被 `ai-chats` 引用的 Skill 在解除引用前删除返回 400。仅保存配置，Skill 执行运行时尚未实现。

服务器控制台可执行一条指令（以控制台身份，不经过宿主 shell）：

```sh
curl -b cookies.txt -H 'Content-Type: application/json' \
  -d '{"command":"list"}' \
  "$BASE/api/v1/servers/<server-record-id>/console"
```

返回 `200 {"serverId":"...","command":"list","output":"<插件回执文本>"}`。指令会通过 Bridge 的 `RUN_COMMAND`（`player_name` 为空）交给插件执行，等待插件回执；超时返回 `504`，插件离线返回 `503`，空指令/超过 1000 字节/含换行/服务器已停用返回 `400`。`output` 优先取回执中的 `content`/`output`/`message`/`result`/`text` 字段，取不到时保留原始回执并截断到 8000 字节。执行动作会写入运行日志（含服务器与指令，不记录回执正文）。

服务器 detail 可选加入绑定设置，例如：

```json
{"requireBinding":true,"kickMessage":"请先绑定账号：绑定 #code（#time 后过期）"}
```

若启用 `requireBinding`，未绑定玩家加入时会通过 `PLAYER_JOIN` 回调要求插件踢出玩家并显示提示；不要仅凭配置写入成功就推断插件已实现或已执行该回调。

## 本地工作台接口

下表以 `/api/v1` 为前缀。沿用 `easybot_session` 和现有写请求来源检查。未登录返回 401。参数、失效关联及无效预览返回 400 和 `message`。实际清理逐人返回结果，请逐项检查。数据库版本 18 增加本地状态与审计表，无需重新建立原有绑定和会话。

| 路径 | 用途 |
| --- | --- |
| `GET/PUT /servers/{serverId}/bindings/settings` | 支持部分更新。`lifetimeSeconds` 为 60–1800，默认 300。`maxAttempts` 为 1–10，默认 5。`kickMessage` 支持 `#code` 和 `#time`。`success`、`expired`、`conflict`、`limit` 为结果消息 |
| `POST /servers/{serverId}/commands/simulate` | 草稿传 `{detail,enabled,event}`，编辑已有命令时附 `draftId` 核验当前服务器的允许列表。直接模拟已保存命令传 `{id,event}` |
| `GET/PUT /servers/{serverId}/access` | 写入 `{whitelist,entries}`，每项为 `{identity,allow,reason,expiresAt}`，时间为 RFC3339 或 null。返回 `{policy,audit}`，PUT 另含 `enforcement`。进服检查与在线踢出都限定在该服务器 |
| `GET /chats` | 发现的会话、所属账号、平台、连接状态、服务器 ID。身份为账号、会话类型、会话 ID 三元组 |
| `GET /chats/{adapter}/{peer}/members` | 仅用于普通群聊，返回最新成员。频道和私聊不使用该路由 |
| `GET/PUT /chats/{adapter}/{peer}/policy` | 读写保留策略，更新须传旧 `version`，首次创建省略。`graceHours` 为 0–8760，`exempt` 为平台成员 ID 字符串数组 |
| `POST /chats/{adapter}/{peer}/preview` | 按已保存策略返回 `{token,items,canRemove}`，同群新预览替换旧预览，五分钟有效 |
| `POST /chats/{adapter}/{peer}/execute` | `{"token":"...","ids":["..."]}`。仅可提交预览候选人，一次性消费。逐人重读成员、机器人权限、策略、关联和绑定，返回 `removed`、`skipped` 或 `failed` 及原因 |
| `GET /chats/{adapter}/{peer}/audit` | 最近 200 条策略变更、移除请求与执行结果 |
| `GET/POST /routes`、`PUT/DELETE /routes/{id}` | 消息连接记录。状态 `ready`、`offline`、`invalid`、`paused`。玩家连接及拓扑草稿使用下述 `/routes/topology` 契约 |
| `GET /routes/topology`、`POST /routes/validate`、`POST /routes/apply` | 读取拓扑及修订号、校验草稿、原子应用草稿。并发修订不一致返回 409 |
| `GET /routes/events` | 通过管理会话鉴权 WebSocket 每秒推送网关与消息投递状态。重连后客户端应重新读取拓扑快照 |
| `/gateway/sessions`、`/gateway/history`、`/gateway/captures` | 查看当前会话、会话摘要及经鉴权下载捕获记录。捕获默认关闭，正文另受显式策略控制 |
| `GET /directory/{players,accounts,bindings}` | 只读，`q`、`serverId`、`bound`、`online`（玩家）、`page`（从 1 开始），返回 `{items,total}`，每页 20 条。档案按服或会话保留最近观测，未知在线状态不计入离线 |
| `GET /managed-servers/{serverId}/modules/{kind}` | 列出本机托管服务器 `plugins` 或 `mods` 目录中的 `.jar`/`.zip` 文件（含 `.disabled` 项），返回 `{name,directory,enabled,size,modifiedAt,meta?}` 数组；`meta` 为从 `plugin.yml`/`paper-plugin.yml`/`velocity-plugin.json`/`fabric.mod.json`/`quilt.mod.json`/`mods.toml` 解析的 `{id,name,version,description,authors,dependencies,source}`（解析失败时省略）。`kind` 仅接受 `plugins` 或 `mods`；远程接入服务器返回 409 |
| `POST /managed-servers/{serverId}/modules/{kind}` | 上传插件/模组文件，`multipart/form-data` 字段 `file`。仅允许 `.jar`/`.zip` 及 `.disabled` 形式，单个文件上限 128 MiB；同名文件被原子替换，文件名的路径部分会被丢弃。返回 201 与文件信息。 |
| `PUT /managed-servers/{serverId}/modules/{kind}/{name}/enabled` | 请求体 `{"enabled":true|false}`。启用/禁用通过增删 `.disabled` 后缀重命名实现，不修改文件内容；目标不存在返回 404，冲突返回 409 |
| `DELETE /managed-servers/{serverId}/modules/{kind}/{name}` | 删除目录下的单个插件/模组文件，成功返回 204。拒绝目录、符号链接、路径穿越与未知扩展名。文件变更在服务端重启后生效 |
| `GET /managed-servers/{serverId}/files?path=` | 列出托管服务器根目录或子目录（`path` 为相对路径，空为根）；返回 `{path,entries:[{name,path,isDir,size,modifiedAt}]}`，目录优先排序，跳过符号链接。远程接入服务器返回 409 |
| `GET /managed-servers/{serverId}/files/content?path=` | 读取允许在线编辑的 UTF-8 文本配置，返回 `{path,size,content,modifiedAt}`；扩展名白名单与 512 KiB 限制，二进制/过大文件返回 409 |
| `PUT /managed-servers/{serverId}/files/content` | 请求体 `{path,content}`，原子写入已有或新建文本文件（同目录临时文件后重命名）；仅允许白名单扩展名、合法 UTF-8 与不超过 512 KiB；运行中保存需重启生效 |

保留条件示例。`any` 和 `all` 可以包含服务器及子条件，嵌套最多五层。`atLeast` 只计算所选服务器。任一被引用的关联失效时暂停清理。

```json
{
  "graceHours": 24,
  "exempt": ["12345678"],
  "rule": {
    "op": "any",
    "servers": ["survival"],
    "children": [{"op":"atLeast","servers":["creative","games","test"],"n":2}]
  }
}
```

### 外接适配器的成员能力

- [OneBot 11](https://github.com/botuniverse/onebot-11/blob/master/api/public.md) 使用数字 `group_id` 与 `user_id`。预览调用 `get_group_member_list`，执行前分别用 `get_group_member_info` 和 `no_cache:true` 复查机器人和成员。移除使用 `set_group_kick`，`reject_add_request:false`。标准没有通用机器人标记，保护本机已识别账号及协议端标记的机器人，其余请加入豁免。
- [QQ 官方群成员列表](https://bot.q.qq.com/wiki/develop/api-v2/autogen/api/v2_groups_group_openid_members.get.html) 使用 OpenID 和游标分页。列表及详情需白名单（11253）。[机器人群内状态](https://bot.q.qq.com/wiki/develop/api-v2/autogen/api/v2_groups_group_openid_bot_state.get.html) 必须明确授权 `remove_member`。[移除接口](https://bot.q.qq.com/wiki/develop/api-v2/autogen/api/v2_groups_group_openid_batch_remove_members.post.html) 每次提交一人，便于核对回执。40103011 表示管理端未启用，40103012 表示群主未授权。平台限流时不自动重试移除。
- [Satori](https://satori.chat/zh-CN/introduction.html) 为后续协议参考，当前未接入。
- 消息撤回、群/频道信息、OneBot 常用动作以及 QQ 官方 Bot Markdown/富媒体/图文卡片消息和 URL 媒体上传，既可通过管理 HTTP 接口调用（见路由索引中的 `/api/v1/adapter/{id}/recall`、`/info`、`/friends`、`/onebot`、`/group-ban`、`/group-kick`、`/send-markdown`、`/send-media`、`/send-card`、`/upload-media`），也可通过插件宿主 `adapter` 权限调用；细节和限制见 [社交接入说明](SOCIAL_STAGE.md#扩展管理与协议适配动作) 与 [插件开发指南](PLUGIN_DEVELOPMENT.md#路由服务器生命周期与-qqonebot-管理)。

### 旧命令迁移

以下接口仅供已登录的本地管理员使用。已归属的命令不能再次迁移。

| 接口 | 行为 |
| --- | --- |
| `GET /api/v1/commands/unassigned` | 未归属命令数组。可传 `serverId` 获取目标服校验失败的 `reason`。分页使用 `limit`（1–100）和 `offset`（默认 0）。 |
| `POST /api/v1/commands/unassigned/{id}/assign` | 请求包含 `serverId` 和可选的 JSON 字符串 `detail`。省略时校验原配置。成功返回同一 ID 的已停用记录及更新后的时间。服务器或待迁入记录不存在返回 404，校验失败返回 400。 |
| `DELETE /api/v1/commands/unassigned/{id}` | 请求体为 `{"confirm":true}`。从全局待迁移列表移除并返回 204。迁入和放弃都在同一事务内将原定义记入 `workspace_audit` 的 `legacy-command` 分类。 |

## 4. 配置 Minecraft 路由

服务器列表使用 `GET /api/v1/servers`，每条记录附带 `bridge` 实时状态及 `groupCount`（当前服务器已关联会话数）；详情和基础设置使用 `GET/PUT /api/v1/servers/{serverId}`。没有 Bridge 运行时时，列表中的状态为 `unavailable`，不以 enabled 推断在线。服务器记录中的 `address` 是身份/备注字段，不是 Bridge 拨号目标；Bridge 监听地址、端口、TLS 和路径属于 Core 全局配置。

服务器群/频道与私聊关联使用 `GET /api/v1/servers/{serverId}/groups` 和 `PUT /api/v1/servers/{serverId}/groups/{adapterId}/{peerType}/{peerId}`，关联上独立保存 linked、enabled、commandsEnabled、allowedCommands。同一会话可以关联多台服务器，各服务器设置互相独立。命令、身份、绑定接口及示例见[服务器作用域契约](SERVER_SCOPE.md)；管理界面在服务器详情中配置这些项目。

路由页面将玩家数据连接与消息连接分开。玩家连接可声明绕过网关的直连，或通过 Core 网关代理。拓扑只声明连接意图，不会自动配置外部 DNS、防火墙或远程服务器。消息连接使用 `serverId` 和 `targetServerId` 连接服务器，或使用 `serverId`、`adapterId`、`groupId` 连接社交群。服务器的命令功能、允许命令及会话开关仍由服务器群组关联独立管理。

1. 创建并启动可用的社交适配器。
2. 用 `GET /api/v1/social/groups?adapterId=<adapter-id>` 发现或读取群/频道；随后通过 `PUT /api/v1/servers/{serverId}/groups/{adapterId}/{peerType}/{peerId}` 设置 `linked:true`、`enabled:true`。每服务器的 `commandsEnabled` 与 `allowedCommands` 也在该关联上保存；聊天同步不要求启用命令。适配器侧目录只用于发现，不再保存启用或命令开关，群聊自身的保留策略通过独立接口写入。
3. 读取 `GET /api/v1/routes/topology`，在包含 `revision` 的草稿中编辑连接，再调用 `POST /api/v1/routes/validate` 校验并用 `POST /api/v1/routes/apply` 应用。消息连接默认包含全部已实现事件类别，命令、绑定和管理事件只发送脱敏通知。

```sh
curl -b cookies.txt -H 'Content-Type: application/json'   -d '{"revision":0,"routes":[{"id":"<route-uuid>","type":"message","serverId":"<server-id>","adapterId":"<adapter-id>","groupId":"<group-id>","enabled":true,"link":true,"direction":"both","excludePrefixes":["!"]}],"layout":{},"policy":{"rate":60,"concurrent":20,"banSeconds":60,"historyDays":30,"hours":24,"mib":1024,"count":1000,"sessionMiB":64}}'   "$BASE/api/v1/routes/validate"
```

| 字段 | 说明 |
| --- | --- |
| `serverId` | Minecraft `servers` 记录 ID |
| `adapterId` | 社交适配器记录 ID |
| `groupId` | 社交群 ID |
| `link` | 仅在拓扑草稿缺少关联时明确确认建立关联，命令权限关闭。已禁用的关联须回服务器启用 |
| `excludePrefixes` | 双向过滤的消息前缀数组，至多 32 项，每项至多 128 字节 |
| `direction` | `both`、`mc2social`（Minecraft 到社交平台）或 `social2mc`（社交平台到 Minecraft）；缺省按 `both` 处理 |
| `mcFormat` | Minecraft 消息转出模板，支持 `{server}`、`{player}`、`{content}` |
| `socialFormat` | 社交消息转入模板，支持 `{group}`、`{sender}`、`{content}` |

拓扑成功应用后，Core 向涉及的服务器发布插件事件 `route.applied`（负载含 `revision`、`connections`）；插件可订阅该事件并按需重新调用 `route.list()`。插件当前只读路由配置，不提供插件侧拓扑写入入口。

命令类 Minecraft 聊天事件若标记 `use_command: true`，不会转发到社交平台。双向转发会抑制短时间内的自身回声；社交事件 ID 的去重状态在当前进程内保留，最长 10 分钟。转发依赖对应 Bridge 在线、同步规则启用以及该服务器的会话关联已启用；相关配置 CRUD 成功不等于消息已由真实 Minecraft 插件收发。

## 5. EasyBot Bridge WebSocket 握手

### 5.1 连接和 Hello

插件连接 `ws://127.0.0.1:26991/bridge`。部分插件默认连接 26990，需按 Core 的监听地址修改。跨不可信网络时必须配置 TLS 并使用 `wss://`。每条消息都是独立的 UTF-8 JSON 文本帧，单条上限 1 MiB。Core 先发送 Hello。

```json
{"op":0,"version":"EasybotCE","system":"Go","dotnet":"","session_id":"<连接 UUID>","token":"<随机值>","interval":120}
```

### 5.2 Identify 与 IdentifySuccess

插件在 10 秒内回复 Identify，使用管理台为该服务器生成的令牌。Hello 里的随机值仅用于保持客户端字段兼容，不能填入 Identify。

```json
{"op":1,"token":"<服务器令牌>","plugin_version":"<插件版本>","server_description":"Paper"}
```

Core 只接受能唯一匹配到一条已启用记录的令牌。多条记录共用令牌时，需先在管理台分别轮换。授权成功后，服务器身份绑定到本次连接，业务帧无法指定其他服务器。同一台服务器重新连接会替换前一条连接。

```json
{"op":3,"server_name":"生存服","support_get_plugin_list":false}
```

无效首包、重复鉴权和旧 v2 封装帧会触发关闭码 `1002`。令牌错误、重复或服务器停用时鉴权返回 `1008`。轮换令牌时当前连接会断开，需更新插件配置。协议直接传递长期令牌，没有应用层签名和序列号防重放机制。不要在工单、日志或截图中暴露令牌。

### 5.3 心跳与业务帧

`op` 的数字值固定如下：

| `op` | 方向 | 含义 |
| ---: | --- | --- |
| `0` | Core → 插件 | Hello（仅握手阶段，不封装） |
| `1` | 插件 → Core | Identify（仅握手阶段，不封装） |
| `2` | 插件 → Core | Heartbeat，直接发送 `{"op":2}`，Core 不另发业务层 pong |
| `3` | Core → 插件 | IdentifySuccess（认证成功通知） |
| `4` | 双向 | Packet，请求或事件，配合 `exec_op` |
| `5` | 双向 | Callback，使用 `callback_id` 对应请求 |

Core 在 Hello 中通告 `interval: 120` 秒。插件应保持连接并定期发心跳，建议不超过该间隔。Core 读超时约为 270 秒。连接意外关闭后，插件应退避重连并重新执行令牌鉴权。

握手期间最多允许 64 个并发连接，每个来源 IP 最多同时 8 个，10 秒窗口内失败 16 次将受限。限流时返回 429 或 503 并带 Retry-After。认证通过即释放握手名额。已认证服务器上限由 `bridge.maxConnections` 独立控制。生产部署要求单进程独占数据库。发送侧读取授权缓存，本进程更新或删除服务器后立即使缓存失效；若其他实例或外部工具直接改库，最长需等待 5 秒才开始下一次复核，另加查询耗时（超时 3 秒）。同步规则、服务器与会话关联变更后路由缓存立即失效，其他实例的修改最长延迟 2 秒。存储异常时暂停业务，连续不可用满 15 秒后在复核时断开。聊天、进退服和死亡消息按服排队，每服最多等待 64 条，队列满时丢弃新事件，授权暂停时丢弃的排队事件也计入 `droppedEvents`。关停时取消社交转发，等待最多 2 秒，超时日志记录未退出的连接和转发任务数量。

## 6. Minecraft 插件到 Core 的操作

普通事件使用 `op: 4`，业务字段直接放在顶层。插件需要回执时提供唯一的 `callback_id`，Core 以 `op: 5` 返回相同的 `callback_id` 和 `exec_op`。单向事件可以使用空回调 ID。

### `NEED_SYNC_SETTING` 与 `SYNC_SETTINGS_UPDATED`

Java 客户端在登录成功后主动请求同步设置。Core 通过独立的 `op: 4` 消息下发默认同步模式和零费用，实际消息路由由服务器会话关联与互通规则控制。以下每行各为一条消息。

```jsonl
{"op":4,"exec_op":"NEED_SYNC_SETTING","callback_id":""}
{"op":4,"exec_op":"SYNC_SETTINGS_UPDATED","callback_id":"<UUID>","sync_mode":0,"sync_money":0}
```

### `REPORT_PLAYER` 玩家预登录

插件通过顶层 `player_name` 和 `player_uuid` 上报身份。Core 记录当前服务器的玩家观察信息，忽略 `player_ip`。此消息不增加在线人数，准入判断仍由 `PLAYER_JOIN` 完成。

### `SYNC_MESSAGE`：聊天

```json
{
  "op": 4,
  "exec_op": "SYNC_MESSAGE",
  "callback_id": "event-1",
  "player": {
    "player_name": "Steve",
    "player_uuid": "<Minecraft UUID>",
    "ip": "",
    "skin_url": "",
    "bedrock": false,
    "player_name_raw": "Steve"
  },
  "message": "大家好",
  "use_command": false
}
```

Core 清理换行/空字符并限制聊天内容长度；空消息丢弃。命令事件标记 `use_command: true` 时会阻止向社交平台转发。

### `SYNC_ENTER_EXIT_MESSAGE`：玩家进退服

```json
{"op":4,"exec_op":"SYNC_ENTER_EXIT_MESSAGE","callback_id":"event-2","player":{"player_name":"Steve","player_uuid":"<UUID>"},"is_enter":true,"players":"Steve,Alex"}
```

`players` 可选；提供时用于设置当前在线人数。省略时 Core 按 `is_enter` 对人数加一或减一。

### `SYNC_DEATH_MESSAGE`：死亡事件

```json
{"op":4,"exec_op":"SYNC_DEATH_MESSAGE","callback_id":"event-3","player":{"player_name":"Steve","player_uuid":"<UUID>"},"raw":"Steve fell from a high place","killer":""}
```

当前 Core 会接收并记录该事件；除非另有同步规则处理，不要据此推断死亡信息会发到社交群。

### `SERVER_STATE_CHANGED`：在线玩家快照

```json
{"op":4,"exec_op":"SERVER_STATE_CHANGED","callback_id":"event-4","players":"Steve,Alex"}
```

`players` 是逗号分隔的在线玩家名列表；尾部分隔符和空项忽略，空字符串表示 0 人。Core 只用它更新 Bridge 在线人数。

### `PLAYER_JOIN`：绑定准入回调

玩家加入时发送 `PLAYER_JOIN`，Core 根据服务器 `detail.requireBinding` 及绑定数据库决定是否踢出。`callback_id` 必须保留在回包中：

```json
{"op":4,"exec_op":"PLAYER_JOIN","callback_id":"join-1","player":{"player_name":"Steve","player_uuid":"<UUID>"}}
```

Core 回应 `op: 5`：

```json
{"op":5,"callback_id":"join-1","exec_op":"PLAYER_JOIN","kick":true,"kick_message":"请先完成账号绑定后再进入服务器。"}
```

名单限制、强制绑定、身份不完整或配置不可用都可能导致拒绝加入。插件按 `kick` 与 `kick_message` 执行准入结果。

### `START_BIND`：为玩家创建绑定码

```json
{"op":4,"exec_op":"START_BIND","callback_id":"bind-1","player_name":"Steve"}
```

Core 回 `op: 5`，`code` 是绑定码，`time` 是剩余有效时间的 Go duration 字符串（例如 `5m0s`）：

```json
{"op":5,"callback_id":"bind-1","exec_op":"START_BIND","code":"AB12CD","time":"5m0s"}
```

此操作目前按玩家名创建挑战（没有传 UUID）。玩家仍需在允许的社交群按 `绑定 <验证码>` 完成确认。

### `GET_SOCIAL_ACCOUNT`：查询已绑定社交账号

```json
{"op":4,"exec_op":"GET_SOCIAL_ACCOUNT","callback_id":"account-1","player_name":"Steve"}
```

Core 回 `platform`、`name`、`uuid` 与 ISO-8601 `time`；未找到绑定时这些字段为空字符串：

```json
{"op":5,"callback_id":"account-1","exec_op":"GET_SOCIAL_ACCOUNT","time":"2026-01-01T00:00:00Z","platform":"qqbot","name":"Alice","uuid":"<社交平台账号 ID>"}
```

### `GET_BIND_INFO` 与 `QUERY_BIND_STATUS`

两者都按当前服务器与 `player_name` 查询。`GET_BIND_INFO` 返回 `id`、`name`、`platform` 以及逗号分隔的 `bind_names`，仅列出该账号在本服已知的规范化玩家名。`QUERY_BIND_STATUS` 返回 `is_bound` 与 `social_accounts` 数组，数组元素含 `platform`、`name` 和 `uuid`。当前绑定流程每位玩家对应零个或一个社交账号。跨平台二次确认 `CONFIRM_BIND` 尚未开放，返回失败回执。

## 7. Core 到 Minecraft 插件的操作

### `SEND_TO_CHAT`：向游戏广播聊天

社交群消息满足启用的 `sync-rules` 后，Core 会发出此业务包：

```json
{"op":4,"callback_id":"<correlation-id>","exec_op":"SEND_TO_CHAT","text":"[群聊] Alice: 大家好"}
```

插件负责在游戏中广播 `text`。该包没有应用层送达确认；HTTP `sent:true` 也只代表 Core 已将帧写入 WebSocket，不代表游戏客户端确实显示了消息。

当社交消息包含图片时，Core 同时发送 `extra` 段数组。数组中的文本段使用 `type:2` 和 `text`，图片段使用 `type:3`、公开可访问的 `url` 和显示用的 `summary`。这是 `easybot-mod` 的 Bridge 1.7.x 图片格式。没有图片时继续发送原有的纯文本包。

### `RUN_COMMAND`：请求执行 Minecraft 命令

管理员通过 `POST /api/v1/servers/{serverId}/console` 请求执行。Core 发出 `player_name`、`command`、`enable_papi`，空 `player_name` 表示游戏控制台。Java 客户端用相同的 `callback_id` 回复 `op:5`、`exec_op:"RUN_COMMAND"`、`success` 和 `text`。回执仅反映插件处理情况，游戏内效果需单独确认。此通道没有命令白名单或独立沙箱。

### `PLACEHOLDER_API_QUERY` 查询

群聊命令的 PAPI 动作通过已鉴权的本服 Bridge 发出 `player_name`、`query_text`、`callback_id`，接收同一 callback 的 `op:5`、`success`、`text`。它不会调用 `RUN_COMMAND`。先执行本服会话与命令权限校验，仅查询管理员在模板中定义的占位符。超时、玩家来源、限额与失败行为见 [命令文档](COMMANDS.md)。

### 在线黑名单处理

保存访问策略后，Core 仅对新生效的黑名单调用 `PLAYER_LIST`，按 UUID 或 `name:玩家名`精确匹配，复核策略后通过同一连接发送 `UN_BIND_NOTIFY`（`player_name` 和 `kick_message`）。原版 Java Bridge 对此调用 `KickPlayer`，Core 保留绑定记录。切换白名单和重复保存有效黑名单不会批量踢人。

`PUT /servers/{serverId}/access` 的 `enforcement` 包含 `state`、`acknowledged`、`failed`。`state` 为 `unchanged`（没有新增禁入）、`offline`（Bridge 不在线）、`no_match`（未匹配）、`acknowledged`（插件已回执）或 `failed`（查询失败或部分请求未确认）。两个计数分别记录插件已回执数和逐人处理失败数。查询整体失败时两个计数均为零。名单写入成功后，即使实时操作失败仍返回 200。回执无法证明玩家已离服。

### 服务器快照

Core 使用 `GET_SERVER_INFO`、`GET_EXTENSIONS`、`PLAYER_LIST` 请求服务器信息、扩展与玩家列表。字段与超时规则见[快照契约](API_BRIDGE_SNAPSHOT.md)。

## 8. Bridge 状态、测试发送与令牌轮换 API

这些路径均要求管理 cookie：

```sh
# 所有服务器的实时连接状态
curl -b cookies.txt "$BASE/api/v1/bridge/status"

# 单个服务器状态
curl -b cookies.txt "$BASE/api/v1/bridge/<server-id>/status"

# 向已连接服务器广播一条测试消息
curl -b cookies.txt -H 'Content-Type: application/json' \
  -d '{"text":"EasybotCE Bridge 连通性测试"}' \
  "$BASE/api/v1/bridge/<server-id>/send"
```

状态数组元素字段包括 `serverId`、`serverName`、`state`（`online` / `offline`）、`protocolVersion`、`onlinePlayers`，以及可选 `pluginVersion`、`serverDescription`、`connectionId`、`capabilities`、`remoteAddr`、`connectedAt`、`lastSeenAt`、`lastError`。`protocolVersion: 1` 是 Core 管理接口对原版协议的标记，握手不传版本号。状态来自当前进程的真实已认证连接；配置记录的 `enabled` 不代表在线。无运行时返回 `503`，未知记录返回 `404`。

发送成功响应为 `200 {"sent":true}`；文本必须是 1–2000 字节，服务器离线返回 `503`，参数无效返回 `400`。该成功结果只是 WebSocket 写入成功，并无游戏端 ACK。令牌轮换见第 3 节。

## 9. 绑定管理 HTTP API

下列接口都要求管理 cookie，并使用已有服务器的路由 ID。挑战默认有效 300 秒、最多尝试 5 次；验证码只能成功消费一次。

```sh
curl -b cookies.txt -H 'Content-Type: application/json' \
  -d '{"playerUuid":"<Minecraft UUID>","lifetimeSeconds":300,"maxAttempts":5}' \
  "$BASE/api/v1/servers/<server-id>/bindings/challenges"
```

| 方法与路径 | 用途 |
| --- | --- |
| `POST /api/v1/servers/{serverId}/bindings/challenges` | 管理员创建该服务器的绑定挑战 |
| `POST /api/v1/servers/{serverId}/bindings/confirm` | 管理员以 code、platformType、accountId，可选 displayName 确认当前服务器的挑战 |
| `GET /api/v1/servers/{serverId}/bindings` | 列出当前服务器的绑定 |
| `DELETE /api/v1/servers/{serverId}/bindings/{id}` | 删除当前服务器的绑定 |
| `GET /api/v1/servers/{serverId}/bindings/audit` | 查询当前服务器的绑定审计 |
| `GET/PUT /api/v1/servers/{serverId}/bindings/settings` | 按服绑定策略，包括 maxPlayersPerAccount（默认 2，范围 1–32）、requireBinding、lifetimeSeconds、maxAttempts 和提示 |

自动群消息确认格式为 `绑定 <验证码>`；Core 按验证码所属服务器校验当前适配器和群的启用关联。共享群可以确认不同服务器的挑战，不受命令消费方及命令允许列表限制。旧 groupId 字段不再作为授权边界；管理员 HTTP 确认是显式管理操作，不把请求体群 ID 当作平台身份。所有旧全局绑定接口返回 410。

Bridge 的 `START_BIND`、`PLAYER_JOIN` 与账号查询按已认证的服务器隔离，真实插件互通仍待验收。完整数据模型及 API 见 [服务器作用域契约](SERVER_SCOPE.md)。

## 10. HTTP API 路由索引

除第 2 节列出的公开身份/健康检查路径外，下表接口均需管理 cookie。`{id}` 为 URL 路径参数。

| 方法与路径 | 用途 |
| --- | --- |
| `GET /api/v1/health` | 健康检查（公开） |
| `GET /api/v1/setup/status` | 初始化状态（公开） |
| `GET /api/v1/auth/session` | 当前会话状态（公开） |
| `POST /api/v1/auth/login`、`POST /api/v1/auth/logout` | 登录 / 退出 |
| `GET /api/v1/app/info` | 应用信息 |
| `GET /api/v1/dashboard/data` | 首页统计、运行时间和近期日志。`resources` 按时间升序提供主机采样，每 3 秒一次，最多 41 条。首轮完成前可能为 `null`。每条含 `at`（RFC 3339）、`cpu`（百分比）、`memory` 与 `disk`（`used`、`total` 单位为字节，磁盘取配置目录所在卷）、`rx` 与 `tx`（收发字节/秒）。无法获取的指标及首次网络速率为 `null` |
| `GET /api/v1/records?kind={kind}` | 列出指定 kind 的配置记录 |
| `POST /api/v1/records`、`PUT /api/v1/records/{kind}/{id}`、`DELETE /api/v1/records/{kind}/{id}` | 通用记录增改删；适配器需使用专用接口，群记录不支持手工 CRUD |
| `GET /api/v1/adapter/types`、`GET /api/v1/adapter/list` | 适配器类型 / 配置列表 |
| `POST /api/v1/adapter/create`、`PUT /api/v1/adapter/{id}`、`DELETE /api/v1/adapter/{id}` | 创建、更新、删除适配器 |
| `PUT /api/v1/adapter/{id}/enabled` | 设置适配器启用状态，body 为 `{"enabled":true}` |
| `POST /api/v1/adapter/{id}/start`、`stop`、`restart`、`test` | 适配器运行控制与连通测试 |
| `GET /api/v1/adapter/{id}/status`、`capabilities`、`groups` | 适配器状态、能力和群列表 |
| `POST /api/v1/adapter/{id}/send` | 发社交消息，body 字段 `messageType`、`peerId`、`message`，可选 `messageId` |
| `POST /api/v1/adapter/{id}/recall` | 撤回消息，body `{peerType:"group"|"private"|"channel", peerId, messageId}`；OneBot 使用 `delete_msg`，QQ 官方 Bot 按会话类型调用 v2 撤回接口 |
| `GET /api/v1/adapter/{id}/info?targetType=&targetId=` | 查询信息：`targetType=group`（OneBot `get_group_info` / QQ 群信息）、`guild`（QQ 频道服务器）、`channel`（QQ 子频道详情） |
| `GET /api/v1/adapter/{id}/friends` | OneBot 11 好友列表（`get_friend_list`） |
| `POST /api/v1/adapter/{id}/onebot` | 执行 OneBot 11 白名单动作，body `{action, params}`；拒绝白名单外动作（400/409） |
| `POST /api/v1/adapter/{id}/group-ban` | OneBot 11 群禁言，body `{groupId, userId, duration}`，`duration` 为秒（0–2592000） |
| `POST /api/v1/adapter/{id}/group-kick` | OneBot 11 移除群成员，body `{groupId, userId, rejectAddRequest?}` |
| `POST /api/v1/adapter/{id}/send-markdown` | QQ 官方 Bot Markdown 消息，body `{peerType, peerId, content, messageId?}`；`peerType` 为 group/private/channel，`messageId` 为被回复消息 ID |
| `POST /api/v1/adapter/{id}/send-media` | QQ 官方 Bot 富媒体消息，body `{peerType, peerId, fileInfo, messageId?}`；`fileInfo` 来自上传接口，`peerType` 为 group/private |
| `POST /api/v1/adapter/{id}/send-card` | QQ 官方 Bot 图文卡片消息，body `{peerType, peerId, card, messageId?}`；`card.type` 为 `tuwen`，`content` 需含 `title`/`description`/`url`/`pic_url`（后两者为 https） |
| `POST /api/v1/adapter/{id}/upload-media` | QQ 官方 Bot URL 上传媒体，body `{peerType, peerId, fileType, url}`；`fileType` 为 1 图片/2 视频/3 语音/4 文件，返回 `{fileUuid, fileInfo, ttl}` |
| `POST /api/v1/adapter/{id}/qq` | QQ 官方 Bot 高级管理动作统一入口，body `{action, params}`，返回 `{"result":...}`。支持 QQ 群管理动作：`groupBotState`、`groupAnnounces`、`groupJoinRequests`、`approveGroupJoinRequest`、`joinApprovalStrategies`、`createJoinApprovalStrategy`、`updateJoinApprovalStrategy`、`deleteJoinApprovalStrategy`、`executeJoinApprovalStrategy`、`updateJoinApprovalWhitelist`、`groupBlacklist`、`modifyGroupBlacklist`、`getGroupRestrictChatSetting`、`setGroupRestrictChatSetting`；Markdown 素材：`uploadMarkdownImage`、`markdownImages`、`deleteMarkdownImage`；频道/私信/媒体：`guildMembers`、`guildMember`、`getChannelPermissions`、`setChannelPermissions`、`addReaction`、`removeReaction`、`reactionUsers`、`createDM`、`sendDM`、`deleteDM`、`sendEmbed`、`sendArk`、`sendMediaUrl`、`uploadMediaUrl`、`uploadMediaBinary`、`uploadMediaChunked`；未知动作返回 403。群管理参数：`groupId`，列表支持 `cursor`/`limit`；审批支持 `memberOpenid`、`op`（`approve`/`decline`）、`joinRequestId`、`rejectReason`、`addToMemberBlacklist`；自动审批策略支持 `groupOpenids` 与 `groupIds` 二选一、`isEnable`（on/off）、`expireAt`（RFC3339）、`remark`、`groupAction:{op:add/del,groupOpenids|groupIds}`；策略操作使用 `strategyId`；白名单支持 `op`（add/del）与 `whitelistUsers`；黑名单支持 `op`（`add`/`del`）与 `memberOpenids`；禁言支持 `members:[{op:add/update/del,memberOpenId,muteExpireAt}]`。`uploadMarkdownImage` 支持 `fileName` + `dataBase64`；大图片请使用 `/markdown-image` |
| `POST /api/v1/adapter/{id}/media-file` | multipart/form-data 上传本地媒体文件并走 QQ 媒体上传：字段 `peerType`、`peerId`、`fileType`、`fileName`、`mode`（`chunked` 默认或 `binary`）、`file`；返回 `{fileUuid, fileInfo, ttl}`。`binary` 限 5 MiB，`chunked` 限 200 MiB |
| `POST /api/v1/adapter/{id}/markdown-image` | multipart/form-data 上传 QQ 官方 Bot Markdown 素材图片：字段 `file`、可选 `fileName`；仅支持 png/jpeg/gif/webp，单张 ≤10 MiB；返回 `{imageId, url, ttl, previewUrl}`，其中 `url` 为 `qqbot-media://image/v1/<token>`，可直接写入 Markdown 内容。素材列表/删除使用 `/qq` 的 `markdownImages`/`deleteMarkdownImage` |
| `GET /api/v1/social/groups?adapterId={id}` | 发现并列出已观测群/频道；仅含适配器侧的发现与会话基本资料，不含启用或命令开关 |
| `GET /api/v1/bridge/status`、`GET /api/v1/bridge/{id}/status`、`POST /api/v1/bridge/{id}/send` | Bridge 状态及测试广播 |
| `GET /api/v1/servers/{serverId}/bridge` | Bridge 聚合快照；契约、缓存与子块降级见 [API Bridge 快照](API_BRIDGE_SNAPSHOT.md) |
| `POST /api/v1/servers/{serverId}/console` | 以控制台身份执行一条服务器指令，返回插件回执文本 |
| `GET /api/v1/servers/{serverId}/token` | 读取当前服务器令牌，`no-store`，不轮换、不断开会话 |
| `POST /api/v1/servers/{id}/token` | 轮换 Minecraft Bridge token |
| `GET /api/v1/servers`、`GET/PUT /api/v1/servers/{serverId}` | 带 Bridge 状态的服务器列表、详情和基础设置 |
| `/api/v1/servers/{serverId}/groups/*`、`/private-accounts/*` | 服务器独立会话关联、开关与命令范围，详见服务器作用域契约 |
| `/api/v1/servers/{serverId}/bindings/*` | 服务器绑定管理，详见第 9 节 |
| `/api/v1/servers/{serverId}/commands/*`、`/records/command-identities/*` | 服务器命令、身份、校验、模拟、诊断与审计；模拟不会执行。旧全局命令/绑定和通用 records 中的命令/身份读写返回 410 |
| `GET /api/v1/logs`、`GET /api/v1/logs/status`、`PUT /api/v1/logs/settings` | 日志查询、状态和设置；日志查询支持 `serverId`、`adapterId`、`level`（可逗号分隔多个级别，如 `warn,error`）、`component`、`requestId`、`q`、`from`、`to` 分页筛选。非法级别或时间返回 400 |
| `GET /api/v1/logs/export` | 按与 `/logs` 相同的筛选参数返回 CSV 附件（UTF-8 BOM，表头 `time,level,source,requestId,message`），最多 10000 条，超出时响应头 `X-Easybot-Truncated: true`；合并持久化与内存缓冲记录 |
| `GET /api/v1/logs/stream` | 实时日志 SSE（`text/event-stream`），按与 `/logs` 相同的筛选参数推送内存缓冲中新增的 `LogEntry` JSON。事件 ID 为日志 ID，重连时通过 `Last-Event-ID` 续传。游标已移出内存时最多重放最近 500 条中的匹配项。每 15 秒发送注释保活，客户端断开后结束。日志页“实时流”开关与筛选预设（浏览器 localStorage）基于本接口与 `/logs` 实现 |
| `/api/v1/managed-servers/*`、`/api/v1/managed-jobs/*` | 本机托管服务器的安装任务、核心目录、进程启停、控制台、备份、升级与插件/模组文件，详见 [本机托管服务器](MANAGED_SERVERS.md)；模块文件接口见本地工作台接口 |
| `/api/v1/templates/*` | 图片模板导入、详情、删除、重载、预览、草稿与版本，详见第 11 节 |
| `/api/v1/render-jobs/{renderId}`、`/image` | 渲染任务诊断与受控 PNG 读取 |
| `/api/v1/plugins/*`、`/api/v1/plugin-pages/*` | 插件安装、生命周期、详情、日志、事件、权限与页面，详见第 12 节 |
| `/api/v1/servers/{serverId}/templates/*`、`/plugins/*` | 服务器级模板绑定与插件授权，详见第 11、12 节 |

错误通常返回 JSON `{"message":"..."}`；通用参数校验可能返回 `{"code":"validation_error","message":"..."}`。常见 HTTP 状态：`400` 请求/配置错误、`401` 未登录或登录失败、`404` 记录不存在、`409` 记录依赖冲突、`429` 频率限制、`503` 运行时不可用或目标离线。具体路由还可能返回适配器平台错误字段 `code` 和 `retryable`。

## 11. 图片模板与渲染 API

模板资源全局安装，运行权限按服务器授予。所有接口需管理 cookie。

### 11.1 全局模板

| 方法与路径 | 说明 |
| --- | --- |
| `GET /api/v1/templates` | 模板摘要列表 |
| `GET /api/v1/templates/{templateId}` | 模板详情，含 `items`（子模板）、版本与草稿状态 |
| `POST /api/v1/templates/import` | 上传 ZIP 安装或替换模板，`multipart/form-data`，字段 `file`，上限 64 MiB |
| `POST /api/v1/templates/import-directory` | 从服务器本地绝对路径安装，body `{"path":"..."}`；仅管理员在可信环境使用 |
| `POST /api/v1/templates/design` | 保存可视化设计，body 为设计对象；后端编译为普通模板并作为草稿保存 |
| `DELETE /api/v1/templates/{templateId}` | 删除模板、草稿、历史版本与服务器绑定 |
| `POST /api/v1/templates/{templateId}/reload` | 从安装目录重新加载并校验 |

模板详情响应示例：

```json
{
  "id": "server_status",
  "name": "服务器状态",
  "version": "1.0.0",
  "schemaVersion": 1,
  "status": "installed",
  "items": [
    { "key": "main", "name": "状态卡片", "path": "index.html", "width": 640, "height": 360 }
  ],
  "installedAt": "2026-12-12T10:00:00Z",
  "updatedAt": "2026-12-12T10:00:00Z",
  "installDir": "..."
}
```

### 11.2 草稿与版本

| 方法与路径 | 说明 |
| --- | --- |
| `POST /api/v1/templates/{templateId}/draft` | 上传 ZIP 作为草稿，不改变当前发布版本 |
| `POST /api/v1/templates/{templateId}/draft/publish` | 发布草稿，被替换版本自动归档 |
| `DELETE /api/v1/templates/{templateId}/draft` | 丢弃草稿 |
| `GET /api/v1/templates/{templateId}/versions` | 历史版本列表，用于回滚 |
| `POST /api/v1/templates/{templateId}/versions/{version}/rollback` | 回滚到指定版本，当前版本被归档 |

### 11.3 预览与渲染任务

`POST /api/v1/templates/{templateId}/items/{itemKey}/preview` 渲染预览，body：

```json
{ "context": { "serverId": "<服务器 ID>", "values": { "accent": "#2458a6" } } }
```

成功返回 `image/png`；响应头 `X-Easybot-Render-Id` 为渲染任务 ID。`serverId` 只用于选择作用域，`no_server` 子模板可以省略；服务器触发渲染时仍必须存在启用绑定。

| 方法与路径 | 说明 |
| --- | --- |
| `GET /api/v1/render-jobs/{renderId}` | 渲染任务状态、耗时、尺寸、被阻止的请求与控制台日志 |
| `GET /api/v1/render-jobs/{renderId}/image` | 受控读取渲染 PNG，任务过期或不存在返回 404 |
| `GET /api/v1/templates/runtime` | 浏览器探测状态，`available:false` 时渲染不可用 |
| `GET /api/v1/templates/runtime/download` | 查询当前 Core 的 Chromium 安装任务 |
| `POST /api/v1/templates/runtime/download` | 无需请求体。启动、续传或重试。任务已运行、已安装或平台不支持时返回 409 |
| `DELETE /api/v1/templates/runtime/download` | 请求取消，保留已下载部分。继续查询直到任务停止 |

三个下载接口均要求本地管理会话。成功返回 `state`、`total`（总字节）、`bytes`（已下载字节）、`speed`（字节/秒），失败时附带 `error`。任务从 `idle` 进入 `downloading` 和 `verifying`，完成后为 `ready`，取消后为 `paused`，失败时为 `failed`。安装状态与当前渲染器的可用性分开判断，安装完成后重新调用运行探测接口。

Core 从 npmmirror 下载固定版本的 Chrome for Testing Headless Shell，检查大小和 SHA-256，解压并启动探测成功后才发布到配置目录的 `appdata/chromium`。重启后可手动续传同版本的分片。镜像忽略 Range 时从头接收，校验不符的分片会丢弃。

渲染失败会返回错误消息；浏览器不可用时不会返回伪成功图片。

### 11.4 服务器模板绑定

| 方法与路径 | 说明 |
| --- | --- |
| `GET /api/v1/servers/{serverId}/templates` | 该服务器的模板绑定列表 |
| `PUT /api/v1/servers/{serverId}/templates/{templateId}` | 启用或停用，body `{"enabled":true,"settings":{...}}` |
| `DELETE /api/v1/servers/{serverId}/templates/{templateId}` | 解除绑定 |

服务器的模板作用域由路径中的 `{serverId}` 决定，请求体不能改写服务器身份。

## 12. 插件 API

插件全局安装，运行与授权按服务器单独配置。

### 12.1 全局插件

| 方法与路径 | 说明 |
| --- | --- |
| `GET /api/v1/plugins` | 插件摘要列表 |
| `GET /api/v1/plugins/{pluginId}` | 详情，含 `apiVersion`、`entry`、`dependencies`、`permissions`、`configSchema` |
| `POST /api/v1/plugins/import` | 上传插件（ZIP 或 JS），`multipart/form-data` 字段 `file`；可选 `upgrade=true` 表示升级安装 |
| `DELETE /api/v1/plugins/{pluginId}` | 删除插件；仍被服务器绑定时返回错误 |
| `POST /api/v1/plugins/{pluginId}/enable`、`disable`、`reload` | 全局资源状态与重载 |
| `GET /api/v1/plugins/{pluginId}/logs` | 该插件最近日志。省略筛选时返回全部，`scope=install` 仅查安装事件，`scope=server` 仅查实例事件。可单独传 `serverId` 或搭配 `scope=server` 查询单服。未知范围或安装范围同时指定服务器返回 400。每条记录返回 `scope`，实例事件另有 `serverId`。 |
| `GET /api/v1/plugins/{pluginId}/events` | 当前事件订阅，不含处理器实现 |
| `GET /api/v1/plugins/{pluginId}/permissions` | 插件声明的权限 |

全局启用只标记资源可用，不会启动脚本；实际运行必须由服务器绑定触发。

### 12.2 服务器插件授权

| 方法与路径 | 说明 |
| --- | --- |
| `GET /api/v1/servers/{serverId}/plugins` | 该服务器的插件绑定列表，含状态、失败次数与错误 |
| `PUT /api/v1/servers/{serverId}/plugins/{pluginId}` | 保存授权并启用，见下方请求体 |
| `DELETE /api/v1/servers/{serverId}/plugins/{pluginId}` | 解除绑定并停止实例 |
| `POST /api/v1/servers/{serverId}/plugins/{pluginId}/enable` | 启动或从熔断隔离中重新启动 |
| `POST /api/v1/servers/{serverId}/plugins/{pluginId}/disable` | 停止实例，保留授权记录 |
| `POST /api/v1/servers/{serverId}/plugins/{pluginId}/reload` | 重载实例 |

授权请求体：

```json
{
  "enabled": true,
  "grantedPermissions": ["log", "events", "storage"],
  "allowedHosts": ["api.example.com"],
  "config": { "template": "欢迎回来" }
}
```

- `grantedPermissions` 必须是插件声明权限的子集，否则返回错误。
- 未授予的宿主 API 以惰性桩安装，调用无效果。
- 除 `log/events/config/storage/http/ui/command/player/binding/query` 外，`logs` 权限开放当前服务器的只读日志查询 `logs.query(options)`（按级别/组件/关键词/请求 ID/时间范围/分页，强制使用注入的服务器作用域）；`route`、`server`、`adapter` 权限分别开放只读路由、当前服务器状态与受控生命周期/托管文件与备份管理、与当前服务器关联的 QQ 官方 Bot / OneBot 11 管理接口；接口与限制见 [插件开发指南](PLUGIN_DEVELOPMENT.md#路由服务器生命周期与-qqonebot-管理) 与[日志查询](PLUGIN_DEVELOPMENT.md#日志查询)。插件侧 `server.start/stop/restart/backup/restore/upgrade/delete` 与 `adapter.start/stop/restart` 异步受理，不返回操作完成结果；`server.backups/backups` 可查看备份，`server.lockBackup/deleteBackup/setBackupRetention` 管理备份，`server.config/updateConfig` 读写托管运行配置，`server.files/readFile/writeFile` 与 `server.modules/setModuleEnabled/deleteModule` 管理托管文件与模块，`server.bridge` 返回只读 Bridge 聚合快照，`server.install` 创建并启动托管安装任务并返回 `jobId/serverId`，`adapter.test` 同步返回测试结果；`adapter` 另开放 `sendMarkdown`、`sendMedia`、`sendCard`、`uploadMedia` 及高级动作分发 `qq(adapterId, action, params)`（仅 QQ 官方 Bot，含 QQ 群管理与 Markdown 素材动作，动作见管理 API 的 `/adapter/{id}/qq`）。插件事件新增 `adapter.notice.received`、`adapter.request.received`、`route.applied`、`server.process.started/stopped/failed`，其中 QQ 群通知/入群申请也会按服务器关联投递。托管文件/模块/备份写操作仅限本机托管服务器并受原有路径、扩展名与大小校验约束。
- `allowedHosts` 归一化为小写并按字母排序；空白名单等于禁止全部网络访问。
- 服务器必须存在且启用，否则拒绝绑定。

### 12.3 插件页面

| 方法与路径 | 说明 |
| --- | --- |
| `GET /api/v1/plugin-pages?serverId={id}` | 该服务器可见的插件页面 |
| `GET /api/v1/plugins/{pluginId}/pages/{pageId}?serverId={id}` | 加载当前服务器授权的 `page`、`data` 和按名称排序的动作数组 `actions`。同名页面按 `serverId` 隔离，body 可选查询参数对象 |
| `POST /api/v1/plugins/{pluginId}/pages/{pageId}/actions/{action}?serverId={id}` | 执行页面动作，body 为动作输入 JSON |

页面访问要求该服务器上的插件实例正在运行；未授权或未运行返回 `403`。页面 schema 与动作结果都由 WebUI 受控渲染，插件不能注入主页面。

## 13. 当前实现边界与验证状态

- 已实现的 Core 功能包括原版 Bridge 令牌鉴权、心跳、消息转发、玩家状态、绑定查询与准入、命令回执以及服务器快照。
- Core 不打包 Minecraft 插件。插件列表能力声明为 false。跨平台确认、在线更新与任意扩展 RPC 未开放，不支持的请求带有回调 ID 时会收到错误回执。
- `go test ./internal/bridge` 覆盖鉴权、重复令牌、连接撤销、双向转发、状态与绑定回调。另以原版 Java Bridge 1.7.1、1.7.5、1.7.6 和模拟游戏端在本机验证了协议互通。
- 尚未由此文档或自动化测试证明：指定 Minecraft 插件成功加载、真实游戏内聊天双向收发、Paper/Spigot/Folia 兼容、公网 WSS、真实命令执行效果及插件侧权限行为。部署后应先用测试服验证，并把 `online` 状态、游戏内消息和服务器日志作为端到端证据。
- 模板与插件（第 11、12 节）：本机 Edge 已验证入口像素、上下文和进程退出后恢复。插件通过内联 JavaScript 夹具模拟验证，真实包待验收，覆盖命令、事件、页面、存储、两服隔离与禁用后失效。仍未验证：真实平台图片送达（缺 OneBot/QQ 凭据）、渲染并发压测与最低配置、恶意外链/超大文件/死循环的完整对抗测试集。插件为 Goja 同进程运行，不是操作系统级沙箱。
- 插件宿主的路由/服务器/适配器权限通过 Go 单元测试覆盖服务器作用域、未授权惰性桩、密钥不泄漏、托管与远程生命周期差异、备份/恢复、适配器连接控制以及 QQ/OneBot 管理动作；OneBot 通知/请求事件解析与插件事件投递由 events/adapter 测试覆盖；真实 Minecraft 插件在游戏内调用、托管进程事件联调与真实 QQ/OneBot 账号送达仍需环境验收。

## 12. 实现位置

- Bridge 协议与处理：`internal/bridge/protocol.go`、`internal/bridge/security.go`、`internal/bridge/server.go`
- Minecraft/社交同步：`internal/bridge/router.go`
- 管理 API 路由：`internal/api/routes.go`
- Bridge 管理 HTTP API：`internal/api/bridge_handlers.go`
- 管理认证：`internal/api/auth.go`
- Bridge 与管理服务配置/监听：`internal/config/settings.go`、`internal/bootstrap/run.go`
