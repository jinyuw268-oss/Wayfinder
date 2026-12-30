<!--
  页面外壳(契约文件:改动需同步 contracts.lock):侧栏导航 + 内容区 + 侧栏底部运行状态(views/shell/ShellFooter.vue)。
  桌面展开七项,平板保留七个有名称的图标。手机底部只留五项,名称也显示;日志、规则、指南进「更多」。
  鉴权状态读不到时顶部提示原因并自动重试。
-->
<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue'
import { RouterLink, RouterView, useRoute } from 'vue-router'
import { mainNav, phoneNav } from '@/router/routes'
import { useSession, refreshSession } from '@/composables/useSession'
import { retryDelayMs } from '@/composables/useResource'
import ShellFooter from '@/views/shell/ShellFooter.vue'
import { endSentence } from '@/views/shared/sentence'
import BrandMark from './BrandMark.vue'

const wideQuery = '(min-width: 640px)'
const wide = ref(true)
if (typeof window.matchMedia === 'function') {
  try {
    const mq = window.matchMedia(wideQuery)
    wide.value = mq.matches
    const onChange = (event: MediaQueryListEvent) => {
      wide.value = event.matches
    }
    mq.addEventListener('change', onChange)
    onScopeDispose(() => mq.removeEventListener('change', onChange))
  } catch {
    wide.value = true
  }
}
const navItems = computed(() => (wide.value ? mainNav : phoneNav))
const route = useRoute()
const moreSection = computed(() => ['more', 'logs', 'rules', 'guide'].includes(String(route.name)))

const { error } = useSession()
const retryIn = ref(0)
const sessionNote = computed(() => {
  const message = error.value?.message
  if (!message) return ''
  const retry = retryIn.value > 0 ? `${retryIn.value} 秒后重试。` : '正在重试。'
  return `读取登录状态失败：${endSentence(message)}${retry}`
})
let attempt = 0
let timer: ReturnType<typeof setInterval> | undefined

watch(
  error,
  (e) => {
    if (timer) clearInterval(timer)
    timer = undefined
    retryIn.value = 0
    if (!e || e.status === 401) {
      attempt = 0
      return
    }
    retryIn.value = retryDelayMs(attempt++) / 1000
    timer = setInterval(() => {
      retryIn.value--
      if (retryIn.value <= 0) {
        if (timer) clearInterval(timer)
        timer = undefined
        void refreshSession()
      }
    }, 1000)
  },
  { immediate: true },
)
onScopeDispose(() => timer && clearInterval(timer))
</script>

<template>
  <div class="shell">
    <aside class="shell__side" aria-label="主导航">
      <div class="shell__brand">
        <BrandMark :size="26" />
        <span class="shell__brand-text">Wayfinder<small class="shell__brand-sub">（寻路）</small></span>
      </div>
      <nav class="shell__nav">
        <RouterLink
          v-for="item in navItems"
          :key="String(item.name)"
          :to="{ name: item.name }"
          class="shell__link"
          :class="{ 'router-link-active': item.name === 'more' && moreSection }"
          :aria-label="item.meta?.title"
          :title="item.meta?.title"
        >
          <component :is="item.meta?.icon" :size="18" aria-hidden="true" />
          <span class="shell__label">{{ item.meta?.title }}</span>
        </RouterLink>
      </nav>
      <div class="shell__footer">
        <ShellFooter />
      </div>
    </aside>
    <main class="shell__main">
      <div v-if="error && error.status !== 401" class="wf-banner wf-banner--danger shell__banner" role="alert">
        <span>{{ sessionNote }}</span>
        <span class="wf-spacer" />
        <button type="button" class="wf-btn wf-btn--sm" @click="refreshSession()">立即重试</button>
      </div>
      <RouterView />
    </main>
  </div>
</template>

<style scoped>
.shell {
  display: grid;
  grid-template-columns: var(--wf-sidebar-width) minmax(0, 1fr);
  min-height: 100vh;
}

.shell__side {
  position: sticky;
  top: 0;
  height: 100vh;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-2);
  padding: var(--wf-space-4) var(--wf-space-3);
}

.shell__brand {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
  padding: 0 var(--wf-space-2);
  font-weight: var(--wf-weight-bold);
  font-size: var(--wf-text-lg);
}

/* 品牌文字连写成「Wayfinder（寻路）」(与登录 / 设密页一致),全角括号自带间隔,不另加间距。 */
.shell__brand-sub {
  font-size: var(--wf-text-xs);
  font-weight: var(--wf-weight-medium);
  color: var(--wf-text-3);
}

.shell__nav {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
}

.shell__link {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
  min-height: 40px;
  padding: 0 var(--wf-space-3);
  border-radius: var(--wf-radius-md);
  color: var(--wf-text-2);
  font-weight: var(--wf-weight-medium);
  text-decoration: none;
}

.shell__link:hover {
  background: var(--wf-surface-hover);
  text-decoration: none;
}

.shell__link.router-link-active {
  background: var(--wf-accent-soft);
  color: var(--wf-accent-text);
}

.shell__footer {
  margin-top: auto;
}

.shell__main {
  min-width: 0;
  padding: var(--wf-space-4);
  max-width: var(--wf-content-max);
  width: 100%;
}

.shell__banner {
  margin-bottom: var(--wf-space-4);
}

@media (min-width: 640px) and (max-width: 1023px) {
  .shell {
    grid-template-columns: var(--wf-sidebar-collapsed) minmax(0, 1fr);
  }

  .shell__side {
    padding-inline: var(--wf-space-2);
  }

  .shell__brand,
  .shell__link {
    justify-content: center;
    padding-inline: 0;
  }

  .shell__link {
    min-height: var(--wf-touch-min);
  }

  .shell__label,
  .shell__brand-text,
  .shell__footer {
    display: none;
  }
}

@media (max-width: 639px) {
  .shell {
    display: block;
    padding-bottom: var(--wf-bottom-nav-height);
  }

  .shell__side {
    position: fixed;
    inset: auto 0 0 0;
    height: auto;
    min-height: var(--wf-bottom-nav-height);
    flex-direction: row;
    padding: 6px 4px 10px;
    z-index: var(--wf-z-sticky);
    background: var(--wf-surface);
    box-shadow: var(--wf-shadow-sm);
  }

  .shell__brand,
  .shell__footer {
    display: none;
  }

  .shell__nav {
    flex: 1;
    flex-direction: row;
    justify-content: space-around;
    gap: 2px;
  }

  .shell__link {
    flex: 1;
    flex-direction: column;
    justify-content: center;
    gap: 2px;
    min-height: var(--wf-bottom-item-min);
    padding: 0 2px;
    font-size: var(--wf-text-xs);
  }

  .shell__main {
    padding-bottom: var(--wf-space-2);
  }
}
</style>
