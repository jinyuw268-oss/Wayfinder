// 日志页「最低级别」筛选的选项文字;级别与来源本身的文案和色调用 styles/semantic.ts 的 logLevel、logSource。
import type { LogLevel } from '@/api'

/** 「最低级别」筛选的选项文字。 */
export const minLevelOption: Record<LogLevel, string> = {
  debug: '全部（含调试）',
  info: '信息及以上',
  warning: '警告及以上',
  error: '只看错误',
}
