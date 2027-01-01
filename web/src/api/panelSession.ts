// 状态查询也可能续签或清除 Cookie。按调用顺序完成这些请求，避免旧响应覆盖新会话。
type SessionChange = 'replace' | 'logout'
let generation = 0
let queued: Promise<void> | undefined
let changes = 0
let expiredDuringChange = false

const expired = new Set<() => void>()
const changed = new Set<(change: SessionChange) => void>()

export function onSessionExpired(fn: () => void): () => void {
  expired.add(fn)
  return () => expired.delete(fn)
}

export function onSessionChanged(fn: (change: SessionChange) => void): () => void {
  changed.add(fn)
  return () => changed.delete(fn)
}

export function sessionGeneration() {
  return generation
}

// 改密请求完成之前，旧连接可能已被服务端关闭。改密失败时仍须处理真实失效。
export function reportExpired(started: number) {
  if (started !== generation) return
  if (changes > 0) {
    expiredDuringChange = true
    return
  }
  for (const fn of expired) fn()
}

export function sessionRequest<T>(change: SessionChange | undefined, send: () => Promise<T>): Promise<T> {
  if (change) changes++
  async function run() {
    try {
      const result = await send()
      if (change) {
        generation++
        expiredDuringChange = false
        for (const fn of changed) fn(change)
      }
      return result
    } finally {
      if (change && --changes === 0 && expiredDuringChange) {
        expiredDuringChange = false
        reportExpired(generation)
      }
    }
  }
  const request = queued ? queued.then(run) : run()
  const done = () => {
    if (queued === completion) queued = undefined
  }
  const completion = request.then(done, done)
  queued = completion
  return request
}
