// 主备控制器给出的原因码与后端说明。列表之外的文字原样显示。
const reasons: Record<string, string> = {
  'new-instance': '新实例尚未放行',
  initializing: '正在初始化，保持阻断',
  'prepare-failed': '线路准备失败，实例已停止',
  'initial-verified': '启动核验通过',
  'verified-after-block': '阻断后复核通过',
  'stable-primary': '主线路持续稳定，已自动回切',
  'manual-primary': '本机确认回切完成',
  'manual-denied': '本机回切未获确认，实例已停止',
  'health-denied': '健康检查未通过，已撤销放行',
  'primary-failure-threshold': '主线路失败次数未达切换阈值，保持阻断',
  'preflight-denied': '线路预检未通过，保持阻断',
  'business-retest-denied': '切换后业务复测未通过，实例已停止',
  'selection-or-cleanup-uncertain': '线路切换或连接清理结果不明，实例已停止',
  'lease-expired': '放行已到期，保持阻断',
  'grant-failed': '放行未获确认，实例已停止',
  'initial-grant-while-ready': '放行状态异常，实例已停止',
  'renew-denied': '续期条件不符，实例已停止',
  'renew-failed': '续期失败，实例已停止',
  'revoke-failed': '撤销未获确认，实例已停止',
  'not-authorized': '未获授权，已撤销放行并停止实例',
  'clock-regressed': '时钟回退，实例已停止',
  stopped: '实例已停止',
  'domain-policy-incompatible': '与域名规则不兼容，已撤销放行',
  'paired configuration, approved node instance or endpoint mismatch': '主备配置、已批准的节点版本或端点不一致',
  'paired backend not installed; both paths blocked': '未安装主备执行端，两条线路均阻断',
  'paired owner backend unavailable': '主备执行端不可用',
  'paired configuration rejected': '主备配置未获接受',
}

export function pairReason(reason: string): string {
  return Object.hasOwn(reasons, reason) ? reasons[reason]! : reason
}
