<!--
  订阅分享分节:把选定的节点做成一条带访问令牌的订阅链接,给其他设备或他人导入。
  列表显示名称、启用、节点数、过期、访问情况;可复制链接(可选格式)、看二维码、编辑、换新链接、删除。链接含令牌,页面上不显示原文。
  经本机地址(localhost、127.0.0.1、::1)打开面板时,在列表上方提醒复制出的链接其他设备用不了。
-->
<script setup lang="ts">
import { computed, ref } from 'vue'
import { Pencil, Plus, QrCode, RefreshCcw, Trash2 } from '@lucide/vue'
import { api, type ShareFormat, type ShareLinkInput, type ShareLinkView, type SubscriptionView } from '@/api'
import { useResource } from '@/composables/useResource'
import {
  CopyButton,
  ResourceState,
  SettingsSection,
  formatDate,
  formatDateTime,
  formatRelative,
  useAction,
  useConfirm,
  useEvents,
  useNow,
} from '@/views/shared'
import QrDialog from './QrDialog.vue'
import ShareLinkDialog from './ShareLinkDialog.vue'
import { inputOf, loopbackPageHost, selectionSummary, shareFormatMeta, shareFormatValues, shareUrl } from './share'
import { dateWithRelative } from './subscription'

const props = defineProps<{ subscriptions: readonly SubscriptionView[] }>()

const links = useResource((s) => api.shareLinksList(s))
// 订阅刷新后节点数可能变化;别处改了设置(如另一个窗口)也重新读取。
useEvents(['subscription.refreshed', 'settings.changed'], () => void links.reload(), {
  onReconnect: () => void links.reload(),
})

const now = useNow()
const confirm = useConfirm()
const copyFormat = ref<ShareFormat | ''>('')
const editing = ref<ShareLinkView | 'new'>()
const showing = ref<ShareLinkView>()

const subName = (id: string) => props.subscriptions.find((s) => s.id === id)?.name
/** 经本机地址打开面板时的主机名:复制出的链接用的也是它。 */
const loopbackHost = loopbackPageHost()

/** 以接口返回值替换列表里的一条(或追加新的一条)。 */
function upsert(v: ShareLinkView) {
  const list = links.data.value ?? []
  links.data.value = list.some((l) => l.id === v.id) ? list.map((l) => (l.id === v.id ? v : l)) : [...list, v]
}

const update = useAction((id: string, body: ShareLinkInput) => api.shareLinksUpdate(id, body), {
  key: (id) => id,
  success: (v, _id, body) =>
    body.rotateToken ? `已为「${v.name}」换新链接，旧链接已失效` : `已${v.enabled ? '启用' : '停用'}分享「${v.name}」`,
  failure: '操作失败',
})
const remove = useAction((id: string) => api.shareLinksDelete(id), {
  key: (id) => id,
  success: '已删除分享，链接已失效',
  failure: '删除失败',
})

async function onToggle(l: ShareLinkView, ev: Event) {
  const el = ev.target as HTMLInputElement
  const want = el.checked
  el.checked = l.enabled
  const r = await update.run(l.id, inputOf(l, { enabled: want }))
  if (r.ok) upsert(r.value)
}

async function onRotate(l: ShareLinkView) {
  const ok = await confirm({
    title: '换新链接',
    message: `「${l.name}」会换新令牌。旧链接立即失效。已导入的要重新导入。`,
    confirmText: '换新链接',
    danger: true,
  })
  if (!ok) return
  const r = await update.run(l.id, inputOf(l, { rotateToken: true }))
  if (r.ok) upsert(r.value)
}

async function onRemove(l: ShareLinkView) {
  const ok = await confirm({
    title: '删除分享',
    message: `删除后「${l.name}」的链接失效。用它的设备无法再更新。`,
    confirmText: '删除',
    danger: true,
  })
  if (!ok) return
  const r = await remove.run(l.id)
  if (r.ok) links.data.value = (links.data.value ?? []).filter((x) => x.id !== l.id)
}

function onSaved(v: ShareLinkView) {
  editing.value = undefined
  upsert(v)
}

function expiryText(l: ShareLinkView): { text: string; title?: string } {
  if (!l.expireAt) return { text: '不过期' }
  const title = formatDateTime(l.expireAt)
  if (l.expired) return { text: `已于 ${formatDate(l.expireAt)} 过期`, title }
  return { text: `${dateWithRelative(l.expireAt, now.value)} 过期`, title }
}

const editingLink = computed(() => (editing.value === 'new' ? undefined : editing.value))
</script>

<template>
  <SettingsSection
    title="订阅分享"
    description="把节点做成一条订阅链接。"
    help="给其他设备导入。链接含令牌，页面不显示。泄露后可以换新。"
  >
    <template #actions>
      <div class="share__format">
        <label for="share-copy-format" class="wf-secondary">复制格式</label>
        <select id="share-copy-format" v-model="copyFormat" class="wf-select share__format-select">
          <option value="">不指定</option>
          <option v-for="f in shareFormatValues" :key="f" :value="f">{{ shareFormatMeta[f].label }}</option>
        </select>
      </div>
      <button type="button" class="wf-btn wf-btn--primary" @click="editing = 'new'">
        <Plus :size="16" aria-hidden="true" />
        新增分享
      </button>
    </template>

    <ResourceState
      :resource="links"
      empty
      empty-title="还没有订阅分享"
      empty-description="把节点给其他设备用。"
      loading-label="正在读取订阅分享…"
    >
      <template #default="{ data }">
        <p v-if="loopbackHost" class="wf-banner wf-banner--warn">
          链接按当前打开面板的地址
          {{ loopbackHost }} 生成。这个地址别的设备用不了。用局域网地址打开后再复制。
        </p>
        <ul class="wf-card share__list" role="list">
          <li v-for="l in data" :key="l.id" class="share__item">
            <div class="share__main">
              <div class="share__title">
                <span class="share__name">{{ l.name }}</span>
                <span v-if="l.expired" class="wf-tag wf-tag--danger">已过期</span>
                <span v-if="!l.enabled" class="wf-tag">已停用</span>
              </div>
              <p class="share__meta">
                {{ selectionSummary(l.selection, subName) }} · <span class="wf-num">{{ l.nodeCount }}</span> 个节点
              </p>
              <p class="share__meta wf-secondary">
                <span :title="expiryText(l).title">{{ expiryText(l).text }}</span>
                · 访问 <span class="wf-num">{{ l.accessCount }}</span> 次
                <template v-if="l.lastAccessAt">
                  · <span :title="formatDateTime(l.lastAccessAt)">最近 {{ formatRelative(l.lastAccessAt, now) }}</span>
                </template>
                <template v-else> · 还没有被访问过</template>
              </p>
            </div>
            <div class="share__actions">
              <label class="share__switch">
                <input
                  type="checkbox"
                  class="wf-switch"
                  role="switch"
                  :checked="l.enabled"
                  :disabled="update.isBusy(l.id)"
                  :aria-label="`启用分享「${l.name}」`"
                  @change="onToggle(l, $event)"
                />
                <span class="wf-secondary" aria-hidden="true">启用</span>
              </label>
              <CopyButton
                :text="shareUrl(l.path, copyFormat || undefined)"
                label="复制链接"
                :title="`复制「${l.name}」的链接`"
              />
              <button
                type="button"
                class="wf-btn wf-btn--sm"
                :aria-label="`「${l.name}」的二维码`"
                @click="showing = l"
              >
                <QrCode :size="14" aria-hidden="true" />
                二维码
              </button>
              <button type="button" class="wf-btn wf-btn--sm" :aria-label="`编辑「${l.name}」`" @click="editing = l">
                <Pencil :size="14" aria-hidden="true" />
                编辑
              </button>
              <button
                type="button"
                class="wf-btn wf-btn--sm"
                :disabled="update.isBusy(l.id)"
                :aria-label="`为「${l.name}」换新链接`"
                @click="onRotate(l)"
              >
                <RefreshCcw :size="14" aria-hidden="true" />
                换新链接
              </button>
              <button
                type="button"
                class="wf-btn wf-btn--sm wf-btn--danger"
                :disabled="remove.isBusy(l.id)"
                :aria-label="`删除「${l.name}」`"
                @click="onRemove(l)"
              >
                <Trash2 :size="14" aria-hidden="true" />
                删除
              </button>
            </div>
          </li>
        </ul>
      </template>
      <template #empty-actions>
        <button type="button" class="wf-btn wf-btn--primary" @click="editing = 'new'">
          <Plus :size="16" aria-hidden="true" />
          新增分享
        </button>
      </template>
    </ResourceState>

    <ShareLinkDialog
      v-if="editing"
      :link="editingLink"
      :subscriptions="subscriptions"
      @close="editing = undefined"
      @saved="onSaved"
    />
    <QrDialog v-if="showing" :link="showing" @close="showing = undefined" />
  </SettingsSection>
</template>

<style scoped>
.share__format {
  display: inline-flex;
  align-items: center;
  gap: var(--wf-space-2);
  font-size: var(--wf-text-sm);
}

.share__format-select {
  width: auto;
}

.share__list {
  list-style: none;
  margin: 0;
  padding: 0 var(--wf-space-4);
}

.share__item {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  align-items: start;
  gap: var(--wf-space-3) var(--wf-space-4);
  padding: var(--wf-space-3) 0;
}

.share__item + .share__item {
  border-top: var(--wf-border-width) solid var(--wf-border);
}

.share__main {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
  min-width: 0;
}

.share__title {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-1) var(--wf-space-2);
}

.share__name {
  font-weight: var(--wf-weight-bold);
  overflow-wrap: anywhere;
}

.share__meta {
  font-size: var(--wf-text-sm);
  overflow-wrap: anywhere;
}

.share__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: flex-end;
  gap: var(--wf-space-2);
}

.share__switch {
  display: inline-flex;
  align-items: center;
  gap: var(--wf-space-2);
  margin-right: var(--wf-space-2);
  font-size: var(--wf-text-sm);
  cursor: pointer;
}

@media (max-width: 1023px) {
  .share__item {
    grid-template-columns: minmax(0, 1fr);
  }

  .share__actions {
    justify-content: flex-start;
  }
}
</style>
