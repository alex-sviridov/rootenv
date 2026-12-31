import { describe, it, expect } from 'vitest'
import { finalCheckResult } from '../finalCheck'

const checks = [{ id: '1', state: 'passed' }, { id: '2', state: 'failed' }]
const attempt = (desired_state, current_state, final_check) => ({ desired_state, current_state, final_check })

describe('finalCheckResult', () => {
  it.each([
    ['no attempt', null],
    ['a lab without final check', attempt('provisioned', 'provisioned', null)],
    ['a running lab', attempt('provisioned', 'provisioned', { state: 'open' })],
    ['a lab that was stopped without finishing', attempt('decommissioned', 'decommissioned', { state: 'open' })],
  ])('is null for %s', (_, value) => {
    expect(finalCheckResult(value)).toBeNull()
  })

  it.each([
    ['running', 'right after finishing', attempt('finished', 'provisioned', { state: 'open' }), 0, 0],
    ['running', 'during the check', attempt('finished', 'provisioned', { state: 'running', checks }), 1, 2],
    ['finished', 'after the check', attempt('finished', 'provisioned', { state: 'finished', checks }), 1, 2],
    ['finished', 'after the lab is gone', attempt('decommissioned', 'decommissioned', { state: 'finished', checks }), 1, 2],
    ['interrupted', 'if the lab went away during the check', attempt('decommissioned', 'decommissioned', { state: 'running', checks }), 1, 2],
  ])('is %s %s', (state, _, value, passed, total) => {
    expect(finalCheckResult(value)).toMatchObject({ state, passed, total })
  })
})
