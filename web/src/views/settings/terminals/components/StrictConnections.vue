<script setup lang="ts">
import { api } from '@/api'
import { useResource } from '@/composables/useResource'
import { formatHostPort, ResourceState } from '@/views/shared'

const props = defineProps<{ deviceId: string }>()
const connections = useResource((signal) => api.strictDevicesConnections(props.deviceId, signal))
</script>

<template>
  <ResourceState :resource="connections" loading-label="正在读取连接…" empty empty-title="没有读到活跃连接。">
    <template #default="{ data }">
      <ul>
        <li v-for="(c, i) in data" :key="i">
          {{ c.network.toUpperCase() }} {{ formatHostPort(c.host || c.ip, c.port) }} · 上传 {{ c.upload }} B / 下载
          {{ c.download }} B
        </li>
      </ul>
    </template>
  </ResourceState>
</template>
