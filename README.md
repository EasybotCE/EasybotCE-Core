# EasybotCE Core

[![CI](https://github.com/EasybotCE/EasybotCE-Core/actions/workflows/ci.yml/badge.svg?branch=develop)](https://github.com/EasybotCE/EasybotCE-Core/actions/workflows/ci.yml)
[![License: AGPL-3.0-only](https://img.shields.io/badge/License-AGPL--3.0--only-blue.svg)](LICENSE)

EasybotCE Core 是一个以 Go 构建的机器人服务端，提供管理 API、Web 管理台和可扩展的消息接入能力。管理台由 React、TypeScript 和 Ant Design 构建，默认使用 SQLite 保存数据。

> 当前实现和验收边界以专题文档为准。自动化测试或模拟验证不等于已通过真实平台账号、Minecraft 插件或游戏服务器的端到端验收。

## 功能概览

- **Web 管理台**：管理配置、适配器、服务器、命令、权限及运行日志。
- **社交平台接入**：包含 OneBot 11 正向 WebSocket 与 QQ 官方 Bot 适配器；真实账号验证状态见[社交接入阶段说明](docs/SOCIAL_STAGE.md)。
- **命令与权限**：支持文本命令、身份授权、范围控制、冷却限流及执行审计。
- **插件与模板**：提供 JavaScript 插件运行时和图片模板渲染；运行边界及验证情况见[开发说明](docs/开发说明.md)。
- **Minecraft Bridge**：仓库包含 Bridge 相关代码和管理入口；实际协议、部署方式及兼容性边界见 [API 手册](docs/API_CALLS.md) 与 [Bridge 说明](docs/BRIDGE_MCDR.md)。不包含 Minecraft 插件本体，也不据模拟测试宣称已完成真实环境兼容。

AI 对话尚未实现；已有配置入口不代表具备运行能力。详细功能状态见[开发说明](docs/开发说明.md)及各专题状态文档。

## 快速开始

1. 从[发布版本](https://github.com/EasybotCE/EasybotCE-Core/releases)下载适合当前系统的压缩包。
2. 解压到可写目录。
3. Windows 双击 `easybotce.exe`；Linux 运行 `./easybotce`（如无执行权限，先运行 `chmod +x easybotce`）。
4. 在浏览器打开 <http://127.0.0.1:5001>，使用首次启动时在程序终端显示的管理密码登录。

程序会在首次启动时创建 `config.json`、生成管理密码，并创建默认 SQLite 数据库 `appdata/easybot.db`。管理密码仅在首次启动时显示；如需再次查看，可检查配置文件中的 `auth.password`。密码以明文保存在配置中，请限制文件访问权限。

默认管理服务绑定 `0.0.0.0:5001`。对外开放前请配置防火墙，仅开放必要端口，并为公网访问配置 HTTPS。升级或迁移前请先停止程序并备份配置和数据库，详见[升级说明](docs/开发说明.md#旧库选择)。

## 从源码运行

开发环境要求 Go 1.26.9+、Node.js 22.18+。在仓库根目录执行以下命令构建前端资源及程序：

```sh
node build.mjs
```

手动启动、前端热更新和测试方法见[开发说明](docs/开发说明.md)与[管理台说明](web/README.md)。发布包内含页面资源，普通使用者无需安装 Go、Node.js 或单独启动前端服务。

## 文档

- [开发说明与升级指南](docs/开发说明.md)
- [API 调用手册](docs/API_CALLS.md)
- [网页管理台说明](web/README.md)
- [WebUI 实施状态](docs/WEBUI.md)
- [服务器作用域与接口边界](docs/SERVER_SCOPE.md)
- [社交接入阶段与验收边界](docs/SOCIAL_STAGE.md)
- [Minecraft Bridge 部署说明](docs/BRIDGE_MCDR.md)
- [文档索引与架构决策](docs/README.md)

## 参与贡献

欢迎提交问题和贡献。请先阅读[贡献规范](CONTRIBUTING.md)，并在提交前运行与改动相关的测试和检查。使用 AI 辅助贡献时，请按规范在 PR 中披露工具和用途。

## 许可证

本项目使用 [GNU Affero General Public License v3.0（`AGPL-3.0-only`）](LICENSE)。分发本软件或修改版本时须按许可证提供相应源代码；通过网络向用户提供修改版服务时，也须向用户提供获取相应源代码的方式。作者与署名信息见 [AUTHORS.md](AUTHORS.md)。
