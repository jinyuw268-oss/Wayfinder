import { exactUtc, type ProtectedRun } from './protectedView'

const maxDuration = 120_000_000_000n
const nanosPerMs = 1_000_000n
const runID = /^[A-Za-z0-9_-]{32}$/
const targetID = /^[0-9a-f]{32}$/

export function roundWindowActive(run: ProtectedRun, now = Date.now()): boolean {
  if (
    !Number.isFinite(now) ||
    !runID.test(run.runId) ||
    !targetID.test(run.targetId) ||
    (run.environment !== 'field' && run.environment !== 'synthetic')
  )
    return false
  const start = exactUtc(run.startedAt),
    end = exactUtc(run.deadline)
  const instant = BigInt(Math.trunc(now)) * nanosPerMs
  return start !== undefined && end !== undefined && start <= instant && instant < end && end - start <= maxDuration
}

export function serializeRoundHandoff(run: ProtectedRun, now = Date.now()): string | undefined {
  if (!roundWindowActive(run, now)) return undefined
  return (
    JSON.stringify({
      format: 'wayfinder-strict-round-v1',
      runId: run.runId,
      targetId: run.targetId,
      startedAt: run.startedAt,
      deadline: run.deadline,
      environment: run.environment,
    }) + '\n'
  )
}
