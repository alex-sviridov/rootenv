import { describe, it, expect, vi, beforeEach } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { setActivePinia, createPinia } from 'pinia'
import { withSetup } from './utils'
import { useLabSession } from '../useLabSession'
import { useAttemptsStore } from '@/stores/attempts'
import { fetchLab } from '@/api/labs'
import { fetchLastAttempt, fetchAttempt, fetchActiveAttempt, subscribeToAttempt } from '@/api/attempts'

vi.mock('vue-router', () => ({ useRoute: () => ({ params: { group: 'g', slug: 'l' } }) }))
vi.mock('@/api/labs', () => ({ fetchLab: vi.fn() }))
vi.mock('@/api/attempts', () => ({
  fetchLastAttempt: vi.fn(),
  fetchAttempt: vi.fn(),
  fetchActiveAttempt: vi.fn(),
  subscribeToAttempt: vi.fn(),
}))
vi.mock('@/composables/useGraderConnection', async () => {
  const { ref } = await import('vue')
  return { useGraderConnection: () => ({ grades: ref({}), connect: vi.fn(), close: vi.fn() }) }
})

const attempt = { id: 'a1', current_state: 'provisioned', desired_state: 'provisioned', final_check: { state: 'open' } }
const lab = { id: 'g_l', title: 'Lab', content: [{ title: 'Task', content: 'text' }], final_page: { content: 'Save your work.' } }

beforeEach(() => {
  setActivePinia(createPinia())
  fetchLab.mockResolvedValue(lab)
  fetchLastAttempt.mockResolvedValue(attempt)
  fetchAttempt.mockResolvedValue(attempt)
  fetchActiveAttempt.mockResolvedValue(attempt)
  subscribeToAttempt.mockResolvedValue(vi.fn())
})

describe('useLabSession', () => {
  it('shows the final check after the last task', async () => {
    const { result, unmount } = withSetup(() => useLabSession())
    await flushPromises()
    expect(result.isFinalTask.value).toBe(false)
    result.selectedTask.value = 1
    expect(result.isFinalTask.value).toBe(true)
    expect(result.currentTask.value).toEqual({ title: 'Final check', content: 'Save your work.' })
    unmount()
  })

  it('closes the tabs when the lab is finished, also from another window', async () => {
    const { result, unmount } = withSetup(() => useLabSession())
    await flushPromises()
    result.openTab({ name: 'server-0' }, 'exec')
    expect(result.tabs.value).toHaveLength(1)
    const onUpdate = subscribeToAttempt.mock.lastCall[1]
    onUpdate({ record: { ...attempt, desired_state: 'finished' } })
    await flushPromises()
    expect(useAttemptsStore().lastAttempt.desired_state).toBe('finished')
    expect(result.tabs.value).toEqual([])
    unmount()
  })
})
