// 路由实例与访问守卫(契约文件:改动需同步 contracts.lock)。
// 守卫:没设过访问密码 → /setup;没登录 → /login(登录后回到原页面);已登录访问登录 / 设密页 → 概览。
// 鉴权状态读不到时不臆测,照常进入页面,由外壳显示原因并重试。
import { createRouter, createWebHistory } from 'vue-router'
import { onSessionExpired } from '@/api/http'
import { sessionGeneration } from '@/api/panelSession'
import { ensureSession, markSessionExpired, refreshSession } from '@/composables/useSession'
import { routes } from './routes'

export const router = createRouter({
  history: createWebHistory(),
  routes,
  scrollBehavior: () => ({ top: 0 }),
})

router.beforeEach(async (to) => {
  const s = await ensureSession()
  if (!s) return true
  if (!s.passwordSet) return to.name === 'setup' ? true : { name: 'setup' }
  if (to.name === 'setup') return s.authenticated ? { name: 'overview' } : { name: 'login' }
  if (to.meta.public) return s.authenticated ? { name: 'overview' } : true
  if (!s.authenticated) return { name: 'login', query: { redirect: to.fullPath } }
  return true
})

router.afterEach((to) => {
  document.title = to.meta.title ? `${to.meta.title} · Wayfinder（寻路）` : 'Wayfinder（寻路）'
})

let checking = false
onSessionExpired(() => {
  if (checking) return
  markSessionExpired()
  const current = router.currentRoute.value
  if (!current.meta.public) {
    checking = true
    const started = sessionGeneration()
    void refreshSession().then((session) => {
      checking = false
      if (session?.authenticated || started !== sessionGeneration() || router.currentRoute.value !== current) return
      return router.replace({ name: 'login', query: { redirect: current.fullPath } })
    })
  }
})
