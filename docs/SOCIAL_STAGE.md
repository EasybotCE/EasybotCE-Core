# 社交接入、文本命令与权限：PR #11

> 本文保留社交接入阶段的协议与验证说明。命令、身份、绑定和会话配置均使用服务器作用域，数据归属和隔离规则以 [SERVER_SCOPE.md](SERVER_SCOPE.md) 为准；管理台当前页面及边界见 [WEBUI.md](WEBUI.md)。页面功能已接入管理 API 不代表真实平台账号及 Minecraft 插件端到端验收通过。

本阶段实现产品入口、OneBot 11、QQ 官方 Bot、群/频道设置、统一社交事件，以及无需 Minecraft 的文本命令、身份授权、冷却限流和审计。Minecraft、AI、JS、物品预览、群内登录/密码/三连、跨服、游戏图片与 Docker/FULL 均继续暂缓。

## 接入流程

1. 启动发布包中的 Go 程序，打开管理台（默认 5001），无需 Vite。
2. 创建 OneBot 11 正向 ws/wss，或 QQ 官方 Bot。QQ 官方 Bot 固定使用 Gateway WebSocket 长连接接收事件，不提供 Webhook 回调；旧配置中的 `Mode` 字段会被忽略。新建配置默认不订阅需要私域权限的频道全部消息，只有账号获授权时再启用。列表不回显凭据，编辑留空保留旧密钥。
3. 保存、测试、手动启动。OneBot 测试验证身份；QQ 官方 Bot 测试只验证 token 和网关地址。测试不启动持续连接，也不证明消息权限。
4. 通过平台目录发现群和频道，再为服务器保存独立的会话关联和开关。OneBot 调用群列表；QQ 频道分页查询 guild 后查询文字子频道。QQ 普通群通过消息、机器人入群及通知事件观测，列表不是完整群目录。重新观测不覆盖已保存的关联配置。
5. 通过服务器作用域 API 创建文本命令和身份；群、频道和私聊均须有该服务器的启用关联和命令开关。会话允许列表只包含当前服务器命令，空列表表示不额外限制；共享会话只启用一台服务器消费命令。服务器详情提供当前服务器的命令和身份管理、模拟诊断入口；页面行为及验证边界见 [WEBUI.md](WEBUI.md)。

停止、停用、删除遵循运行时生命周期。停用先停止，删除同时清除群设置和收件箱；开启启动配置不等于当前已连接。更新运行中的配置会重新连接。

## 事件及恢复语义

- 事件统一包含平台、适配器、会话类型/ID、事件/消息 ID、用户 ID、显示名、可信角色、时间和正文。QQ OpenID 与 OneBot QQ 号分开使用；无法确认角色时为 unknown。
- 基础过滤只丢弃机器人、自身、缺失身份、非法会话类型与重复事件；未关联服务器或关联未启用的会话仍通过基础过滤，AI 对话等基础功能照常消费，未关联的会话只被观测以便在控制台建立关联。命令、群消息转发、插件事件与运维等服务器功能才要求会话关联了至少一个启用中的服务器。基础消费者在事件处理成功时执行一次；服务器功能失败触发重试时不会重复触发基础消费者。普通群与频道不会混用 ID。管理诊断主动发送不受群事件开关限制。
- 生产 Store 使用数据库 `social_inbox`，不再使用容量 256 的内存队列。每适配器独立消费；存储或消费者错误保留事件并重试，状态显示 queueError。处理结束立即清除正文，24 小时内保留短期接收去重凭据。尚未处理的正文会暂存在数据库，备份同样可能包含这些内容。
- 重启后恢复尚未完成的事件；超过入库时间 15 分钟的事件只做过期清理，避免积压命令很久以后执行。停用/离线时暂停消费。生产部署须单进程独占数据库；不提供多实例任务租约。
- 相同平台事件按适配器、会话、发送者、类型和稳定 ID 去重。缺少平台 ID 的消息分配内部 ID，保证同一条入库记录恢复时稳定，不能识别上游无 ID 的重新投递。
- QQ Gateway 在重连后使用 session/seq Resume，序号仅在事件入库后推进；Webhook 接收已移除，不再支持平台回调重投。OneBot 正向 WS 不提供统一历史重放合同，数据库故障前未成功入库的消息无法保证补回。磁盘损坏、上游不补发和发送超时均不能承诺“绝不丢失”或端到端 exactly-once。
- 命令有独立持久化执行凭据：先原子预留再发送。崩溃后已预留的命令不会重发，保留 reserved 以供排查；这避免重复回复，但中断时可能未发送，不能视作已送达。

## 命令及管理 API

具体配置、权限、模拟和审计见 [文本命令说明](COMMANDS.md)。管理 API 新增：

- `POST /api/v1/servers/{serverId}/commands/{id}/simulate`：只读模拟匹配、参数、服务器关联、会话开关和权限，不发消息、不消耗冷却、不写执行审计。
- `GET /api/v1/servers/{serverId}/commands/audit`：当前服务器最近 200 条执行记录。
- 命令在 `/api/v1/servers/{serverId}/commands` 配置；命令身份使用 `/api/v1/servers/{serverId}/records/command-identities`，保存时校验同服引用。旧全局命令不自动分配给服务器，不参与执行。
- 服务器关联上的 `allowedCommands` 保存同服务器的命令允许列表；会话与命令开关对群、频道及私聊均生效。
- 数据库迁移 8 为 social_groups；9 为 social_inbox；10 为群命令范围和 command_executions 及查询索引；17 删除适配器侧的会话启用、命令开关、允许列表与群启用凭据表，适配器目录仅保留发现与会话基本资料。升级前备份，新 schema 不支持直接用旧程序回退写入。MySQL DDL 中断后可检查已有列继续迁移。

## 扩展管理与协议适配动作

除收发消息、群目录和成员管理外，适配器补充了以下常用能力。管理端可通过 `POST /api/v1/adapter/{id}/recall`、`GET .../info`、`GET .../friends`、`POST .../onebot`、`POST .../group-ban`、`POST .../group-kick`、`POST .../send-markdown`、`POST .../send-media`、`POST .../send-card`、`POST .../upload-media`、`POST .../qq`、`POST .../media-file`、`POST .../markdown-image` 调用（另见 [API 手册](API_CALLS.md)），插件侧则通过 `adapter` 权限调用同一组动作（见 [插件开发指南](PLUGIN_DEVELOPMENT.md#路由服务器生命周期与-qqonebot-管理)）；插件调用仅限与当前服务器关联的适配器/会话。当前阶段以 QQ 群机器人为验收范围，频道机器人能力不作为本阶段范围。

- **QQ 官方 Bot API 基础**：按 2026-08-10 官方变更，默认 API 与获取 token 的域名统一为 `https://api.bot.qq.com`（`/app/getAppAccessToken`）；配置中的 `APIBase`/`TokenURL` 仍可覆盖以连接本地模拟器。失败判断以响应体 `err_code`（兼容旧的 `code`）与 HTTP 状态为准，不再只依赖 HTTP 状态码。仅 `50000000-59999999` 服务端内部错误做最多 2 次指数退避+抖动重试（重试期间请求体中的 `msg_id`/`msg_seq` 保持不变，供平台去重）；`40011027`（AccessToken 无效或过期）清空缓存并重新获取凭证后重试一次；其他业务错误不自动重试，限流错误记录 `Retry-After` 冷却窗口。
- **QQ 官方 Bot 消息能力**：支持撤回（群/C2C/频道）、群信息（`GET /v2/groups/{group_openid}/info`）、频道服务器信息（`GET /guilds/{guild_id}`）、子频道列表（`GET /guilds/{guild_id}/channels`）与子频道详情（`GET /channels/{channel_id}`）；支持 Markdown 消息（群/C2C `msg_type=2`，频道 `markdown` 字段）、富媒体消息（`msg_type=7`）、图文卡片消息（`msg_type=8`，校验 `tuwen` 字段限制）、频道 Embed/Ark 消息与频道私信（创建/发送文本或 Markdown/撤回）。引用回复对同一条 `msg_id` 的连续回复使用递增 `msg_seq`（10 分钟窗口内保留最近 1024 个引用键）。媒体上传支持三种官方方式：URL 上传、≤5 MiB 的 multipart 二进制直传，以及按 `upload_prepare` → 分片 PUT → `upload_part_finish` → `files` 合并的完整分片流程（≤200 MiB）；`sendMediaUrl` 按 `kind+peer+file_type+url` 缓存 `file_info`，在其 `ttl` 到期前复用、过期后自动重新上传（`ttl=0` 视为长期有效）。工具调用仍需真实账号具备对应权限（部分接口需白名单），错误沿用现有分类与脱敏。
- **QQ 官方 Bot Markdown 素材管理**：按官方 `media-images/prepare` → 预签名 PUT → `media-images/complete` 流程上传 png/jpeg/gif/webp 图片（单张 ≤10 MiB），获得 `qqbot-media://image/v1/<token>` 引用后可直接写入 Markdown 内容；支持素材列表查询与删除（释放 100 张配额）。管理端通过 `POST /api/v1/adapter/{id}/markdown-image`（multipart）或 `/qq` 的 `uploadMarkdownImage` 动作上传；`/qq` 另提供 `markdownImages`、`deleteMarkdownImage`。预签名 PUT 不携带 Authorization，Content-Type 必须与 prepare 一致；图片有效期与配额以平台规则为准。
- **QQ 官方 Bot 群管理**：面向 QQ 群机器人补充群状态（`bot_state`）、群公告分页（`announces`）、入群申请列表与审批（`join_request_list`、`approval_join_request/{member_openid}`）、入群自动审批策略（`join_approval_strategy` 列表/创建/修改/删除/执行/白名单）、群黑名单查询与操作（`member_blacklist`）、群禁言状态查询与成员禁言设置（`restrict_chat_setting`）。管理端通过 `POST /api/v1/adapter/{id}/qq` 的 `groupBotState`、`groupAnnounces`、`groupJoinRequests`、`approveGroupJoinRequest`、`joinApprovalStrategies`、`createJoinApprovalStrategy`、`updateJoinApprovalStrategy`、`deleteJoinApprovalStrategy`、`executeJoinApprovalStrategy`、`updateJoinApprovalWhitelist`、`groupBlacklist`、`modifyGroupBlacklist`、`getGroupRestrictChatSetting`、`setGroupRestrictChatSetting` 调用；插件侧通过 `adapter.qq(adapterId, action, params)` 使用同一组动作。群管理接口通常要求机器人已连接、为群管理员或具备对应权限；黑名单与自动审批策略当前为平台内邀能力。单次黑名单操作最多 20 人，禁言设置最多 20 人；自动审批策略最多关联 100 个群，白名单单次最多 10000 个号码；具体参数与平台限制见 [API 手册](API_CALLS.md)。
- **QQ 官方 Bot 频道管理（非本阶段范围）**：保留已有频道成员、权限位图与表情表态能力，但频道机器人不在本阶段验收范围。
- **OneBot 11**：好友列表（`get_friend_list`）、陌生人信息（`get_stranger_info`，`no_cache:true`）、群信息（`get_group_info`，`no_cache:true`）、撤回（`delete_msg`）、禁言（`set_group_ban`，0–2592000 秒）、踢人（`set_group_kick`，`reject_add_request:false`）以及好友申请/群邀请审批动作（`set_friend_add_request`、`set_group_add_request`，可通过 `POST .../onebot` 或插件 `adapter.onebot` 的 `params` 传入 `flag`、`approve` 等字段）；同时开放白名单内的原始动作查询（登录信息、状态、版本、群列表/成员、发送消息等）。数字 ID 在本地校验，非数字参数不会发送到协议端。
- **OneBot 11 通知与请求事件**：解析群/私聊 `notice` 与 `request` 的群号、用户号、操作者、请求类型、备注、`flag`、禁言时长与文件信息，经持久化收件箱后以 `adapter.notice.received` / `adapter.request.received` 插件事件投递给会话关联的启用服务器；事件对象新增 `operatorId`、`targetId`、`comment`、`flag`、`duration`、`fileName`、`fileSize` 字段，未映射字段仍保留在 `raw`。不进入命令、消息转发或 AI 对话链路。未关联服务器时不投递（群通知只记录会话发现）。由于 OneBot 通知通常没有稳定事件 ID，这类插件事件仅尽力去重，重连补发可能重复。
- **QQ 事件更新**：群通知识别 `GROUP_ADD_ROBOT`、`GROUP_DEL_ROBOT`、已下线的 `GROUP_MSG_RECEIVE`/`GROUP_MSG_REJECT`、`GROUP_BOT_RECV_SCOPE_CHANGE`、`GROUP_BOT_PROACTIVE_MSG_CHANGE`、`GROUP_MEMBER_ROLE_CHANGE`、`GROUP_BOT_PERMISSION_CHANGE`、`GROUP_MEMBER_ADD`、`GROUP_MEMBER_REMOVE`；入群申请 `GROUP_JOIN_REQUEST` 映射为 `request` 事件（`subType=group`，保留 `join_request_id`、验证消息与 `raw`）。默认 Intents 已包含 `GROUP_MEMBER_EVENT (1<<24)`，以接收群成员与入群申请事件。群通知/请求仅投递给关联且启用中的服务器，类型分别为 `adapter.notice.received` 与 `adapter.request.received`；未关联时只记录群发现。
- 仍未实现：频道身份组成员/子频道/日程/公告管理等频道能力（不在本阶段范围）、QQ 素材与群能力在真实账号下的权限/配额/送达验收、OneBot 审批结果的客户端回调（审批动作本身已开放）、较少见通知字段的逐一映射，以及真实账号下的平台权限验收。

## 验证边界


本地自动化覆盖 Gateway 事件入库、入群观测、去重及跨重启存储、Gateway Resume、命令匹配/权限/身份/参数/限流，以及 Gateway → 收件箱 → 群/C2C/频道命令 → 平台 HTTP 回复集成链路。平台 401 不退出管理会话，管理会话 401 才退出。

扩展管理与协议适配动作由 httptest/WebSocket 模拟服务器覆盖：QQ 与 OneBot 的撤回/群信息/好友/禁言/踢人/白名单动作、QQ Markdown/富媒体/图文卡片消息、URL 上传与缓存 TTL 失效重传、分片上传与二进制直传、QQ 群状态/公告/入群申请审批/黑名单/禁言、入群自动审批策略与白名单、QQ Markdown 素材上传（prepare/PUT/complete）与列表删除、QQ 群事件映射与插件事件投递、频道成员/权限/表情表态/私信/Embed/Ark、OneBot `set_friend_add_request`/`set_group_add_request` 审批动作与通知扩展字段、QQ 回复 `msg_seq` 递增、错误码分类/服务端错误重试/`40011027` 取 token 重试、OneBot `notice`/`request` 字段解析与插件事件投递、以及管理 HTTP 端点（含参数校验、白名单拒绝和未登录拒绝）。真实 QQ 官方 Bot / OneBot 11 账号下的接口权限、事件字段差异与消息送达尚未实测；本次未进行真实账号验收。

检查命令：`go test ./...`、`go vet ./...`、`npm test --prefix web`、`npm run build --prefix web` 和 `node build.mjs`。

用户确认暂时没有真实账号：P0 本轮完成代码与自动化验收，真实 OneBot/QQ 账号权限、实际送达和长期稳定性继续待实测。MySQL/PostgreSQL 新迁移本轮若无实例，不声明已在外部数据库实测。Bridge 既有代码保留，不进行 Minecraft 验收。

协议依据：[QQ 事件接收与通知](https://bot.q.qq.com/wiki/develop/api-v2/dev-prepare/interface-framework/event-emit.html)。

本地 Edge 无头界面回归已覆盖内嵌页面登录、命令表单保存、模拟解析、身份规则保存、服务器关联开关与允许列表的保存/重新发现；未发现页面脚本异常。此为自动化界面测试，不代替人工平台验收。
