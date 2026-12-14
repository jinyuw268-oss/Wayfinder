// 浏览器页签是否在前台。后台时停掉实时读取，回到前台再接上。
import { ref } from 'vue'

export const pageVisible = ref(typeof document === 'undefined' || document.visibilityState !== 'hidden')

if (typeof document !== 'undefined') {
  document.addEventListener('visibilitychange', () => {
    pageVisible.value = document.visibilityState !== 'hidden'
  })
}
