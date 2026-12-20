import { test } from 'vitest'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { stripTypeScriptTypes } from 'node:module'

const source = stripTypeScriptTypes(await readFile(new URL('../src/features/adapters/adapterConfig.ts', import.meta.url), 'utf8'))
const { retainedAdapterConfig } = await import(`data:text/javascript;base64,${Buffer.from(source).toString('base64')}`)

test('QQ legacy Mode fields are removed regardless of casing', () => {
  const config = { AppID: 'app', Mode: 'webhook', mode: 'webhook', MODE: 'webhook', APIBase: 'https://example.test' }
  const retained = retainedAdapterConfig('QQBot', config, new Set(['AppID']))
  assert.deepEqual(retained, { APIBase: 'https://example.test' })
})

test('other adapter unknown fields remain preserved', () => {
  const config = { mode: 'custom', extraOption: 3 }
  assert.deepEqual(retainedAdapterConfig('Onebot11', config, new Set()), config)
})
