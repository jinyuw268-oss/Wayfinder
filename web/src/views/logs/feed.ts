// 日志数据:先读最近的日志(logsRecent),同时接实时流(logsStream)追加;切换最低级别时带 level 参数重读并重开实时流。
// 暂停时新日志先暂存;清屏只清本页显示;本页最多保留 MAX_ROWS 条,超出时丢掉最早的。
import { effectScope, onScopeDispose, ref, shallowRef, watch, type EffectScope, type Ref, type ShallowRef } from 'vue'
import { api, type LogEntry, type LogLevel } from '@/api'
import { useResource, type Resource } from '@/composables/useResource'
import { useStream, type Stream } from '@/composables/useStream'

/** 本页最多保留的条数(显示的与暂存的各自计)。 */
export const MAX_ROWS = 5000
/** 打开页面或切换级别时读取的最近日志条数。 */
export const RECENT_LIMIT = 500
/** 实时日志攒一小批再更新列表,日志很密时不逐条重绘。 */
const FLUSH_MS = 150

export interface LogRow extends LogEntry {
  /** 本页内的序号,做列表 key。 */
  seq: number
  /** 小写的 message,给关键字筛选用。 */
  text: string
}

export interface LogFeed {
  /** 显示中的日志,按时间先后。 */
  rows: Readonly<ShallowRef<LogRow[]>>
  /** 暂停期间收到、尚未显示的日志。 */
  pending: Readonly<ShallowRef<LogRow[]>>
  paused: Readonly<Ref<boolean>>
  /** 用户清过屏,之后还没有重新读取。 */
  cleared: Readonly<Ref<boolean>>
  /** 当前级别的最近日志读取;清屏后为空(不再等待或重试)。 */
  recent: Readonly<ShallowRef<Resource<LogEntry[]> | undefined>>
  /** 当前级别的实时流。 */
  stream: Readonly<ShallowRef<Stream<LogEntry> | undefined>>
  pause: () => void
  resume: () => void
  /** 清屏:清空显示的与暂存的日志,不影响面板与内核保存的日志。 */
  clear: () => void
  /** 清空本页后重新读取最近的日志,实时流不断开。 */
  reload: () => void
}

const keyOf = (e: LogEntry) => `${e.time}\u0000${e.level}\u0000${e.source}\u0000${e.message}`
const timeOf = (e: LogEntry) => Date.parse(e.time) || 0
const cap = (rows: LogRow[]) => (rows.length > MAX_ROWS ? rows.slice(rows.length - MAX_ROWS) : rows)

export function useLogFeed(level: Readonly<Ref<LogLevel>>): LogFeed {
  const rows = shallowRef<LogRow[]>([])
  const pending = shallowRef<LogRow[]>([])
  const paused = ref(false)
  const cleared = ref(false)
  const recent = shallowRef<Resource<LogEntry[]>>()
  const stream = shallowRef<Stream<LogEntry>>()
  let seq = 0
  let incoming: LogRow[] = []
  let flushTimer: ReturnType<typeof setTimeout> | undefined
  let streamScope: EffectScope | undefined
  let recentScope: EffectScope | undefined

  const toRow = (e: LogEntry): LogRow => ({ ...e, seq: ++seq, text: e.message.toLowerCase() })

  /** 把攒着的实时日志放进列表;暂停时放进暂存。 */
  function flush() {
    if (flushTimer) clearTimeout(flushTimer)
    flushTimer = undefined
    if (!incoming.length) return
    const batch = incoming
    incoming = []
    if (paused.value) pending.value = cap([...pending.value, ...batch])
    else rows.value = cap([...rows.value, ...batch])
  }

  function dropLocal() {
    if (flushTimer) clearTimeout(flushTimer)
    flushTimer = undefined
    incoming = []
    rows.value = []
    pending.value = []
  }

  /** 最近日志读到后放在最前面;读取期间已经从实时流收到的同几条在读到的列表里也有,按出现次数去掉重复的。 */
  function settle(list: readonly LogEntry[]) {
    flush()
    const counts = new Map<string, number>()
    for (const e of list) counts.set(keyOf(e), (counts.get(keyOf(e)) ?? 0) + 1)
    const fresh = (r: LogRow) => {
      const k = keyOf(r)
      const n = counts.get(k) ?? 0
      if (n > 0) counts.set(k, n - 1)
      return n === 0
    }
    const head = [...list].sort((a, b) => timeOf(a) - timeOf(b)).map(toRow)
    rows.value = cap([...head, ...rows.value.filter(fresh)])
    pending.value = pending.value.filter(fresh)
  }

  function stopRecent() {
    recentScope?.stop()
    recentScope = undefined
    recent.value = undefined
  }

  function startRecent(lv: LogLevel) {
    stopRecent()
    const scope = effectScope(true)
    recentScope = scope
    recent.value = scope.run(() => {
      const res = useResource((signal) => api.logsRecent({ level: lv, limit: RECENT_LIMIT }, signal))
      watch(res.data, (list) => {
        if (list) settle(list)
      })
      return res
    })
  }

  function start(lv: LogLevel) {
    streamScope?.stop()
    dropLocal()
    cleared.value = false
    const scope = effectScope(true)
    streamScope = scope
    stream.value = scope.run(() =>
      useStream<LogEntry>(
        (h) => api.logsStream(h, { level: lv }),
        (e) => {
          incoming.push(toRow(e))
          flushTimer ??= setTimeout(flush, FLUSH_MS)
        },
      ),
    )
    startRecent(lv)
  }

  watch(level, start, { immediate: true })

  onScopeDispose(() => {
    streamScope?.stop()
    stopRecent()
    if (flushTimer) clearTimeout(flushTimer)
  })

  return {
    rows,
    pending,
    paused,
    cleared,
    recent,
    stream,
    pause() {
      flush()
      paused.value = true
    },
    resume() {
      // 还没放进列表的一批比暂存的新,先并入暂存,顺序才不会乱。
      flush()
      paused.value = false
      rows.value = cap([...rows.value, ...pending.value])
      pending.value = []
    },
    clear() {
      dropLocal()
      stopRecent()
      cleared.value = true
    },
    reload() {
      dropLocal()
      cleared.value = false
      startRecent(level.value)
    },
  }
}
