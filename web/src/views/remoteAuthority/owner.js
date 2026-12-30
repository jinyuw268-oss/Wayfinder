'use strict'
/* global ownerQr */
const field = (id) => document.getElementById(id)
const out = field('output')
const progress = field('progress')
// Reuse one summary row per local check. Keep only short, fixed status
// labels here. Detailed replies and one-time values have their own lifetime.
function setupCheck(title, initial) {
  const label = document.createElement('dt')
  const value = document.createElement('dd')
  label.textContent = title
  field('setup-checks').append(label, value)
  let timeout
  function reset() {
    clearTimeout(timeout)
    value.textContent = initial
  }
  reset()
  return {
    reset,
    show(text) {
      reset()
      value.textContent = text
      timeout = setTimeout(reset, 90000)
    },
  }
}
const setup = {
  login: setupCheck('本机身份', '请登录'),
  diagnostics: setupCheck('面板与内核', '请运行分层自检'),
  preflight: setupCheck('连接器与公钥', '请检查版本与联网'),
  arm: setupCheck('本次服务', '请核对保护和启用状态'),
}
function resetChecks() {
  for (const check of Object.values(setup)) check.reset()
}
function updateChecks(action, result) {
  if (action === 'login') {
    resetChecks()
    setup.login.show('本机登录已确认')
  } else if (action === 'diagnostics') {
    const problems =
      !result.clockSane ||
      result.unavailable?.length ||
      result.panel !== 'responding' ||
      result.kernel !== 'running' ||
      !recentCheck(result, result.panelAt) ||
      !recentCheck(result, result.kernelAt)
    setup.diagnostics.show(problems ? '请查看分层自检详情' : '本机面板与内核运行正常')
    const state = result.frozen ? '已冻结' : result.armed ? '本次服务已启用' : '本次服务未启用'
    setup.arm.show(result.unavailable?.length ? '远程服务保持关闭' : state)
  } else if (action === 'preflight') {
    setup.preflight.show(
      result.connectorVersion && result.publicKeys === 'reachable'
        ? '请核对版本和公钥检查结果'
        : '检查未完成，请查看详情',
    )
  } else if (action === 'thaw' || action === 'arm') {
    setup.arm.show('请再次运行分层自检')
  }
}
function recentCheck(result, at) {
  const delta = Date.parse(result.checkedAt) - Date.parse(at)
  return result.clockSane === true && Number.isFinite(delta) && delta >= 0 && delta <= 120000
}

const timers = new Set()
let qrTimer
let qrLine
let reportTimer
let reportText = ''
let downloadURL = ''
let epoch = 0
let reveals = 0
let clicks = 0
function hidePair() {
  clearTimeout(qrTimer)
  qrLine = undefined
  field('pair').hidden = true
  field('qr').width = field('qr').height = 0
}
function releaseReportURL() {
  if (downloadURL) URL.revokeObjectURL(downloadURL)
  downloadURL = ''
}
function hideReport() {
  clearTimeout(reportTimer)
  reportText = ''
  field('save-report').hidden = true
  releaseReportURL()
}
field('save-report').onclick = () => {
  if (document.hidden || !reportText) return
  releaseReportURL()
  const link = document.createElement('a')
  downloadURL = URL.createObjectURL(new Blob([reportText], { type: 'text/plain;charset=utf-8' }))
  link.href = downloadURL
  link.download = 'wayfinder-support.txt'
  document.body.append(link)
  try {
    link.click()
  } finally {
    link.remove()
    const url = downloadURL
    setTimeout(() => {
      if (downloadURL === url) releaseReportURL()
    }, 0)
  }
}
function show(text, duration) {
  for (const timer of timers) clearTimeout(timer)
  timers.clear()
  hidePair()
  hideReport()
  out.replaceChildren()
  return append(text, duration)
}
function append(text, duration = 90000) {
  // An overlapping answer gets its own display window. It must never
  // prolong the lifetime of a code in an earlier answer.
  if (!timers.size) out.replaceChildren()
  const line = document.createElement('span')
  line.textContent = text
  out.append(line)
  const timer = setTimeout(() => {
    if (!timers.delete(timer)) return
    if (qrLine === line) hidePair()
    line.remove()
    if (!timers.size) out.textContent = '显示时间已结束'
  }, duration)
  timers.add(timer)
  return line
}
// The local HTTPS response dates are precise to a second. Use the end of
// that second and charge the whole round trip against the display window.
function pairingWindow(response, started) {
  const server = Date.parse(response.headers?.get('Date'))
  return (until, newlyIssued = false) => {
    const expiry = typeof until === 'string' ? Date.parse(until) : NaN
    if (!Number.isFinite(expiry)) return 0
    const elapsed = performance.now() - started
    if (Number.isFinite(server)) {
      const remaining = expiry - server - 999
      return remaining > 120000 ? 0 : Math.min(90000, remaining - elapsed)
    }
    // Only a fresh invitation has a fixed lifetime. A pending claim may
    // already be near its own cutoff when the list is requested.
    if (newlyIssued) return Math.min(90000, 120000 - elapsed)
    const remaining = expiry - Date.now()
    return remaining > 120000 ? 0 : Math.min(90000, remaining, 120000 - elapsed)
  }
}
function showInvite(result, report, windowFor) {
  const { Secret, Ref, Expires, binding } = result
  if (!/^[A-Za-z0-9_-]{43}$/.test(Secret) || !/^[a-f0-9]{64}$/.test(Ref)) {
    report('邀请不可用，请重新生成。')
    return
  }
  const duration = windowFor(Expires, true)
  if (!(duration > 0)) {
    report('邀请已到期或有效期未核实。请核对时间和待确认的手机，再决定是否重新生成。')
    return
  }
  const manual =
    '手动邀请码 ' +
    Secret +
    '\n到期时间 ' +
    Expires +
    '\n邀请引用 ' +
    Ref +
    '\n取消未认领的邀请需要此引用，清屏或到时隐藏后不再显示，请先记下。'
  if (!binding) {
    report('本机未配置管理域名，仅支持手动输入。\n' + manual, duration)
    return
  }
  const { origin, issuer, router, pin } = binding
  if (
    !/^https:\/\/(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,61}[a-z0-9]$/.test(origin) ||
    origin.length > 180 ||
    origin.endsWith('.cloudflareaccess.com') ||
    origin === 'https://cloudflareaccess.com' ||
    !/^https:\/\/[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.cloudflareaccess\.com$/.test(issuer) ||
    !/^[A-Za-z0-9_-]{1,64}$/.test(router) ||
    !/^[a-f0-9]{64}$/.test(pin)
  ) {
    report('无法核实本机配对设置，未生成二维码。请检查管理域名和指纹。\n' + manual, duration)
    return
  }
  // The router enforces the expiry. The browser clock only decides whether a
  // scannable code is offered, so a skewed clock never hides the manual code.
  const ttl = Date.parse(Expires) - Date.now()
  if (!(ttl > 0 && ttl <= 125000)) {
    report('浏览器时间与邀请到期时间不符，未生成二维码。请核对时间，或手动输入。\n' + manual, duration)
    return
  }
  const payload =
    'WAYFINDER-PAIR/1:' + JSON.stringify({ origin, issuer, router, pin, invitation: Secret, expiresAt: Expires })
  hidePair()
  qrLine = report(
    ['管理域名 ' + origin, 'Access 颁发方 ' + issuer, '路由器 ' + router, '指纹 ' + pin, manual].join('\n'),
    duration,
  )
  const matrix = ownerQr.encode(payload, { ecc: 'M', border: 4, maxVersion: 25 })
  const canvas = field('qr')
  canvas.width = canvas.height = matrix.size * 5
  const ctx = canvas.getContext('2d')
  if (!ctx) return
  ctx.fillStyle = '#fff'
  ctx.fillRect(0, 0, canvas.width, canvas.height)
  ctx.fillStyle = '#000'
  matrix.data.forEach((row, y) =>
    row.forEach((filled, x) => {
      if (filled) ctx.fillRect(x * 5, y * 5, 5, 5)
    }),
  )
  field('pair').hidden = false
  qrTimer = setTimeout(hidePair, Math.min(ttl, 90000))
}
function stamp(at, missing = '未核实') {
  return !at || at.startsWith('0001-') || !Number.isFinite(Date.parse(at)) ? missing : at
}
function label(labels, value) {
  return Object.hasOwn(labels, value) ? labels[value] : '未识别（' + (value || '空') + '）'
}
function showPending(devices, report, windowFor) {
  report(devices.length ? '已读取待确认的手机。到期的申请会逐条隐藏。' : '没有待确认的手机')
  let skipped = false
  for (const [index, device] of devices.entries()) {
    const duration = windowFor(device.ExpiresAt)
    if (duration > 0) append(deviceList([device], true, index + 1), duration)
    else skipped = true
  }
  if (skipped) append('有申请已到期或有效期未核实。请重新读取“待确认”。')
}
function deviceList(devices, pending, first = 1) {
  const roles = { viewer: '查看者', labMaintainer: '维护者', labAuthorizationAdmin: '授权管理员' }
  const states = { authorized: '已授权', revoked: '已撤销', frozen: '已冻结', disarmed: '本次服务未启用' }
  if (!devices.length) return '尚无绑定记录'
  return devices
    .map((d, i) =>
      [
        i + first + '. ' + d.Alias,
        '手机公钥指纹 ' + d.Fingerprint,
        '授权对象 ' + d.Scope.join('、'),
        ...(pending
          ? [
              '待配对引用 ' + d.Reference,
              d.RemoteApproval ? '由签发邀请的备用管理员核对，本机可取消' : '确认码 ' + d.Code,
              '到期时间 ' + stamp(d.ExpiresAt),
            ]
          : [
              '角色 ' + label(roles, d.Role) + '，' + label(states, d.State) + '，授权代次 ' + d.Generation,
              '登记时间 ' + stamp(d.RegisteredAt),
              '最近核对 ' + stamp(d.LatestVerifiedSession, '本次启动后未连接'),
            ]),
      ].join('\n'),
    )
    .join('\n\n')
}
function statusText(s) {
  const actions = {
    freeze: '冻结全部会话',
    thaw: '解除冻结',
    revoke: '撤销手机',
    reset: '重置信任',
    invite: '生成邀请',
    cancel: '取消邀请',
    pairBegin: '发起配对',
    pairProof: '提交配对证明',
    pairConfirm: '批准配对',
    'device-revoke': '手机挂失',
    'replace-self': '更换手机',
    'replace-lost-local': '本机批准换机',
    'device-invite': '备用管理员签发邀请',
    'device-confirm-invite': '备用管理员批准配对',
    'replace-self-local-grant': '调整换机许可',
    'local-auth-changed': '本机身份验证变更',
    'lab-maintenance-scope': '调整维护权限',
    'lab-authorization-scope': '调整管理员权限',
    'lab-maintenance-withdrawn': '撤销维护权限',
    'product-diagnostic-scope': '调整诊断权限',
    'maintenance-outcome': '维护结果',
    'recovery-rotate': '轮换恢复材料',
    'recovery-confirm': '确认恢复材料',
    'recovery-disable': '关闭独立恢复',
    'recovery-denied': '拒绝恢复',
    'emergency-redeem': '独立恢复',
    'recovery-successor-confirm': '确认后继恢复材料',
    'recovery-successor-reissue': '补发后继恢复材料',
  }
  const log = (s.Audit ?? [])
    .slice()
    .reverse()
    .map((e) =>
      [
        stamp(e.at),
        label(actions, e.action),
        '版本 ' + e.revision,
        e.deviceRef && '手机 ' + e.deviceRef,
        e.operationId && '操作 ' + e.operationId,
        e.result,
      ]
        .filter(Boolean)
        .join(' · '),
    )
  return [
    s.Frozen ? '已冻结' : s.Armed ? '本次服务已启用' : '本次服务未启用',
    '已授权 ' + s.Authorized + ' 台，已撤销 ' + s.Revoked + ' 台，版本 ' + s.Revision,
    '',
    '操作记录（最近的在前）',
    ...(log.length ? log : ['暂无记录']),
  ].join('\n')
}
function denialList(items) {
  const sources = { authority: '手机授权', strict: '指定出口', operations: '维护操作' }
  const actions = {
    session: '建立会话',
    request: '请求',
    'pair-begin': '发起配对',
    'pair-proof': '配对证明',
    'emergency-begin': '发起恢复',
    'emergency-proof': '恢复证明',
    preview: '预览',
    apply: '应用更改',
  }
  const reasons = {
    'unavailable-or-unverified': '不可用或未核实',
    'recovery-proof-denied': '恢复证明未通过',
    'invalid-device-proof': '手机证明无效',
    'invalid-or-used-invitation': '邀请无效或已使用',
    'invalid-or-used-proof': '证明无效或已使用',
    'local-reauth-required': '需要重新核对本机身份',
    'unavailable-or-expired': '不可用或已过期',
    'binding-denied': '身份或绑定不符',
    'stale-or-unavailable': '授权已失效或不可用',
    'insufficient-scope': '超出授权范围',
    'not-authorized': '未获授权',
    'object-scope-denied': '对象超出范围',
    'proof-or-scope-denied': '证明或范围不符',
  }
  const rows = items.map((item) =>
    [
      stamp(item.at),
      Object.hasOwn(sources, item.source) ? sources[item.source] : '其他来源',
      item.action.startsWith('local-')
        ? '本机操作'
        : Object.hasOwn(actions, item.action)
          ? actions[item.action]
          : '其他操作',
      Object.hasOwn(reasons, item.reason) ? reasons[item.reason] : '原因未核实',
      /^[a-f0-9]{12}$/.test(item.deviceRef) && '手机 ' + item.deviceRef,
    ]
      .filter(Boolean)
      .join(' · '),
  )
  return ['仅显示本次服务启动以来最近 128 条拒绝记录，重启后清空。', ...(rows.length ? rows : ['暂无拒绝记录'])].join(
    '\n',
  )
}
function routerFingerprint(pin, source) {
  const valid = typeof pin === 'string' && /^[a-f0-9]{64}$/.test(pin)
  const value = valid ? pin : '未核实'
  const lines =
    source === 'reset' ? ['新路由器指纹 ' + value] : ['启动时配置的身份指纹 ' + value, '重置后可能仍是旧指纹。']
  lines.push('请在路由器本机核对指纹。', '/usr/libexec/wayfinder-remote-owner/wayfinder-remote product-pin')
  if (source === 'reset' && valid) {
    lines.push('核对一致后再改配置。', '更新 owner.json 的 pin。', '重启主服务，自检后重新配对。')
  }
  return { valid, text: lines.join('\n') }
}
function resultText(action, result) {
  switch (action) {
    case 'devices':
      return deviceList(result, false)
    case 'status':
      return statusText(result)
    case 'denials':
      return denialList(result)
    case 'preflight': {
      const status = {
        reachable: '已取回并核对 Access 公钥格式',
        unavailable: '未能获取有效的 Access 公钥，请检查设备时间、DNS 和直连网络',
        unknown: '未检查，请核对 Access 设置与启动状态',
        busy: '已有检查在进行，请稍后复查',
      }
      return [
        '检查时间 ' + stamp(result.checkedAt),
        '本机连接器版本 ' + (result.connectorVersion || '未核实，请在本机核对安装来源与版本'),
        '出站联网 ' + (Object.hasOwn(status, result.publicKeys) ? status[result.publicKeys] : '未核实'),
        '公钥请求与手机登录、连接器就绪分别检查。请另用手机在外部网络核对访问。',
      ].join('\n')
    }
    case 'rotateRecovery':
      return '恢复材料 ' + result.code + '\n请离线保存，再确认已保存。'
    case 'recoveryStatus': {
      const states = {
        disabled: '未配置',
        expired: '已过期',
        locked: '已锁定',
        disarmed: '当前不可用',
        'awaiting-local-confirmation': '请确认已保存',
        armed: '可用',
      }
      return [
        label(states, result.State),
        result.State !== 'disabled' && '生成时间 ' + stamp(result.CreatedAt),
        result.State !== 'disabled' && '到期时间 ' + stamp(result.ExpiresAt),
      ]
        .filter(Boolean)
        .join('\n')
    }
    default:
      return ''
  }
}
function diagnostics(result) {
  const panel = { responding: '本机健康检查通过', unavailable: '本机健康检查未通过' }
  const kernel = {
    stopped: '已停止',
    running: '运行中',
    starting: '启动中',
    stopping: '停止中',
    failed: '异常',
    missingExactUID: '运行中，自动重定向不支持管理直连。请更新内核并重新部署。',
  }
  const dependencies = {
    network: '专用直连账户或独立 DNS 地址',
    starting: '正在检查启动条件',
    identity: '路由器身份与指纹',
    access: 'Access 身份验证设置或设备时间',
    connector: '连接器就绪检查设置',
    reads: '读取来源或对象范围',
    feeds: '订阅来源文件或主机设置',
    preview: '指定出口预览与授权',
    strictJournal: '指定出口授权或事务恢复',
    operations: '维护对象或授权',
    journal: '维护事务恢复',
    recovery: '独立恢复验证',
    fixed: '固定出口诊断',
    sessions: '手机会话服务',
    ingress: '本机入口',
  }
  const ingress = { listening: '入口正在监听', unreachable: '入口不可达' }
  const connector = { observed: '连接器报告就绪', unavailable: '连接器本地探测未就绪' }
  function checked(at) {
    return recentCheck(result, at) ? stamp(at) : '未核实'
  }
  function observed(at) {
    const age = Date.parse(result.checkedAt) - Date.parse(at)
    if (!result.clockSane || !Number.isFinite(age) || age < 0) return '未核实'
    return (age > 120000 ? '历史记录，已过期 ' : '最近成功 ') + at
  }
  return [
    ...(result.unavailable?.length
      ? [
          '远程服务保持关闭。请在本机核实以下项目，修正后重启主服务。',
          ...result.unavailable.map(
            (id) => '· ' + (Object.hasOwn(dependencies, id) ? dependencies[id] : '未识别的启动条件'),
          ),
          '',
        ]
      : []),
    '一、本机授权服务可用，' +
      (ingress[result.localIngress] ?? '入口未检查') +
      '。' +
      (result.frozen ? '已冻结' : result.armed ? '本次服务已启用' : '本次服务未启用'),
    '主面板 ' + (panel[result.panel] ?? '未核实') + '，代理内核 ' + (kernel[result.kernel] ?? '未核实'),
    '面板检查 ' + checked(result.panelAt) + '，内核检查 ' + checked(result.kernelAt),
    '二、' + (connector[result.connector] ?? '连接器未核实') + '，检查时间 ' + checked(result.connectorAt),
    '三、Access 身份断言核验 ' + observed(result.lastAccess),
    '四、内层握手 ' + observed(result.lastHandshake) + '\n授权范围内的回复写出 ' + observed(result.lastScopedRead),
    '各层分别记录。手机是否实际收到回复、外部网络能否访问，请在手机上确认。',
    '',
    '设备时间 ' + result.checkedAt + (result.clockSane ? '（未见时钟异常）' : '（时钟未核实）'),
    '身份存储可用空间 ' + (result.freeMiB == null ? '未核实' : result.freeMiB + ' MiB'),
    '管理域名 ' + (result.origin ?? '未配置，仅支持手动配对'),
    '路由器 ' + result.router,
    routerFingerprint(result.pin, 'diagnostics').text,
    'Access 颁发方 ' + (result.issuer || '未核实'),
    '应用受众 ' + (result.audience || '未核实'),
    '可授权对象 ' + result.objects.join(', '),
    '换机 ' +
      (result.deviceReplacement ? '已配置' : '未配置') +
      '，独立恢复 ' +
      (result.independentRecovery ? '已配置' : '未配置'),
  ].join('\n')
}
function clearPage() {
  ++epoch
  resetChecks()
  finishReview(false, false)
  progress.textContent = ''
  for (const input of document.querySelectorAll('input')) {
    if (input.type === 'checkbox') input.checked = false
    else input.value = ''
  }
  show('已清除')
}

function operationList() {
  const groups = new Map()
  function include(kind, targets) {
    groups.set(kind, [...new Set([...(groups.get(kind) ?? []), ...targets])])
  }
  if (field('operations').value.trim()) {
    for (const row of field('operations').value.split(',')) {
      const [kind, ...targets] = row.trim().split(/\s+/)
      if (!/^[a-zA-Z]+\.[a-zA-Z]+$/.test(kind) || !targets.length || !targets.every(validObject))
        return '请填写每项操作及对象标识'
      if (kind === 'device.invite') return '签发换机邀请需单独勾选并同时允许同账号挂失。'
      include(kind, targets)
    }
  }
  for (const [id, kind] of [
    ['chain-test', 'chain.test'],
    ['chain-edit', 'chain.edit'],
  ]) {
    const text = field(id).value.trim()
    if (!text) continue
    const targets = text.split(',').map((s) => s.trim())
    if (!targets.every(validObject)) return '请用英文逗号分隔已批准的链和关联终端标识。'
    include(kind, targets)
  }
  if (field('allow-revoke').checked) include('device.revoke', ['catalog'])
  if (field('allow-invite').checked) {
    if (!field('allow-revoke').checked) return '签发换机邀请需先配置换机并勾选同账号挂失。'
    include('device.invite', ['catalog'])
  }
  if (!groups.size) return '请选择或填写维护权限。撤销全部维护权限请使用“恢复为查看者”。'
  return Array.from(groups, ([action, targets]) => ({ action, targets }))
}
function validObject(value) {
  return /^[A-Za-z0-9_-]{1,64}$/.test(value)
}

// The reviewed request is held until a decision. Only public identifiers and
// action names go into the dialog, never credentials, codes or identity data.
const impacts = {
  freeze: '清退所有远程会话，作废邀请。异地恢复暂停。解冻后仍须重新启用。',
  revoke: '清退这台手机的会话。重新连接将被拒绝。其他手机的授权保留。',
  reset: '作废全部手机授权、邀请和恢复码。更换路由器身份和证书。须更新本机 pin 并重新配对。家庭代理与终端规则保留。',
  rotateRecovery: '旧恢复码立即作废。新码只显示一次。离线保存并确认后才能使用。',
  disableRecovery: '当前恢复码将作废。不能再用它异地恢复。',
  confirm: '仅批准已核对的新手机和申请范围。请先核对完整指纹、别名与确认码。',
  cancel: '作废这份邀请。新手机将无法用它获得授权。',
  grantOperations: '替换该手机的全部维护权限。未列出的维护操作将失效。',
  grantDeviceAdmin: '替换维护权限，仅允许同账号挂失。不能签发换机邀请。',
  grantStrict: '替换维护权限，仅允许指定出口操作。',
  grantReplacement: '允许这台手机批准同账号换机。换机成功后旧机失权。',
  withdrawReplacement: '取消这台手机批准换机的权限。',
  grantDiagnostic: '允许这台手机对指定节点执行固定诊断。',
  withdrawDiagnostic: '撤销这台手机的固定诊断权限。',
  withdrawMaintenance: '撤销这台手机的维护权限。保留查看权限。',
}
const invalidatesAccess = new Set([
  'freeze',
  'revoke',
  'reset',
  'disableRecovery',
  'withdrawMaintenance',
  'withdrawDiagnostic',
  'withdrawReplacement',
])
function shortID(value) {
  return value.slice(0, 8) + '…' + value.slice(-8)
}
function objectLabel(value) {
  return value.length > 20 ? shortID(value) : value
}
function reviewTarget(data) {
  const lines = []
  if (data.device) lines.push('手机指纹 ' + shortID(data.device))
  if (data.action === 'freeze') lines.push('所有已授权手机和待批邀请')
  if (data.action === 'disableRecovery') lines.push('本路由器的独立恢复')
  if (data.reference) lines.push((data.action === 'reset' ? '路由器指纹 ' : '邀请引用 ') + shortID(data.reference))
  if (data.target) lines.push('目标 ' + objectLabel(data.target))
  if (data.scope) lines.push('范围 ' + data.scope.map(objectLabel).join('、'))
  for (const op of data.operations ?? []) lines.push(op.action + ' ' + op.targets.map(objectLabel).join('、'))
  return lines.join('\n')
}

const dialog = field('review')
let reviewing
function finishReview(approved, restoreFocus = true) {
  if (!reviewing) return
  const { button, resolve, timeout } = reviewing
  reviewing = undefined
  clearTimeout(timeout)
  if (dialog.open) dialog.close()
  for (const id of ['review-title', 'review-target', 'review-impact']) field(id).textContent = ''
  if (restoreFocus && !document.hidden) button.focus()
  resolve(approved)
}
field('review-accept').onclick = () => finishReview(true)
field('review-cancel').onclick = () => finishReview(false)
dialog.oncancel = (event) => {
  event.preventDefault()
  finishReview(false)
}
dialog.onclose = () => {
  if (!dialog.open) finishReview(false)
}
function reviewAction(button, data) {
  const title = '确认执行“' + button.textContent + '”？'
  const target = reviewTarget(data)
  const impact = impacts[data.action]
  if (typeof dialog.showModal !== 'function') return window.confirm([title, target, impact].join('\n'))
  field('review-title').textContent = title
  field('review-target').textContent = target
  field('review-impact').textContent = impact
  return new Promise((resolve) => {
    reviewing = { button, resolve, timeout: setTimeout(() => finishReview(false), 90000) }
    try {
      dialog.showModal()
      field('review-cancel').focus()
    } catch {
      finishReview(false)
    }
  })
}
function promptFor(id, message) {
  show(message)
  progress.textContent = message
  field(id).focus()
}
function failureMessage(status) {
  const reason = {
    400: '请核对输入格式。',
    403: '本机未批准请求。请核对登录、密码和授权范围。',
    404: '请核对本机 HTTPS 入口。',
    503: '请在本机检查服务状态。',
  }
  return '操作未获确认。' + (reason[status] ?? '请检查连接和服务状态。') + '先核对状态，请勿重复提交。'
}
field('password').onkeydown = (event) => {
  if (event.key !== 'Enter' || event.isComposing || event.repeat) return
  event.preventDefault()
  const login = document.querySelector('[data-action="login"]')
  if (login.disabled || reviewing || document.hidden) return
  login.focus({ preventScroll: true })
  login.click()
}
field('clear').onclick = () => {
  clearPage()
  field('password').focus()
}
window.addEventListener('pagehide', clearPage)
document.addEventListener('visibilitychange', () => {
  if (document.hidden) clearPage()
})
for (const button of document.querySelectorAll('[data-action]')) {
  if (Object.hasOwn(impacts, button.dataset.action)) button.setAttribute('aria-haspopup', 'dialog')
  button.onclick = async () => {
    if (button.disabled || reviewing || document.hidden) return
    const action = button.dataset.action
    const password = field('password').value
    field('password').value = ''
    if (!password && action !== 'logout') {
      promptFor('password', '请先输入当前面板密码')
      return
    }
    const data = { action, password }
    if (action === 'grantOperations') {
      const operations = operationList()
      if (typeof operations === 'string') {
        promptFor('operations', operations)
        return
      }
      data.operations = operations
    }
    if (['confirm', 'cancel', 'reset'].includes(action)) data.reference = field('reference').value.trim()
    if (action === 'confirm' || action === 'confirmRecoverySaved') data.code = field('code').value.trim()
    if (
      ['confirm', 'revoke', 'rotateRecovery'].includes(action) ||
      action.startsWith('grant') ||
      action.startsWith('withdraw')
    )
      data.device = field('device').value.trim()
    if (['grantStrict', 'grantDiagnostic'].includes(action)) data.target = field('target').value.trim()
    if (action === 'invite' || action === 'rotateRecovery')
      data.scope = field('scope')
        .value.split(',')
        .map((s) => s.trim())
        .filter(Boolean)
    if (action === 'rotateRecovery') {
      data.issuer = field('issuer').value.trim()
      data.subject = field('subject').value.trim()
    }
    field('code').value = ''
    if (Object.hasOwn(impacts, action)) {
      if ('device' in data && !/^[a-f0-9]{64}$/.test(data.device))
        return promptFor('device', '请填写完整的 64 位手机公钥指纹')
      if ('reference' in data && !/^[a-f0-9]{64}$/.test(data.reference))
        return promptFor('reference', action === 'reset' ? '请填写完整的路由器身份指纹' : '请填写完整的待配对引用')
      if ('target' in data && !validObject(data.target)) return promptFor('target', '请填写有效的批准标识')
      if (data.scope && (!data.scope.length || !data.scope.every(validObject)))
        return promptFor('scope', '请填写有效的授权对象')
      const before = epoch
      const choice = reviewAction(button, data)
      if (!(typeof choice === 'boolean' ? choice : await choice) || document.hidden || epoch !== before) return
      if (data.operations) field('allow-revoke').checked = field('allow-invite').checked = false
    }
    // Retiring authority also retires earlier in-flight replies. Even a lost
    // receipt must not bring a previously displayed invitation back.
    if (invalidatesAccess.has(action)) clearPage()
    else if (action === 'cancel' || action === 'confirm') ++epoch
    if (Object.hasOwn(setup, action)) setup[action].reset()
    if (action === 'diagnostics' || action === 'thaw') setup.arm.reset()
    const request = epoch
    const seen = reveals
    const click = ++clicks
    const report = (text, duration) => {
      if (click !== clicks) return append('较早请求的回复，状态可能已变化。\n' + text, duration)
      return seen !== reveals ? append(text, duration) : show(text, duration)
    }
    const auth = action === 'login' || action === 'logout'
    const path = '/api/wayfinder/v1/' + (auth ? 'auth/' + action : 'remote-owner')
    show('正在核对本机授权…')
    button.disabled = true
    button.setAttribute('aria-busy', 'true')
    progress.textContent = '正在核对' + button.textContent
    let completed = false
    try {
      const started = performance.now()
      const response = await fetch(path, {
        method: 'POST',
        credentials: 'same-origin',
        redirect: 'error',
        cache: 'no-store',
        headers: { 'Content-Type': 'application/json', 'X-Wayfinder-Client': 'web' },
        body: JSON.stringify(auth ? (action === 'login' ? { password } : {}) : data),
      })
      if (!response.ok) {
        if (!document.hidden && request === epoch) {
          if (response.status === 403 && click === clicks) resetChecks()
          report(failureMessage(response.status))
        }
        return
      }
      const result = auth ? null : await response.json()
      if (document.hidden || request !== epoch) return
      if (action === 'logout') {
        clearPage()
        show('已退出登录，本页信息已清除。')
      } else if (action === 'invite') showInvite(result, report, pairingWindow(response, started))
      else if (action === 'pending') showPending(result, report, pairingWindow(response, started))
      else if (action === 'diagnostics') report(diagnostics(result))
      else if (action === 'reset') {
        const { valid, text } = routerFingerprint(result?.pin, action)
        report(valid ? button.textContent + '已完成\n' + text : text)
        if (!valid) return
      } else if (action === 'support') {
        if (typeof result.text !== 'string' || !result.text || result.text.length > 4096) throw new Error()
        report(result.text)
        if (click === clicks) {
          reportText = result.text
          field('save-report').hidden = false
          reportTimer = setTimeout(hideReport, 90000)
        }
      } else report([button.textContent + '已完成', resultText(action, result)].filter(Boolean).join('\n'))
      if (request === epoch && click === clicks) updateChecks(action, result)
      if (action === 'invite' || action === 'rotateRecovery') ++reveals
      completed = true
    } catch {
      if (!document.hidden && request === epoch) report(failureMessage())
    } finally {
      button.disabled = false
      button.removeAttribute('aria-busy')
      if ((request === epoch || (action === 'logout' && completed)) && click === clicks && !document.hidden) {
        progress.textContent = completed ? '请求已完成。请核对操作详情。' : '操作未获确认。请核对操作详情。'
        if (!reviewing && (document.activeElement === button || document.activeElement === document.body)) {
          field('feedback-title').focus({ preventScroll: true })
          field('feedback').scrollIntoView({ block: 'nearest' })
        }
      }
    }
  }
}
