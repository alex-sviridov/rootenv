import { describe, it, expect } from 'vitest'
import { shallowMount } from '@vue/test-utils'
import LabConsole from '../LabConsole.vue'

describe('LabConsole', () => {
  it('marks only the tabs of virtual machines', () => {
    const tabs = [
      { id: 't1', serverId: 'web', type: 'exec', label: 'web' },
      { id: 't2', serverId: 'machine', type: 'console', label: 'machine' },
    ]
    const wrapper = shallowMount(LabConsole, { props: { tabs, activeTabId: 't1' } })
    expect(wrapper.findAll('button').map(b => b.text())).toEqual(['web×', 'machinetty×'])
  })
})
