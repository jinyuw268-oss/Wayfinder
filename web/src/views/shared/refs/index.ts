// 引用(MemberRef / ExitRef)相关的公共件:目录、按引用取名、选择器与标签;另有按 id 取订阅名的订阅名目录。
export {
  useRefCatalog,
  refKey,
  sameRef,
  type RefCatalog,
  type ResolvedRef,
  type RefOption,
  type RefOptionGroup,
  type RefOptionsFilter,
  type RefListError,
  type ListKind,
} from './catalog'
export { useSubscriptionCatalog, type SubscriptionCatalog, type ResolvedSubscription } from './subscriptions'
export { default as MemberRefPicker } from './MemberRefPicker.vue'
export { default as MemberRefLabel } from './MemberRefLabel.vue'
