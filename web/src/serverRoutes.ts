import type { useText } from './common'

export function serverPageLabels(t: ReturnType<typeof useText>) {
  return {
    overview: t('概览', 'Overview'),
    players: t('玩家', 'Players'),
    bindings: t('绑定', 'Bindings'),
    lists: t('黑白名单', 'Access lists'),
    plugins: t('插件', 'Plugins'),
    templates: t('图片模板', 'Templates'),
    roles: t('角色管理','Roles'),
    commands: t('命令', 'Commands'),
    links: t('会话关联', 'Conversations'),
    token: t('接入凭据', 'Credentials'),
    settings: t('设置', 'Settings'),
  }
}

export type ServerPage = keyof ReturnType<typeof serverPageLabels>

export function serverHref(serverId: string, page: ServerPage = 'overview') {
  return '/servers/' + encodeURIComponent(serverId) + '/' + page
}

// Old bookmarks may carry a player search, a binding ID or an access-list target.
export function legacyServerPath(hash: string) {
  return hash.startsWith('#/servers/') || hash === '#/servers' ? hash.slice(1) : undefined
}
