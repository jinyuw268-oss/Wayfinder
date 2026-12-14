<!--
  共享网络(/settings/shared-network):在路由器上开给其他设备连入的代理服务。
  列表显示类型、监听地址与端口、用户数、出口与给其他设备的连接地址;可新增、编辑、启用 / 停用、删除。
-->
<script setup lang="ts">
import { computed, ref } from 'vue'
import { Plus } from '@lucide/vue'
import { api, type SharedServer } from '@/api'
import { useResource } from '@/composables/useResource'
import {
  ConfirmDialog,
  ResourceState,
  SettingsSection,
  useAction,
  useApplyToasts,
  useConfirm,
  useEvents,
} from '@/views/shared'
import ServerDialog from './components/ServerDialog.vue'
import ServerItem from './components/ServerItem.vue'

useApplyToasts()

const servers = useResource((s) => api.sharedServersList(s))
useEvents('settings.changed', () => void servers.reload(), { onReconnect: () => void servers.reload() })

const confirm = useConfirm()
const editing = ref<SharedServer | 'new'>()
const editingServer = computed(() => (editing.value === 'new' ? undefined : editing.value))

/** 以接口返回值替换列表里的一条(或追加新的一条)。 */
function upsert(v: SharedServer) {
  const list = servers.data.value ?? []
  servers.data.value = list.some((s) => s.id === v.id) ? list.map((s) => (s.id === v.id ? v : s)) : [...list, v]
}

const toggle = useAction((s: SharedServer, enabled: boolean) => api.sharedServersUpdate(s.id, { ...s, enabled }), {
  key: (s) => s.id,
  success: (v) => `已${v.enabled ? '启用' : '停用'}「${v.name}」`,
  failure: '保存失败',
})

async function onToggle(s: SharedServer, enabled: boolean) {
  const r = await toggle.run(s, enabled)
  if (r.ok) upsert(r.value)
}

const remove = useAction((s: SharedServer) => api.sharedServersDelete(s.id), {
  key: (s) => s.id,
  success: (_v, s) => `已删除「${s.name}」`,
  failure: '删除失败',
})

async function onRemove(s: SharedServer) {
  const ok = await confirm({
    title: '删除共享服务',
    message: `确定删除「${s.name}」？它会停止监听。正在连入的设备会断开。`,
    confirmText: '删除',
    danger: true,
  })
  if (!ok) return
  const r = await remove.run(s)
  if (r.ok) servers.data.value = (servers.data.value ?? []).filter((x) => x.id !== s.id)
}

function onSaved(v: SharedServer) {
  editing.value = undefined
  upsert(v)
}
</script>

<template>
  <div class="wf-stack">
    <SettingsSection
      title="共享网络"
      description="给其他设备连入的服务。"
      help="设备指向路由器的地址和端口。流量按分流或指定出口走。"
    >
      <template #actions>
        <button type="button" class="wf-btn wf-btn--primary" @click="editing = 'new'">
          <Plus :size="16" aria-hidden="true" />
          新增服务
        </button>
      </template>

      <ResourceState
        :resource="servers"
        empty
        empty-title="还没有共享服务"
        empty-description="让其他设备经路由器上网。"
        loading-label="正在读取共享服务…"
      >
        <template #default="{ data }">
          <ul class="wf-card srv-list" role="list">
            <li v-for="s in data" :key="s.id" class="srv-list__item">
              <ServerItem
                :server="s"
                :toggling="toggle.isBusy(s.id)"
                :removing="remove.isBusy(s.id)"
                @toggle="onToggle(s, $event)"
                @edit="editing = s"
                @remove="onRemove(s)"
              />
            </li>
          </ul>
        </template>
        <template #empty-actions>
          <button type="button" class="wf-btn wf-btn--primary" @click="editing = 'new'">
            <Plus :size="16" aria-hidden="true" />
            新增服务
          </button>
        </template>
      </ResourceState>
    </SettingsSection>

    <ServerDialog v-if="editing" :server="editingServer" @close="editing = undefined" @saved="onSaved" />
    <ConfirmDialog />
  </div>
</template>

<style scoped>
.srv-list {
  list-style: none;
  margin: 0;
  padding: 0 var(--wf-space-4);
}

.srv-list__item + .srv-list__item {
  border-top: var(--wf-border-width) solid var(--wf-border);
}
</style>
