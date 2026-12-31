import {
  ClockIcon,
  ArrowPathIcon,
  CheckCircleIcon,
  BoltIcon,
  BoltSlashIcon,
  ExclamationTriangleIcon,
} from '@heroicons/vue/24/outline'

export { ClockIcon, BoltSlashIcon, ExclamationTriangleIcon }

export const attemptConfig = {
  new:             { label: 'Starting',      dot: 'bg-slate-400',  text: 'text-slate-400',  ping: false },
  provisioning:    { label: 'Provisioning',  dot: 'bg-yellow-400', text: 'text-yellow-400', ping: true  },
  provisioned:     { label: 'Running',       dot: 'bg-green-400',  text: 'text-green-400',  ping: true  },
  finished:        { label: 'Finished',      dot: 'bg-indigo-400', text: 'text-indigo-400', ping: false },
  failed:          { label: 'Failed',        dot: 'bg-red-400',    text: 'text-red-400',    ping: false },
  decommissioning: { label: 'Shutting down', dot: 'bg-orange-400', text: 'text-orange-400', ping: true  },
}

export const serverStateConfig = {
  pending:         { icon: ClockIcon,       iconCls: 'text-slate-500',  label: 'Pending',     labelCls: 'text-slate-500',  spin: false },
  provisioning:    { icon: ArrowPathIcon,   iconCls: 'text-yellow-400', label: 'Starting',    labelCls: 'text-yellow-400', spin: true  },
  provisioned:     { icon: CheckCircleIcon, iconCls: 'text-green-400',  label: 'Running',     labelCls: 'text-green-400',  spin: false },
  failed:          { icon: ExclamationTriangleIcon, iconCls: 'text-red-400', label: 'Failed', labelCls: 'text-red-400', spin: false },
  decommissioning: { icon: ArrowPathIcon,   iconCls: 'text-orange-400', label: 'Terminating', labelCls: 'text-orange-400', spin: true  },
}

export const serverStatusConfig = {
  poweredon:  { icon: BoltIcon,      iconCls: 'text-green-400', label: 'On',  labelCls: 'text-green-400' },
  poweredoff: { icon: BoltSlashIcon, iconCls: 'text-slate-500', label: 'Off', labelCls: 'text-slate-500' },
}
