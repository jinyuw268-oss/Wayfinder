// 规则页:判断一次设置变更(settings.changed 事件)会不会影响访问路径,据此重新推算、提示诊断结果可能过期。
import type { PanelEvent, SettingsSection } from '@/api'

/** 确定不影响访问路径的设置分区:面板外观与时区、登录、订阅分享、共享网络。 */
const unrelated: readonly SettingsSection[] = ['panel', 'auth', 'shareLinks', 'sharedServers']
const unrelatedSections: ReadonlySet<string> = new Set(unrelated)

/** 事件没有列出分区,或列出了上面以外的分区,都按「可能影响」处理。 */
export function affectsRoute(ev: PanelEvent): boolean {
  const d = ev.data
  if (typeof d !== 'object' || d === null || !('sections' in d) || !Array.isArray(d.sections)) return true
  const sections: unknown[] = d.sections
  return sections.length === 0 || sections.some((s) => typeof s !== 'string' || !unrelatedSections.has(s))
}
