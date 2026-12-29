<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'

export interface UiSelectOption {
  value: string | number
  label: string
  disabled?: boolean
}

export interface UiSelectProps {
  modelValue?: string | number
  options: UiSelectOption[]
  placeholder?: string
  disabled?: boolean
  id?: string
  ariaLabel?: string
}

const props = withDefaults(defineProps<UiSelectProps>(), {
  modelValue: '',
  placeholder: undefined,
  disabled: false,
  id: undefined,
  ariaLabel: undefined,
})

const emit = defineEmits<{
  'update:modelValue': [value: string]
  change: [value: string]
}>()

const triggerRef = ref<HTMLButtonElement | null>(null)
const menuRef = ref<HTMLDivElement | null>(null)

const isOpen = ref(false)
const highlightedIndex = ref(-1)
const placement = ref<'bottom' | 'top'>('bottom')
const inheritedGame = ref<string | undefined>(undefined)

const menuStyle = ref<Record<string, string>>({})

const selectedOption = computed(() =>
  props.options.find((opt) => String(opt.value) === String(props.modelValue)),
)

const displayLabel = computed(() => selectedOption.value?.label ?? props.placeholder ?? '')

const isPlaceholder = computed(() => !selectedOption.value && !!props.placeholder)

const listboxId = `ae-select-list-${Math.random().toString(36).slice(2, 9)}`

function findFirstEnabledIndex(): number {
  return props.options.findIndex((opt) => !opt.disabled)
}

function findLastEnabledIndex(): number {
  for (let i = props.options.length - 1; i >= 0; i -= 1) {
    if (!props.options[i]?.disabled) return i
  }
  return -1
}

function findSelectedIndex(): number {
  return props.options.findIndex(
    (opt) => !opt.disabled && String(opt.value) === String(props.modelValue),
  )
}

function moveHighlight(delta: 1 | -1) {
  const len = props.options.length
  if (len === 0) return
  let idx = highlightedIndex.value
  for (let step = 0; step < len; step += 1) {
    idx = (idx + delta + len) % len
    if (!props.options[idx]?.disabled) {
      highlightedIndex.value = idx
      scrollOptionIntoView(idx)
      return
    }
  }
}

function scrollOptionIntoView(index: number) {
  nextTick(() => {
    const el = menuRef.value?.querySelector<HTMLElement>(`[data-option-index="${index}"]`)
    el?.scrollIntoView({ block: 'nearest' })
  })
}

function updatePosition() {
  const trigger = triggerRef.value
  if (!trigger) return

  const rect = trigger.getBoundingClientRect()
  const viewportW = window.innerWidth
  const viewportH = window.innerHeight
  const gap = 5
  const edgePadding = 8

  const measuredHeight = menuRef.value?.offsetHeight ?? 0
  const estimatedHeight = Math.min(260, Math.max(1, props.options.length) * 32 + 10)
  const menuHeight = measuredHeight > 0 ? Math.min(260, measuredHeight) : estimatedHeight

  const spaceBelow = viewportH - rect.bottom - edgePadding
  const spaceAbove = rect.top - edgePadding

  const flipUp = spaceBelow < menuHeight && spaceAbove > spaceBelow
  placement.value = flipUp ? 'top' : 'bottom'

  const width = Math.min(rect.width, viewportW - edgePadding * 2)
  const left = Math.max(edgePadding, Math.min(rect.left, viewportW - width - edgePadding))

  if (flipUp) {
    const maxHeight = Math.max(88, Math.min(260, spaceAbove - gap))
    menuStyle.value = {
      left: `${Math.round(left)}px`,
      bottom: `${Math.round(viewportH - rect.top + gap)}px`,
      width: `${Math.round(width)}px`,
      maxHeight: `${Math.round(maxHeight)}px`,
    }
  } else {
    const maxHeight = Math.max(88, Math.min(260, spaceBelow - gap))
    menuStyle.value = {
      left: `${Math.round(left)}px`,
      top: `${Math.round(rect.bottom + gap)}px`,
      width: `${Math.round(width)}px`,
      maxHeight: `${Math.round(maxHeight)}px`,
    }
  }
}

function openMenu() {
  if (props.disabled || isOpen.value) return
  inheritedGame.value =
    triggerRef.value?.closest('[data-game]')?.getAttribute('data-game') ?? undefined

  const selIdx = findSelectedIndex()
  highlightedIndex.value = selIdx >= 0 ? selIdx : findFirstEnabledIndex()
  updatePosition()
  isOpen.value = true

  nextTick(() => {
    updatePosition()
    if (highlightedIndex.value >= 0) {
      scrollOptionIntoView(highlightedIndex.value)
    }
  })
}

function closeMenu(restoreFocus = false) {
  if (!isOpen.value) return
  isOpen.value = false
  if (restoreFocus) {
    triggerRef.value?.focus()
  }
}

function toggleMenu() {
  if (props.disabled) return
  if (isOpen.value) {
    closeMenu()
  } else {
    openMenu()
  }
}

function selectOption(option: UiSelectOption) {
  if (option.disabled) return
  const nextVal = String(option.value)
  emit('update:modelValue', nextVal)
  emit('change', nextVal)
  closeMenu(true)
}

function onTriggerKeydown(event: KeyboardEvent) {
  if (props.disabled) return

  switch (event.key) {
    case 'ArrowDown': {
      event.preventDefault()
      if (!isOpen.value) {
        openMenu()
      } else {
        moveHighlight(1)
      }
      break
    }
    case 'ArrowUp': {
      event.preventDefault()
      if (!isOpen.value) {
        openMenu()
      } else {
        moveHighlight(-1)
      }
      break
    }
    case 'Home': {
      if (isOpen.value) {
        event.preventDefault()
        highlightedIndex.value = findFirstEnabledIndex()
        if (highlightedIndex.value >= 0) scrollOptionIntoView(highlightedIndex.value)
      }
      break
    }
    case 'End': {
      if (isOpen.value) {
        event.preventDefault()
        highlightedIndex.value = findLastEnabledIndex()
        if (highlightedIndex.value >= 0) scrollOptionIntoView(highlightedIndex.value)
      }
      break
    }
    case 'Enter':
    case ' ': {
      event.preventDefault()
      if (!isOpen.value) {
        openMenu()
      } else {
        const current = props.options[highlightedIndex.value]
        if (current && !current.disabled) {
          selectOption(current)
        } else {
          closeMenu(true)
        }
      }
      break
    }
    case 'Escape': {
      if (isOpen.value) {
        event.preventDefault()
        event.stopPropagation()
        closeMenu(true)
      }
      break
    }
    case 'Tab': {
      if (isOpen.value) {
        closeMenu(false)
      }
      break
    }
  }
}

function onDocumentPointerDown(event: PointerEvent) {
  const target = event.target as Node | null
  if (!target) return
  if (triggerRef.value?.contains(target) || menuRef.value?.contains(target)) {
    return
  }
  closeMenu(false)
}

function onWindowScroll(event: Event) {
  const target = event.target as Node | null
  if (target && menuRef.value?.contains(target)) {
    return
  }
  closeMenu(false)
}

function onWindowResize() {
  closeMenu(false)
}

function onDocumentKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape' && isOpen.value) {
    event.preventDefault()
    event.stopPropagation()
    closeMenu(true)
  }
}

function attachGlobalListeners() {
  document.addEventListener('pointerdown', onDocumentPointerDown, true)
  document.addEventListener('keydown', onDocumentKeydown, true)
  window.addEventListener('scroll', onWindowScroll, true)
  window.addEventListener('resize', onWindowResize)
}

function detachGlobalListeners() {
  document.removeEventListener('pointerdown', onDocumentPointerDown, true)
  document.removeEventListener('keydown', onDocumentKeydown, true)
  window.removeEventListener('scroll', onWindowScroll, true)
  window.removeEventListener('resize', onWindowResize)
}

watch(isOpen, (open) => {
  if (open) {
    attachGlobalListeners()
  } else {
    detachGlobalListeners()
  }
})

watch(
  () => props.disabled,
  (disabled) => {
    if (disabled && isOpen.value) {
      closeMenu(false)
    }
  },
)

onBeforeUnmount(() => {
  detachGlobalListeners()
})
</script>

<template>
  <div class="ae-select" :class="{ 'is-open': isOpen, 'is-disabled': disabled }">
    <button
      :id="id"
      ref="triggerRef"
      type="button"
      role="combobox"
      class="ae-select__trigger"
      :class="{ 'is-open': isOpen, 'is-placeholder': isPlaceholder }"
      :disabled="disabled"
      :aria-label="ariaLabel"
      :aria-expanded="isOpen"
      aria-haspopup="listbox"
      :aria-controls="listboxId"
      @click="toggleMenu"
      @keydown="onTriggerKeydown"
    >
      <span class="ae-select__value">{{ displayLabel }}</span>
      <span class="ae-select__chevron" :class="{ 'is-rotated': isOpen }" aria-hidden="true">
        <svg viewBox="0 0 16 16" fill="none">
          <path
            d="M4.25 6.25 8 10l3.75-3.75"
            stroke="currentColor"
            stroke-width="1.5"
            stroke-linecap="round"
            stroke-linejoin="round"
          />
        </svg>
      </span>
    </button>

    <Teleport to="body">
      <Transition :name="placement === 'top' ? 'ae-select-pop-up' : 'ae-select-pop-down'">
        <div
          v-if="isOpen"
          :id="listboxId"
          ref="menuRef"
          role="listbox"
          class="ae-select-menu"
          :data-game="inheritedGame"
          :style="menuStyle"
          :aria-label="ariaLabel || '下拉选项'"
        >
          <button
            v-for="(opt, index) in options"
            :key="String(opt.value)"
            type="button"
            role="option"
            class="ae-select-menu__option"
            :data-option-index="index"
            :class="{
              'is-selected': String(opt.value) === String(modelValue),
              'is-highlighted': index === highlightedIndex,
              'is-disabled': opt.disabled,
            }"
            :aria-selected="String(opt.value) === String(modelValue)"
            :disabled="opt.disabled"
            @mouseenter="!opt.disabled && (highlightedIndex = index)"
            @mousedown.prevent
            @click="selectOption(opt)"
          >
            <span class="ae-select-menu__label">{{ opt.label }}</span>
          </button>
        </div>
      </Transition>
    </Teleport>
  </div>
</template>

<style scoped>
.ae-select {
  position: relative;
  display: flex;
  width: 100%;
  box-sizing: border-box;
}

.ae-select.is-disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

/* Trigger Button — matches WinUI 3 UiInput geometry & bottom hairline */
.ae-select button.ae-select__trigger {
  position: relative;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  width: 100%;
  height: 36px;
  margin: 0;
  padding: 0 10px 0 11px;
  box-sizing: border-box;
  border-radius: var(--ae-r-sm);
  background-color: var(--ae-control-well);
  border: none;
  box-shadow: none;
  color: var(--ae-text-primary);
  font-family: var(--ae-font-sans);
  font-size: var(--ae-text-base);
  font-weight: 400;
  text-align: left;
  cursor: pointer;
  user-select: none;
  overflow: hidden;
  transition:
    background-color var(--ae-dur-fast) var(--ae-ease);
}

/* Signature WinUI 3 1.5px bottom hairline */
.ae-select button.ae-select__trigger::after {
  content: '';
  position: absolute;
  left: 0;
  right: 0;
  bottom: 0;
  height: 1.5px;
  background-color: var(--ae-border-control-bottom);
  pointer-events: none;
  transition:
    background-color var(--ae-dur-fast) var(--ae-ease),
    height var(--ae-dur-fast) var(--ae-ease);
}

.ae-select button.ae-select__trigger:hover:not(:disabled) {
  background-color: rgba(255, 255, 255, 0.095);
}

.ae-select button.ae-select__trigger:active:not(:disabled) {
  transform: none;
}

.ae-select button.ae-select__trigger:focus-visible,
.ae-select button.ae-select__trigger.is-open {
  outline: none;
  background-color: rgba(12, 16, 26, 0.62);
}

.ae-select button.ae-select__trigger:focus-visible::after,
.ae-select button.ae-select__trigger.is-open::after {
  height: 2px;
  background-color: var(--ae-accent);
}

.ae-select button.ae-select__trigger:disabled {
  cursor: not-allowed;
  opacity: 1;
}

.ae-select__value {
  flex: 1 1 auto;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  line-height: 1.25;
}

.ae-select button.ae-select__trigger.is-placeholder .ae-select__value {
  color: var(--ae-text-tertiary);
}

.ae-select__chevron {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 16px;
  height: 16px;
  flex-shrink: 0;
  color: var(--ae-text-secondary);
  transition:
    transform 160ms var(--ae-ease),
    color var(--ae-dur-fast) var(--ae-ease);
}

.ae-select__chevron.is-rotated {
  transform: rotate(180deg);
  color: var(--ae-text-primary);
}

.ae-select__chevron svg {
  width: 14px;
  height: 14px;
}

/* Custom Frosted Acrylic Popover Menu (Teleported to body) */
.ae-select-menu {
  position: fixed;
  z-index: 200;
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: 4px;
  box-sizing: border-box;
  overflow-y: auto;
  border-radius: 10px;
  background-color: var(--ae-acrylic-strong);
  backdrop-filter: var(--ae-blur-strong);
  -webkit-backdrop-filter: var(--ae-blur-strong);
  border: 1px solid var(--ae-border-default);
  box-shadow: var(--ae-shadow-lg);
  font-family: var(--ae-font-sans);
}

.ae-select-menu button.ae-select-menu__option {
  position: relative;
  display: flex;
  align-items: center;
  width: 100%;
  height: 32px;
  flex-shrink: 0;
  margin: 0;
  padding: 0 10px 0 12px;
  box-sizing: border-box;
  border: none;
  border-radius: 6px;
  background: transparent;
  box-shadow: none;
  color: var(--ae-text-secondary);
  font-family: var(--ae-font-sans);
  font-size: var(--ae-text-base);
  font-weight: 400;
  text-align: left;
  cursor: pointer;
  user-select: none;
  transition:
    background-color 120ms var(--ae-ease),
    color 120ms var(--ae-ease);
}

/* Signature WinUI 3 3px x 14px vertical pill accent indicator */
.ae-select-menu button.ae-select-menu__option::before {
  content: '';
  position: absolute;
  left: 3px;
  top: 50%;
  width: 3px;
  height: 14px;
  border-radius: var(--ae-r-pill);
  background-color: var(--ae-accent);
  transform: translateY(-50%) scaleY(0);
  opacity: 0;
  transition:
    transform 160ms var(--ae-ease-fluent),
    opacity 120ms var(--ae-ease);
}

.ae-select-menu button.ae-select-menu__option:hover:not(:disabled),
.ae-select-menu button.ae-select-menu__option.is-highlighted:not(:disabled) {
  background-color: rgba(255, 255, 255, 0.08);
  color: var(--ae-text-primary);
}

.ae-select-menu button.ae-select-menu__option.is-selected {
  background-color: rgba(255, 255, 255, 0.09);
  color: #f6f8ff;
  font-weight: 500;
}

.ae-select-menu button.ae-select-menu__option.is-selected.is-highlighted:not(:disabled),
.ae-select-menu button.ae-select-menu__option.is-selected:hover:not(:disabled) {
  background-color: rgba(255, 255, 255, 0.12);
}

.ae-select-menu button.ae-select-menu__option.is-selected::before {
  transform: translateY(-50%) scaleY(1);
  opacity: 1;
}

.ae-select-menu button.ae-select-menu__option:active:not(:disabled) {
  transform: none;
  background-color: rgba(255, 255, 255, 0.14);
}

.ae-select-menu button.ae-select-menu__option:focus-visible {
  outline: none;
}

.ae-select-menu button.ae-select-menu__option:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}

.ae-select-menu__label {
  flex: 1 1 auto;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  line-height: 1.25;
}

/* Crisp 140ms Enter / Leave Transitions */
.ae-select-pop-down-enter-active,
.ae-select-pop-down-leave-active,
.ae-select-pop-up-enter-active,
.ae-select-pop-up-leave-active {
  transition:
    opacity 140ms var(--ae-ease),
    transform 140ms var(--ae-ease-fluent);
}

.ae-select-pop-down-enter-from,
.ae-select-pop-down-leave-to {
  opacity: 0;
  transform: translateY(-4px) scale(0.985);
}

.ae-select-pop-up-enter-from,
.ae-select-pop-up-leave-to {
  opacity: 0;
  transform: translateY(4px) scale(0.985);
}
</style>
