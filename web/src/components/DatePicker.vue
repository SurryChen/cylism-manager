<template>
  <div ref="root" class="date-picker" @keydown.esc="onEscape">
    <button :id="id" ref="trigger" type="button" class="form-input date-trigger"
      :class="{ 'date-placeholder': !date }" :disabled="disabled" :aria-expanded="open"
      :aria-controls="open ? panelID : undefined" @click="toggle">
      <span>{{ date || '选择日期' }}</span>
      <CalendarDays :size="15" aria-hidden="true" />
    </button>
    <section v-if="open" :id="panelID" class="date-calendar" aria-label="日历">
      <div class="date-calendar-heading">
        <button type="button" class="icon-button" aria-label="上个月" @click="moveMonth(-1)"><ChevronLeft :size="15" aria-hidden="true" /></button>
        <strong aria-live="polite">{{ month.getFullYear() }} 年 {{ month.getMonth() + 1 }} 月</strong>
        <button type="button" class="icon-button" aria-label="下个月" @click="moveMonth(1)"><ChevronRight :size="15" aria-hidden="true" /></button>
      </div>
      <div class="date-calendar-days">
        <span v-for="day in weekdays" :key="day" aria-hidden="true">{{ day }}</span>
        <span v-for="blank in month.getDay()" :key="'empty-' + blank" aria-hidden="true" />
        <button v-for="day in days" :key="day.value" type="button" class="date-day"
          :aria-label="day.value" :aria-current="day.value === today ? 'date' : undefined"
          :aria-pressed="day.value === date" @click="choose(day.value)">{{ day.number }}</button>
      </div>
      <div class="date-calendar-actions">
        <button v-if="clearable && date" type="button" class="btn btn-sm" @click="choose('')">清除</button>
        <button type="button" class="btn btn-sm" @click="choose(today)">今天</button>
      </div>
    </section>
  </div>
</template>

<script setup>
import { computed, onBeforeUnmount, onMounted, ref, useId, watch } from 'vue'
import { CalendarDays, ChevronLeft, ChevronRight } from 'lucide-vue-next'
import { localDate } from '../utils/formatters.js'

const props = defineProps({ id: String, disabled: Boolean, clearable: Boolean })
const date = defineModel({ type: String, default: '' })
const root = ref(null)
const trigger = ref(null)
const open = ref(false)
const month = ref(new Date())
const today = ref(localDate())
const panelID = useId()
const weekdays = ['日', '一', '二', '三', '四', '五', '六']
const days = computed(() => {
  const year = month.value.getFullYear()
  const index = month.value.getMonth()
  const count = new Date(year, index + 1, 0).getDate()
  return Array.from({ length: count }, (_, dayIndex) => ({
    number: dayIndex + 1,
    value: localDate(new Date(year, index, dayIndex + 1)),
  }))
})

function toggle() {
  if (!open.value) {
    today.value = localDate()
    const current = new Date((date.value || today.value) + 'T00:00:00')
    month.value = new Date(current.getFullYear(), current.getMonth(), 1)
  }
  open.value = !open.value
}

function moveMonth(offset) {
  month.value = new Date(month.value.getFullYear(), month.value.getMonth() + offset, 1)
}

function choose(value) {
  date.value = value
  open.value = false
  trigger.value?.focus()
}

function onEscape(event) {
  if (!open.value) return
  event.stopPropagation()
  open.value = false
  trigger.value?.focus()
}

function closeOutside(event) {
  if (open.value && !root.value?.contains(event.target)) open.value = false
}

watch(() => props.disabled, disabled => { if (disabled) open.value = false })
onMounted(() => {
  document.addEventListener('pointerdown', closeOutside)
  document.addEventListener('focusin', closeOutside)
})
onBeforeUnmount(() => {
  document.removeEventListener('pointerdown', closeOutside)
  document.removeEventListener('focusin', closeOutside)
})
</script>

<style scoped>
.date-trigger { display: flex; align-items: center; justify-content: space-between; gap: var(--space-8); font: inherit; font-size: var(--button-font-size); cursor: pointer; }
.date-trigger:disabled { cursor: not-allowed; opacity: .5; }
.date-trigger svg, .date-placeholder { color: var(--text-muted); }
.date-calendar { max-width: 20rem; margin-top: var(--space-4); padding: var(--space-8); border: 1px solid var(--border-muted); border-radius: var(--radius-control); background: var(--surface-raised); }
.date-calendar-heading, .date-calendar-actions { display: flex; align-items: center; justify-content: space-between; gap: var(--space-4); font-size: 12px; }
.date-calendar-actions { justify-content: flex-end; margin-top: var(--space-8); }
.date-calendar-days { display: grid; grid-template-columns: repeat(7, minmax(0, 1fr)); margin-top: var(--space-4); text-align: center; color: var(--text-secondary); font-size: 11px; }
.date-calendar-days > span { padding: var(--space-4) 0; }
.date-day { min-height: 28px; padding: 0; border: 0; border-radius: var(--radius-control); background: transparent; color: var(--text-primary); font: inherit; cursor: pointer; }
.date-day:hover { background: var(--surface-hover); }
.date-day:focus-visible { outline: 2px solid var(--focus); outline-offset: -2px; }
.date-day[aria-current="date"] { font-weight: 700; }
.date-day[aria-pressed="true"] { background: var(--action-primary); color: var(--action-contrast); }
</style>
