<!--
  侧栏底部运行状态:外壳在不窄于 640px 时显示侧栏,这里也只在这个宽度挂载内容(ShellStatus),
  手机底部导航不读取任何数据。数据与概览页共用一份(views/shell/runtime.ts)。
  运行状态要读概览与流量,都要登录。外壳在首次路由跳转完成之前会先渲染一次(那时还不知道要去的是不是登录页),
  这时不挂载;已知没登录(会话过期、刚退出)时也不挂载。鉴权状态读不到时照常挂载,与路由守卫「不臆测」一致。
-->
<script setup lang="ts">
import { computed, onScopeDispose, ref } from 'vue'
import { useRoute } from 'vue-router'
import { useSession } from '@/composables/useSession'
import ShellStatus from './components/ShellStatus.vue'

const query = window.matchMedia('(min-width: 640px)')
const desktop = ref(query.matches)
const onChange = (e: MediaQueryListEvent) => {
  desktop.value = e.matches
}
query.addEventListener('change', onChange)
onScopeDispose(() => query.removeEventListener('change', onChange))

const route = useRoute()
const { state } = useSession()
/** 可以读运行数据:首次路由跳转已完成(之前 matched 为空),且不是已知没登录。 */
const canRead = computed(() => route.matched.length > 0 && state.value?.authenticated !== false)
</script>

<template>
  <ShellStatus v-if="desktop && canRead" />
</template>
