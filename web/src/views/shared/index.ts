// 公共视图层(views/shared/):多页共用的骨架、组件与辅助函数。页面从这里按名字引入,不各写一套。
//   import { ResourceState, useAction, describeError, useConfirm, MemberRefPicker } from '@/views/shared'
//
// ========== 页面骨架与交互约定(各页面照此实现,保持观感一致) ==========
//
// 【主导航页(概览 / 代理 / 连接 / 日志 / 规则)】
//   顶部用 components/PageHeader(title 取路由 meta.title,右侧默认插槽放页面级操作);整页用 .wf-stack 竖向堆叠分节。
//   一页只有一个 h1(PageHeader 里的)。页面内的分区用 .wf-card,卡片内小标题用 .wf-card__header + .wf-card__title。
//
// 【设置子页(设置下的各页签)】
//   子页已经在 SettingsLayout 里,它提供「设置」h1 与页签;子页不再放 h1,也不放 PageHeader。
//   子页根元素用 .wf-stack;每个分区用 <SettingsSection title=… description=…>(内部是 h2,子节用 level="h3")。
//   需要卡片承载时,SettingsSection 里再放 .wf-card。
//
// 【卡片与分节】
//   卡片一律 .wf-card;卡片之间、分节之间的间距交给外层 .wf-stack(--wf-space-4),不在组件里写死 margin。
//   并排卡片用 .wf-grid(自动按 280px 最小宽度换行)。
//
// 【表单】
//   每个控件套 .wf-field(label + 控件 + .wf-field__hint / .wf-field__error);控件用 .wf-input / .wf-select / .wf-textarea。
//   开关用 <input type="checkbox" class="wf-switch" role="switch">,带说明的开关用 <SwitchRow>。
//   校验在保存前做(validate.ts 的函数),错误写在字段下方并加 aria-invalid;必填、端口、CIDR、正则、端口段都有现成校验。
//   编辑用 useDraft 做副本:dirty 表示有未保存修改,outdated 表示源数据在编辑期间变过;底部用 <SaveBar> 提示并保存 / 放弃。
//   密钥 / 密码类字段后端返回空或占位值,原样提交即保留原值,界面要在 hint 里说明这一点。
//   整数用 <IntField>,访问密码用 <PasswordField>,接口密钥一类用 <SecretField>,少量互斥选项排成一行用 <SegmentedRadio>,
//   每个选项带标题与一句说明(可带角标)的互斥选项排成卡片用 <ChoiceCards>。
//   接入指南(/guide)里写了坑点的设置项,旁边用 <GuideHint topic=…> 写一两句,链到指南的对应条目。
//
// 【编辑对话框】
//   对话框组件由父组件用 v-if 挂载,收到 close 后卸载;关闭一律经 useCloseGuard:
//   有未保存的修改时,按 Esc、点遮罩、点右上角关闭或「取消」都先确认放弃;保存进行中不关闭;保存成功后直接 emit('close')。
//
// 【操作区】
//   页面级操作放 PageHeader 默认插槽或 SettingsSection 的 #actions;行内操作放各行右侧。
//   写操作一律用 useAction / runAction:自动管忙碌态(按钮 :disabled 防重复提交)、成功与失败 toast。
//
// 【读取中 / 空 / 失败 / 数据过期】
//   读取用 composables/useResource;展示统一套 <ResourceState :resource=…>:
//     首次读取 → LoadingState;无数据且失败 → ErrorState(错误码、后端原因、倒计时、立即重试);
//     有旧数据但刷新失败 → 照常渲染内容,上方紧凑错误说明「显示的是上次读到的数据」;
//     数组且 empty 时为空 → EmptyState(标题 / 说明 / 操作插槽)。
//   实时数据用 composables/useStream;事件驱动的刷新用 events.ts 的 useEvents。绝不显示任何示例 / 占位数据。
//
// 【写操作反馈的措辞】
//   成功:做了什么 +(如有)耗时,如「已保存」「已热替换出站 · 用时 85 毫秒」。
//   失败:describeError 给出后端 message,并补齐 409 需要先停用的服务、429 多少秒后重试、502 内核状态码。
//   返回 ApplyResult 的用 describeApply,返回 KernelOperation 的用 describeKernelOperation(讲清下发方式 / 成败 / 耗时 / 是否已回退直连)。
//
// 【确认危险操作】
//   删除、清空、恢复默认、关闭全部连接等不可撤销操作,先 await useConfirm() 的 confirm({ danger: true, confirmText })。
//   页面里放一个 <ConfirmDialog /> 承接显示。
//
// 【三档宽度】
//   桌面 ≥1024px、平板 640–1023px、手机 <640px(侧栏 / 底部导航由外壳处理)。
//   用 .wf-grid 做自适应多列;表格一律包进 .wf-table-wrap,窄屏横向滚动不撑破页面;避免写死像素宽度,用 token 间距。
//
// 视觉只用 tokens.css 的 --wf-* 与 base.css 的 wf-* 类;语义文字与颜色取 styles/semantic.ts。图标只用 @lucide/vue。

// 读取状态外壳。
export { default as ResourceState } from './ResourceState.vue'
// 读取失败的错误块(ResourceState 的错误就是它;读取失败时其他内容仍要照常显示、不能套 ResourceState 的地方直接用)。
export { default as ReadErrorBlock } from './ReadErrorBlock.vue'

// 写操作封装与结果文案。
export {
  useAction,
  runAction,
  describeError,
  describeErrorDetail,
  describeApply,
  describeKernelOperation,
  describeService,
  conflictServices,
  retryAfterSec,
  applyModeLabel,
  kernelActionLabel,
  type Action,
  type ActionResult,
  type ActionOptions,
  type Outcome,
} from './action'

// 确认危险操作。
export { default as ConfirmDialog } from './ConfirmDialog.vue'
export { useConfirm, type ConfirmOptions } from './useConfirm'

// 事件流(整应用共用一条连接)。
export { useEvents, useApplyToasts, type EventsStatus, type EventsOptions } from './events'

// 引用(节点 / 组 / 链 / 直连 / 拒绝);订阅名目录(按 id 取订阅名)。
export {
  useRefCatalog,
  refKey,
  sameRef,
  useSubscriptionCatalog,
  MemberRefPicker,
  MemberRefLabel,
  type RefCatalog,
  type ResolvedRef,
  type RefOption,
  type RefOptionGroup,
  type RefOptionsFilter,
  type RefListError,
  type ListKind,
  type SubscriptionCatalog,
  type ResolvedSubscription,
} from './refs'

// 编辑对话框的关闭确认(有未保存的修改时确认放弃,保存进行中不关闭)。
export { useCloseGuard, type CloseGuard, type CloseGuardOptions } from './closeGuard'

// 测速结果标签。
export { default as ProbeTag } from './ProbeTag.vue'

// 多行文本 ↔ string[]。
export { default as LinesInput } from './LinesInput.vue'

// 自动更新编辑与文案。
export { default as AutoUpdateField } from './AutoUpdateField.vue'
export { describeAutoUpdate, describeInterval, validateAutoUpdate, validateDailyAt } from './autoUpdate'

// 可排序列表。
export { default as ReorderList } from './ReorderList.vue'

// 复制按钮。
export { default as CopyButton } from './CopyButton.vue'

// 只提供局域网定位码，手机独立验证管理权限。
export { default as AdminPhoneBinding } from './AdminPhoneBinding.vue'

// 设置子页分节、带说明的开关行、表单保存栏。
export { default as SettingsSection } from './SettingsSection.vue'
export { default as NameField } from './NameField.vue'
export { default as OutboundIdentityFields } from './OutboundIdentityFields.vue'
export { default as DeleteErrorNotice } from './DeleteErrorNotice.vue'
export { default as SwitchRow } from './SwitchRow.vue'
export { default as SaveBar } from './SaveBar.vue'

// 表单字段:整数、访问密码、接口密钥、分段单选、带说明的卡片单选。
export { default as IntField } from './IntField.vue'
export { default as PasswordField } from './PasswordField.vue'
export { default as SecretField } from './SecretField.vue'
export { default as SegmentedRadio } from './SegmentedRadio.vue'
export { default as ChoiceCards } from './ChoiceCards.vue'

// 表单草稿(副本、脏标记、以返回值为准提交)。
export { useDraft, type Draft } from './draft'

// 地址 / 时间 / 延迟 / 耗时格式(字节、速率、时长见 styles/semantic.ts);时间按显示时区(面板实际生效的时区)。
export {
  formatHostPort,
  formatDate,
  formatTime,
  formatDateTime,
  formatRelative,
  formatDelay,
  formatElapsed,
  toInputDateTime,
  fromInputDateTime,
  useNow,
} from './format'
export { displayTimeZone, setDisplayTimeZone, refreshDisplayTimeZone } from './timeZone'

// 表单字段校验。
export {
  validatePort,
  validatePortRange,
  validatePortList,
  validateIp,
  validateCidr,
  validateIpOrCidr,
  validateMac,
  validateDomain,
  validateRegex,
  toBrowserRegex,
  splitHostPort,
  validateHttpUrl,
  validateCidrOf,
  validateLoopbackListen,
  validateStatusList,
  validateHostname,
  isLoopbackHost,
  validatePasswordRule,
  PASSWORD_MIN_CHARS,
  PASSWORD_MAX_CHARS,
  type Validator,
} from './validate'

// 几项设置之间的约束(白名单入口要 FakeIP 与 DNS 劫持、TUN 地址不能与 FakeIP 段重叠),给相关设置页做事先提示。
export {
  whitelistWithoutFakeIp,
  whitelistWithoutHijack,
  prefixesOverlap,
  tunFakeIpOverlaps,
  type TunFakeIpOverlap,
} from './crossChecks'
// 保存失败时后端指出的出错字段(FieldDetail),按 JSON 路径标到对应字段下方。
export {
  useFieldErrors,
  fieldErrorOf,
  stripFieldPrefix,
  pathWithin,
  type FieldError,
  type FieldErrors,
} from './fieldErrors'
// 把接口返回的数据存成本地 JSON 文件(文件名带显示时区的日期与时刻)。
export { stampedFileName, downloadJson } from './download'
// 接入指南里坑点条目的锚点与地址;设置项旁链到指南的简短提示。
export { guideTopics, guideHref, type GuideTopic } from './guide'
export { default as GuideHint } from './GuideHint.vue'
export { default as LineMark } from './LineMark.vue'
