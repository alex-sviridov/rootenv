<script setup>
import { ref, computed, watch } from 'vue'
import { ArrowPathIcon, CheckCircleIcon, XCircleIcon, ExclamationTriangleIcon } from '@heroicons/vue/24/outline'
import { finalCheckResult } from '@/lib/finalCheck'
import AppButton from '@/components/ui/AppButton.vue'

const props = defineProps({
  attempt: { type: Object, default: null },
  loading: { type: Boolean, default: false },
})
const emit = defineEmits(['finish'])

const checkConfig = {
  checking:    { icon: ArrowPathIcon,           label: 'Checking…',                   cls: 'text-slate-400', spin: true },
  passed:      { icon: CheckCircleIcon,         label: 'Passed',                      cls: 'text-green-400' },
  failed:      { icon: XCircleIcon,             label: 'Failed',                      cls: 'text-red-400' },
  unreachable: { icon: ExclamationTriangleIcon, label: 'The server does not respond', cls: 'text-amber-400' },
}
const notChecked = { icon: ExclamationTriangleIcon, label: 'Not checked', cls: 'text-slate-500' }

const result = computed(() => finalCheckResult(props.attempt))
const canFinish = computed(() =>
  props.attempt?.current_state === 'provisioned' && props.attempt.final_check?.state === 'open'
)
const isConfirming = ref(false)
watch(() => props.attempt?.id, () => { isConfirming.value = false })

const configOf = (check) =>
  result.value.state === 'interrupted' && check.state === 'checking' ? notChecked : checkConfig[check.state]
</script>

<template>
  <div v-if="result" aria-live="polite">
    <p v-if="!result.total && result.state === 'running'" class="text-sm text-slate-400">Closing the terminals…</p>
    <ul v-else class="space-y-3">
      <li
        v-for="check in result.checks"
        :key="check.id"
        class="flex items-center gap-3 px-4 py-3 rounded-lg border border-slate-700 bg-slate-800"
      >
        <component
          :is="configOf(check).icon"
          class="w-5 h-5 shrink-0"
          :class="[configOf(check).cls, configOf(check).spin ? 'animate-spin' : '']"
        />
        <span class="flex-1 min-w-0 text-sm text-slate-200">{{ check.description }}</span>
        <span class="shrink-0 text-xs font-medium" :class="configOf(check).cls">{{ configOf(check).label }}</span>
      </li>
    </ul>
    <p v-if="result.state === 'finished'" class="mt-6 text-sm font-semibold text-white">
      {{ result.passed }} of {{ result.total }} passed
    </p>
    <p v-if="result.state === 'interrupted'" class="mt-6 text-sm text-amber-400">
      The lab was stopped before the check was over.
    </p>
  </div>

  <div v-else-if="isConfirming && canFinish" class="rounded-lg border border-amber-500/25 bg-amber-500/10 p-4">
    <p class="mb-4 text-sm text-amber-200">All terminals will be closed, and you cannot continue this lab. Finish now?</p>
    <AppButton :loading="loading" @click="emit('finish')">Yes, finish</AppButton>
    <AppButton variant="ghost" :disabled="loading" @click="isConfirming = false">Cancel</AppButton>
  </div>

  <div v-else>
    <p class="mb-4 text-sm text-slate-400">
      {{ canFinish
        ? 'This ends your work: the terminals are closed, and your servers are checked once.'
        : 'You can finish the lab while it is running.' }}
    </p>
    <AppButton :disabled="!canFinish" @click="isConfirming = true">Finish and check</AppButton>
  </div>
</template>
