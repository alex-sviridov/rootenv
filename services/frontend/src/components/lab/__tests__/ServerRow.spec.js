import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import ServerRow from '../ServerRow.vue'

describe('ServerRow', () => {
  it.each([['exec', 'exec'], ['ssh', 'ssh'], ['console', 'tty']])('shows the protocol %s as the button %s', async (protocol, label) => {
    const server = { name: 'server-0', state: 'provisioned', status: 'poweredon', protocols: [protocol] }
    const wrapper = mount(ServerRow, { props: { server } })
    const buttons = wrapper.findAll('button')
    expect(buttons.map(b => b.text())).toEqual([label])
    await buttons[0].trigger('click')
    expect(wrapper.emitted('open-tab')).toEqual([[{ server, protocol }]])
  })

  it('offers no terminals in a finished lab', () => {
    const server = { name: 'server-0', state: 'provisioned', status: 'poweredon', protocols: ['exec'] }
    expect(mount(ServerRow, { props: { server, isFinished: true } }).find('button').exists()).toBe(false)
  })
})
