import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import FinalCheck from '../FinalCheck.vue'

const running = { id: 'a1', current_state: 'provisioned', desired_state: 'provisioned', final_check: { state: 'open' } }
const withChecks = (state, checks, changes) => ({ ...running, desired_state: 'finished', final_check: { state, checks }, ...changes })
const button = (wrapper, text) => wrapper.findAll('button').find(b => b.text() === text)

describe('FinalCheck', () => {
  it('finishes only after a confirmation', async () => {
    const wrapper = mount(FinalCheck, { props: { attempt: running } })
    await button(wrapper, 'Finish and check').trigger('click')
    expect(wrapper.emitted('finish')).toBeUndefined()
    await button(wrapper, 'Cancel').trigger('click')
    await button(wrapper, 'Finish and check').trigger('click')
    await button(wrapper, 'Yes, finish').trigger('click')
    expect(wrapper.emitted('finish')).toHaveLength(1)
  })

  it.each([
    ['there is no attempt', null],
    ['the lab is starting', { ...running, current_state: 'provisioning' }],
    ['the lab is gone', { ...running, current_state: 'decommissioned', desired_state: 'decommissioned' }],
    ['the lab was started without a final check', { ...running, final_check: null }],
  ])('cannot be finished when %s', (_, attempt) => {
    const wrapper = mount(FinalCheck, { props: { attempt } })
    expect(button(wrapper, 'Finish and check').attributes('disabled')).toBeDefined()
  })

  it('asks again in a new attempt', async () => {
    const wrapper = mount(FinalCheck, { props: { attempt: running } })
    await button(wrapper, 'Finish and check').trigger('click')
    await wrapper.setProps({ attempt: { ...running, id: 'a2' } })
    expect(button(wrapper, 'Finish and check')).toBeDefined()
  })

  it('shows the state of every check', async () => {
    const checks = ['checking', 'passed', 'failed', 'unreachable'].map((state, i) => ({ id: `${i}`, description: `<b>${i}</b>`, state }))
    const wrapper = mount(FinalCheck, { props: { attempt: withChecks('running', checks) } })
    expect(wrapper.findAll('li').map(li => li.text())).toEqual([
      '<b>0</b>Checking…', '<b>1</b>Passed', '<b>2</b>Failed', '<b>3</b>The server does not respond',
    ])
    expect(wrapper.text()).not.toContain('of 4 passed')
    expect(wrapper.find('button').exists()).toBe(false)

    await wrapper.setProps({ attempt: withChecks('finished', checks) })
    expect(wrapper.text()).toContain('1 of 4 passed')
  })

  it('shows what happens before the first result', () => {
    const wrapper = mount(FinalCheck, { props: { attempt: { ...running, desired_state: 'finished' } } })
    expect(wrapper.text()).toBe('Closing the terminals…')
  })

  it('tells when the lab was stopped during the check', () => {
    const attempt = withChecks('running', [{ id: '1', description: 'd', state: 'checking' }], { current_state: 'decommissioned' })
    const text = mount(FinalCheck, { props: { attempt } }).text()
    expect(text).toContain('Not checked')
    expect(text).toContain('stopped before the check was over')
  })
})
