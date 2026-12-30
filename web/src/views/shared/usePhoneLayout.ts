import { onScopeDispose, readonly, ref } from 'vue'

/** 与 base.css 的手机断点一致，供虚拟滚动预估行高。 */
export function usePhoneLayout() {
  const query = window.matchMedia?.('(max-width: 639px)')
  const narrow = ref(query?.matches ?? false)
  const update = (ev: MediaQueryListEvent) => {
    narrow.value = ev.matches
  }
  query?.addEventListener('change', update)
  onScopeDispose(() => query?.removeEventListener('change', update))
  return readonly(narrow)
}
