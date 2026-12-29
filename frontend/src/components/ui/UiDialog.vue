<script setup lang="ts">
import { onBeforeUnmount, watch } from 'vue'

export interface UiDialogProps {
  open: boolean
  width?: string
  maxHeight?: string
  title?: string
  subtitle?: string
  noPadding?: boolean
  closeOnBackdrop?: boolean
  showClose?: boolean
  teleportTo?: string | false
}

const props = withDefaults(defineProps<UiDialogProps>(), {
  width: '680px',
  maxHeight: 'min(84vh, 600px)',
  title: undefined,
  subtitle: undefined,
  noPadding: false,
  closeOnBackdrop: true,
  showClose: true,
  teleportTo: 'body',
})

const emit = defineEmits<{
  close: []
  'update:open': [value: boolean]
}>()

function requestClose() {
  emit('update:open', false)
  emit('close')
}

function onBackdropClick(event: MouseEvent) {
  if (!props.closeOnBackdrop) return
  if (event.target === event.currentTarget) {
    requestClose()
  }
}

function onKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape' && props.open) {
    event.stopPropagation()
    requestClose()
  }
}

watch(
  () => props.open,
  (isOpen) => {
    if (isOpen) {
      window.addEventListener('keydown', onKeydown)
    } else {
      window.removeEventListener('keydown', onKeydown)
    }
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKeydown)
})
</script>

<template>
  <Teleport :to="teleportTo || 'body'" :disabled="teleportTo === false">
    <Transition name="ae-dialog">
      <div
        v-if="open"
        class="ae-dialog-backdrop"
        role="presentation"
        @mousedown="onBackdropClick"
      >
        <div
          class="ae-dialog"
          role="dialog"
          aria-modal="true"
          :aria-label="title || '对话框'"
          :style="{ width, maxHeight }"
        >
          <header v-if="title || $slots.header || showClose" class="ae-dialog__header">
            <slot name="header">
              <div class="ae-dialog__heading">
                <h2 v-if="title" class="ae-dialog__title">{{ title }}</h2>
                <p v-if="subtitle" class="ae-dialog__subtitle">{{ subtitle }}</p>
              </div>
            </slot>
            <button
              v-if="showClose"
              type="button"
              class="ae-dialog__close"
              aria-label="关闭"
              @click="requestClose"
            >
              <svg viewBox="0 0 16 16" fill="none" aria-hidden="true">
                <path
                  d="M4 4l8 8M12 4l-8 8"
                  stroke="currentColor"
                  stroke-width="1.5"
                  stroke-linecap="round"
                />
              </svg>
            </button>
          </header>

          <div class="ae-dialog__body" :class="{ 'is-no-pad': noPadding }">
            <slot />
          </div>

          <footer v-if="$slots.footer" class="ae-dialog__footer">
            <slot name="footer" />
          </footer>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.ae-dialog-backdrop {
  position: fixed;
  inset: 0;
  z-index: 150;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px;
  box-sizing: border-box;
  background-color: var(--ae-scrim);
  backdrop-filter: blur(6px);
  -webkit-backdrop-filter: blur(6px);
}

.ae-dialog {
  display: flex;
  flex-direction: column;
  max-width: calc(100vw - 40px);
  box-sizing: border-box;
  overflow: hidden;
  border-radius: var(--ae-r-lg);
  background-color: var(--ae-acrylic-strong);
  backdrop-filter: var(--ae-blur-strong);
  -webkit-backdrop-filter: var(--ae-blur-strong);
  border: 1px solid var(--ae-border-default);
  box-shadow: var(--ae-shadow-elevated);
  color: var(--ae-text-primary);
  font-family: var(--ae-font-sans);
}

.ae-dialog__header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 16px 18px 14px 20px;
  border-bottom: 1px solid var(--ae-border-subtle);
  flex-shrink: 0;
}

.ae-dialog__heading {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.ae-dialog__title {
  margin: 0;
  font-size: var(--ae-text-xl);
  font-weight: 600;
  line-height: 1.25;
  color: var(--ae-text-primary);
  letter-spacing: -0.01em;
}

.ae-dialog__subtitle {
  margin: 0;
  font-size: var(--ae-text-sm);
  color: var(--ae-text-tertiary);
}

.ae-dialog__close {
  appearance: none;
  border: none;
  margin: 0;
  width: 30px;
  height: 30px;
  flex-shrink: 0;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  border-radius: var(--ae-r-sm);
  background: transparent;
  color: var(--ae-text-secondary);
  cursor: pointer;
  transition:
    background-color var(--ae-dur-fast) var(--ae-ease),
    color var(--ae-dur-fast) var(--ae-ease);
}

.ae-dialog__close:hover {
  background-color: var(--ae-acrylic-subtle-hover);
  color: var(--ae-text-primary);
}

.ae-dialog__close:focus-visible {
  outline: 2px solid var(--ae-accent);
  outline-offset: -2px;
}

.ae-dialog__close svg {
  width: 14px;
  height: 14px;
}

.ae-dialog__body {
  flex: 1 1 auto;
  min-height: 0;
  overflow-y: auto;
  padding: 20px;
}

.ae-dialog__body.is-no-pad {
  padding: 0;
  display: flex;
  flex-direction: column;
}

.ae-dialog__footer {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 10px;
  padding: 13px 20px;
  border-top: 1px solid var(--ae-border-subtle);
  flex-shrink: 0;
}

/* Transition */
.ae-dialog-enter-active,
.ae-dialog-leave-active {
  transition: opacity var(--ae-dur-base) var(--ae-ease);
}

.ae-dialog-enter-active .ae-dialog,
.ae-dialog-leave-active .ae-dialog {
  transition:
    transform var(--ae-dur-base) var(--ae-ease-fluent),
    opacity var(--ae-dur-base) var(--ae-ease);
}

.ae-dialog-enter-from,
.ae-dialog-leave-to {
  opacity: 0;
}

.ae-dialog-enter-from .ae-dialog,
.ae-dialog-leave-to .ae-dialog {
  opacity: 0;
  transform: scale(0.97) translateY(6px);
}
</style>
