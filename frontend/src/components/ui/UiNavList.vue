<script setup lang="ts">
export interface UiNavItem {
  id: string
  label: string
  badge?: string
  disabled?: boolean
}

export interface UiNavListProps {
  items: UiNavItem[]
  modelValue: string
  ariaLabel?: string
}

withDefaults(defineProps<UiNavListProps>(), {
  ariaLabel: '导航列表',
})

const emit = defineEmits<{
  'update:modelValue': [id: string]
}>()

function select(item: UiNavItem) {
  if (item.disabled) return
  emit('update:modelValue', item.id)
}
</script>

<template>
  <nav class="ae-nav-list" :aria-label="ariaLabel">
    <button
      v-for="item in items"
      :key="item.id"
      type="button"
      class="ae-nav-list__item"
      :class="{
        'is-active': item.id === modelValue,
        'is-disabled': item.disabled,
      }"
      :disabled="item.disabled"
      :aria-current="item.id === modelValue ? 'page' : undefined"
      @click="select(item)"
    >
      <span v-if="$slots.icon" class="ae-nav-list__icon" aria-hidden="true">
        <slot name="icon" :item="item" :active="item.id === modelValue" />
      </span>
      <span class="ae-nav-list__label">{{ item.label }}</span>
      <span v-if="item.badge" class="ae-nav-list__badge">{{ item.badge }}</span>
    </button>
  </nav>
</template>

<style scoped>
.ae-nav-list {
  display: flex;
  flex-direction: column;
  gap: 3px;
  width: 100%;
  box-sizing: border-box;
}

.ae-nav-list__item {
  position: relative;
  display: flex;
  align-items: center;
  gap: 9px;
  width: 100%;
  height: 36px;
  padding: 0 12px 0 14px;
  margin: 0;
  border: none;
  border-radius: var(--ae-r-sm);
  background: transparent;
  color: var(--ae-text-secondary);
  font-family: var(--ae-font-sans);
  font-size: var(--ae-text-base);
  font-weight: 450;
  text-align: left;
  cursor: pointer;
  user-select: none;
  transition:
    background-color var(--ae-dur-fast) var(--ae-ease),
    color var(--ae-dur-fast) var(--ae-ease);
}

/* Signature WinUI 3 3px x 16px rounded vertical pill accent indicator */
.ae-nav-list__item::before {
  content: '';
  position: absolute;
  left: 3px;
  top: 50%;
  width: 3px;
  height: 16px;
  border-radius: var(--ae-r-pill);
  background-color: var(--ae-accent);
  transform: translateY(-50%) scaleY(0);
  opacity: 0;
  transition:
    transform var(--ae-dur-base) var(--ae-ease-fluent),
    opacity var(--ae-dur-fast) var(--ae-ease);
}

.ae-nav-list__item:hover:not(:disabled) {
  background-color: var(--ae-acrylic-subtle);
  color: var(--ae-text-primary);
}

.ae-nav-list__item.is-active {
  background-color: rgba(255, 255, 255, 0.08);
  color: var(--ae-text-primary);
  font-weight: 500;
}

.ae-nav-list__item.is-active::before {
  transform: translateY(-50%) scaleY(1);
  opacity: 1;
}

.ae-nav-list__item:focus-visible {
  outline: 2px solid var(--ae-accent);
  outline-offset: -2px;
}

.ae-nav-list__item:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}

.ae-nav-list__icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 16px;
  height: 16px;
  flex-shrink: 0;
  opacity: 0.78;
}

.ae-nav-list__item.is-active .ae-nav-list__icon {
  color: var(--ae-accent);
  opacity: 1;
}

.ae-nav-list__icon :deep(svg) {
  width: 15px;
  height: 15px;
}

.ae-nav-list__label {
  flex: 1 1 auto;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.ae-nav-list__badge {
  flex-shrink: 0;
  padding: 1px 6px;
  border-radius: var(--ae-r-pill);
  background-color: rgba(255, 255, 255, 0.07);
  color: var(--ae-text-tertiary);
  font-family: var(--ae-font-mono);
  font-size: var(--ae-text-xs);
  font-variant-numeric: tabular-nums;
}

.ae-nav-list__item.is-active .ae-nav-list__badge {
  background-color: var(--ae-accent-soft);
  color: var(--ae-accent);
}
</style>
