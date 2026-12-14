// 链式代理的测速结果:chainsList 不带测速结果,这里记下本次打开面板以来每条链最近一次 chainTest 的返回值,切换页面后仍保留。
import { reactive } from 'vue'
import type { NodeProbe } from '@/api'

export const chainProbes = reactive(new Map<string, NodeProbe>())
