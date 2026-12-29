<script setup lang="ts">
export interface UiSwitchProps {
  modelValue: boolean
  disabled?: boolean
  label?: string
  description?: string
  labelPosition?: 'left' | 'right'
}

const props = withDefaults(defineProps<UiSwitchProps>(), {
  disabled: false,
  label: undefined,
  description: undefined,
  labelPosition: 'right',
})

const emit = defineEmits<{
  'update:modelValue': [value: boolean]
}>()

function toggle() {
  if (props.disabled) return
  emit('update:modelValue', !props.modelValue)
}
</script>

<template>
  <button
    type="button"
    role="switch"
    class="ae-switch"
    :class="{
      'is-checked': modelValue,
      'is-disabled': disabled,
      'is-label-left': labelPosition === 'left',
    }"
    :aria-checked="modelValue"
    :disabled="disabled"
    @click="toggle"
  >
    <span class="ae-switch__track" aria-hidden="true">
      <span class="ae-switch__thumb" />
    </span>
    <span v-if="$slots.default || label" class="ae-switch__meta">
      <span class="ae-switch__label">
        <slot>{{ label }}</slot>
      </span>
      <span v-if="description" class="ae-switch__desc">{{ description }}</span>
    </span>
  </button>
</template>

<style scoped>
.ae-switch {
  appearance: none;
  border: none;
  padding: 0;
  margin: 0;
  background: transparent;
  display: inline-flex;
  align-items: center;
  gap: 10px;
  cursor: pointer;
  user-select: none;
  text-align: left;
  font-family: var(--ae-font-sans);
  color: var(--ae-text-primary);
}

.ae-switch.is-label-left {
  flex-direction: row-reverse;
}

.ae-switch:hover:not(:disabled),
.ae-switch:active:not(:disabled) {
  background: transparent;
  transform: none;
}

.ae-switch:focus-visible {
  outline: none;
}

.ae-switch:focus-visible .ae-switch__track {
  outline: 2px solid var(--ae-accent);
  outline-offset: 2px;
}

.ae-switch.is-disabled {
  cursor: not-allowed;
  opacity: 0.44;
}

/* Authentic WinUI 3 Dark Toggle Track (40x20px pill) */
.ae-switch__track {
  position: relative;
  display: inline-flex;
  align-items: center;
  width: 40px;
  height: 20px;
  flex-shrink: 0;
  box-sizing: border-box;
  border-radius: var(--ae-r-pill);
  background-color: transparent;
  border: 1px solid rgba(255, 255, 255, 0.52);
  transition:
    background-color var(--ae-dur-fast) var(--ae-ease),
    border-color var(--ae-dur-fast) var(--ae-ease);
}

.ae-switch:hover:not(:disabled) .ae-switch__track {
  background-color: rgba(255, 255, 255, 0.06);
  border-color: rgba(255, 255, 255, 0.68);
}

.ae-switch.is-checked .ae-switch__track {
  background-color: var(--ae-accent);
  border-color: transparent;
}

.ae-switch.is-checked:hover:not(:disabled) .ae-switch__track {
  background-color: var(--ae-accent-hover);
}

/* 12px Thumb with WinUI 3 subtle hover scale & active stretch */
.ae-switch__thumb {
  position: absolute;
  left: 3px;
  width: 12px;
  height: 12px;
  border-radius: var(--ae-r-pill);
  background-color: #e2e8f0;
  transition:
    transform var(--ae-dur-fast) var(--ae-ease-fluent),
    width var(--ae-dur-fast) var(--ae-ease),
    background-color var(--ae-dur-fast) var(--ae-ease);
}

.ae-switch:hover:not(:disabled) .ae-switch__thumb {
  transform: scale(1.08);
}

.ae-switch:active:not(:disabled) .ae-switch__thumb {
  width: 15px;
}

.ae-switch.is-checked .ae-switch__thumb {
  background-color: var(--ae-accent-ink);
  transform: translateX(20px);
}

.ae-switch.is-checked:hover:not(:disabled) .ae-switch__thumb {
  transform: translateX(20px) scale(1.08);
}

.ae-switch.is-checked:active:not(:disabled) .ae-switch__thumb {
  width: 15px;
  transform: translateX(17px);
}

.ae-switch__meta {
  display: inline-flex;
  flex-direction: column;
  gap: 2px;
}

.ae-switch__label {
  font-size: var(--ae-text-base);
  color: var(--ae-text-primary);
  line-height: 1.3;
}

.ae-switch__desc {
  font-size: var(--ae-text-sm);
  color: var(--ae-text-tertiary);
  line-height: 1.35;
}
</style>
