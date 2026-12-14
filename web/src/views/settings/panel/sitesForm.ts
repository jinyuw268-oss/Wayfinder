// 常用网站名单：最多 8 个。名字 1–20 字，网址只收带主机的 http 或 https。
import type { WatchSite } from '@/api'

export const MAX_SITES = 8

export interface SiteDraft {
  name: string
  url: string
}

export function emptySite(): SiteDraft {
  return { name: '', url: '' }
}

export function sitesFromPanel(sites: readonly WatchSite[] | undefined): SiteDraft[] {
  return (sites ?? []).map((s) => ({ name: s.name, url: s.url }))
}

export function siteHost(url: string): string {
  try {
    return new URL(url).hostname
  } catch {
    return url
  }
}

export function siteFieldError(site: SiteDraft, existing: readonly SiteDraft[] = []): string | undefined {
  const name = site.name.trim()
  const url = site.url.trim()
  if (name === '' && url === '') return undefined
  if ([...name].length < 1 || [...name].length > 20) return '名字为 1–20 字。'
  let parsed: URL
  try {
    parsed = new URL(url)
  } catch {
    return '需要 http 网址。'
  }
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return '需要 http 网址。'
  if (!parsed.hostname) return '网址缺少主机。'
  if (existing.some((s) => s.url.trim() === url)) return '这个网址已经有了。'
  return undefined
}

export function sitesToSave(drafts: readonly SiteDraft[]): { sites?: WatchSite[]; error?: string } {
  const filled = drafts.filter((s) => s.name.trim() !== '' || s.url.trim() !== '')
  if (filled.length > MAX_SITES) return { error: '最多 8 个' }
  for (const site of filled) {
    const error = siteFieldError(site)
    if (error) return { error }
  }
  return { sites: filled.map((s) => ({ name: s.name.trim(), url: s.url.trim() })) }
}
