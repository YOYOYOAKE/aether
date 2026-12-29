<script setup lang="ts">
export interface UiButtonProps {
  variant?: 'accent' | 'glass' | 'subtle' | 'ghost' | 'danger'
  size?: 'sm' | 'md' | 'lg'
  pill?: boolean
  iconOnly?: boolean
  loading?: boolean
  disabled?: boolean
  opticalRim?: boolean
  type?: 'button' | 'submit' | 'reset'
}

const props = withDefaults(defineProps<UiButtonProps>(), {
  variant: 'subtle',
  size: 'md',
  pill: false,
  iconOnly: false,
  loading: false,
  disabled: false,
  opticalRim: false,
  type: 'button',
})

const emit = defineEmits<{
  click: [event: MouseEvent]
}>()

function onClick(event: MouseEvent) {
  if (props.disabled || props.loading) return
  emit('click', event)
}
</script>

<template>
  <button
    :type="type"
    class="ae-btn"
    :class="[
      `ae-btn--${variant}`,
      `ae-btn--${size}`,
      {
        'is-pill': pill,
        'is-icon-only': iconOnly,
        'is-loading': loading,
        'has-optical-rim': opticalRim,
      },
    ]"
    :disabled="disabled || loading"
    :aria-busy="loading || undefined"
    @click="onClick"
  >
    <span v-if="loading" class="ae-btn__spinner" aria-hidden="true">
      <svg viewBox="0 0 16 16" fill="none">
        <circle cx="8" cy="8" r="6" stroke="currentColor" stroke-opacity="0.24" stroke-width="1.8" />
        <path
          d="M14 8a6 6 0 0 0-6-6"
          stroke="currentColor"
          stroke-width="1.8"
          stroke-linecap="round"
        />
      </svg>
    </span>
    <span class="ae-btn__content" :class="{ 'is-dimmed': loading }">
      <slot />
    </span>
  </button>
</template>

<style scoped>
.ae-btn {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 7px;
  box-sizing: border-box;
  margin: 0;
  font-family: var(--ae-font-sans);
  font-size: var(--ae-text-base);
  font-weight: 500;
  line-height: 1;
  letter-spacing: 0.01em;
  white-space: nowrap;
  user-select: none;
  cursor: pointer;
  border-radius: var(--ae-r-sm);
  border: 1px solid transparent;
  transition:
    background-color var(--ae-dur-fast) var(--ae-ease),
    border-color var(--ae-dur-fast) var(--ae-ease),
    color var(--ae-dur-fast) var(--ae-ease),
    box-shadow var(--ae-dur-fast) var(--ae-ease),
    transform var(--ae-dur-fast) var(--ae-ease),
    opacity var(--ae-dur-fast) var(--ae-ease);
}

.ae-btn:focus-visible {
  outline: 2px solid var(--ae-accent);
  outline-offset: 2px;
}

.ae-btn:active:not(:disabled) {
  transform: scale(0.985);
}

.ae-btn:disabled {
  cursor: not-allowed;
  transform: none;
}

.ae-btn.is-loading:disabled {
  cursor: progress;
}

/* Sizes */
.ae-btn--sm {
  height: 30px;
  padding: 0 11px;
  font-size: var(--ae-text-sm);
}

.ae-btn--md {
  height: 36px;
  padding: 0 15px;
  font-size: var(--ae-text-base);
}

.ae-btn--lg {
  height: 44px;
  padding: 0 20px;
  font-size: var(--ae-text-md);
  font-weight: 600;
}

.ae-btn.is-pill {
  border-radius: var(--ae-r-pill);
}

.ae-btn.is-icon-only {
  padding: 0;
}
.ae-btn--sm.is-icon-only {
  width: 30px;
}
.ae-btn--md.is-icon-only {
  width: 36px;
}
.ae-btn--lg.is-icon-only {
  width: 44px;
}

/* Variants */
.ae-btn--accent {
  background-color: var(--ae-accent);
  color: var(--ae-accent-ink);
  font-weight: 600;
  border-color: transparent;
  box-shadow: var(--ae-shadow-sm);
}
.ae-btn--accent:hover:not(:disabled) {
  background-color: var(--ae-accent-hover);
}
.ae-btn--accent:active:not(:disabled) {
  background-color: var(--ae-accent-pressed);
}
.ae-btn--accent:disabled:not(.is-loading) {
  background-color: var(--ae-accent-disabled-bg);
  backdrop-filter: var(--ae-blur-acrylic);
  -webkit-backdrop-filter: var(--ae-blur-acrylic);
  border-color: var(--ae-accent-disabled-border);
  color: var(--ae-accent-disabled-ink);
  box-shadow: none;
}

.ae-btn--glass {
  background-color: var(--ae-control-fill);
  backdrop-filter: var(--ae-blur-acrylic);
  -webkit-backdrop-filter: var(--ae-blur-acrylic);
  border-color: rgba(255, 255, 255, 0.04);
  box-shadow: var(--ae-shadow-sm);
  color: var(--ae-text-primary);
}
.ae-btn--glass:hover:not(:disabled) {
  background-color: var(--ae-control-fill-hover);
  border-color: var(--ae-border-default);
}
.ae-btn--glass:active:not(:disabled) {
  background-color: var(--ae-control-fill-active);
}
.ae-btn--glass:disabled:not(.is-loading) {
  border-color: var(--ae-border-subtle);
  color: var(--ae-text-disabled);
}

.ae-btn--subtle {
  background-color: var(--ae-control-fill);
  border-color: transparent;
  box-shadow: none;
  color: var(--ae-text-primary);
}
.ae-btn--subtle:hover:not(:disabled) {
  background-color: var(--ae-control-fill-hover);
}
.ae-btn--subtle:active:not(:disabled) {
  background-color: var(--ae-control-fill-active);
}
.ae-btn--subtle:disabled:not(.is-loading) {
  background-color: var(--ae-control-fill-disabled);
  color: var(--ae-text-disabled);
}

.ae-btn--ghost {
  background-color: transparent;
  border-color: transparent;
  color: var(--ae-text-secondary);
}
.ae-btn--ghost:hover:not(:disabled) {
  background-color: var(--ae-control-fill);
  color: var(--ae-text-primary);
}
.ae-btn--ghost:active:not(:disabled) {
  background-color: var(--ae-control-fill-active);
}
.ae-btn--ghost:disabled:not(.is-loading) {
  background-color: transparent;
  color: var(--ae-text-disabled);
}

.ae-btn--danger {
  background-color: var(--ae-danger-soft);
  border-color: rgba(217, 106, 106, 0.18);
  box-shadow: none;
  color: #f3a6a6;
}
.ae-btn--danger:hover:not(:disabled) {
  background-color: rgba(217, 106, 106, 0.24);
  border-color: rgba(217, 106, 106, 0.32);
  color: #fad0d0;
}
.ae-btn--danger:active:not(:disabled) {
  background-color: rgba(217, 106, 106, 0.30);
}
.ae-btn--danger:disabled:not(.is-loading) {
  background-color: var(--ae-danger-disabled-bg);
  border-color: var(--ae-danger-disabled-border);
  color: var(--ae-danger-disabled-ink);
}

/* Optional restrained Newton's Rings 1px perimeter interference rim */
.ae-btn.has-optical-rim::before {
  content: '';
  position: absolute;
  inset: -1px;
  border-radius: inherit;
  padding: 1px;
  background: var(--ae-optical-shimmer);
  opacity: 0.56;
  pointer-events: none;
  -webkit-mask:
    linear-gradient(#fff 0 0) content-box,
    linear-gradient(#fff 0 0);
  -webkit-mask-composite: xor;
  mask-composite: exclude;
  transition: opacity var(--ae-dur-base) var(--ae-ease);
}

.ae-btn.has-optical-rim:hover:not(:disabled)::before {
  opacity: 0.85;
}

.ae-btn__content {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 7px;
}

.ae-btn__content :deep(svg) {
  width: 15px;
  height: 15px;
  flex-shrink: 0;
}

.ae-btn__content.is-dimmed {
  opacity: 0.72;
}

.ae-btn__spinner {
  display: inline-flex;
  width: 14px;
  height: 14px;
  animation: ae-spin 0.8s linear infinite;
}

.ae-btn__spinner svg {
  width: 14px;
  height: 14px;
}
</style>
