import { memo, type CSSProperties, type ReactNode } from 'react'

export const palette = [
  '#000000',
  '#0000AA',
  '#00AA00',
  '#00AAAA',
  '#AA0000',
  '#AA00AA',
  '#FFAA00',
  '#AAAAAA',
  '#555555',
  '#5555FF',
  '#55FF55',
  '#55FFFF',
  '#FF5555',
  '#FF55FF',
  '#FFFF55',
  '#FFFFFF',
]

// Accept legacy section signs and ampersand-prefixed formatting at word boundaries.
// Keep ordinary query strings and unsupported sequences as literal text.
export const formatToken =
  /§(?:x(?:§[\da-f]){6}|#[\da-f]{6}|[\da-fk-or])|(?:(?<!\S)|(?<=&[\da-fk-or]))&(?:x(?:&[\da-f]){6}|#[\da-f]{6}|[\da-fk-or])/gi

export default memo(function MinecraftText({ text }: { text: string }) {
  const children: ReactNode[] = []
  let offset = 0,
    style: CSSProperties = {},
    obfuscated = false
  const emit = (end: number) => {
    if (end <= offset) return
    const value = text.slice(offset, end)
    children.push(
      <span key={offset} style={style}>
        {obfuscated ? value.replace(/\S/gu, '▓') : value}
      </span>,
    )
  }
  for (const hit of text.matchAll(formatToken)) {
    emit(hit.index)
    const code = hit[0].slice(1).toLowerCase()
    offset = hit.index + hit[0].length
    switch (code) {
      case 'k':
        obfuscated = true
        break
      case 'l':
        style = { ...style, fontWeight: 'bold' }
        break
      case 'o':
        style = { ...style, fontStyle: 'italic' }
        break
      case 'm':
      case 'n': {
        const lines = new Set(
          String(style.textDecorationLine || '')
            .split(' ')
            .filter(Boolean),
        )
        lines.add(code === 'm' ? 'line-through' : 'underline')
        style = { ...style, textDecorationLine: [...lines].join(' ') }
        break
      }
      case 'r':
        style = {}
        obfuscated = false
        break
      default: {
        const color = code.length === 1 ? palette[parseInt(code, 16)] : '#' + code.replace(/[x§&#]/g, '')
        style = { color }
        obfuscated = false
      }
    }
  }
  if (!offset) return text
  emit(text.length)
  return <>{children}</>
})
