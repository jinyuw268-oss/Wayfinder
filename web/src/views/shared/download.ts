// 把接口返回的数据存成本地 JSON 文件(备份、诊断导出等),文件名带日期与时刻,与界面上显示的时间同一时区。
// 用法:downloadJson(stampedFileName('wayfinder-backup', backup.createdAt), backup)
import { formatDate, formatTime } from './format'

/** 「前缀-20260131-080509.json」(显示时区);at 无效或缺省时用当前时间。 */
export function stampedFileName(prefix: string, at?: string): string {
  const parsed = at ? new Date(at) : undefined
  const d = parsed && !Number.isNaN(parsed.getTime()) ? parsed : new Date()
  return `${prefix}-${formatDate(d).replaceAll('-', '')}-${formatTime(d).replaceAll(':', '')}.json`
}

/** 把数据格式化成 JSON(两格缩进)并让浏览器下载。 */
export function downloadJson(fileName: string, data: unknown): void {
  const blob = new Blob([`${JSON.stringify(data, null, 2)}\n`], { type: 'application/json' })
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = fileName
  link.rel = 'noopener'
  document.body.append(link)
  link.click()
  link.remove()
  // 部分浏览器在 click 之后才开始读取,稍后再释放。
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}
