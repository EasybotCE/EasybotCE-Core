# EasybotCE Core

EasybotCE 的主程序，使用 Go 提供管理 API、React 和 Ant Design 6 提供网页管理台，默认使用 SQLite 保存数据。发布包包含程序和页面资源，解压后即可运行。

## 文档导航

- 开发：[开发说明](docs/开发说明.md) · [API 调用手册](docs/API_CALLS.md) · [网页管理台说明](web/README.md) · [WebUI 重构与状态](docs/WEBUI.md) · [项目结构检查](docs/项目结构检查.md)
- 当前边界：[服务器作用域](docs/SERVER_SCOPE.md) · [社交平台状态](docs/SOCIAL_STAGE.md) · [WebUI 实施状态](docs/WEBUI.md)
- 协作：[贡献规范](CONTRIBUTING.md) · [署名说明](AUTHORS.md) · [许可证](LICENSE)

## 当前进度

当前迭代包含社交接入、群/频道配置、统一事件、文本命令与权限。管理台提供 Minecraft 服务器记录和 Bridge token 配置入口；这不代表真实插件互通、游戏服行为或绑定流程已完成验收。验收边界及操作流程见 [社交接入阶段说明](docs/SOCIAL_STAGE.md) 和 [Minecraft Bridge 说明](docs/BRIDGE_MCDR.md)。

| 功能 | 状态 |
| --- | --- |
| 管理台、配置管理、登录认证、持久化运行日志 | 已实现 |
| OneBot 11 正向 WebSocket 适配器 | 已实现连接、消息收发接口、状态管理与断线重连；已通过协议模拟器验证，真实账号仍待验收 |
| QQ 官方 Bot 适配器 | 已实现 Gateway WebSocket 长连接接收、QQBot token、群/C2C/频道收发和频道发现；真实账号仍待验收 |
| 文本命令与权限 | 已实现匹配、文本回复、身份授权、群级范围、冷却限流、模拟解析和执行审计；自动化验证通过，真实账号待测 |
| MySQL、PostgreSQL 存储 | 已提供实现和集成测试；具体版本以对应 CI 验证结果为准 |
| Minecraft 桥接、基础消息转发及部分绑定 | 现有代码保留，本期不推进或验收游戏对接；不声明真实插件兼容 |
| JavaScript 插件执行 | 已实现 Goja 同进程运行时：清单/依赖校验、逐服务器授权、事件总线、命令注册、schema 页面、配置/存储/HTTP 宿主后端、执行超时与失败熔断；自动化夹具验证通过。不是操作系统级沙箱 |
| 图片模板渲染 | 已实现受限 Chromium 渲染、渲染任务诊断、资源校验、版本草稿回滚与可视化编辑器；本机 Edge 已验证入口像素、上下文和浏览器退出后恢复。目标环境与平台图片送达待验收 |
| AI 对话 | 尚未实现；已有配置入口不代表运行能力可用 |

产品与代码的当前状态请以[开发说明](docs/开发说明.md)及各专题状态文档为准。历史规划文档仅作为需求背景，不代表当前承诺或已实现状态。

## 快速开始

1. 从 [发布版本](https://github.com/EasybotCE/Core/releases) 下载适合当前系统的发布包。
2. 解压到可写目录，页面资源已内置于程序中。
3. Windows 双击 `easybotce.exe`；Linux 在解压目录运行 `./easybotce`，缺少执行权限时先执行 `chmod +x easybotce`。
4. 浏览器打开 `http://127.0.0.1:5001`，运行期间保持程序窗口或终端打开。

默认管理服务与 Bridge 均绑定全部网卡。浏览器访问管理台时必须输入配置中的管理密码；普通用户不需要安装 Go、Node.js、数据库服务器，也不需要额外启动前端服务。外网使用前请配置防火墙，并建议为管理服务启用 HTTPS。

Windows 双击启动失败时会显示错误原因，按回车后关闭窗口；从已有终端或自动化任务启动时，程序直接返回错误码。

## 配置与登录

**旧版升级前请停服并备份配置和数据库，解压时保留已生效的 `config.json`。** 默认库为 `appdata/easybot.db`。首次使用包内默认数据库设置时，即使已填写管理密码，Core 仍会检查旧 `appsettings.json` 和旧库。遇到不明确的路径或多份候选库会停止启动。请按[升级说明](docs/开发说明.md#旧库选择)指定原库。不要删除看似空白的数据库。

程序在首次启动时于程序目录创建 `config.json`，并生成 12 位数字管理密码写入配置；该密码仅在首次启动控制台显示一次。SQLite 数据库及其父目录（默认 `appdata/easybot.db`）也会在启动时自动创建。管理页面静态资源随发布程序构建并内置；直接源码运行时需先构建前端资源。修改配置后需重启。配置结构为 `server`、`bridge`、`database`、`auth` 和 `logging`，完整示例见 [config.example.json](internal/config/config.example.json)。`EASYBOT_CONFIG` 可指定配置文件，环境变量可覆盖对应设置。

默认监听 `0.0.0.0:5001`，本机及外网访问均需使用 `auth.password` 登录；Bridge 默认独立监听 `0.0.0.0:26991`。密码以明文保存在配置文件中，请限制文件访问权限。外网访问前配置防火墙，仅开放必要端口；通过公网传输凭据时建议配置 HTTPS。旧版 .NET 格式配置不会被静默覆盖，需迁移到新结构。

## 升级与原版迁移

升级前停止程序，备份并保留 `config.json` 和 `appdata`，再替换程序。已有 CE 数据库也可通过 `EASYBOT_SQLITE_PATH` 指定路径继续使用。

原版 `.NET appsettings.json` 与 `token.txt` 不再作为 CE 启动配置；请按示例迁移监听地址、数据库、日志和 Bridge 设置。复制启动配置不会导入原版数据库、适配器或插件数据，原版数据库需要单独迁移。

## 源码开发

开发环境要求：Go 1.26.0+、Node.js 22.18+。在仓库根目录执行：

```powershell
node build.mjs
```

脚本自动安装前端依赖、构建页面、编译程序并生成发布包：Windows 输出 `release/easybotce-windows-amd64.zip`，Linux 输出对应平台的 `.tar.gz`；本地编译程序同时保存在 `bin`。

手动运行、热更新和测试命令见 [开发说明](docs/开发说明.md)，前端开发见 [管理台说明](web/README.md)。CI 包含跨平台测试、静态检查、发布包构建和数据库集成测试。

贡献者和开发代理须遵守 [贡献规范](CONTRIBUTING.md)。建议使用中文说明 PR 和提交；中文 CI 仅提醒，不阻断合并。使用 AI 辅助贡献时须披露工具及用途，详细要求见贡献规范。

## 项目结构

| 路径 | 内容 |
| --- | --- |
| `cmd/EasybotCE` | 守护进程及管理 Web 服务入口 |
| `internal/` | 配置、存储、适配器、运行日志和版本化管理 API |
| `web/` | [React、TypeScript、Ant Design 6、Vite 管理台](web/README.md) |
| `assets/` | 图标源文件与 Windows 图标资源 |
| `.github/workflows/` | CI 工作流 |
| `docs/WEBUI.md` | 控制台结构、技术栈与前端实现边界 |
| `docs/SERVER_SCOPE.md` | 服务器作用域数据与 API 契约 |

## 许可证与署名

本仓库使用 [GNU Affero General Public License v3.0（`AGPL-3.0-only`）](LICENSE) 许可证，允许商业使用。分发本软件或修改后的版本时，须遵守 AGPLv3，包括以相同许可证提供相应源代码；如果你修改了本程序并允许用户通过网络与其交互，还须向这些用户提供获取相应源代码的方式。许可证全文见 [LICENSE](LICENSE)，作者与署名说明见 [AUTHORS.md](AUTHORS.md)。

### Minecraft Bridge

Core 提供独立 Bridge WebSocket 服务端（默认端口 26991），不包含 Minecraft 插件本体。可使用授权范围内已有的 EasyBot 插件连接；HTTP 管理 API、原版 Bridge 帧协议、操作字段及验证边界见[API 调用手册](docs/API_CALLS.md)，部署提示见 [`docs/BRIDGE_MCDR.md`](docs/BRIDGE_MCDR.md)。
