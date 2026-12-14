// 规则页:路径附加说明(TraceNote,语义码 + 参数)换算成文字与色调。文案表按 TraceNoteCode 穷举:
// 后端新增说明码而这里没配文案时 typecheck 会失败。参数键用 TraceNoteParam,按含义写进说明。
import type { TraceNote, TraceNoteCode, TraceNoteParam } from '@/api'
import { refKind, type Tone } from '@/styles/semantic'

/** 旁路由形态下虚拟终端的网关 / DNS 已改指本机(模拟终端信息里另有醒目提示时不重复列出)。 */
export const NOTE_GATEWAY_REPOINTED: TraceNoteCode = 'gateway_repointed'

type Params = Readonly<Partial<Record<TraceNoteParam, string>>>

interface KnownNote {
  tone: Tone
  /** 页面上的短句。 */
  text: (p: Params) => string
  /** 问号里的细节,不计入页面句子。 */
  help?: (p: Params) => string | undefined
}

/** 内核内置出站的标签显示为中文,其余(节点、节点组、链式代理的名称)原样。 */
const builtinOutbounds: Record<string, string> = {
  direct: refKind.direct,
  block: refKind.reject,
  reject: refKind.reject,
}
const outbound = (tag: string) => `「${builtinOutbounds[tag] ?? tag}」`

const knownNotes: Record<TraceNoteCode, KnownNote> = {
  gateway_repointed: {
    tone: 'warn',
    text: () => '旁路由下，网关与 DNS 已指到本机。',
    help: (p) => {
      const dhcp = [p.dhcpGateway && `网关 ${p.dhcpGateway}`, p.dhcpDns && `DNS ${p.dhcpDns}`]
        .filter(Boolean)
        .join('、')
      const from = dhcp ? `DHCP 下发的是${dhcp}。` : ''
      const to = p.repointedTo ? `已指到 ${p.repointedTo}。` : ''
      return `${from}${to}结果代表按旁路由配置的终端。不代表某台真实终端。`
    },
  },
  log_stream_timeout: {
    tone: 'info',
    text: () => '没等到 DNS 日志。DNS 结论取自应答本身。',
    help: (p) => (p.error ? `读取内核日志时出错：${p.error}` : undefined),
  },
  kernel_mode_no_entry: { tone: 'info', text: () => '内核诊断看不到入口放行。' },
  kernel_stopped: { tone: 'warn', text: () => '内核没运行。只能按设置推算。' },
  virtual_client_unsupported: {
    tone: 'warn',
    text: () => '这台设备不能模拟终端。',
    help: () => '缺少 veth、ip-full 一类组件。',
  },
  dns_queried: { tone: 'info', text: () => '为判定入口做了直连查询。' },
  connection_not_observed: {
    tone: 'warn',
    text: () => '连接表里没有这次访问。',
    help: (p) => {
      const parts = [p.rule && `命中规则「${p.rule}」`, p.exit && `出口${outbound(p.exit)}`].filter(Boolean)
      const predicted = parts.length ? `推算${parts.join('、')}。` : ''
      return `${predicted}可能被拒绝了，或内核没有登记这条连接。`
    },
  },
  prediction_mismatch: {
    tone: 'warn',
    text: (p) => (p.actual ? `实际经${outbound(p.actual)}。` : '实际出口和推算不一致。'),
    help: (p) => {
      const predicted = p.predicted ? `推算的是${outbound(p.predicted)}。` : ''
      return `${predicted}可能是设置还没下发到内核。`
    },
  },
  entry_needs_address: {
    tone: 'info',
    text: () => '入口这一步留空。',
    help: () => '拿不到目标地址，透明代理入口要按地址判定。规则与出口按进内核给出。',
  },
  fakeip_address: {
    tone: 'info',
    text: () => '这是 FakeIP 地址。只给出入口判定。',
    help: () => '内核会换回当初查询的域名再分流。推算不知道对应哪个域名。',
  },
  dns_hijacked: {
    tone: 'info',
    text: () => '查询由内核回答。没有出口。',
    help: () => '命中劫持 DNS 的规则，发往 53 端口，不经出站。',
  },
}

export interface NoteView {
  key: string
  tone: Tone
  code: string
  /** 页面上的短句;码表里没有的码为空。 */
  text?: string
  /** 问号里的细节。 */
  help?: string
  /** 只有码表里没有的码才列出原始参数。 */
  params: [string, string][]
}

/**
 * 把附加说明换算成显示用的条目;hide 里的码不列出。码表按 TraceNoteCode 穷举,
 * 运行时仍防着码表外的码(不让整页因为一条说明出错):原样显示码与参数。
 */
export function describeNotes(
  notes: readonly TraceNote[] | undefined,
  hide: readonly TraceNoteCode[] = [],
): NoteView[] {
  return (notes ?? [])
    .filter((n) => !hide.includes(n.code))
    .map((n, i) => {
      const known: KnownNote | undefined = knownNotes[n.code]
      const params = n.params ?? {}
      return {
        key: `${i}:${n.code}`,
        tone: known?.tone ?? 'info',
        code: n.code,
        text: known?.text(params),
        help: known?.help?.(params),
        params: known ? [] : Object.entries(params),
      }
    })
}

/** 旁路由形态下 DHCP 原本下发的网关与 DNS(取自 gateway_repointed 的参数);没有这条说明时为空。 */
export function dhcpBeforeRepoint(
  notes: readonly TraceNote[] | undefined,
): { gateway?: string; dns?: string } | undefined {
  const p: Params | undefined = notes?.find((n) => n.code === NOTE_GATEWAY_REPOINTED)?.params
  return p ? { gateway: p.dhcpGateway || undefined, dns: p.dhcpDns || undefined } : undefined
}
