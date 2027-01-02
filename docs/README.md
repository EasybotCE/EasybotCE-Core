# 文档索引

本目录按“当前契约、实施设计、历史规划”分层。修改代码、协议或页面流程时，应先确认改动是否已经写入对应契约，再实施代码和测试。

## 文档状态

| 文档 | 状态 | 用途 |
| --- | --- | --- |
| [开发说明.md](开发说明.md) | 当前 | 本地开发、构建、配置、数据库和运行边界 |
| [WEBUI.md](WEBUI.md) | 历史设计 | React 管理台重写前的信息架构参考，当前实现以 [管理台设计总览](管理台设计总览.md) 和代码为准 |
| [API_CALLS.md](API_CALLS.md) | 当前 | 当前管理 HTTP API 与原版 Bridge 协议调用手册 |
| [API_BRIDGE_SNAPSHOT.md](API_BRIDGE_SNAPSHOT.md) | 已实现 | `GET /api/v1/servers/{serverId}/bridge` 的聚合快照契约 |
| [SERVER_SCOPE.md](SERVER_SCOPE.md) | 当前 | 服务器作用域的数据归属、隔离规则和现有 HTTP 路由 |
| [COMMANDS.md](COMMANDS.md) | 当前 | 文本命令、身份权限、模拟、诊断和审计边界 |
| [SOCIAL_STAGE.md](SOCIAL_STAGE.md) | 当前阶段边界 | OneBot 11、QQ Bot、群/频道发现和验收边界 |
| [BRIDGE_MCDR.md](BRIDGE_MCDR.md) | 当前部署摘录 | Minecraft Bridge 的部署与快速边界；协议字段以 `API_CALLS.md` 为准 |
| [项目结构检查.md](项目结构检查.md) | 历史检查 | 旧版结构记录，不代表当前实现 |
| [PLAN.md](PLAN.md) | 历史规划 | 初始重建规划基线，不代表当前承诺或实现状态 |
| [REMAINING_PLAN.md](REMAINING_PLAN.md) | 历史规划 | 后续产品策划和已执行工作包背景，不代表当前实现状态 |
| [DEVELOP_REVIEW_FIXES.md](DEVELOP_REVIEW_FIXES.md) | 历史记录 | 指定基线版本的代码审查修复对照 |
| [ASSET_RUNTIME.md](ASSET_RUNTIME.md) | 当前契约 | 图片模板和脚本插件清单、权限表、运行环境与兼容验证矩阵 |
| [TEMPLATE_DEVELOPMENT.md](TEMPLATE_DEVELOPMENT.md) | 当前指南 | 图片模板开发：包结构、渲染上下文、资源限制、发布与调试 |
| [PLUGIN_DEVELOPMENT.md](PLUGIN_DEVELOPMENT.md) | 当前指南 | 插件开发：包结构、十四项权限、宿主 API、事件命令页面与调试 |
| [术语表.md](术语表.md) | 当前 | 管理台命名、状态口径与服务/依赖术语 |
| [管理台设计总览.md](管理台设计总览.md) | 当前 | 新管理台信息架构、技术选型与状态边界汇总 |
| [SERVER_INTEGRATION.md](SERVER_INTEGRATION.md) | 设计契约 | Core 对接外部 `server` 服务的边界（仅 Core 视角） |

> 外部 `server` 服务自身的接口与内部设计属于私有仓库 `https://github.com/EasybotCE/Services`，不在本目录中展开。

## 架构决策

- [ADR 0001：服务器详情工作台](adr/0001-server-detail-workspace.md)
- [ADR 0002：Bridge 快照边界](adr/0002-bridge-snapshot-boundary.md)
- [ADR 0003：主题语义 token](adr/0003-theme-tokens.md)
- [ADR 0004：样式表分层收敛与 preflight](adr/0004-stylesheet-layers.md)
- [ADR 0005：管理台前端重写为 React + Ant Design 6](adr/0005-frontend-react-antd-rewrite.md)
- [ADR 0006：管理台信息架构与导航](adr/0006-console-information-architecture.md)
- [ADR 0007：管理台重写的仓库结构](adr/0007-console-project-structure.md)
- [ADR 0008：外部 server 服务的接入边界](adr/0008-external-server-service.md)
- [ADR 0009：图片渲染器继续使用 Chromium，并提供镜像下载](adr/0009-image-renderer-chromium.md)

## 整理规则

1. 一个主题只有一个主文档。协议字段和路由以 `API_CALLS.md` 或对应设计契约为准，其他文档使用链接引用，不复制完整字段表。
2. 历史规划保留在版本库中用于追溯，但不再把其中的“未来计划”写成当前能力。新增状态说明应更新现行文档或在 `README.md` 中重新定向。
3. `BRIDGE_MCDR.md` 只保留部署摘录，不新增新的协议字段；需要扩展 Bridge 请求、回执或快照语义时，先更新 `API_CALLS.md`、`API_BRIDGE_SNAPSHOT.md` 或 ADR。
4. 只有出现新的独立主题时新增文档。页面布局、交互和主题细节优先合并进 `WEBUI.md`，不要为每个页面建立一份分散的规格文件。
5. 所有状态描述使用“已实现、模拟验证、真实环境验证、待实现”四类边界，不以页面入口、配置 CRUD 或自动化替身代替真实运行验收。
6. 私有 `server` 服务的内部设计只写在私有仓库，Core 文档仅保留对接边界，不复制其接口字段表与运营细节。

## 当前验证边界

实例工作台与聚合快照已实现，协议和页面约束分别以 [API_BRIDGE_SNAPSHOT.md](API_BRIDGE_SNAPSHOT.md) 和 [WEBUI.md](WEBUI.md) 为准。自动化测试和浏览器模拟已覆盖关键边界；真实插件、平台账号及公网 TLS 仍需单独环境验收。
