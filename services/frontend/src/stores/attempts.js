import { defineStore } from 'pinia'
import { ref, computed } from 'vue'
import { fetchLastAttempt, fetchAttempt, createAttempt, fetchActiveAttempt, decommissionAttempt, subscribeToAttempt } from '@/api/attempts'

export const useAttemptsStore = defineStore('attempts', () => {
  const lastAttempt = ref(null)
  const activeAttempt = ref(null)
  const loading = ref(false)
  const error = ref(null)

  const servers = computed(() => lastAttempt.value?.assets ?? [])

  let _unsubscribe = null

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
    _unsubscribe = await subscribeToAttempt(attemptId, (event) => _applyRecord(event.record))
    // The attempt may have changed before the subscription was ready.
    _applyRecord(await fetchAttempt(attemptId))
  }

  async function stopWatching() {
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

  return {
    lastAttempt, activeAttempt, servers, loading, error,
    loadLastAttempt, loadActiveAttempt, addAttempt, removeAttempt,
    startWatching, stopWatching,
  }
})
