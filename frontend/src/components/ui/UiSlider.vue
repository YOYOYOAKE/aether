<script setup lang="ts">
import { computed, ref } from 'vue'

export interface UiSliderProps {
  modelValue: number
  min?: number
  max?: number
  step?: number
  marks?: number[]
  unit?: string
  block?: boolean
  disabled?: boolean
  ariaLabel?: string
}

const props = withDefaults(defineProps<UiSliderProps>(), {
  min: 0,
  max: 100,
  step: 1,
  marks: undefined,
  unit: undefined,
  block: false,
  disabled: false,
  ariaLabel: '滑块',
})

const emit = defineEmits<{
  'update:modelValue': [value: number]
  change: [value: number]
}>()

const inputRef = ref<HTMLInputElement | null>(null)
const isDragging = ref(false)

const clampedValue = computed(() => {
  const v = Number.isFinite(props.modelValue) ? props.modelValue : props.min
  return Math.min(props.max, Math.max(props.min, v))
})

const sortedMarks = computed<number[]>(() => {
  if (!props.marks || props.marks.length === 0) return []
  return [
    ...new Set(
      props.marks.filter((n) => Number.isFinite(n) && n >= props.min && n <= props.max),
    ),
  ].sort((a, b) => a - b)
})

const useMarks = computed(() => sortedMarks.value.length > 0)

function linearPercent(val: number): number {
  const span = props.max - props.min
  if (span <= 0) return 0
  return Math.min(100, Math.max(0, ((val - props.min) / span) * 100))
}

const percent = computed(() => linearPercent(clampedValue.value))

const markNodes = computed(() =>
  sortedMarks.value.map((val) => ({
    value: val,
    percent: linearPercent(val),
    passed: clampedValue.value >= val,
    active: clampedValue.value === val,
  })),
)

function applyMagneticSnap(raw: number): number {
  if (!useMarks.value) return raw
  const span = props.max - props.min
  const snapRadius = Math.max(2, Math.round(span * 0.012))
  let closest = raw
  let minDist = Infinity
  for (const m of sortedMarks.value) {
    const dist = Math.abs(raw - m)
    if (dist <= snapRadius && dist < minDist) {
      minDist = dist
      closest = m
    }
  }
  return closest
}

function onInput(event: Event) {
  const target = event.target as HTMLInputElement
  const raw = Number(target.value)
  if (!Number.isFinite(raw)) return
  emit('update:modelValue', applyMagneticSnap(raw))
}

function onChange(event: Event) {
  const target = event.target as HTMLInputElement
  const raw = Number(target.value)
  if (!Number.isFinite(raw)) return
  emit('change', applyMagneticSnap(raw))
}

function onKeydown(event: KeyboardEvent) {
  if (props.disabled) return
  let delta = 0
  if (event.key === 'ArrowLeft' || event.key === 'ArrowDown') {
    delta = -props.step
  } else if (event.key === 'ArrowRight' || event.key === 'ArrowUp') {
    delta = props.step
  } else {
    return
  }

  event.preventDefault()
  const next = Math.min(props.max, Math.max(props.min, clampedValue.value + delta))
  if (next !== clampedValue.value) {
    emit('update:modelValue', next)
    emit('change', next)
  }
}

function selectMark(val: number) {
  if (props.disabled) return
  emit('update:modelValue', val)
  emit('change', val)
  inputRef.value?.focus({ preventScroll: true })
}
</script>

<template>
  <div
    class="ae-slider"
    :class="{
      'is-disabled': disabled,
      'is-dragging': isDragging,
      'has-marks': useMarks,
      'is-block': block,
    }"
  >
    <div class="ae-slider__main">
      <div class="ae-slider__track-wrap">
        <div class="ae-slider__rail" aria-hidden="true">
          <div class="ae-slider__fill" :style="{ width: `${percent}%` }" />
        </div>
        <span
          v-for="node in markNodes"
          :key="`dot-${node.value}`"
          class="ae-slider__dot"
          :class="{ 'is-passed': node.passed, 'is-active': node.active }"
          :style="{ left: `${node.percent}%` }"
          aria-hidden="true"
        />
        <div class="ae-slider__thumb" :style="{ left: `${percent}%` }" aria-hidden="true" />
        <input
          ref="inputRef"
          class="ae-slider__input"
          type="range"
          :min="min"
          :max="max"
          :step="step"
          :value="clampedValue"
          :disabled="disabled"
          :aria-label="ariaLabel"
          @pointerdown="isDragging = true"
          @pointerup="isDragging = false"
          @pointercancel="isDragging = false"
          @blur="isDragging = false"
          @input="onInput"
          @change="onChange"
          @keydown="onKeydown"
        />
      </div>

      <div v-if="useMarks" class="ae-slider__marks">
        <button
          v-for="node in markNodes"
          :key="`lbl-${node.value}`"
          type="button"
          class="ae-slider__mark-btn mono"
          :class="{ 'is-active': node.active }"
          :style="{ left: `${node.percent}%` }"
          :disabled="disabled"
          tabindex="-1"
          @click="selectMark(node.value)"
        >
          {{ node.value }}
        </button>
      </div>
    </div>

    <span class="ae-slider__value mono">
      {{ clampedValue }}<span v-if="unit" class="ae-slider__unit">{{ unit }}</span>
    </span>
  </div>
</template>

<style scoped>
.ae-slider {
  display: inline-flex;
  align-items: center;
  gap: 14px;
  width: 360px;
  max-width: 100%;
  user-select: none;
}

.ae-slider.is-block {
  display: flex;
  width: 100%;
}

.ae-slider.has-marks {
  align-items: flex-start;
}

.ae-slider.is-disabled {
  pointer-events: none;
}

.ae-slider__main {
  flex: 1 1 auto;
  min-width: 0;
  display: flex;
  flex-direction: column;
  padding: 0 9px;
  box-sizing: border-box;
}

.ae-slider__track-wrap {
  position: relative;
  width: 100%;
  height: 22px;
  display: flex;
  align-items: center;
}

.ae-slider__rail {
  position: relative;
  width: 100%;
  height: 4px;
  border-radius: var(--ae-r-pill);
  background-color: rgba(255, 255, 255, 0.14);
  overflow: hidden;
  pointer-events: none;
}

.ae-slider.is-disabled .ae-slider__rail {
  background-color: rgba(255, 255, 255, 0.08);
}

.ae-slider__fill {
  height: 100%;
  border-radius: inherit;
  background-color: var(--ae-accent);
}

.ae-slider.is-disabled .ae-slider__fill {
  background-color: rgba(216, 224, 238, 0.24);
}

.ae-slider__dot {
  position: absolute;
  top: 50%;
  width: 5px;
  height: 5px;
  border-radius: 50%;
  transform: translate(-50%, -50%);
  background-color: rgba(255, 255, 255, 0.24);
  pointer-events: none;
  transition: background-color var(--ae-dur-fast) var(--ae-ease);
}

.ae-slider__dot.is-passed {
  background-color: var(--ae-accent);
}

.ae-slider.is-disabled .ae-slider__dot {
  background-color: rgba(255, 255, 255, 0.14);
}

/* WinUI 3 Fluent Dark Concentric Thumb (100% opaque outer shell + dynamic inner core) */
.ae-slider__thumb {
  position: absolute;
  top: 50%;
  z-index: 2;
  width: 18px;
  height: 18px;
  border-radius: 50%;
  transform: translate(-50%, -50%);
  background-color: #2b3242;
  border: 1px solid rgba(255, 255, 255, 0.15);
  box-shadow: 0 2px 6px rgba(0, 0, 0, 0.42);
  display: flex;
  align-items: center;
  justify-content: center;
  pointer-events: none;
  transition:
    border-color var(--ae-dur-fast) var(--ae-ease),
    box-shadow var(--ae-dur-fast) var(--ae-ease),
    background-color var(--ae-dur-fast) var(--ae-ease);
}

.ae-slider__thumb::after {
  content: '';
  width: 10px;
  height: 10px;
  border-radius: 50%;
  background-color: var(--ae-accent);
  transition:
    transform var(--ae-dur-fast) var(--ae-ease),
    background-color var(--ae-dur-fast) var(--ae-ease);
}

.ae-slider:hover:not(.is-disabled) .ae-slider__thumb {
  border-color: rgba(255, 255, 255, 0.24);
}

.ae-slider:hover:not(.is-disabled) .ae-slider__thumb::after {
  transform: scale(1.18);
  background-color: var(--ae-accent-hover);
}

.ae-slider.is-dragging:not(.is-disabled) .ae-slider__thumb::after {
  transform: scale(0.84);
  background-color: var(--ae-accent-pressed);
}

.ae-slider:focus-within:not(.is-disabled) .ae-slider__thumb {
  border-color: var(--ae-accent-border);
  box-shadow: 0 0 0 3px var(--ae-accent-soft), 0 2px 6px rgba(0, 0, 0, 0.42);
}

.ae-slider.is-disabled .ae-slider__thumb {
  background-color: #222836;
  border-color: rgba(255, 255, 255, 0.08);
  box-shadow: none;
}

.ae-slider.is-disabled .ae-slider__thumb::after {
  background-color: rgba(216, 224, 238, 0.30);
}

.ae-slider__input {
  position: absolute;
  inset: 0;
  z-index: 3;
  width: 100%;
  height: 100%;
  margin: 0;
  padding: 0;
  opacity: 0;
  cursor: pointer;
  appearance: none;
  -webkit-appearance: none;
}

.ae-slider__input:disabled {
  cursor: not-allowed;
}

.ae-slider__marks {
  position: relative;
  width: 100%;
  height: 18px;
  margin-top: 2px;
}

.ae-slider__mark-btn {
  position: absolute;
  top: 0;
  transform: translateX(-50%);
  appearance: none;
  border: none;
  background: transparent;
  padding: 1px 1px;
  margin: 0;
  font-size: 10px;
  line-height: 1.2;
  color: rgba(188, 200, 220, 0.52);
  cursor: pointer;
  white-space: nowrap;
  transition: color var(--ae-dur-fast) var(--ae-ease);
}

.ae-slider__mark-btn:hover:not(:disabled) {
  color: var(--ae-text-primary);
}

.ae-slider__mark-btn.is-active {
  color: var(--ae-accent);
  font-weight: 600;
}

.ae-slider.is-disabled .ae-slider__mark-btn {
  color: var(--ae-text-disabled);
  cursor: not-allowed;
}

.ae-slider__value {
  min-width: 60px;
  height: 22px;
  display: inline-flex;
  align-items: center;
  justify-content: flex-end;
  text-align: right;
  font-size: var(--ae-text-base);
  font-weight: 600;
  color: var(--ae-text-primary);
  white-space: nowrap;
  flex-shrink: 0;
}

.ae-slider.is-disabled .ae-slider__value {
  color: var(--ae-text-disabled);
}

.ae-slider__unit {
  margin-left: 3px;
  font-size: var(--ae-text-xs);
  font-weight: 500;
  color: var(--ae-text-tertiary);
}
</style>
