// 外观(契约文件:改动需同步 contracts.lock):把面板设置里的配色与字体落到 <html data-theme / data-font>。
// 读不到面板设置时保持随系统配色与系统字体(这是界面默认外观,不涉及任何数据展示)。
import { panelSettingsGet } from '@/api/generated/endpoints'
import type { PanelSettings } from '@/api/generated/types'

export function applyAppearance(p: Pick<PanelSettings, 'theme' | 'font'>) {
  const root = document.documentElement
  if (p.theme === 'light' || p.theme === 'dark') root.dataset.theme = p.theme
  else delete root.dataset.theme
  if (p.font === 'serif' || p.font === 'mono') root.dataset.font = p.font
  else delete root.dataset.font
}

export async function loadAppearance(): Promise<void> {
  try {
    applyAppearance(await panelSettingsGet())
  } catch {
    // 面板设置页会显示读取失败的原因;外观保持默认。
  }
}
