<script setup lang="ts">
export interface UiBadgeProps {
  variant?: 'glass' | 'accent' | 'ok' | 'warn' | 'danger' | 'ember' | 'gold' | 'purple' | 'blue'
  dot?: boolean
  mono?: boolean
  size?: 'sm' | 'md'
}

withDefaults(defineProps<UiBadgeProps>(), {
  variant: 'glass',
  dot: false,
  mono: false,
  size: 'sm',
})
</script>

<template>
  <span
    class="ae-badge"
    :class="[
      `ae-badge--${variant}`,
      `ae-badge--${size}`,
      { 'is-mono': mono },
    ]"
  >
    <span v-if="dot" class="ae-badge__dot" aria-hidden="true" />
    <slot />
  </span>
</template>

<style scoped>
.ae-badge {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  box-sizing: border-box;
  border-radius: var(--ae-r-pill);
  border: 1px solid transparent;
  font-family: var(--ae-font-sans);
  font-weight: 500;
  line-height: 1;
  white-space: nowrap;
  user-select: none;
}

.ae-badge--sm {
  height: 20px;
  padding: 0 8px;
  font-size: var(--ae-text-xs);
}

.ae-badge--md {
  height: 24px;
  padding: 0 10px;
  font-size: var(--ae-text-sm);
}

.ae-badge.is-mono {
  font-family: var(--ae-font-mono);
  font-variant-numeric: tabular-nums;
}

.ae-badge__dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background-color: currentColor;
  flex-shrink: 0;
}

.ae-badge--glass {
  background-color: var(--ae-acrylic-subtle);
  color: var(--ae-text-secondary);
}

.ae-badge--accent {
  background-color: var(--ae-accent-soft);
  color: var(--ae-accent);
}

.ae-badge--ok {
  background-color: var(--ae-ok-soft);
  color: var(--ae-ok);
}

.ae-badge--warn {
  background-color: var(--ae-warn-soft);
  color: var(--ae-warn);
}

.ae-badge--danger {
  background-color: var(--ae-danger-soft);
  color: var(--ae-danger);
}

.ae-badge--ember {
  background-color: var(--ae-rank-6-soft);
  color: var(--ae-rank-6);
}

.ae-badge--gold {
  background-color: var(--ae-rank-gold-soft);
  color: var(--ae-rank-gold);
}

.ae-badge--purple {
  background-color: var(--ae-rank-purple-soft);
  color: var(--ae-rank-purple);
}

.ae-badge--blue {
  background-color: var(--ae-rank-blue-soft);
  color: var(--ae-rank-blue);
}
</style>
