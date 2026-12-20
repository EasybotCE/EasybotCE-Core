# ADR 0005：管理台前端重写为 React + Ant Design 6

- 状态：已接受
- 日期：2026-12-19

> 迁移已完成。React 管理台已接管 `web/`，原有构建路径保持不变，详见 [ADR 0007](0007-console-project-structure.md)。

## 背景

现有管理台是 Vue 3 + TypeScript + Vite，无第三方组件库，使用项目自有 CSS 语义 token（见 ADR 0003、ADR 0004）。用户要求在“AI 运维”页面使用 Ant Design X（`@ant-design/x`、`@ant-design/x-card`）构建类 Codex 的对话式 LUI。Ant Design X 与 `x-card` 是 React 专属实现，无法在 Vue 中直接使用。

2026-12-19 核对 npm 元数据：

- `@ant-design/x@2.10.0` 的 `peerDependencies` 为 `antd: ^6.1.1`、`react >=18.0.0`、`react-dom >=18.0.0`。
- `@ant-design/x-card@2.10.0` 的 `peerDependencies` 为 `react >=18.0.0`、`react-dom >=18.0.0`。
- `antd` 当前 `latest` 为 `6.7.4`。

即 Ant Design X 与 antd 6 直接匹配，不存在版本冲突。

## 决策

1. 管理台前端整体重写为 **React + Ant Design 6 + Ant Design X**，技术栈统一为单一框架，主题、i18n、组件库各保留一套。
2. 旧 Vue 管理台保留在 `web/` 作为对照；新站建立在并列的新目录（见 ADR 0006）。旧站最终删除由维护者手动执行，不由本次改动删除。
3. 回到单页整体导航结构（侧栏 + 顶栏），采用 antd 原生 `Layout`/`Menu`/`Dropdown` 组壳，不引入 `@ant-design/pro-components` 的 ProLayout，避免带入外部强风格。
4. 生产交付维持“Go 进程嵌入构建产物、与管理 API 共用端口”的方式，Vite 仍只用于开发热更新与构建。前端构建产物进入 `internal/webui/dist` 的嵌入流程（见 ADR 0007）。
5. 三态主题（`system | light | dark`，默认 `system`）与语义 token 原则继续有效；React 侧用 antd 6 的 theme algorithm 与项目 CSS 变量映射实现，不复制旧组件样式。

## 影响

- ADR 0003 的 token 原则保留，但“组件语义 token 由项目自有 CSS 提供”改为“由 antd 6 theme + 项目 CSS 变量共同提供”。
- ADR 0004 描述的 Vue 样式表分层规范不再适用于新站；新站按 React/antd 结构重新组织样式，旧规范在新站内失效。
- 前端测试从 Node `--test` 驱动 `.mjs` 迁移到 React 可用栈（如 Vitest + Testing Library），具体在实施 ADR 中确定。
- 构建脚本 `build.mjs` 面向的前端目录需从 `web/` 切换到新站目录；切换时机以新站达到可交付为条件，避免中途破坏现有可发布产物。
- `@ant-design/x` 与 `@ant-design/x-card` 的引入属于新增运行时依赖，需在实施时一次性登记并锁定版本。

## 验收

- 新站在干净环境可用 antd 6 + `@ant-design/x` 安装、类型检查与构建通过。
- 导航、主题、i18n 在浅色/深色/跟随系统下表现一致。
- Go 进程能嵌入并托管新站产物，`/api/v1/*` 路由不受影响。
- 旧 `web/` 未被本次改动删除；最终删除由维护者手动完成。

## 决策补充（第五轮）

- **测试与构建工具链**：构建使用 Vite + `@vitejs/plugin-react`；测试使用 Vitest + Testing Library；lint 沿用 ESLint；TypeScript 开启严格模式。
- **token 源头**：以 antd 6 `theme.algorithm` 与 `token`/`components` 覆盖为源头，项目 CSS 变量只做品牌层补充。旧站品牌 CSS 整体舍去。
