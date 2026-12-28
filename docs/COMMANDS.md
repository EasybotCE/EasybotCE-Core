# 文本命令与权限

当前动作支持原会话文本回复和已启用图片模板，图片失败可按配置回退文本。命令可独立要求发送者已绑定当前服务器。可显式开启 PAPI 查询。群聊命令不执行宿主 shell 或 Minecraft 指令；管理员仍可在服务器概览使用游戏控制台。服务器数据归属及完整接口见 [服务器作用域契约](SERVER_SCOPE.md)。

## 配置与操作

命令和命令身份在每台服务器范围内独立保存；保存后对运行时生效。群、频道和私聊必须关联当前服务器，并打开该关联的会话与命令开关。同一个平台会话可关联多台服务器；服务器、会话关联与命令三者均按路由服务器隔离。

服务器详情提供可搜索筛选的命令列表、结构化编辑和高级 JSON，并提供命令身份规则树、草稿模拟、多命令诊断与执行审计。接口均带服务器 ID；不带服务器的旧命令 API 及通用 records 命令读写返回 410。角色管理从服务器命令页进入独立路径 `/servers/{serverId}/roles`，面包屑可返回当前服务器及命令页。蓝色逻辑组支持 AND、OR、NOR，账号、会话、绑定条件可嵌套、折叠、删除；提供保存状态、撤销、离开提醒和高级 JSON。保存期间禁用编辑，失败保留草稿。命令身份通过 `/api/v1/servers/{serverId}/records/command-identities` 维护。旧成员列表按 OR 显示，保持平面成员结构时继续保存 members，避免给已有 1000 个成员的角色增加虚拟根节点。

关键词模式使用前缀 + 关键词/别名 + 空格分隔参数；匹配区分大小写。正则模式使用 Go RE2，对移除前缀后的整条正文匹配，捕获组是参数；不支持回溯、反向引用或别名。单条输入最多 8192 字节，正则最多 256 字节。

回复变量为 `{sender}`、`{senderId}`、`{peerId}`、`{args}` 和 `{arg1}` 等。只替换为文本，不进行表达式求值。配置和展开后的回复最多 4000 字节。参数数量范围 0–32。

在服务器的命令工作室中，可以按名称、关键词或别名查找命令，切换卡片和列表视图。编辑文本回复或图片失败回退时，点击「高级文本编辑器」可设置 Minecraft 颜色、样式和选区渐变。预览使用示例值，聊天平台可能直接显示格式码。字节数按 UTF-8 统计，实际展开后仍由 Core 校验长度。点击「应用到草稿」后还需保存命令才会生效。

在回复框输入 `{` 可补全 Core 变量，输入 `%` 可补全常见 PlaceholderAPI 写法。用上下键选中候选，Enter 或 Tab 插入，Esc 关闭候选。高级编辑器也可以按名称或描述查找变量，在光标处插入或替换选区。PAPI 目录是本地编辑提示，不探测服务器扩展。未开启 PAPI 解析的文本命令会原样发送 `%player_name%` 等占位符。高级编辑器的渐变使用 Ant Design ColorPicker，可调整颜色和色标；变量选择器使用独立的搜索与详情窗口。图片失败回退文本中的 Core 和 PAPI 变量都会原样发送。

### PAPI 查询

命令编辑器选择 PAPI 或打开「PAPI 解析」后，保存 `action: {"type":"papi","papiPlayer":"auto"}`。每条回复允许 1–32 个不同的 `%扩展_参数%` 占位符。只有管理员在回复模板中写入的占位符会查询，成员消息、昵称和查询结果中的变量不会再次展开。PAPI 模式与图片模式互斥。

- `auto` 默认对包含 `%player_…%` 的模板使用发送者在本服最早绑定玩家，其他模板不传玩家。
- `bound` 对全部扩展传入本服绑定玩家。Vault 等其他依赖玩家的扩展可使用此项。
- `server` 不传玩家，只解析无需玩家上下文的扩展。
- UUID 绑定必须已有本服 Bridge 上报的玩家名称；不使用社交昵称充当游戏名。旧名称绑定可使用记录的名称标识。无法确定玩家时拒绝查询。
- 通过已鉴权的本服 Bridge 发送 `PLACEHOLDER_API_QUERY`，携带 `player_name`、`query_text` 和 `callback_id`。不同占位符以换行组成一次查询，返回结果按行对应。不支持包含换行的单个扩展结果，长度上限 4000 字节，超时 3 秒。
- 沿用命令的会话关联、权限、绑定、限流和去重。插件离线、超时、扩展未解析或返回无效时不发送回复，在命令审计中保留具体原因。模板中的 Core 变量和已解析 PAPI 结果在同一遍展开。
- 草稿模拟与诊断不调用插件，PAPI 仍显示占位符。运行时需要服务器插件支持 PAPI 查询，且安装 PlaceholderAPI 及对应扩展。插件不支持时不会退回执行游戏指令。

示例 `commands.detail`：

```json
{
  "keyword": "问候", "aliases": ["hello"], "prefix": "/", "match": "exact",
  "reply": "你好，{sender}！{arg1}", "permission": "all", "identityId": "",
  "adapterIds": [], "peerTypes": ["group", "private", "channel"], "peerIds": [], "userIds": [],
  "minArgs": 0, "maxArgs": 1, "userCooldown": 3, "peerCooldown": 1, "perMinute": 30
}
```

`serverId` 在记录顶层，由 API 路由确定，不放入 detail。列表为空代表不额外限制该维度；会话允许列表为空也只允许当前服务器的命令。peer ID 与 user ID 在不同适配器可能同名，敏感命令建议同时限制 adapterIds。群命令允许列表与命令自身范围取交集，不授予额外权限。

规则按记录 ID 排序，首个启用且格式有效的匹配命令处理后停止，包括权限拒绝；避免配置重叠关键词。停用、错误格式和不匹配的记录不执行。未关联、服务器禁用或没有消费方时不执行旧全局命令。

## 权限与命令身份

- `all`：任意符合范围的用户。
- `admin`：可信角色 `admin` 或 `owner`。
- `owner`：只允许可信 `owner`。
- `custom`：命中同一服务器内指定且启用的命令身份。

QQ 官方 Bot 未提供可靠群管理员身份时为 `unknown`，不能通过 `admin`/`owner` 权限。可用 `custom` 精确指定对应适配器的 QQ OpenID，不能把 OneBot QQ 号用于官方 Bot。命令身份成员按适配器、平台、用户 ID 和角色匹配；缺少配置、身份停用或引用无效均默认拒绝。删除被引用身份后，相应命令默认拒绝。

### 组合身份规则

身份 detail 支持 rule 或旧 members，两种非空配置不能并存。旧配置保持兼容，编辑器仅在用户保存该身份时改写为等价的规则树。

```json
{
  "rule": {
    "type": "all",
    "children": [
      { "type": "bound" },
      { "type": "member", "adapterId": "适配器 ID", "platform": "qq", "role": "admin" }
    ]
  }
}
```

逻辑组 type 为 all、any、none，分别表示全部满足、任意满足、所有子条件均不满足。组至少包含一个子条件，根节点计为第 1 层，最多 5 层、1000 个节点。member 使用与旧成员相同的适配器、平台、用户和角色条件。conversation 必须指定 adapterId、peerType、peerId，仅在当前服务器的会话边界内判断。bound 查询实际发送者在当前服务器的绑定关系。

空组、未知节点、失效身份和绑定查询故障均拒绝授权。故障不会经否定组反转为允许。规则执行、草稿模拟和服务器命令诊断共用求值逻辑。requireBinding 同样在三条路径中检查。模拟不发送消息、不消费验证码或冷却、不新增执行审计。

## 冷却、执行与审计

每用户冷却按服务器、命令、适配器、会话及用户隔离；每会话冷却按服务器、命令、适配器及会话隔离。每分钟限额按服务器、命令和适配器统计。最多 4 条命令同时发送，每次总发送上下文最多 10 秒；内存限流缓存有容量限制，满时拒绝新执行。冷却状态不跨进程重启，执行去重凭据跨重启保留。

发送携带原消息 ID，QQ 使用被动回复；OneBot 忽略引用参数。只有明确未接受的 offline/rate_limited 错误会进行最多 3 次有界尝试，并遵守 QQ Retry-After。网络超时、断连或其他结果不明错误不自动重发。

执行审计保存 30 天，不记录消息或回复正文，包含服务器、命令、适配器、会话、用户、事件、原因和耗时。`accepted` 表示平台 API 接受，非目标会话真实送达；`failed` 表示失败或未确认，须看 reason；`rejected` 表示权限/参数/限流等拒绝；`reserved` 表示预留后发生中断，结果未知，系统不会自动重发。

## 模拟与诊断 API

模拟只检查给定样例的配置、关联、身份和参数，不发送、不消耗冷却、不读取另一实时实例的内存限流状态，也不新增审计。样例角色不能改变真实平台角色。草稿模拟和多命令诊断共用同一判断。

所有服务器作用域接口都要求有效服务器 ID；请求中的 `event.serverId` 不覆盖路由和已保存关联。旧全局命令接口返回 410。

- `POST /api/v1/servers/{serverId}/commands/validate` 接收 `detail` 字符串，执行与保存相同的配置及身份引用校验，成功返回 `valid:true,persisted:false`。
- `POST /api/v1/servers/{serverId}/commands/{id}/simulate` 模拟已保存命令。
- `POST /api/v1/servers/{serverId}/commands/simulate` 模拟已保存命令或草稿。样例事件如下：

```json
{
  "event": {
    "type": "message", "adapterId": "适配器 ID", "platform": "qq",
    "messageType": "group", "peerId": "群 ID", "senderId": "用户 ID",
    "senderName": "测试用户", "senderRole": "member", "content": "/hello 世界"
  }
}
```

  已保存命令使用 `id` 替代草稿字段；草稿使用 `detail`（TextCommand 的 JSON 字符串）和 `enabled`，两种方式互斥。没有持久化 ID 的新草稿不能命中群的非空命令允许列表；保存并纳入允许列表后可按 ID 验证。成功返回 `simulated:true,executed:false,result:<CommandDecision>`。
- `POST /api/v1/servers/{serverId}/commands/diagnose` 接收相同的 `event`，独立检查最多 500 条记录，返回 items、matched、allowed、invalid、disabled、unsupported、conflict、firstMatchId。每条结果使用运行时判断，包括真实群开关、命令允许列表、范围与命令身份成员。角色来自管理端输入的假设事件，不改变真实平台授权。
- 匹配超过一条时 `conflict=true`，包含权限拒绝的匹配。`firstMatchId` 遵守运行时的 ID 升序及首个匹配规则；`allowed` 是各条独立判断数量，不代表都会执行。

旧的 message/context 预览请求返回 400，调用方应改传 `event`。#10 的独立 `schemaVersion/triggers/identity` 预览引擎及第二套编辑器已移除；已有 schemaVersion 预览记录保留原始 JSON，不自动转换、启用或删除，可在服务器命令页只读查看并明确删除。诊断将其计入 unsupported，不把合法运行命令误报为无效。配置语义不自动迁移。

删除命令前应从该服务器关联会话的允许列表移除引用；存在引用时返回 409 并指出会话。旧孤立引用可保留并关闭群或命令开关，不会自动清空为允许全部。

## 边界与验证

本地 HTTP/SQLite 回归覆盖合法文本命令、与运行模拟的一致性、冲突顺序、旧预览隔离、鉴权、输入上限和无写入副作用。真实 QQ 账号和 Minecraft 插件行为仍需另行验证。

旧身份已有 1000 条成员规则且保持平面成员结构时，保存继续使用 members 格式，避免增加逻辑根节点后超出规则树限制。
