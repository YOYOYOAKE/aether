<script setup lang="ts">
import { computed } from 'vue'

export type UiPityTagTone = 'up' | 'off' | 'accent' | 'neutral'

export interface UiPityBarProps {
  label: string
  count: number
  max?: number
  tag?: string
  tagTone?: UiPityTagTone | 'ember' | 'gold' | 'muted'
  isCurrent?: boolean
  rarity?: 3 | 4 | 5 | 6
  sublabel?: string
  dense?: boolean
  meta?: string
}

const props = withDefaults(defineProps<UiPityBarProps>(), {
  max: 90,
  tag: undefined,
  tagTone: undefined,
  isCurrent: false,
  rarity: undefined,
  sublabel: undefined,
  dense: false,
  meta: undefined,
})

const ratio = computed(() => {
  const safeMax = Math.max(1, props.max)
  return Math.max(0, Math.min(1, props.count / safeMax))
})

const reservePx = computed(() => {
  if (!props.tag) return 0
  return props.tag.length <= 2 ? 42 : 56
})

const lineWidth = computed(() => {
  if (props.count <= 0) return '0px'
  if (props.tag) {
    return `calc((100% - ${reservePx.value}px) * ${ratio.value.toFixed(4)})`
  }
  return `calc(100% * ${ratio.value.toFixed(4)})`
})

const lineToneClass = computed(() => {
  if (props.isCurrent) return 'is-current'
  if (ratio.value <= 0.45) return 'is-early'
  if (ratio.value <= 0.72) return 'is-mid'
  return 'is-late'
})

const resolvedTagTone = computed<UiPityTagTone>(() => {
  if (props.tagTone === 'ember' || props.tagTone === 'gold') return 'up'
  if (props.tagTone === 'muted') return 'off'
  if (props.tagTone) return props.tagTone

  const normalized = props.tag?.trim().toUpperCase()
  if (normalized === 'UP') return 'up'
  if (normalized === '歪' || normalized === '常驻') return 'off'
  if (props.isCurrent) return 'accent'
  return 'neutral'
})

const tagClass = computed(() => [
  `tone-${resolvedTagTone.value}`,
  {
    'is-rank-6': props.rarity === 6 && resolvedTagTone.value === 'up',
    'is-flush': props.count <= 0,
  },
])
</script>

<template>
  <div class="ae-pity-row" :class="{ 'is-current-row': isCurrent, 'is-dense': dense }">
    <span class="ae-pity-label">
      {{ label }}
    </span>

    <div class="ae-pity-track" aria-hidden="true">
      <span class="ae-pity-track__bg" />
      <div class="ae-pity-track__inner">
        <span
          class="ae-pity-line"
          :class="lineToneClass"
          :style="{
            width: lineWidth,
            minWidth: count > 0 ? '6px' : '0px',
          }"
        />
        <span v-if="tag" class="ae-pity-tag" :class="tagClass">
          {{ tag }}
        </span>
      </div>
    </div>

    <span class="ae-pity-count">{{ count }}</span>
    <span v-if="meta" class="ae-pity-meta">{{ meta }}</span>
  </div>
</template>

<style scoped>
.ae-pity-row {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  height: 30px;
  padding: 0 8px;
  box-sizing: border-box;
  border-radius: 8px;
  font-family: var(--ae-font-sans);
  transition: background-color var(--ae-dur-fast, 140ms) var(--ae-ease, cubic-bezier(0.22, 1, 0.36, 1));
}

.ae-pity-row:hover {
  background-color: rgba(255, 255, 255, 0.045);
}

.ae-pity-row.is-current-row .ae-pity-label {
  color: var(--ae-text-primary);
  font-weight: 600;
}

.ae-pity-label {
  width: 92px;
  flex-shrink: 0;
  font-size: 13px;
  font-weight: 500;
  color: var(--ae-text-primary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.ae-pity-track {
  position: relative;
  flex: 1;
  min-width: 0;
  height: 22px;
  display: flex;
  align-items: center;
}

.ae-pity-track__bg {
  position: absolute;
  left: 0;
  right: 0;
  height: 3px;
  border-radius: 999px;
  background-color: rgba(255, 255, 255, 0.09);
  pointer-events: none;
}

.ae-pity-track__inner {
  position: relative;
  z-index: 1;
  display: flex;
  align-items: center;
  width: 100%;
  height: 100%;
}

.ae-pity-line {
  height: 4px;
  border-radius: 999px;
  flex-shrink: 0;
  transition: width 320ms var(--ae-ease-out, cubic-bezier(0.22, 1, 0.36, 1));
}

.ae-pity-line.is-early {
  background-color: var(--ae-pity-early, #2e9a67);
}

.ae-pity-line.is-mid {
  background-color: var(--ae-pity-mid, #4e8098);
}

.ae-pity-line.is-late {
  background-color: var(--ae-pity-late, #8d4347);
}

.ae-pity-line.is-current {
  background-color: var(--ae-accent);
  box-shadow: 0 0 10px var(--ae-accent-soft);
}

.ae-pity-tag {
  margin-left: 6px;
  flex-shrink: 0;
  height: 18px;
  padding: 0 6px;
  border-radius: 4px;
  font-size: 10.5px;
  font-weight: 600;
  letter-spacing: 0.02em;
  line-height: 1;
  display: inline-flex;
  align-items: center;
  white-space: nowrap;
  box-sizing: border-box;
  background-color: #191e2b;
}

.ae-pity-tag.is-flush {
  margin-left: 0;
}

.ae-pity-tag.tone-up {
  color: var(--ae-rank-5);
  background-image: linear-gradient(rgba(229, 183, 90, 0.16), rgba(229, 183, 90, 0.16));
  border: none;
}

.ae-pity-tag.tone-up.is-rank-6 {
  color: var(--ae-rank-6);
  background-image: linear-gradient(rgba(232, 123, 69, 0.16), rgba(232, 123, 69, 0.16));
  border: none;
}

.ae-pity-tag.tone-off {
  color: #e49b9b;
  background-image: linear-gradient(rgba(217, 106, 106, 0.14), rgba(217, 106, 106, 0.14));
  border: none;
}

.ae-pity-tag.tone-accent {
  color: var(--ae-accent);
  background-image: linear-gradient(var(--ae-accent-soft), var(--ae-accent-soft));
  border: none;
}

.ae-pity-tag.tone-neutral {
  color: var(--ae-text-secondary);
  background-image: linear-gradient(rgba(255, 255, 255, 0.06), rgba(255, 255, 255, 0.06));
  border: none;
}

.ae-pity-count {
  width: 32px;
  text-align: right;
  flex-shrink: 0;
  font-family: var(--ae-font-mono);
  font-variant-numeric: tabular-nums;
  font-size: 13px;
  font-weight: 600;
  color: var(--ae-text-primary);
}

.ae-pity-meta {
  width: 54px;
  flex-shrink: 0;
  text-align: right;
  font-family: var(--ae-font-mono);
  font-variant-numeric: tabular-nums;
  font-size: 11px;
  color: var(--ae-text-tertiary);
  white-space: nowrap;
}

.ae-pity-row.is-dense {
  height: 28px;
  padding: 0 7px;
  gap: 8px;
  border-radius: 6px;
}

.ae-pity-row.is-dense .ae-pity-label {
  width: 78px;
  font-size: 12.5px;
}

.ae-pity-row.is-dense .ae-pity-count {
  width: 24px;
  font-size: 12.5px;
}
</style>
