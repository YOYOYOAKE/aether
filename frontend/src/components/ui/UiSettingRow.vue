<script setup lang="ts">
export interface UiSettingRowProps {
  label?: string
  description?: string
  warnDescription?: boolean
  stacked?: boolean
  compact?: boolean
}

withDefaults(defineProps<UiSettingRowProps>(), {
  label: undefined,
  description: undefined,
  warnDescription: false,
  stacked: false,
  compact: false,
})
</script>

<template>
  <div class="ae-setting-row" :class="{ 'is-compact': compact, 'is-stacked': stacked }">
    <div class="ae-setting-row__main">
      <div v-if="label || description || $slots.label || $slots.description" class="ae-setting-row__info">
        <div v-if="label || $slots.label" class="ae-setting-row__label">
          <slot name="label">{{ label }}</slot>
        </div>
        <div
          v-if="description || $slots.description"
          class="ae-setting-row__desc"
          :class="{ 'is-warn': warnDescription }"
        >
          <slot name="description">{{ description }}</slot>
        </div>
      </div>
      <div v-if="$slots.default" class="ae-setting-row__control">
        <slot />
      </div>
    </div>
    <div v-if="$slots.extra" class="ae-setting-row__extra">
      <slot name="extra" />
    </div>
  </div>
</template>

<style scoped>
.ae-setting-row {
  position: relative;
  display: flex;
  flex-direction: column;
  gap: 9px;
  padding: 12px 15px;
  box-sizing: border-box;
}

.ae-setting-row.is-compact {
  padding: 10px 14px;
}

.ae-setting-row__main {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
  min-height: 28px;
}

.ae-setting-row.is-stacked .ae-setting-row__main {
  flex-direction: column;
  align-items: stretch;
  gap: 8px;
}

.ae-setting-row__info {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
  flex: 1 1 auto;
}

.ae-setting-row__label {
  font-size: var(--ae-text-base);
  font-weight: 500;
  color: var(--ae-text-primary);
  line-height: 1.35;
}

.ae-setting-row__desc {
  font-size: var(--ae-text-sm);
  color: rgba(216, 224, 238, 0.60);
  line-height: 1.45;
}

.ae-setting-row__desc.is-warn {
  color: var(--ae-warn);
}

.ae-setting-row__control {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  flex-shrink: 0;
}

.ae-setting-row.is-stacked .ae-setting-row__control {
  justify-content: flex-start;
  width: 100%;
}

.ae-setting-row__extra {
  min-width: 0;
}
</style>
