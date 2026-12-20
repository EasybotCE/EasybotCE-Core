# EasyBotCE Minecraft Bridge（Core 服务端）

API 调用、原版 Java Bridge 握手帧、插件与 Core 的操作字段、HTTP 管理接口及验证边界已整理在[《EasyBotCE API 调用手册》](API_CALLS.md)。本页保留部署提示与快速边界说明。

本仓库实现的是 Go Bridge 服务端，不实现、不打包 Minecraft 插件本体。Minecraft 插件由使用方从已授权的 EasyBot 插件项目单独构建和部署；Core 仓库不复制插件源码、反编译源码或二进制。

## Core 端配置

1. 在 EasyBotCE 管理台创建并启用 Minecraft 服务器记录，妥善保管记录详情中的 Bridge token。
2. Bridge 默认监听 `0.0.0.0:26991/bridge`。只允许受信网络访问；公网使用需配置 `bridge.tls.certificate` 和 `bridge.tls.privateKey`，并让插件通过 `wss://` 连接。TLS 证书与管理台 HTTPS 配置相互独立。
3. 将插件的服务地址改为 Core 的实际地址。同机默认使用 `ws://127.0.0.1:26991/bridge`，部分原版插件预填的端口为 26990。将服务器「接入凭据」中的令牌填入插件的 token 字段。
4. Core 使用原版 `easybot-bridge` 1.7.x 的令牌鉴权和顶层 JSON 帧，已移除自定义 v2。令牌会直接出现在协议帧中，Java 客户端也可能将其写入日志。限制日志访问并在分享前脱敏。令牌泄露后立即轮换。每台服务器使用唯一令牌，避免两个插件实例互相替换连接。
5. 管理台 Bridge 状态来自实际连接，不从服务器记录的 `enabled` 字段推断在线。可使用 `GET /api/v1/bridge/status` 查看连接状态；认证后的 `POST /api/v1/bridge/{id}/send` 可发送测试消息。

## 已实现与边界

Core 接收聊天、进退服、死亡和玩家状态事件；支持 `SEND_TO_CHAT` 广播及 `RUN_COMMAND` 请求/回执；支持心跳、身份认证、连接替换、离线状态和在线人数。消息转发由既有 `sync-rules` 记录和启用的服务器会话关联共同控制，在管理台「互通」配置。`RUN_COMMAND` 是高权限能力，无命令白名单或独立沙箱；插件返回的回执只表示已接收/提交，不代表游戏端命令效果已验证。

本地 Go 测试覆盖令牌鉴权、无效帧拒绝、状态更新和连接生命周期。已用原版 Java Bridge 1.7.1、1.7.5、1.7.6 在回环网络完成握手与双向收发，游戏行为使用测试替身。另用 1.7.6 客户端与独立 Core 进程验证了管理 API 的快照、控制台回执、广播与令牌轮换断连。Minecraft 插件加载、游戏内效果和公网 WSS 尚待验证。

## 绑定 Core API（部分实现）

管理员登录后可创建一个限时绑定挑战：

```http
POST /api/v1/servers/{serverId}/bindings/challenges
Content-Type: application/json

{"playerUuid":"<Minecraft UUID>","lifetimeSeconds":300,"maxAttempts":5}
```

响应中的验证码只能成功消费一次。玩家在已关联到该服务器且启用的群中发送 `绑定 <验证码>`，Core 按验证码的服务器归属校验当前适配器与群关联。共享群可完成另一台服务器的绑定，不要求该服务器是群内命令消费方。`groupId` 不再作为授权边界。限制服务器加入时，可在服务器 detail 中设置 `requireBinding: true` 与 `kickMessage`。管理员通过 `/api/v1/servers/{serverId}/bindings` 的列表、删除和审计接口管理绑定；旧全局绑定入口返回 410。完整契约见 [服务器作用域](SERVER_SCOPE.md)。

玩家也可由插件通过 `START_BIND` 请求验证码。跨平台二次确认和退群解绑尚未开放。管理 HTTP 接口始终需要本地管理会话。
