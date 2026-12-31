import { ref, computed, watch, onMounted, onUnmounted } from 'vue'
import { useRoute } from 'vue-router'
import { useBreadcrumbsStore } from '@/stores/breadcrumbs'
import { useAttemptsStore } from '@/stores/attempts'
import { fetchLab } from '@/api/labs'
import { useTerminalTabs } from '@/composables/useTerminalTabs'
import { useGraderConnection } from '@/composables/useGraderConnection'

export function useLabSession() {
  const route = useRoute()
  const breadcrumbs = useBreadcrumbsStore()
  const attemptsStore = useAttemptsStore()

  const lab = ref(null)
  const selectedTask = ref(0)
  const error = ref(null)

  const { tabs, activeTabId, limitError, openTab, selectTab, closeTab, moveTab, resetTabs } = useTerminalTabs()

  const attemptId = computed(() => attemptsStore.lastAttempt?.id ?? null)

  const hasFinalCheck = computed(() => !!lab.value?.final_page)
  const isFinalTask = computed(() => hasFinalCheck.value && selectedTask.value === lab.value.content.length)
  const isFinished = computed(() => attemptsStore.lastAttempt?.desired_state === 'finished')

  const currentTask = computed(() => {
    if (isFinalTask.value) return { title: 'Final check', content: lab.value.final_page.content }
    return lab.value?.content?.[selectedTask.value] ?? null
  })

  // relay-exec closes the terminals too, also those in other windows.
  watch(isFinished, (finished) => { if (finished) resetTabs() })

  let graderConnection = null
  let graderConnectedForId = null
  const grades = ref({})

  watch(() => attemptsStore.lastAttempt?.id, async (id) => {
    await attemptsStore.stopWatching()
    resetTabs()
    const attempt = attemptsStore.lastAttempt
    if (id && attempt?.current_state !== 'decommissioned') {
      await attemptsStore.startWatching(id)
    }
  })

  watch(() => attemptsStore.lastAttempt?.current_state, (state) => {
    const id = attemptsStore.lastAttempt?.id
    if (state === 'provisioned' && id && graderConnectedForId !== id) {
      graderConnection?.close()
      graderConnection = useGraderConnection(id)
      grades.value = graderConnection.grades.value
      watch(graderConnection.grades, (g) => { grades.value = g })
      graderConnection.connect()
      graderConnectedForId = id
    } else if (state !== 'provisioned' && graderConnection) {
      graderConnection.close()
      graderConnection = null
      graderConnectedForId = null
      grades.value = {}
    }
  })

  async function initLab(group, slug) {
    lab.value = null
    error.value = null
    selectedTask.value = 0
    resetTabs()
    // The store outlives this page. Without the reset the watchers above would not
    // see the attempt of a lab that the user comes back to.
    attemptsStore.lastAttempt = null
    try {
      lab.value = await fetchLab(`${group}_${slug}`)

      breadcrumbs.set([
        { label: 'Rootenv', to: '/' },
        lab.value.group_title ? { label: lab.value.group_title, to: `/labs/${group}` } : null,
        { label: lab.value.title },
      ].filter(Boolean))

      await attemptsStore.stopWatching()
      await Promise.all([
        attemptsStore.loadLastAttempt(lab.value.id),
        attemptsStore.loadActiveAttempt(),
      ])
    } catch {
      error.value = 'Lab not found.'
    }
  }

  onMounted(() => {
    const { group, slug } = route.params
    if (group && slug) initLab(group, slug)
  })

  onUnmounted(() => {
    graderConnection?.close()
    attemptsStore.stopWatching()
  })

  return {
    lab, selectedTask, currentTask, error,
    tabs, activeTabId, limitError, openTab, selectTab, closeTab, moveTab,
    attemptId, grades, hasFinalCheck, isFinalTask, isFinished,
  }
}
