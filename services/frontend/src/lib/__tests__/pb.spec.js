import { describe, it, expect, beforeEach, vi } from 'vitest'

function storeSession(exp) {
  const token = `x.${btoa(JSON.stringify({ exp }))}.x`
  localStorage.setItem('pocketbase_auth', JSON.stringify({ token, record: { id: 'user-1' } }))
  return token
}

describe('stored session', () => {
  beforeEach(() => {
    vi.resetModules()
    localStorage.clear()
  })

  it('is kept while it is valid', async () => {
    const token = storeSession(Date.now() / 1000 + 60)
    const { pb } = await import('@/lib/pb')
    expect(pb.authStore.token).toBe(token)
  })

  it('is forgotten when it has expired', async () => {
    storeSession(1)
    const { pb } = await import('@/lib/pb')
    expect(pb.authStore.token).toBe('')
  })
})
