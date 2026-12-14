// 界面显示时间用的时区:面板实际生效的时区(面板元信息的 timeZone:面板设置里选了时区就是它,选「跟随系统」时是
// 路由器的系统时区),与订阅、规则集每天定时更新用的时区一致。面板没给出时区名、浏览器不认识或还没读到时,按这台设备
// 的时区显示。登录后读一次;面板设置页读到或保存面板设置后再读(与外观的做法相同)。
import { readonly, ref, watch } from 'vue'
import { api } from '@/api'
import { useSession } from '@/composables/useSession'

const zone = ref<string>()

/** 显示时区的 IANA 名;undefined 表示按这台设备的时区。 */
export const displayTimeZone = readonly(zone)

/** 浏览器认识这个 IANA 时区名。 */
export function knownTimeZone(tz: string): boolean {
  try {
    new Intl.DateTimeFormat('en-US', { timeZone: tz })
    return true
  } catch {
    return false
  }
}

/** 设定显示时区:空串、缺省或浏览器不认识的时区名都按这台设备的时区。 */
export function setDisplayTimeZone(tz: string | undefined): void {
  zone.value = tz && knownTimeZone(tz) ? tz : undefined
}

/** 重新读面板元信息里的生效时区;读不到时保持原来的显示时区(「关于」一节会显示读取失败的原因)。 */
export async function refreshDisplayTimeZone(): Promise<void> {
  try {
    setDisplayTimeZone((await api.meta()).timeZone)
  } catch {
    // 保持原样。
  }
}

const session = useSession()
watch(
  () => session.state.value?.authenticated,
  (authed) => {
    if (authed) void refreshDisplayTimeZone()
    else if (authed === false) zone.value = undefined
  },
  { immediate: true },
)
