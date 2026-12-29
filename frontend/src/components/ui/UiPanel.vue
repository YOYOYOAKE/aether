<script setup lang="ts">
export interface UiPanelProps {
  variant?: 'acrylic' | 'elevated' | 'subtle'
  padding?: 'none' | 'sm' | 'md' | 'lg'
  radius?: 'sm' | 'md' | 'lg'
  as?: string
}

withDefaults(defineProps<UiPanelProps>(), {
  variant: 'acrylic',
  padding: 'md',
  radius: 'lg',
  as: 'div',
})
</script>

<template>
  <component
    :is="as"
    class="ae-panel"
    :class="[
      `ae-panel--${variant}`,
      `ae-panel--pad-${padding}`,
      `ae-panel--rad-${radius}`,
    ]"
  >
    <slot />
  </component>
</template>

<style scoped>
.ae-panel {
  box-sizing: border-box;
  color: var(--ae-text-primary);
  font-family: var(--ae-font-sans);
  border: 1px solid var(--ae-border-subtle);
}

/* Variants */
.ae-panel--acrylic {
  background-color: var(--ae-acrylic);
  backdrop-filter: var(--ae-blur-acrylic);
  -webkit-backdrop-filter: var(--ae-blur-acrylic);
  border-color: transparent;
  box-shadow: var(--ae-shadow-panel);
}

.ae-panel--elevated {
  background-color: var(--ae-acrylic-strong);
  backdrop-filter: var(--ae-blur-strong);
  -webkit-backdrop-filter: var(--ae-blur-strong);
  border-color: var(--ae-border-default);
  box-shadow: var(--ae-shadow-elevated);
}

.ae-panel--subtle {
  background-color: var(--ae-acrylic-subtle);
  border-color: var(--ae-border-subtle);
}

/* Padding */
.ae-panel--pad-none {
  padding: 0;
}
.ae-panel--pad-sm {
  padding: 12px;
}
.ae-panel--pad-md {
  padding: 18px;
}
.ae-panel--pad-lg {
  padding: 24px;
}

/* Radii */
.ae-panel--rad-sm {
  border-radius: var(--ae-r-sm);
}
.ae-panel--rad-md {
  border-radius: var(--ae-r-md);
}
.ae-panel--rad-lg {
  border-radius: var(--ae-r-lg);
}
</style>
