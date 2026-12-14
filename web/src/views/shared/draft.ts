// 表单草稿:把读到的设置复制成可编辑的副本,算出「有未保存的修改」,后台刷新时不覆盖正在编辑的内容。
// 用法:const { form, dirty, outdated, reset, commit } = useDraft(() => dns.data.value)
//       模板里 v-model="form.hijack";保存成功后 commit(接口返回值),以返回值为准。
import { computed, ref, watch, type ComputedRef, type Ref } from 'vue'

export interface Draft<T> {
  /** 可编辑的副本;源数据还没读到时为 undefined。 */
  form: Ref<T | undefined>
  /** 副本与上次同步的数据不同。 */
  dirty: ComputedRef<boolean>
  /** 编辑期间源数据变了(编辑内容保留;保存会以编辑内容为准,reset 换成最新数据)。 */
  outdated: Ref<boolean>
  /** 放弃修改:回到最近一次读取或保存的值;编辑期间源数据更新过(outdated)则换成最新数据。 */
  reset: () => void
  /** 保存成功后调用:以接口返回值为新的基准与副本。 */
  commit: (saved: T) => void
}

const clone = <T>(v: T): T => JSON.parse(JSON.stringify(v)) as T

export function useDraft<T>(source: () => T | undefined): Draft<T> {
  const form = ref() as Ref<T | undefined>
  const baseline = ref<string>()
  const outdated = ref(false)
  const dirty = computed(() => form.value !== undefined && JSON.stringify(form.value) !== baseline.value)

  const sync = (v: T) => {
    baseline.value = JSON.stringify(v)
    form.value = clone(v)
    outdated.value = false
  }

  watch(
    source,
    (v) => {
      if (v === undefined) return
      if (form.value === undefined || !dirty.value) sync(v)
      else if (JSON.stringify(v) !== baseline.value) outdated.value = true
    },
    { immediate: true },
  )

  return {
    form,
    dirty,
    outdated,
    reset: () => {
      const v = source()
      // commit 之后源数据可能还是保存前的旧值,所以没有 outdated 时回到基准(最近一次读取或保存的值)。
      if (outdated.value && v !== undefined) sync(v)
      else if (baseline.value !== undefined) {
        form.value = JSON.parse(baseline.value) as T
        outdated.value = false
      } else if (v !== undefined) sync(v)
    },
    commit: sync,
  }
}
