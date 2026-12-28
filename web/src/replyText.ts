import { formatToken } from './MinecraftText'

export type Variable = {
  token: string
  group: 'core' | 'player' | 'server'
  description: string
  sample?: string
}

export function replyVariables(t: (zh: string, en: string) => string): Variable[] {
  return [
    { token: '{sender}', group: 'core', description: t('发送者昵称', 'Sender name'), sample: 'Alex' },
    { token: '{senderId}', group: 'core', description: t('发送者账号', 'Sender ID'), sample: '12345' },
    { token: '{peerId}', group: 'core', description: t('会话 ID', 'Chat ID'), sample: '67890' },
    { token: '{args}', group: 'core', description: t('全部参数', 'All arguments'), sample: 'Alex 42' },
    ...Array.from({ length: 32 }, (_, i) => ({
      token: '{arg' + (i + 1) + '}',
      group: 'core' as const,
      description: t('参数', 'Argument') + ' ' + (i + 1),
      sample: ['Alex', '42'][i],
    })),
    { token: '%player_name%', group: 'player', description: t('玩家名称', 'Player name') },
    { token: '%player_uuid%', group: 'player', description: t('玩家 UUID', 'Player UUID') },
    { token: '%player_displayname%', group: 'player', description: t('玩家显示名', 'Display name') },
    { token: '%player_world%', group: 'player', description: t('所在世界', 'Current world') },
    { token: '%player_health%', group: 'player', description: t('生命值', 'Health') },
    { token: '%player_level%', group: 'player', description: t('经验等级', 'Experience level') },
    { token: '%player_ping%', group: 'player', description: t('网络延迟', 'Ping') },
    { token: '%server_online%', group: 'server', description: t('在线人数', 'Online players') },
    { token: '%server_max_players%', group: 'server', description: t('人数上限', 'Maximum players') },
    { token: '%server_tps%', group: 'server', description: t('每秒刻数', 'Ticks per second') },
    { token: '%server_version%', group: 'server', description: t('服务器版本', 'Server version') },
    { token: '%server_uptime%', group: 'server', description: t('运行时间', 'Uptime') },
  ]
}

export const byteLength = (text: string) => new TextEncoder().encode(text).length
export const hasPapi = (text: string) => /%[a-z0-9]+_[^%{}\s]{1,256}%/i.test(text)

export function example(text: string, variables: Variable[]) {
  return text.replace(/\{\w+\}/g, (key) => variables.find((v) => v.token === key)?.sample ?? key)
}

// Count complete tokens first so a closing % never starts another completion.
export function completion(text: string, caret: number, variables: Variable[]) {
  const before = text.slice(0, caret).replace(/%\w+%/g, ' ')
  const match = before.match(/[%{]\w*$/)?.[0]
  if (!match) return
  const choices = variables.filter((item) => item.token.toLowerCase().startsWith(match.toLowerCase()))
  if (!choices.length) return
  const suffix = text.slice(caret).match(match[0] === '%' ? /^\w*%/ : /^\w*\}/)?.[0] || ''
  return { start: caret - match.length, end: caret + suffix.length, caret, choices }
}

export function stripFormat(text: string) {
  return text.replace(formatToken, '')
}

export type ColorStop = { color: string; percent: number }

// Preserve whole placeholders, line breaks and graphemes (including joined emoji).
export function gradient(text: string, stops: ColorStop[]) {
  if (!stops.length) return text
  const colors = [...stops].sort((a, b) => a.percent - b.percent)
  const segmenter = new Intl.Segmenter(undefined, { granularity: 'grapheme' })
  const units = stripFormat(text)
    .split(/(\{\w+\}|%\w+%)/)
    .flatMap((part, i) => (i % 2 ? [part] : Array.from(segmenter.segment(part), (item) => item.segment)))
  const count = units.filter((unit) => unit.trim()).length
  let n = 0,
    right = 0
  return (
    units
      .map((unit) => {
        if (!unit.trim()) return unit
        const position = (100 * n++) / Math.max(1, count - 1)
        while (right < colors.length && colors[right].percent <= position) right++
        const leftStop = colors[Math.max(0, right - 1)]
        const rightStop = colors[Math.min(colors.length - 1, right)]
        const ratio =
          leftStop === rightStop ? 0 : (position - leftStop.percent) / (rightStop.percent - leftStop.percent)
        const rgb = [1, 3, 5]
          .map((index) => {
            const a = parseInt(leftStop.color.slice(index, index + 2), 16)
            const b = parseInt(rightStop.color.slice(index, index + 2), 16)
            return Math.round(a + (b - a) * ratio)
              .toString(16)
              .padStart(2, '0')
          })
          .join('')
        return '§x' + rgb.replace(/./g, '§$&') + unit
      })
      .join('') + (count ? '§r' : '')
  )
}
