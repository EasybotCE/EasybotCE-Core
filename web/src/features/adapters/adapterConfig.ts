// Prior QQ adapter configs used casing variants of Mode; discard all variants
// so retired transport settings are not preserved in the hidden config.
export function retainedAdapterConfig(type: string, config: Record<string, unknown>, known: Set<string>): Record<string, unknown> {
  return Object.fromEntries(
    Object.entries(config).filter(([key]) =>
      !known.has(key) && !key.endsWith('Configured') && !(type === 'QQBot' && key.toLowerCase() === 'mode'),
    ),
  )
}
