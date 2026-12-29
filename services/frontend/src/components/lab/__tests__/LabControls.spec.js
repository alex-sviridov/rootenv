import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount } from '@vue/test-utils'
import { setActivePinia, createPinia } from 'pinia'
import { useAttemptsStore } from '@/stores/attempts'
import LabControls from '../LabControls.vue'

vi.mock('@/api/attempts', () => ({}))

function mountWithState(state, assets) {
  const attempt = { id: 'a1', lab: 'lab_1', current_state: state, assets }
  const store = useAttemptsStore()
  store.lastAttempt = attempt
  store.activeAttempt = attempt
  return mount(LabControls, { props: { labId: 'lab_1', labName: 'Lab' } })
}

describe('LabControls', () => {
  beforeEach(() => setActivePinia(createPinia()))

  it('shows which server failed and lets the user decommission the lab', () => {
    const wrapper = mountWithState('failed', [
      { name: 'bastion', state: 'failed', status: 'poweredoff', protocols: ['exec'] },
    ])
    expect(wrapper.text()).toContain('The lab has failed')
    expect(wrapper.text()).toMatch(/bastion\s*Failed/)
    expect(wrapper.findAll('button').map(b => b.text())).toContain('Decommission')
    expect(wrapper.text()).not.toContain('exec')
  })

  it('shows no failure for a running lab', () => {
    expect(mountWithState('provisioned', []).text()).not.toContain('failed')
  })
})
