<!--
  日志(/logs):先读最近的日志,再由实时流追加。最低级别切换时带 level 重读并重开实时流;来源与关键字在本页筛选;
  暂停时暂存新日志;清屏只清本页显示;列表自动跟到最新。读取失败显示原因并自动重试,实时流断开时显示原因并自动重连。
  最近日志的读取中与读取失败只在一处说明:已有实时日志时在列表上方(读取中写在状态栏),还没有任何日志时在列表区域。
-->
<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRoute } from 'vue-router'
import { Eraser, Info, Pause, Play } from '@lucide/vue'
import { logLevelValues, logSourceValues, type LogLevel, type LogSource } from '@/api'
import EmptyState from '@/components/EmptyState.vue'
import LoadingState from '@/components/LoadingState.vue'
import PageHeader from '@/components/PageHeader.vue'
import { kernelState, logSource } from '@/styles/semantic'
import { ReadErrorBlock } from '@/views/shared'
import StreamNotice from '@/views/shell/components/StreamNotice.vue'
import StreamTag from '@/views/shell/components/StreamTag.vue'
import { freshSnapshot, useOverviewSource } from '@/views/shell/runtime'
import LogList from './components/LogList.vue'
import { MAX_ROWS, useLogFeed } from './feed'
import { minLevelOption } from './labels'

const route = useRoute()
const level = ref<LogLevel>('info')
const source = ref<LogSource | ''>('')
const keyword = ref('')

const feed = useLogFeed(level)
const { rows, pending, paused, cleared, recent, stream } = feed
const overview = useOverviewSource()

const needle = computed(() => keyword.value.trim().toLowerCase())
const filtered = computed(() => source.value !== '' || needle.value !== '')
const visible = computed(() => {
  const src = source.value
  const q = needle.value
  if (!src && !q) return rows.value
  return rows.value.filter((r) => (!src || r.source === src) && (!q || r.text.includes(q)))
})

const recentError = computed(() => recent.value?.error.value)
const recentRetryInMs = computed(() => recent.value?.retryInMs.value)
const recentLoading = computed(() => !!recent.value && !recent.value.data.value && !recent.value.error.value)
const streamTrouble = computed(() => !!stream.value?.error.value)

const kernelNote = computed(() => {
  const k = freshSnapshot(overview)?.kernel
  if (!k || k.state === 'running') return ''
  return `内核${kernelState[k.state].label}，目前只有面板自己的日志；内核运行后会继续显示内核日志。`
})

const countText = computed(() => {
  const total = rows.value.length
  const parts = [filtered.value ? `显示 ${visible.value.length} / ${total} 条` : `共 ${total} 条`]
  if (total >= MAX_ROWS) parts.push(`本页最多保留 ${MAX_ROWS} 条，较早的已移出`)
  return parts.join('，')
})

const emptyText = computed(() =>
  level.value === 'debug'
    ? '新的日志会实时出现在这里。'
    : `当前只看「${minLevelOption[level.value]}」的日志。新日志会实时出现。`,
)

function togglePause() {
  if (paused.value) feed.resume()
  else feed.pause()
}

function retryRecent() {
  void recent.value?.reload()
}

function clearFilters() {
  source.value = ''
  keyword.value = ''
}
</script>

<template>
  <div class="logs">
    <PageHeader :title="route.meta.title">
      <button type="button" class="wf-btn" :aria-pressed="paused" @click="togglePause">
        <component :is="paused ? Play : Pause" :size="16" aria-hidden="true" />
        {{ paused ? '继续' : '暂停' }}
      </button>
      <button
        type="button"
        class="wf-btn"
        title="只清空本页。面板和内核的日志还在。"
        :disabled="!rows.length && !pending.length"
        @click="feed.clear()"
      >
        <Eraser :size="16" aria-hidden="true" />
        清屏
      </button>
    </PageHeader>

    <div class="logs__body">
      <p v-if="kernelNote" class="wf-banner logs__kernel" role="status">
        <Info :size="16" class="logs__kernel-icon" aria-hidden="true" />
        <span>{{ kernelNote }}</span>
      </p>

      <section class="wf-card logs__card" aria-label="日志">
        <div class="logs__toolbar">
          <label class="wf-field">
            <span class="wf-field__label">最低级别</span>
            <select v-model="level" class="wf-select">
              <option v-for="lv in logLevelValues" :key="lv" :value="lv">{{ minLevelOption[lv] }}</option>
            </select>
          </label>
          <label class="wf-field">
            <span class="wf-field__label">来源</span>
            <select v-model="source" class="wf-select">
              <option value="">全部来源</option>
              <option v-for="s in logSourceValues" :key="s" :value="s">{{ logSource[s] }}</option>
            </select>
          </label>
          <label class="wf-field logs__keyword">
            <span class="wf-field__label">关键字</span>
            <input v-model="keyword" type="search" class="wf-input" placeholder="例如 timeout" />
          </label>
        </div>

        <div class="logs__status">
          <StreamTag v-if="stream" :stream="stream" />
          <span v-if="paused" class="wf-tag wf-tag--warn">已暂停</span>
          <span class="wf-num">{{ countText }}</span>
          <span v-if="paused" class="wf-secondary" role="status">
            暂停期间收到 {{ pending.length }} 条新日志，继续后显示。
          </span>
          <span v-if="recentLoading && rows.length" class="wf-muted">正在读取最近的日志…</span>
        </div>

        <div v-if="streamTrouble || (recentError && rows.length)" class="logs__notices">
          <StreamNotice v-if="stream" :stream="stream" />
          <div v-if="recentError && rows.length" class="wf-banner wf-banner--warn logs__stale" role="status">
            <ReadErrorBlock :error="recentError" :retry-in-ms="recentRetryInMs" compact @retry="retryRecent" />
            <p class="wf-secondary logs__stale-note">最近的日志没读到。下面只有实时日志。</p>
          </div>
        </div>

        <LogList v-if="visible.length" :rows="visible" />
        <div v-else class="logs__placeholder">
          <!-- 已有实时日志(只是被筛选掉)时,读取中与读取失败已在上方说明,这里只显示筛选的空状态。 -->
          <LoadingState v-if="recentLoading && !rows.length" label="正在读取最近的日志…" />
          <ReadErrorBlock
            v-else-if="recentError && !rows.length"
            :error="recentError"
            :retry-in-ms="recentRetryInMs"
            @retry="retryRecent"
          />
          <EmptyState
            v-else-if="filtered && rows.length"
            title="没有符合筛选条件的日志"
            description="换个来源或关键字试试；新的日志符合条件时会出现在这里。"
          >
            <button type="button" class="wf-btn" @click="clearFilters">清除筛选</button>
          </EmptyState>
          <EmptyState
            v-else-if="cleared"
            title="已清屏"
            description="新的日志会继续显示在这里；面板与内核保存的日志不受影响。"
          >
            <button type="button" class="wf-btn" @click="feed.reload()">重新读取最近的日志</button>
          </EmptyState>
          <EmptyState v-else title="暂无日志" :description="emptyText" />
        </div>
      </section>
    </div>
  </div>
</template>

<style scoped>
.logs {
  display: flex;
  flex-direction: column;
  height: calc(100dvh - 2 * var(--wf-space-6));
  min-height: calc(var(--wf-space-10) * 12);
}

.logs__body {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-4);
}

.logs__kernel-icon {
  flex: none;
  margin-top: calc(var(--wf-space-1) / 2);
  color: var(--wf-info);
}

.logs__card {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  padding: 0;
  overflow: hidden;
}

.logs__toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  gap: var(--wf-space-3);
  padding: var(--wf-space-4) var(--wf-space-4) 0;
}

.logs__keyword {
  flex: 1 1 calc(var(--wf-space-10) * 5);
}

.logs__status {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-2);
  padding: var(--wf-space-3) var(--wf-space-4);
  border-bottom: var(--wf-border-width) solid var(--wf-border);
  font-size: var(--wf-text-sm);
  color: var(--wf-text-2);
}

.logs__notices {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-2);
  padding: var(--wf-space-3) var(--wf-space-4);
  border-bottom: var(--wf-border-width) solid var(--wf-border);
}

.logs__stale {
  flex-direction: column;
  gap: var(--wf-space-1);
}

.logs__stale-note {
  font-size: var(--wf-text-xs);
}

.logs__placeholder {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: var(--wf-space-4);
}

@media (max-width: 1023px) {
  .logs {
    height: calc(100dvh - 2 * var(--wf-space-4));
  }
}

@media (max-width: 639px) {
  .logs {
    height: calc(100dvh - var(--wf-bottom-nav-height) - 2 * var(--wf-space-3));
  }
}
</style>
