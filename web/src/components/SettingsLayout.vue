<!-- 设置页布局(契约文件:改动需同步 contracts.lock):顶部页签 + 子页面。页签来自 router/routes.ts 的 settingsNav。 -->
<script setup lang="ts">
import { nextTick, onMounted, ref, watch } from 'vue'
import { RouterLink, RouterView, useRoute } from 'vue-router'
import { settingsNav } from '@/router/routes'

const route = useRoute()
const nav = ref<HTMLElement>()

function markEdges() {
  const el = nav.value
  if (!el) return
  const box = el.getBoundingClientRect()
  const tabs = [...el.querySelectorAll<HTMLElement>('.settings__tab')]
  const moreLeft = tabs.some((tab) => tab.getBoundingClientRect().left < box.left - 1)
  const moreRight = tabs.some((tab) => tab.getBoundingClientRect().right > box.right + 1)
  el.dataset.moreLeft = moreLeft ? '1' : '0'
  el.dataset.moreRight = moreRight ? '1' : '0'
}

function alignCurrent() {
  const el = nav.value
  const current = el?.querySelector<HTMLElement>('.router-link-active')
  if (!el || !current) return
  current.scrollIntoView({ inline: 'nearest', block: 'nearest' })
  let view = el.getBoundingClientRect()
  const place = current.getBoundingClientRect()
  if (place.width > 0 && (place.left < view.left - 1 || place.right > view.right + 1)) {
    el.scrollLeft += place.left - view.left
  }
  view = el.getBoundingClientRect()
  let partial = 0
  for (const tab of el.querySelectorAll<HTMLElement>('.settings__tab')) {
    const start = tab.getBoundingClientRect().left
    const end = tab.getBoundingClientRect().right
    if (start < view.left - 1 && end > view.left + 1) partial = view.left - start
  }
  if (partial > 1) {
    const nextRight = current.getBoundingClientRect().right + partial
    if (nextRight <= view.right + 1) el.scrollLeft -= partial
    else if (place.width > 0) el.scrollLeft += current.getBoundingClientRect().left - view.left
  }
}

async function reveal() {
  await nextTick()
  alignCurrent()
  markEdges()
}

onMounted(reveal)
watch(() => route.name, reveal)
</script>

<template>
  <div class="settings">
    <h1 class="settings__title">设置</h1>
    <nav ref="nav" class="settings__tabs" aria-label="设置分类" @scroll="markEdges">
      <RouterLink v-for="tab in settingsNav" :key="String(tab.name)" :to="{ name: tab.name }" class="settings__tab">
        {{ tab.meta?.title }}
      </RouterLink>
    </nav>
    <RouterView />
  </div>
</template>

<style scoped>
.settings {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-4);
}

.settings__tabs {
  display: flex;
  gap: var(--wf-space-1);
  overflow-x: auto;
  border-bottom: var(--wf-border-width) solid var(--wf-border);
  scrollbar-width: none;
  scroll-snap-type: x mandatory;
  /* 末页也能把当前页签对齐到起点，右边多出来的是空白，不拿来判断还有没有页签。 */
  padding-inline-end: calc(100% - 3rem);
}

.settings__tabs::-webkit-scrollbar {
  display: none;
}

.settings__tabs[data-more-right='1'] {
  mask-image: linear-gradient(to right, black calc(100% - 24px), transparent);
}

.settings__tabs[data-more-left='1']:not([data-more-right='1']) {
  mask-image: linear-gradient(to right, transparent, black 24px);
}

.settings__tabs[data-more-left='1'][data-more-right='1'] {
  mask-image: linear-gradient(to right, transparent, black 24px, black calc(100% - 24px), transparent);
}

.settings__tab {
  flex: none;
  scroll-snap-align: start;
  padding: var(--wf-space-2) var(--wf-space-3);
  color: var(--wf-text-2);
  font-weight: var(--wf-weight-medium);
  border-bottom: 2px solid transparent;
  margin-bottom: -1px;
  text-decoration: none;
  white-space: nowrap;
}

.settings__tab:hover {
  color: var(--wf-text);
  text-decoration: none;
}

.settings__tab.router-link-active {
  color: var(--wf-accent-text);
  border-bottom-color: var(--wf-accent);
}
</style>
