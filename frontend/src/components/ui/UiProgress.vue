<script setup lang="ts">
import { computed } from 'vue'

export interface UiProgressProps {
  value?: number
  indeterminate?: boolean
  optical?: boolean
  tone?: 'accent' | 'ok' | 'warn' | 'danger'
  size?: 'sm' | 'md'
  label?: string
  showValue?: boolean
}

const props = withDefaults(defineProps<UiProgressProps>(), {
  value: 0,
  indeterminate: false,
  optical: false,
  tone: 'accent',
  size: 'md',
  label: undefined,
  showValue: false,
})

const clamped = computed(() => Math.max(0, Math.min(100, props.value)))
</script>

<template>
  <div class="ae-progress" :class="[`ae-progress--${size}`]">
    <div v-if="label || showValue" class="ae-progress__header">
      <span v-if="label" class="ae-progress__label">{{ label }}</span>
      <span v-if="showValue && !indeterminate" class="ae-progress__value">{{ Math.round(clamped) }}%</span>
    </div>
    <div
      class="ae-progress__track"
      role="progressbar"
      :aria-valuemin="0"
      :aria-valuemax="100"
      :aria-valuenow="indeterminate ? undefined : Math.round(clamped)"
      :aria-label="label || '进度'"
    >
      <div
        class="ae-progress__fill"
        :class="[
          `is-${tone}`,
          {
            'is-indeterminate': indeterminate,
            'is-optical': optical,
          },
        ]"
        :style="indeterminate ? undefined : { width: `${clamped}%` }"
      />
    </div>
  </div>
</template>

<style scoped>
.ae-progress {
  display: flex;
  flex-direction: column;
  gap: 6px;
  width: 100%;
  box-sizing: border-box;
  font-family: var(--ae-font-sans);
}

.ae-progress__header {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 8px;
}

.ae-progress__label {
  font-size: var(--ae-text-sm);
  color: var(--ae-text-secondary);
}

.ae-progress__value {
  font-family: var(--ae-font-mono);
  font-size: var(--ae-text-xs);
  font-variant-numeric: tabular-nums;
  color: var(--ae-text-tertiary);
}

.ae-progress__track {
  position: relative;
  width: 100%;
  overflow: hidden;
  border-radius: var(--ae-r-pill);
  background-color: rgba(255, 255, 255, 0.08);
}

.ae-progress--sm .ae-progress__track {
  height: 4px;
}

.ae-progress--md .ae-progress__track {
  height: 6px;
}

.ae-progress__fill {
  height: 100%;
  border-radius: var(--ae-r-pill);
  transition: width var(--ae-dur-slow) var(--ae-ease);
}

.ae-progress__fill.is-accent {
  background-color: var(--ae-accent);
}

.ae-progress__fill.is-ok {
  background-color: var(--ae-ok);
}

.ae-progress__fill.is-warn {
  background-color: var(--ae-warn);
}

.ae-progress__fill.is-danger {
  background-color: var(--ae-danger);
}

.ae-progress__fill.is-optical {
  background: var(--ae-optical-shimmer);
}

.ae-progress__fill.is-indeterminate {
  width: 38%;
  animation: ae-indeterminate 1.45s cubic-bezier(0.4, 0, 0.2, 1) infinite;
}
</style>
