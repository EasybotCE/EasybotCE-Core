// 从 assets/icon.svg 重新生成 Windows 图标资源。
//
// 1) 用无头 Edge 按各尺寸渲染透明 PNG；
// 2) 打包为 assets/easybotce.ico（多尺寸、PNG 压缩条目）；
// 3) 用 rsrc 生成被 Go 链接器自动嵌入的资源对象（命令见文件末尾注释）。
//
// 用法：node .github/scripts/render-windows-icon.mjs
// 依赖：本机 Edge（C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe）、Node.js。
import { spawn } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

// 本文件位于 .github/scripts/，仓库根目录在其上两级。
const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..')
const SVG = path.join(ROOT, 'assets', 'icon.svg')
const OUT_DIR = path.join(ROOT, 'build', 'icon-png')
const ICO = path.join(ROOT, 'assets', 'easybotce.ico')
const SIZES = [16, 24, 32, 48, 64, 128, 256]
const CDP_PORT = Number(process.env.EASYBOT_ICON_CDP_PORT || 9340)
const EDGE = process.env.EASYBOT_EDGE || 'C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe'
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))

const svg = fs.readFileSync(SVG, 'utf8')
  .replace(/<title[\s\S]*?<\/title>/g, '')
  .replace(/<desc[\s\S]*?<\/desc>/g, '')
fs.mkdirSync(OUT_DIR, { recursive: true })
const page = path.join(OUT_DIR, 'render.html')
fs.writeFileSync(page, `<!doctype html><html><head><meta charset="utf-8"><style>
html,body{margin:0;padding:0;background:transparent;overflow:hidden}
#host{width:100vw;height:100vh;display:block}
#host svg{width:100%;height:100%;display:block}
</style></head><body><div id="host">${svg}</div></body></html>`)

const profile = path.join(OUT_DIR, 'edge-profile')
fs.rmSync(profile, { recursive: true, force: true })
const edge = spawn(EDGE, [
  '--headless=new', `--remote-debugging-port=${CDP_PORT}`, `--user-data-dir=${profile}`,
  '--no-first-run', '--no-default-browser-check', '--disable-gpu', '--hide-scrollbars',
  '--force-device-scale-factor=1', '--allow-file-access-from-files', 'about:blank',
], { stdio: 'ignore' })

async function target() {
  for (let attempt = 0; attempt < 60; attempt += 1) {
    try {
      const list = await (await fetch(`http://127.0.0.1:${CDP_PORT}/json/list`)).json()
      const found = list.find((item) => item.type === 'page')
      if (found?.webSocketDebuggerUrl) return found.webSocketDebuggerUrl
    } catch {
      // 浏览器仍在启动。
    }
    await sleep(250)
  }
  throw new Error('无法连接无头 Edge')
}

const ws = new WebSocket(await target())
await new Promise((resolve, reject) => { ws.onopen = resolve; ws.onerror = reject })
let nextId = 0
const pending = new Map()
const listeners = new Map()
ws.onmessage = (event) => {
  const message = JSON.parse(event.data)
  if (message.id) {
    const entry = pending.get(message.id)
    pending.delete(message.id)
    if (message.error) entry.reject(new Error(JSON.stringify(message.error)))
    else entry.resolve(message.result)
    return
  }
  const handlers = listeners.get(message.method)
  if (handlers) { listeners.delete(message.method); for (const handler of handlers) handler(message.params) }
}
function send(method, params = {}) {
  const id = ++nextId
  ws.send(JSON.stringify({ id, method, params }))
  return new Promise((resolve, reject) => pending.set(id, { resolve, reject }))
}
function once(method, timeout = 20000) {
  return new Promise((resolve, reject) => {
    const handler = (params) => { clearTimeout(timer); resolve(params) }
    const timer = setTimeout(() => reject(new Error(`等待 ${method} 超时`)), timeout)
    const list = listeners.get(method) ?? []
    list.push(handler)
    listeners.set(method, list)
  })
}

try {
  await send('Page.enable')
  await send('Emulation.setDefaultBackgroundColorOverride', { color: { r: 0, g: 0, b: 0, a: 0 } })
  const pngs = []
  for (const size of SIZES) {
    await send('Emulation.setDeviceMetricsOverride', { width: size, height: size, deviceScaleFactor: 1, mobile: false })
    const loaded = once('Page.loadEventFired')
    await send('Page.navigate', { url: `file:///${page.replace(/\\/g, '/')}` })
    await loaded.catch(() => {})
    await sleep(300)
    const shot = await send('Page.captureScreenshot', { format: 'png', captureBeyondViewport: false, clip: { x: 0, y: 0, width: size, height: size, scale: 1 } })
    const buffer = Buffer.from(shot.data, 'base64')
    fs.writeFileSync(path.join(OUT_DIR, `icon-${size}.png`), buffer)
    pngs.push({ size, buffer })
    console.log(`渲染 ${size}x${size}（${buffer.length} 字节）`)
  }
  const entries = []
  let offset = 6 + 16 * pngs.length
  for (const { size, buffer } of pngs) {
    const entry = Buffer.alloc(16)
    entry.writeUInt8(size >= 256 ? 0 : size, 0)
    entry.writeUInt8(size >= 256 ? 0 : size, 1)
    entry.writeUInt16LE(1, 4)
    entry.writeUInt16LE(32, 6)
    entry.writeUInt32LE(buffer.length, 8)
    entry.writeUInt32LE(offset, 12)
    entries.push(entry)
    offset += buffer.length
  }
  const header = Buffer.alloc(6)
  header.writeUInt16LE(1, 2)
  header.writeUInt16LE(pngs.length, 4)
  fs.mkdirSync(path.dirname(ICO), { recursive: true })
  fs.writeFileSync(ICO, Buffer.concat([header, ...entries, ...pngs.map((item) => item.buffer)]))
  console.log(`已写入 ${path.relative(ROOT, ICO)}（${fs.statSync(ICO).size} 字节）`)
} finally {
  ws.close()
  edge.kill()
}

// 生成资源对象（被 Go 链接器自动嵌入 exe）：
//   go run github.com/akavel/rsrc@v0.10.2 -arch amd64 -ico assets/easybotce.ico -o cmd/EasybotCE/rsrc_windows_amd64.syso
