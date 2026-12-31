export type AiSkillSource = 'text' | 'md' | 'zip'

export type AiSkillDetail = {
  description?: string
  content?: string
  source?: AiSkillSource | string
  fileName?: string
}

export type AiSkillRecord = {
  id: string
  kind: string
  name: string
  detail: string
  enabled: boolean
  updatedAt?: string
}

export type AiSkillDraft = {
  name: string
  description: string
  content: string
  source: AiSkillSource
  fileName: string
}

export type ImportedSkill = {
  name: string
  description: string
  content: string
  source: 'md' | 'zip'
  fileName: string
}

export type AiText = (zh: string, en: string) => string

const MAX_SKILL_NAME = 80
const MAX_SKILL_DESCRIPTION = 500
const MAX_SKILL_CONTENT = 200000
const MAX_ZIP_MARKDOWN_BYTES = 1000000

export const skillSourceLabels: Record<AiSkillSource, { zh: string; en: string }> = {
  text: { zh: '粘贴文本', en: 'Pasted text' },
  md: { zh: 'Markdown 文件', en: 'Markdown file' },
  zip: { zh: 'ZIP 压缩包', en: 'ZIP archive' },
}

export function parseSkillDetail(record: AiSkillRecord): AiSkillDetail {
  try {
    const value = JSON.parse(record.detail) as unknown
    return value && typeof value === 'object' ? (value as AiSkillDetail) : {}
  } catch {
    return {}
  }
}

function isSkillSource(value: unknown): value is AiSkillSource {
  return value === 'text' || value === 'md' || value === 'zip'
}

export function emptySkillDraft(): AiSkillDraft {
  return { name: '', description: '', content: '', source: 'text', fileName: '' }
}

export function skillDraftFromRecord(record: AiSkillRecord): AiSkillDraft {
  const detail = parseSkillDetail(record)
  return {
    name: record.name || '',
    description: typeof detail.description === 'string' ? detail.description : '',
    content: typeof detail.content === 'string' ? detail.content : '',
    source: isSkillSource(detail.source) ? detail.source : 'text',
    fileName: typeof detail.fileName === 'string' ? detail.fileName : '',
  }
}

export function filterSkills(skills: AiSkillRecord[], query: string): AiSkillRecord[] {
  const text = query.trim().toLowerCase()
  if (!text) return skills
  return skills.filter((skill) => {
    const detail = parseSkillDetail(skill)
    return [skill.name, detail.description || '', detail.fileName || ''].some((value) =>
      value.toLowerCase().includes(text),
    )
  })
}

export function validateSkillDraft(draft: AiSkillDraft, t: AiText): Record<string, string> {
  const errors: Record<string, string> = {}
  const name = draft.name.trim()
  if (!name) errors.name = t('请填写 Skill 名称', 'Enter a skill name')
  else if ([...name].length > MAX_SKILL_NAME)
    errors.name = t('Skill 名称不能超过 80 个字符', 'Skill name must be at most 80 characters')
  if ([...draft.description.trim()].length > MAX_SKILL_DESCRIPTION)
    errors.description = t('Skill 描述不能超过 500 个字符', 'Skill description must be at most 500 characters')
  if (!draft.content.trim()) errors.content = t('请填写 Skill 内容', 'Enter skill content')
  else if ([...draft.content].length > MAX_SKILL_CONTENT)
    errors.content = t('Skill 内容不能超过 200000 个字符', 'Skill content must be at most 200000 characters')
  return errors
}

export function buildSkillPayload(draft: AiSkillDraft): { name: string; detail: string } {
  const source = isSkillSource(draft.source) && draft.source !== 'text' ? draft.source : 'text'
  const detail: Record<string, unknown> = {
    description: draft.description.trim(),
    content: draft.content.replace(/\r\n?/g, '\n'),
    source,
  }
  if (source !== 'text' && draft.fileName.trim()) detail.fileName = draft.fileName.trim()
  return { name: draft.name.trim(), detail: JSON.stringify(detail) }
}

function normalizeMarkdown(raw: string): string {
  return raw.replace(/\r\n?/g, '\n')
}

function parseFrontmatter(raw: string): { meta: Record<string, string>; body: string } {
  const lines = normalizeMarkdown(raw).split('\n')
  if (lines[0]?.trim() !== '---') return { meta: {}, body: normalizeMarkdown(raw) }
  const end = lines.findIndex((line, index) => index > 0 && line.trim() === '---')
  if (end < 0) return { meta: {}, body: normalizeMarkdown(raw) }
  const meta: Record<string, string> = {}
  for (const line of lines.slice(1, end)) {
    const match = /^([A-Za-z0-9_-]+)\s*:\s*(.*)$/.exec(line.trim())
    if (!match) continue
    let value = match[2].trim()
    if (
      value.length >= 2 &&
      ((value.startsWith('"') && value.endsWith('"')) || (value.startsWith("'") && value.endsWith("'")))
    ) {
      value = value.slice(1, -1)
    }
    meta[match[1].toLowerCase()] = value
  }
  if (!Object.keys(meta).length) return { meta: {}, body: normalizeMarkdown(raw) }
  const body = lines
    .slice(end + 1)
    .join('\n')
    .replace(/^\n+/, '')
  return { meta, body }
}

function baseName(path: string): string {
  const parts = path.split('/').filter(Boolean)
  return parts[parts.length - 1] || ''
}

function parentName(path: string): string {
  const parts = path.split('/').filter(Boolean)
  return parts.length >= 2 ? parts[parts.length - 2] : ''
}

function stripExtension(name: string, extensions: string[]): string {
  const lower = name.toLowerCase()
  for (const extension of extensions) {
    if (lower.endsWith(extension)) return name.slice(0, -extension.length)
  }
  return name
}

function markdownSkill(
  raw: string,
  fileName: string,
  source: 'md' | 'zip',
  suggestion: string,
): ImportedSkill {
  const { meta, body } = parseFrontmatter(raw)
  const name = (meta.name || suggestion || stripExtension(baseName(fileName), ['.md', '.markdown'])).trim()
  return {
    name: name.slice(0, MAX_SKILL_NAME),
    description: (meta.description || '').trim().slice(0, MAX_SKILL_DESCRIPTION),
    content: body,
    source,
    fileName,
  }
}

function isMarkdownEntry(name: string): boolean {
  const lower = baseName(name).toLowerCase()
  return lower.endsWith('.md') || lower.endsWith('.markdown')
}

function ignoredZipEntry(name: string): boolean {
  const parts = name.split('/').filter(Boolean)
  return parts.some((part) => part === '__MACOSX') || baseName(name).startsWith('._') || name.endsWith('/')
}

type ZipEntry = {
  name: string
  method: number
  compressedSize: number
  uncompressedSize: number
  localHeaderOffset: number
}

function decodeZipName(bytes: Uint8Array, utf8Flag: boolean): string {
  if (utf8Flag) return new TextDecoder('utf-8').decode(bytes)
  try {
    return new TextDecoder('utf-8', { fatal: true }).decode(bytes)
  } catch {
    try {
      return new TextDecoder('gbk').decode(bytes)
    } catch {
      return new TextDecoder('utf-8').decode(bytes)
    }
  }
}

function readZipEntries(bytes: Uint8Array): ZipEntry[] {
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength)
  let eocd = -1
  const min = Math.max(0, bytes.length - 65557)
  for (let index = bytes.length - 22; index >= min; index--) {
    if (view.getUint32(index, true) === 0x06054b50) {
      eocd = index
      break
    }
  }
  if (eocd < 0) throw new Error('ZIP 文件格式无效')
  const count = view.getUint16(eocd + 10, true)
  const directorySize = view.getUint32(eocd + 12, true)
  const directoryOffset = view.getUint32(eocd + 16, true)
  if (count === 0xffff || directoryOffset === 0xffffffff || directorySize === 0xffffffff) {
    throw new Error('暂不支持 ZIP64 压缩包')
  }
  const entries: ZipEntry[] = []
  let offset = directoryOffset
  for (let index = 0; index < count; index++) {
    if (offset + 46 > bytes.length || view.getUint32(offset, true) !== 0x02014b50) {
      throw new Error('ZIP 目录损坏')
    }
    const flags = view.getUint16(offset + 8, true)
    const method = view.getUint16(offset + 10, true)
    const compressedSize = view.getUint32(offset + 20, true)
    const uncompressedSize = view.getUint32(offset + 24, true)
    const nameLength = view.getUint16(offset + 28, true)
    const extraLength = view.getUint16(offset + 30, true)
    const commentLength = view.getUint16(offset + 32, true)
    const localHeaderOffset = view.getUint32(offset + 42, true)
    if (offset + 46 + nameLength > bytes.length) throw new Error('ZIP 目录损坏')
    const name = decodeZipName(
      bytes.subarray(offset + 46, offset + 46 + nameLength),
      (flags & 0x800) !== 0,
    )
    if (!name.endsWith('/')) {
      entries.push({ name, method, compressedSize, uncompressedSize, localHeaderOffset })
    }
    offset += 46 + nameLength + extraLength + commentLength
  }
  return entries
}

async function inflateRaw(data: Uint8Array): Promise<Uint8Array> {
  if (typeof DecompressionStream === 'undefined') {
    throw new Error('当前环境不支持解压 ZIP 文件')
  }
  const stream = new DecompressionStream('deflate-raw')
  const writer = stream.writable.getWriter()
  const reader = stream.readable.getReader()
  const payload = new Uint8Array(data)
  let failure: unknown
  const writing = (async () => {
    try {
      await writer.write(payload)
      await writer.close()
    } catch (error) {
      failure = error
      await reader.cancel(error).catch(() => undefined)
    }
  })()
  const chunks: Uint8Array[] = []
  let total = 0
  try {
    for (;;) {
      const { done, value } = await reader.read()
      if (done) break
      if (value) {
        chunks.push(value)
        total += value.length
      }
    }
  } catch (error) {
    failure = error
    await writer.abort(error).catch(() => undefined)
  }
  await writing
  if (failure) throw failure
  const result = new Uint8Array(total)
  let offset = 0
  for (const chunk of chunks) {
    result.set(chunk, offset)
    offset += chunk.length
  }
  return result
}

async function readZipEntry(bytes: Uint8Array, entry: ZipEntry): Promise<Uint8Array> {
  if (entry.uncompressedSize > MAX_ZIP_MARKDOWN_BYTES) throw new Error('ZIP 内的 Markdown 文件过大')
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength)
  const offset = entry.localHeaderOffset
  if (offset + 30 > bytes.length || view.getUint32(offset, true) !== 0x04034b50) {
    throw new Error('ZIP 文件格式无效')
  }
  const nameLength = view.getUint16(offset + 26, true)
  const extraLength = view.getUint16(offset + 28, true)
  const start = offset + 30 + nameLength + extraLength
  const end = start + entry.compressedSize
  if (end > bytes.length) throw new Error('ZIP 文件格式无效')
  const raw = bytes.subarray(start, end)
  if (entry.method === 0) return raw
  if (entry.method === 8) return inflateRaw(raw)
  throw new Error('ZIP 使用了不支持的压缩方式')
}

function readFileText(file: File): Promise<string> {
  if (typeof file.text === 'function') return file.text()
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(typeof reader.result === 'string' ? reader.result : '')
    reader.onerror = () => reject(reader.error || new Error('读取文件失败'))
    reader.readAsText(file)
  })
}

function readFileBytes(file: File): Promise<Uint8Array> {
  if (typeof file.arrayBuffer === 'function') {
    return file.arrayBuffer().then((buffer) => new Uint8Array(buffer))
  }
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () =>
      resolve(reader.result instanceof ArrayBuffer ? new Uint8Array(reader.result) : new Uint8Array())
    reader.onerror = () => reject(reader.error || new Error('读取文件失败'))
    reader.readAsArrayBuffer(file)
  })
}

export async function readSkillFile(file: File): Promise<ImportedSkill> {
  const lower = file.name.toLowerCase()
  if (lower.endsWith('.md') || lower.endsWith('.markdown')) {
    const raw = await readFileText(file)
    return markdownSkill(raw, file.name, 'md', stripExtension(file.name, ['.md', '.markdown']))
  }
  if (lower.endsWith('.zip')) {
    const bytes = await readFileBytes(file)
    const entries = readZipEntries(bytes).filter((entry) => !ignoredZipEntry(entry.name))
    const markdownFiles = entries
      .filter((entry) => isMarkdownEntry(entry.name))
      .sort((a, b) => {
        const depth = (name: string) => name.split('/').filter(Boolean).length
        return depth(a.name) - depth(b.name) || a.name.localeCompare(b.name)
      })
    const chosen =
      markdownFiles.find((entry) => baseName(entry.name).toLowerCase() === 'skill.md') || markdownFiles[0]
    if (!chosen) throw new Error('压缩包中未找到 Markdown 文件（如 SKILL.md）')
    const raw = new TextDecoder('utf-8').decode(await readZipEntry(bytes, chosen))
    const fileName = baseName(chosen.name)
    const suggestion =
      fileName.toLowerCase() === 'skill.md'
        ? parentName(chosen.name) || stripExtension(baseName(file.name), ['.zip'])
        : stripExtension(fileName, ['.md', '.markdown'])
    return markdownSkill(raw, file.name, 'zip', suggestion)
  }
  throw new Error('仅支持 .md 或 .zip 文件')
}
