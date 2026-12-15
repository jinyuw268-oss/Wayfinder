// 面板设置页:备份文件的基本结构检查、备份各部分的中文名称,以及一份备份里实际带了哪些部分。
// 与后端一致:订阅(连同订阅分享)、链式代理、终端分流、共享网络可选,其余部分总是包含;
// 内核管理接口密钥导出时置空,恢复时保留本机现在的。备份 settings 的键就是设置分区名(SettingsSection)。
import type { BackupFile, BackupImportResult, BackupScope, ImportMode, SettingsSection } from '@/api'

/** 备份里总是包含的部分(BackupScope 的说明)。 */
export const alwaysIncludedParts = [
  '节点组',
  '目标分流',
  'DNS 设置',
  '透明代理',
  '测速设置',
  '内核设置（不含管理接口密钥）',
  '面板设置',
] as const

/** 导出时可选包含的部分。 */
export const optionalParts: readonly { key: keyof BackupScope; label: string; description: string }[] = [
  { key: 'subscriptions', label: '订阅', description: '订阅地址与其中的节点，连同订阅分享' },
  { key: 'chains', label: '链式代理', description: '多跳串联的出口' },
  { key: 'terminals', label: '终端分流', description: '按来源终端分流的策略' },
  { key: 'sharedServers', label: '共享网络', description: '开给其他设备连入的代理服务' },
]

const scopeKeys: readonly (keyof BackupScope)[] = ['subscriptions', 'chains', 'terminals', 'sharedServers']

/** 备份 settings 里记录设置结构版本的键,不是设置的一部分。 */
const SCHEMA_KEY = 'schemaVersion'

type BackupPart = Exclude<SettingsSection, 'auth' | 'strictDevices'>

/** 备份各部分的名称,也是列出时的顺序;不认识的键原样显示,排在后面。 */
const partLabels: Record<BackupPart, string> = {
  subscriptions: '订阅',
  shareLinks: '订阅分享',
  groups: '节点组',
  chains: '链式代理',
  routing: '目标分流',
  terminals: '终端分流',
  sharedServers: '共享网络',
  dns: 'DNS 设置',
  tproxy: '透明代理',
  probe: '测速设置',
  kernel: '内核设置',
  panel: '面板设置',
}
const partOrder: readonly string[] = Object.keys(partLabels)

/** 追加恢复时逐个追加对象的部分(以 id 为键的列表;目标分流只追加条目),其余部分保持现状。 */
const appendedParts: ReadonlySet<string> = new Set<BackupPart>([
  'subscriptions',
  'shareLinks',
  'groups',
  'chains',
  'routing',
  'terminals',
  'sharedServers',
])

export function partLabel(key: string): string {
  return (partLabels as Record<string, string>)[key] ?? key
}

const rank = (key: string) => {
  const i = partOrder.indexOf(key)
  return i < 0 ? partOrder.length : i
}
const byPart = (a: string, b: string) => rank(a) - rank(b)

/** 一份备份实际带了的部分(按 settings 里出现的键,不按 include 推断)。 */
export interface BackupParts {
  /** 全部部分的名称。 */
  all: string[]
  /** 追加恢复时追加对象的部分;目标分流写成「目标分流条目」。 */
  appended: string[]
  /** 追加恢复时保持现状的部分。 */
  kept: string[]
  /** 带了内核设置(其中的管理接口密钥恢复时保留本机现在的)。 */
  kernel: boolean
}

export function backupParts(file: BackupFile): BackupParts {
  const settings = isObject(file.settings) ? file.settings : {}
  const keys = Object.keys(settings)
    .filter((k) => k !== SCHEMA_KEY)
    .sort(byPart)
  const appended = keys.filter((k) => appendedParts.has(k))
  return {
    all: keys.map(partLabel),
    appended: appended.map((k) => (k === 'routing' ? '目标分流条目' : partLabel(k))),
    kept: keys.filter((k) => !appendedParts.has(k)).map(partLabel),
    kernel: keys.includes('kernel'),
  }
}

/** 恢复前确认框里的说明:替换时哪些部分整体覆盖;追加时哪些部分追加对象、哪些保持现状。 */
export function restoreEffect(mode: ImportMode, fileName: string, parts: BackupParts): string {
  const file = `「${fileName}」`
  if (mode === 'replace') {
    if (!parts.all.length) return `${file}里没有可恢复的部分，恢复不会改动现有设置。`
    const secret = parts.kernel ? '内核密钥保留本机现在的。' : ''
    return `${file}里的${parts.all.join('、')}会整体覆盖。原有内容不再保留。${secret}无法撤销。需要的话先导出一份。`
  }
  const kept = parts.kept.length ? `${parts.kept.join('、')}保持现状，不用备份里的` : ''
  if (!parts.appended.length) return `${file}里没有能追加的对象${kept ? `；${kept}` : ''}，恢复不会改动现有设置。`
  return `${file}里的${parts.appended.join('、')}会追加。重名的跳过。${kept ? `${kept}。` : ''}`
}

export interface ImportRow {
  key: string
  label: string
  imported: number
  skipped: number
}

/** 恢复结果按部分列出导入 / 跳过的条数(按已知部分的顺序,其余键排在后面)。 */
export function importRows(r: BackupImportResult): ImportRow[] {
  const imported = r.imported ?? {}
  const skipped = r.skipped ?? {}
  const keys = [...new Set([...Object.keys(imported), ...Object.keys(skipped)])].sort(byPart)
  return keys.map((key) => ({ key, label: partLabel(key), imported: imported[key] ?? 0, skipped: skipped[key] ?? 0 }))
}

function isObject(v: unknown): v is Record<string, unknown> {
  return typeof v === 'object' && v !== null && !Array.isArray(v)
}

export type BackupCheck = { ok: true; file: BackupFile } | { ok: false; reason: string }

/** 读入的文本是否像一份备份文件:能读成 JSON,且 format / version / createdAt / include / settings 结构对得上。 */
export function checkBackupFile(text: string): BackupCheck {
  let v: unknown
  try {
    v = JSON.parse(text)
  } catch {
    return { ok: false, reason: '文件不是 JSON，或内容不完整' }
  }
  if (!isObject(v)) return { ok: false, reason: '文件内容不是备份（最外层应是一个对象）' }
  if (typeof v.format !== 'string' || !v.format.trim()) return { ok: false, reason: '缺少 format（备份格式）' }
  if (typeof v.version !== 'number' || !Number.isInteger(v.version) || v.version < 1) {
    return { ok: false, reason: 'version（格式版本）应是正整数' }
  }
  if (typeof v.createdAt !== 'string' || Number.isNaN(new Date(v.createdAt).getTime())) {
    return { ok: false, reason: '创建时间无效。' }
  }
  const include = v.include
  if (!isObject(include)) return { ok: false, reason: '缺少 include（包含范围）' }
  for (const k of scopeKeys) {
    if (k in include && typeof include[k] !== 'boolean') return { ok: false, reason: `${k} 应是布尔值。` }
  }
  if (!isObject(v.settings)) return { ok: false, reason: '缺少 settings（设置内容）' }
  return { ok: true, file: v as unknown as BackupFile }
}
