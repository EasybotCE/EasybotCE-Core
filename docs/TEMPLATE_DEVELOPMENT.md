# 图片模板开发指南

本文面向模板作者，说明如何编写、校验、调试与发布 EasyBot Core 图片模板。契约字段以 [ASSET_RUNTIME.md](ASSET_RUNTIME.md) 为准。

## 模板包结构

模板是一个目录或 ZIP，必须包含 `manifest.json`，其余文件按需放置。

```
my-template/
  manifest.json
  index.html
  styles.css
  images/bg.png
  fonts/NotoSansSC.woff2
```

```json
{
  "schemaVersion": 1,
  "id": "server_status",
  "name": "服务器状态",
  "version": "1.0.0",
  "author": "your-name",
  "description": "展示服务器名称与在线人数",
  "items": [
    {
      "key": "main",
      "name": "状态卡片",
      "path": "index.html",
      "width": 640,
      "height": 360,
      "no_server": false,
      "settings": { "accent": "#2458a6" }
    }
  ]
}
```

约束：

- `id`、子模板 `key` 只能使用小写字母、数字、连字符和下划线。
- `path` 必须是相对路径，禁止 `..`、绝对路径与反斜杠。
- `version` 使用 SemVer；发布新版本时可选择保留旧版本用于回滚。
- ZIP 内重复或大小写冲突的路径会被拒绝。

## 渲染上下文

Core 在页面加载前写入 `window.__EASYBOT_CONTEXT__`，并在 `document.body` 就绪后截图。可用字段：

| 字段 | 说明 |
| --- | --- |
| `serverId` | 服务器 ID，来自可信服务器作用域 |
| `serverName` | 服务器显示名 |
| `userId`, `userName` | 触发者平台账号与显示名 |
| `playerName` | 触发者在该服务器绑定的游戏名 |
| `bound` | 触发者是否已绑定 |
| `players[]` | 在线玩家列表，`{ id, name, online }` |
| `values` | 绑定设置与子模板 `settings` 的合并值 |
| `now` | 生成时间（RFC3339） |

模板内容**不能**选择或修改服务器身份；`serverId` 始终来自已认证的调用方。

## 编写页面

页面是一个受限的本地 HTML 文档，由 Core 通过临时本地 HTTP 服务提供：

- **只允许同源资源**：外部网络请求会被拦截并记录到渲染诊断的"被阻止的请求"。
- **CSP 已启用**：`default-src 'self'`，禁用 `object`、`frame`、表单提交与 `base` 改写。
- **不执行任意 Node 能力**：页面内只有浏览器能力。

读取上下文的最小示例：

```html
<!doctype html>
<html>
<head>
  <meta charset="utf-8">
  <style>
    html, body { margin: 0; padding: 0; overflow: hidden; }
    .card { width: 640px; height: 360px; background: #2458a6; color: #fff;
            font: 24px/1.5 "Noto Sans SC", sans-serif; padding: 24px; box-sizing: border-box; }
    .count { font-size: 64px; font-weight: 700; }
  </style>
</head>
<body>
  <div class="card">
    <div id="title">加载中…</div>
    <div class="count" id="count"></div>
  </div>
  <script>
    var ctx = window.__EASYBOT_CONTEXT__ || {};
    document.getElementById('title').textContent = ctx.serverName || '未知服务器';
    document.getElementById('count').textContent = (ctx.players || []).length + ' 人在线';
  </script>
</body>
</html>
```

渲染在 `body` 就绪并执行注入脚本后截图。若页面需要异步数据（例如动画或字体加载），应在截图前完成布局；Core 支持配置额外的等待时间。

## 资源限制

| 项目 | 限制 |
| --- | --- |
| ZIP 大小 | 64 MiB |
| 解压后总大小 | 256 MiB |
| 单文件 | 32 MiB |
| 文件数量 | 4096 |
| 字体单文件 | 8 MiB，需匹配扩展名魔数 |
| 图片单文件 | 8 MiB，单边不超过 8192 |
| 视口尺寸 | 单边不超过 8192 |

SVG 中禁止 `<script>`、`foreignObject`、`iframe`、`object`、`embed`、`javascript:` 与内联事件属性。`bmp`、`tiff`、`ico` 及音视频格式会被拒绝——不支持的资源不会静默替换。

## 可视化编辑器

管理台「图片模板 → 可视化新建」提供图层式编辑：

- 支持文本、矩形、图片三类图层，可设置位置、尺寸、颜色、背景、圆角、字号、字重与对齐。
- 文本图层可绑定白名单变量（`serverName`、`onlineCount`、`playerName` 等），不支持任意表达式。
- 图片图层只接受模板内的相对资源路径。

编辑器保存时由后端编译为普通 HTML 模板，走与 ZIP 导入相同的校验与渲染管线，因此编辑器不能绕过任何限制。

## 发布与验证流程

1. 导入模板（ZIP 或可视化编辑），首次导入直接生效。
2. 在模板详情选择子模板与可选服务器，点击「渲染预览」。
3. 预览返回图片与 `X-Easybot-Render-Id`；用 `GET /api/v1/render-jobs/{renderId}` 查看状态、耗时、被阻止的请求与控制台日志。
4. 修改后「保存草稿」，确认无误再「发布草稿」；被替换的版本自动归档，可「回滚」。
5. 在服务器工作台启用模板，然后在命令动作中选择该模板与子模板。

## 常见问题

**预览显示渲染器不可用**：主机未安装 Chromium/Edge，或未配置 `EASYBOT_CHROMIUM`。程序仍可启动，模板不会伪成功。

**渲染超时或空白**：检查是否引用了外部资源（会被拦截）、字体是否过大、是否在截图前未完成布局。渲染任务 ID 对应的诊断会列出被阻止的请求和控制台异常。

**`no_server` 模板不能用于命令**：`no_server` 只免除了预览时的服务器要求；服务器触发渲染时仍必须启用该模板的服务器绑定。

**受限环境无法启动浏览器**：部分 Windows 或容器环境无法启动带沙箱的渲染进程，表现为浏览器进程启动但 DevTools 端口不可达。此时才需要显式关闭沙箱。
