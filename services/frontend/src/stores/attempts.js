import { defineStore } from 'pinia'
import { ref, computed } from 'vue'
import { fetchLastAttempt, fetchAttempt, createAttempt, fetchActiveAttempt, decommissionAttempt, finishAttempt as requestFinish, subscribeToAttempt } from '@/api/attempts'

const RETRY_DELAY_MS = 2000

export const useAttemptsStore = defineStore('attempts', () => {
  const lastAttempt = ref(null)
  const activeAttempt = ref(null)
  const loading = ref(false)
  const error = ref(null)

  const servers = computed(() => lastAttempt.value?.assets ?? [])

  let _unsubscribe = null
  let _watch = null

  async function withLoading(fn) {
    loading.value = true
    error.value = null
    try {
      await fn()
    } catch (e) {
      if (!e?.isAbort) error.value = e.message
    } finally {
      loading.value = false
    }
  }

  function _applyRecord(record) {
    if (lastAttempt.value?.id === record.id) lastAttempt.value = record
    if (activeAttempt.value?.id === record.id) {
      activeAttempt.value = record.current_state === 'decommissioned' ? null : record
    }
  }

  async function startWatching(attemptId) {
    await stopWatching()
    const watch = _watch = Symbol()
    while (_watch === watch) {
      try {
        if (!_unsubscribe) {
          const unsubscribe = await subscribeToAttempt(attemptId, (event) => _applyRecord(event.record))
          if (_watch !== watch) return await unsubscribe()
          _unsubscribe = unsubscribe
        }
        // The attempt may have changed before the subscription was ready.
        return _applyRecord(await fetchAttempt(attemptId))
      } catch (e) {
        // Without a retry the page would show the old state until a reload.
        const isUnreachable = !e?.status || e.status >= 500
        if (!isUnreachable) throw e
        await new Promise(resolve => setTimeout(resolve, RETRY_DELAY_MS))
      }
    }
  }

  async function stopWatching() {
    _watch = null
    const unsubscribe = _unsubscribe
    _unsubscribe = null
    await unsubscribe?.()
  }

  const loadLastAttempt = (labId) =>
    withLoading(async () => {
      try {
        lastAttempt.value = await fetchLastAttempt(labId)
      } catch (e) {
        if (e?.status === 404) lastAttempt.value = null
        else throw e
      }
    })

  const loadActiveAttempt = async () => {
    try {
      activeAttempt.value = await fetchActiveAttempt()
    } catch {
      activeAttempt.value = null
    }
  }

  const addAttempt = (labId, labName) =>
    withLoading(async () => {
      const attempt = await createAttempt(labId, labName)
      lastAttempt.value = attempt
      activeAttempt.value = attempt
    })

  const removeAttempt = () => {
    if (!lastAttempt.value) return
    return withLoading(async () => {
      await decommissionAttempt(lastAttempt.value.id)
      // A small lab may already be gone by now.
      if (lastAttempt.value && lastAttempt.value.current_state !== 'decommissioned') {
        _applyRecord({ ...lastAttempt.value, current_state: 'decommissioning' })
      }
    })
  }

  const finishAttempt = () => {
    if (!lastAttempt.value) return
    return withLoading(async () => {
      const { id } = lastAttempt.value
      await requestFinish(id)
      // Only this field: the check may already have started by now.
      if (lastAttempt.value?.id === id && lastAttempt.value.desired_state === 'provisioned') {
        _applyRecord({ ...lastAttempt.value, desired_state: 'finished' })
      }
    })
  }

  return {
    lastAttempt, activeAttempt, servers, loading, error,
    loadLastAttempt, loadActiveAttempt, addAttempt, removeAttempt, finishAttempt,
    startWatching, stopWatching,
  }
})
