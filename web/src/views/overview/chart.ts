// 概览曲线图(uPlot)的配置:颜色与字体在运行时从 --wf-* 变量和元素的计算样式读取,字节类刻度按 2 的幂取整。
import type uPlot from 'uplot'
import { memSource } from '@/styles/semantic'
import { formatTime } from '@/views/shared'

export interface ChartLine {
  label: string
  /** 颜色 token 名,如 --wf-accent。 */
  color: string
  /** 为 false 时只画线,不填面积。 */
  fill?: boolean
}

/** 流量曲线,顺序与 runtime.ts 记录的 [上传, 下载] 一致。下载填强调色,上传用次级灰。 */
export const TRAFFIC_LINES: readonly ChartLine[] = [
  { label: '上传', color: '--wf-text-3', fill: false },
  { label: '下载', color: '--wf-accent' },
]

/** 纵轴按 MB/s 标数字。传入的是字节/秒。 */
export function formatMbps(bps: number): string {
  if (!Number.isFinite(bps)) return '—'
  const mb = bps / (1024 * 1024)
  const text = mb >= 10 ? mb.toFixed(0) : mb >= 1 ? mb.toFixed(1) : mb.toFixed(2)
  return `${text} MB/s`
}

/** 横轴三格:窗口起点、中点、现在。 */
export function axisCaptions(windowSec: number): readonly [string, string, string] {
  return [`${windowSec} 秒前`, `${windowSec / 2} 秒前`, '现在']
}

/** 内存曲线,顺序与概览页记录的 [RSS, inuse] 一致。 */
export const MEMORY_LINES: readonly ChartLine[] = [
  { label: memSource.rss, color: '--wf-accent' },
  { label: memSource.inuse, color: '--wf-ok' },
]

export interface ChartSpec {
  lines: readonly ChartLine[]
  /** 横轴显示最近多少秒。 */
  windowSec: number
  /** 右边缘的时刻(秒)。 */
  endSec: () => number
  /** 纵轴刻度的文字。 */
  format: (v: number) => string
  /** 纵轴上限至少到多少,数值很小时不把噪声放大成满屏。 */
  floor: number
  height: number
  /** 横轴用「120 秒前 / 60 秒前 / 现在」,不用时刻。 */
  xMarks?: boolean
}

/** 字节类数值的刻度间隔:1 B 到 1 TB 之间 2 的幂,刻度落在 256 KB、512 KB、1 MB 这样的整数上。 */
const BYTE_INCRS = Array.from({ length: 41 }, (_, i) => 2 ** i)
/** 曲线下方填充的不透明度。 */
const FILL_ALPHA = 0.12

let measureCtx: CanvasRenderingContext2D | null | undefined

function textWidth(font: string, texts: readonly string[]): number {
  measureCtx ??= document.createElement('canvas').getContext('2d')
  const ctx = measureCtx
  if (!ctx) return 0
  ctx.font = font
  return texts.reduce((w, s) => Math.max(w, ctx.measureText(s).width), 0)
}

/** token 的颜色加透明度;写法认不出时不填充。 */
function translucent(color: string): string | undefined {
  const hex = /^#([0-9a-f]{6})$/i.exec(color)?.[1]
  if (hex) {
    const n = Number.parseInt(hex, 16)
    return `rgba(${(n >> 16) & 255}, ${(n >> 8) & 255}, ${n & 255}, ${FILL_ALPHA})`
  }
  const rgb = /^rgba?\(\s*(\d+)[\s,]+(\d+)[\s,]+(\d+)/i.exec(color)
  return rgb ? `rgba(${rgb[1]}, ${rgb[2]}, ${rgb[3]}, ${FILL_ALPHA})` : undefined
}

/** 按 host 当前的计算样式生成 uPlot 配置;配色或字体变了要重新生成。 */
export function chartOptions(host: HTMLElement, width: number, spec: ChartSpec): uPlot.Options {
  const css = getComputedStyle(host)
  const token = (name: string) => css.getPropertyValue(name).trim()
  const px = (name: string) => Number.parseFloat(token(name)) || 0
  const font = `${token('--wf-text-xs')} ${css.fontFamily}`
  const gap = px('--wf-space-2')
  const pad = px('--wf-space-1')
  const muted = token('--wf-text-3')
  // 横轴的时刻文字以刻度为中心,右边留出半个文字宽,最右边的时刻不被裁掉。
  const timeHalf = Math.ceil(textWidth(font, ['00:00:00']) / 2)
  const captionHalf = spec.xMarks ? Math.ceil(textWidth(font, ['120 秒前']) / 2) + 16 : 0
  const labelH = Math.ceil(px('--wf-text-xs')) || 12
  // 横轴起点的文字居中后会伸进纵轴。纵轴 0 刻度也向下探出半行。把横轴整行再往下放一行,两者分开。
  const xGap = spec.xMarks ? labelH : pad
  return {
    width,
    height: spec.height,
    padding: [gap, Math.max(gap, timeHalf + pad), spec.xMarks ? labelH : 0, captionHalf],
    legend: { show: false },
    cursor: { show: false },
    select: { show: false, left: 0, top: 0, width: 0, height: 0 },
    scales: {
      x: {
        time: true,
        range: () => {
          const end = spec.endSec()
          return [end - spec.windowSec, end]
        },
      },
      y: { range: (_u, _min, max) => [0, Math.max(Number.isFinite(max) ? max * 1.15 : 0, spec.floor)] },
    },
    axes: [
      {
        font,
        stroke: muted,
        size: Math.ceil(labelH * 1.5) + xGap,
        gap: xGap,
        space: 90,
        grid: { show: false },
        ticks: { show: false },
        // 三格文案钉在窗口起点、中点和现在,不跟着自动刻度,免得最左边那格对不上。
        splits: spec.xMarks
          ? () => {
              const end = spec.endSec()
              return [end - spec.windowSec, end - spec.windowSec / 2, end]
            }
          : undefined,
        // 离左边缘不到半个文字宽的时刻不标,免得和纵轴最下面的刻度文字叠在一起。
        filter: (u, splits) => (spec.xMarks ? splits : splits.map((s) => (u.valToPos(s, 'x') < timeHalf ? null : s))),
        // 这里收到的是 filter 之后的刻度:换成 null 的不标文字,免得按时间 0 换算出一个多余的时刻。
        values: (_u, splits: (number | null)[]) => {
          if (!spec.xMarks) return splits.map((s) => (s === null ? null : formatTime(s * 1000)))
          const [start, mid, now] = axisCaptions(spec.windowSec)
          const end = spec.endSec()
          const spots = [
            { at: end - spec.windowSec, text: start },
            { at: end - spec.windowSec / 2, text: mid },
            { at: end, text: now },
          ]
          const used = new Set<number>()
          return splits.map((s) => {
            if (s === null) return null
            let best = -1
            let dist = Number.POSITIVE_INFINITY
            spots.forEach((spot, i) => {
              if (used.has(i)) return
              const d = Math.abs(s - spot.at)
              if (d < dist) {
                dist = d
                best = i
              }
            })
            if (best < 0 || dist > spec.windowSec / 6) return null
            used.add(best)
            return spots[best]?.text ?? null
          })
        },
      },
      {
        font,
        stroke: muted,
        gap,
        incrs: BYTE_INCRS,
        grid: { stroke: token('--wf-border'), width: 1 },
        ticks: { show: false },
        values: (_u, splits) => splits.map((s) => spec.format(s)),
        size: (_u, values) => Math.ceil(textWidth(font, values ?? [])) + gap + pad,
      },
    ],
    series: [
      {},
      // 点的显示用 uPlot 缺省规则:点稀疏(刚开始收数据、断开前后)时画出圆点,点密时只画线。
      ...spec.lines.map((line) => {
        const color = token(line.color)
        return {
          label: line.label,
          stroke: color,
          width: 1.5,
          fill: line.fill === false ? undefined : translucent(color),
          points: { fill: color },
        }
      }),
    ],
  }
}
