import { marked } from 'marked'
import DOMPurify from 'dompurify'
import { parseExerciseBlocks } from '@/lib/exercises'

function escapeHtml(str) {
  return str
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
}

marked.use({
  renderer: {
    code({ text, lang }) {
      if (lang !== 'exercise') return false
      const [block] = parseExerciseBlocks('```exercise\n' + text + '\n```')
      if (!block) return false
      return `<div class="exercise-card relative flex items-center gap-3 w-full mb-4 pl-5 pr-4 py-3 rounded-lg border border-slate-700 bg-slate-800 overflow-hidden transition-colors" data-exercise-id="${escapeHtml(block.id)}">
        <span class="accent-bar absolute inset-y-0 left-0 w-1 bg-indigo-500"></span>
        <span class="status-icon relative flex items-center justify-center w-5 h-5 shrink-0">
          <span class="icon-circle absolute inset-0 rounded-full border-2 border-slate-500"></span>
          <svg class="icon-check w-5 h-5 text-white opacity-0 scale-50 transition-all" viewBox="0 0 20 20" fill="none" xmlns="http://www.w3.org/2000/svg"><path d="M5 10.5L8.5 14L15 6.5" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>
        </span>
        <span class="flex flex-col gap-0.5 min-w-0">
          <span class="eyebrow text-xs font-semibold text-indigo-400 uppercase tracking-wide">Exercise</span>
          <span class="desc text-sm text-slate-300">${escapeHtml(block.description)}</span>
        </span>
      </div>`
    },
  },
})

export function renderMarkdown(markdown) {
  return DOMPurify.sanitize(marked.parse(markdown), { ADD_ATTR: ['data-exercise-id'] })
}
