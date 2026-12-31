// Returns null as long as the user has not finished the attempt. The result stays in the attempt
// after its lab is gone. If the lab went away earlier, the check was interrupted.
export function finalCheckResult(attempt) {
  const { state, checks = [] } = attempt?.final_check ?? {}
  const hasStarted = state === 'running' || state === 'finished'
  if (!hasStarted && attempt?.desired_state !== 'finished') return null
  const isGone = attempt.current_state === 'decommissioned'
  return {
    state: state === 'finished' ? 'finished' : isGone ? 'interrupted' : 'running',
    checks,
    passed: checks.filter(check => check.state === 'passed').length,
    total: checks.length,
  }
}
