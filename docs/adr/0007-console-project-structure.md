# ADR 0007：管理台重写的仓库结构

- 状态：已接受
- 日期：2026-12-19

> 目录切换已完成。经维护者授权，旧 Vue 站已移出仓库，React 管理台已从临时目录迁入 [`web/`](../../web/README.md)。`build.mjs` 和 CI 继续使用 `web/`。下文保留迁移期的决策记录。

## 背景

新管理台整体重写为 React + Ant Design 6（ADR 0005），同时会新增一个独立的 `server` 服务（ADR 0008）。旧 Vue 站保留在 `web/` 作为对照，最终由维护者手动删除。需要先确定新目录边界，避免新旧混杂、避免中途破坏现有可发布产物。

## 决策

1. **新前端与旧前端并列，不原地覆盖**。旧站保留在 `web/`；新 React 站建立在并列的新目录 `web-next/`。删除旧站并改名由维护者手动执行。
2. **`server` 服务以独立 Go module 建立在仓库内的 `server/` 子目录**，自带 `go.mod`、可独立编译为二进制、独立进程、独立端口。Core 通过可配置 base URL 调用它。
3. **`server/` 拥有独立的新 git**：作为一个内嵌的独立版本库存在，与 Core 仓库分开管理。Core 侧在 `.gitignore` 中忽略 `server/`，**不采用 submodule**，避免把独立仓库内容并入 Core 版本控制。
4. **构建流水线分阶段切换**：在 `build.mjs` 中面向的前端目录从 `web/` 切到新站目录的时机，取决于新站达到可交付；切换前不破坏现有发布产物。
5. 旧 `web/` 与相关 `internal/webui/dist` 嵌入产物维持现状，直至新站接管。

## 影响

- 本次改动**不删除**任何现有文件，不创建新分支、不推送。
- `.gitignore` 需要新增对 `server/` 的忽略。
- `build.mjs`、`internal/webui/dist` 嵌入流程在新站接管时需要同步更新。
- 目录命名（`web-next/` 等）属于章节级约定，实施时如有更名需同步文档。

## 验收

- 旧 `web/` 与新站目录可同时存在、可分别构建，互不干扰。
- `server/` 作为独立 git 仓库可独立提交，不被 Core 仓库跟踪。
- 在切换点之前，`build.mjs` 仍能产出可用的 Windows 发布包。

## 决策补充（第二轮）

- **新前端目录名确定为 `web-next/`**；`build.mjs` 暂不改，仍指向 `web/`，等新站达到可交付后再切换。
- **`server/` 采用“被 Core 忽略的内嵌独立仓库”形式**：加入 `.gitignore`，不采用 submodule。
- **`server` 的 Go module 名为 `easybot-server`**，默认监听端口 `5002`，可配置。
## 决策补充（第三轮）

- **`server` 的独立仓库为 `https://github.com/EasybotCE/Services`（私有、不开源，当前为空仓库）**。本地 `server/` 是该仓库的检出副本，仍由 Core 的 `.gitignore` 忽略，不采用 submodule。
- `server/` 目录当前尚未存在；首次开发前需从 Services 远端检出。该步骤需维护者授权，不在文档变更中执行。
- `server` 自身的文档位于其私有仓库内的 `docs/`，**不在 Core 的 `docs/` 中展开**。
- Core 版本库、发布产物与构建流程均不包含 `server/` 内容。
- **待处理**：Core 的 `.gitignore` 目前尚未包含 `server/` 规则，需在实施阶段补充；否则 `server/` 会被 Core 的 git 跟踪。