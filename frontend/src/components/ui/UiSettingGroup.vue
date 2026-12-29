<script setup lang="ts">
export interface UiSettingGroupProps {
  title?: string
  hint?: string
  hintMono?: boolean
}

withDefaults(defineProps<UiSettingGroupProps>(), {
  title: undefined,
  hint: undefined,
  hintMono: false,
})
</script>

<template>
  <section class="ae-setting-group">
    <header v-if="title || hint || $slots.header" class="ae-setting-group__head">
      <slot name="header">
        <h3 v-if="title" class="ae-setting-group__title">{{ title }}</h3>
        <span v-if="hint" class="ae-setting-group__hint" :class="{ mono: hintMono }">{{ hint }}</span>
      </slot>
    </header>
    <div class="ae-setting-group__card">
      <slot />
    </div>
  </section>
</template>

<style scoped>
.ae-setting-group {
  display: flex;
  flex-direction: column;
  gap: 7px;
}

.ae-setting-group__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 0 4px;
}

.ae-setting-group__title {
  margin: 0;
  font-size: 12px;
  font-weight: 600;
  color: rgba(216, 224, 238, 0.68);
  letter-spacing: 0.02em;
}

.ae-setting-group__hint {
  font-size: 11.5px;
  color: rgba(188, 200, 220, 0.48);
}

.ae-setting-group__hint.mono {
  font-family: var(--ae-font-mono);
  font-variant-numeric: tabular-nums;
}

.ae-setting-group__card {
  display: flex;
  flex-direction: column;
  border-radius: var(--ae-r-md);
  background-color: var(--ae-surface-group);
  border: 1px solid var(--ae-surface-group-border);
  overflow: hidden;
}

.ae-setting-group__card :deep(.ae-setting-row + .ae-setting-row)::before {
  content: '';
  position: absolute;
  left: 14px;
  right: 14px;
  top: 0;
  height: 1px;
  background-color: var(--ae-surface-group-divider);
  pointer-events: none;
}
</style>
