<script setup lang="ts">
export interface UiInputProps {
  modelValue?: string | number
  placeholder?: string
  type?: 'text' | 'number' | 'password' | 'search'
  size?: 'sm' | 'md'
  align?: 'left' | 'center' | 'right'
  mono?: boolean
  readonly?: boolean
  disabled?: boolean
  invalid?: boolean
  id?: string
  ariaLabel?: string
}

withDefaults(defineProps<UiInputProps>(), {
  modelValue: '',
  placeholder: '',
  type: 'text',
  size: 'md',
  align: 'left',
  mono: false,
  readonly: false,
  disabled: false,
  invalid: false,
  id: undefined,
  ariaLabel: undefined,
})

const emit = defineEmits<{
  'update:modelValue': [value: string]
  focus: [event: FocusEvent]
  blur: [event: FocusEvent]
  keydown: [event: KeyboardEvent]
}>()

function onInput(event: Event) {
  const target = event.target as HTMLInputElement
  emit('update:modelValue', target.value)
}
</script>

<template>
  <div
    class="ae-input"
    :class="[
      `is-${size}`,
      `is-align-${align}`,
      {
        'is-mono': mono,
        'is-disabled': disabled,
        'is-readonly': readonly,
        'is-invalid': invalid,
        'has-prefix': !!$slots.prefix,
        'has-suffix': !!$slots.suffix,
      },
    ]"
  >
    <span v-if="$slots.prefix" class="ae-input__prefix">
      <slot name="prefix" />
    </span>
    <input
      :id="id"
      class="ae-input__control"
      :type="type"
      :value="modelValue"
      :placeholder="placeholder"
      :readonly="readonly"
      :disabled="disabled"
      :aria-label="ariaLabel"
      :aria-invalid="invalid || undefined"
      @input="onInput"
      @focus="$emit('focus', $event)"
      @blur="$emit('blur', $event)"
      @keydown="$emit('keydown', $event)"
    />
    <span v-if="$slots.suffix" class="ae-input__suffix">
      <slot name="suffix" />
    </span>
  </div>
</template>

<style scoped>
.ae-input {
  position: relative;
  display: flex;
  align-items: center;
  gap: 6px;
  width: 100%;
  height: 34px;
  padding: 0 11px;
  box-sizing: border-box;
  border-radius: var(--ae-r-sm);
  background-color: var(--ae-input-well);
  border: 1px solid rgba(255, 255, 255, 0.09);
  overflow: hidden;
  transition:
    background-color var(--ae-dur-fast) var(--ae-ease),
    border-color var(--ae-dur-fast) var(--ae-ease),
    box-shadow var(--ae-dur-fast) var(--ae-ease);
}

.ae-input.is-sm {
  height: 30px;
  padding: 0 9px;
}

.ae-input.has-suffix {
  padding-right: 4px;
}

.ae-input.has-prefix {
  padding-left: 9px;
}

.ae-input:hover:not(.is-disabled) {
  background-color: var(--ae-input-well-hover);
  border-color: rgba(255, 255, 255, 0.16);
}

.ae-input:focus-within:not(.is-disabled) {
  background-color: var(--ae-input-well-focus);
  border-color: var(--ae-accent-border);
  box-shadow: 0 0 0 2px var(--ae-accent-soft);
}

.ae-input.is-invalid,
.ae-input.is-invalid:hover:not(.is-disabled) {
  border-color: var(--ae-danger-border);
}

.ae-input.is-invalid:focus-within:not(.is-disabled) {
  border-color: var(--ae-danger-border);
  box-shadow: 0 0 0 2px var(--ae-danger-soft);
}

.ae-input.is-disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.ae-input input.ae-input__control {
  flex: 1 1 auto;
  min-width: 0;
  height: 100%;
  margin: 0;
  padding: 0 !important;
  border: 0 !important;
  border-radius: 0 !important;
  outline: none !important;
  box-shadow: none !important;
  background: transparent !important;
  color: var(--ae-text-primary);
  font-family: var(--ae-font-sans);
  font-size: var(--ae-text-base);
  line-height: normal;
}

.ae-input input.ae-input__control:focus,
.ae-input input.ae-input__control:focus-visible {
  border: 0 !important;
  outline: none !important;
  box-shadow: none !important;
  background: transparent !important;
}

.ae-input.is-align-left input.ae-input__control {
  text-align: left;
}

.ae-input.is-align-center input.ae-input__control {
  text-align: center;
}

.ae-input.is-align-right input.ae-input__control {
  text-align: right;
}

.ae-input.is-mono input.ae-input__control {
  font-family: var(--ae-font-mono);
  font-size: 12.5px;
  font-variant-numeric: tabular-nums;
}

.ae-input input.ae-input__control::placeholder {
  color: var(--ae-text-tertiary);
  line-height: normal;
}

.ae-input input.ae-input__control:disabled {
  cursor: not-allowed;
}

.ae-input__prefix,
.ae-input__suffix {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  color: var(--ae-text-secondary);
}
</style>
