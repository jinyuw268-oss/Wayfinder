import { validateIp } from './validate'

/** 普通面板只提供局域网定位线索。手机独立认证旁路由，不信任二维码里的身份。 */
export function adminPhoneLocator(host: string): string | undefined {
  if (host !== host.trim() || host.includes(':') || validateIp(host)) return
  const [first, second] = host.split('.').map(Number)
  const privateIp =
    first === 10 ||
    (first === 172 && second !== undefined && second >= 16 && second <= 31) ||
    (first === 192 && second === 168)
  if (privateIp) return `WAYFINDER-SETUP/1:${host}:24877`
}
