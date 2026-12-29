<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'

export interface UiSegmentedItem {
  id: string
  label: string
  dotColor?: string
  count?: string | number
  disabled?: boolean
  hidden?: boolean
}

export interface UiSegmentedProps {
  items: UiSegmentedItem[]
  modelValue: string
  size?: 'sm' | 'md'
  variant?: 'pill' | 'tabs'
  block?: boolean
  floating?: boolean
  ariaLabel?: string
}

const props = withDefaults(defineProps<UiSegmentedProps>(), {
  size: 'md',
  variant: 'pill',
  block: false,
  floating: false,
  ariaLabel: '分段选择',
})

const emit = defineEmits<{
  'update:modelValue': [id: string]
}>()

const containerRef = ref<HTMLElement | null>(null)
const slotRefs = new Map<string, HTMLElement>()
const thumb = reactive({
  left: 0,
  width: 0,
  visible: false,
  instant: true,
})

let resizeObserver: ResizeObserver | null = null
let hasMeasured = false
let lastModelValue = props.modelValue
let lastHiddenKey = getHiddenKey(props.items)
let syncRafId: number | null = null
let instantRafId: number | null = null

function getHiddenKey(items: UiSegmentedItem[]): string {
  return items.map((item) => (item.hidden ? '1' : '0')).join(',')
}

function setSlotRef(id: string, el: unknown) {
  if (el instanceof HTMLElement) {
    slotRefs.set(id, el)
  } else {
    slotRefs.delete(id)
  }
}

function stopThumbSync() {
  if (syncRafId !== null) {
    cancelAnimationFrame(syncRafId)
    syncRafId = null
  }
}

function measureThumb(forceInstant = false) {
  if (props.variant !== 'pill') {
    thumb.visible = false
    return
  }
  const activeEl = slotRefs.get(props.modelValue)
  if (!activeEl) {
    thumb.visible = false
    return
  }

  const nextLeft = activeEl.offsetLeft
  const nextWidth = activeEl.offsetWidth
  if (nextWidth <= 0) {
    thumb.visible = false
    return
  }

  if (!hasMeasured || forceInstant) {
    thumb.instant = true
    thumb.left = nextLeft
    thumb.width = nextWidth
    thumb.visible = true
    hasMeasured = true
    if (instantRafId !== null) {
      cancelAnimationFrame(instantRafId)
    }
    instantRafId = requestAnimationFrame(() => {
      instantRafId = null
      thumb.instant = false
    })
    return
  }

  thumb.instant = false
  thumb.left = nextLeft
  thumb.width = nextWidth
  thumb.visible = true
}

function startThumbSync(durationMs = 260, instant = false) {
  stopThumbSync()
  const start = performance.now()
  const tick = (now: number) => {
    measureThumb(instant)
    if (now - start < durationMs) {
      syncRafId = requestAnimationFrame(tick)
    } else {
      syncRafId = null
      measureThumb(instant)
    }
  }
  syncRafId = requestAnimationFrame(tick)
}

const thumbStyle = computed(() => ({
  transform: `translateX(${thumb.left}px)`,
  width: `${thumb.width}px`,
  opacity: thumb.visible ? 1 : 0,
}))

function select(item: UiSegmentedItem) {
  if (item.disabled || item.hidden) return
  emit('update:modelValue', item.id)
}

onMounted(() => {
  void nextTick(() => {
    measureThumb(true)
  })
  if (containerRef.value && typeof ResizeObserver !== 'undefined') {
    resizeObserver = new ResizeObserver(() => {
      if (syncRafId !== null) return
      measureThumb(!hasMeasured || true)
    })
    resizeObserver.observe(containerRef.value)
  }
})

onBeforeUnmount(() => {
  stopThumbSync()
  if (instantRafId !== null) {
    cancelAnimationFrame(instantRafId)
    instantRafId = null
  }
  resizeObserver?.disconnect()
  resizeObserver = null
})

watch(
  () => [props.modelValue, props.items, props.variant, props.size, props.block],
  () => {
    const modelChanged = props.modelValue !== lastModelValue
    const hiddenKey = getHiddenKey(props.items)
    const hiddenChanged = hiddenKey !== lastHiddenKey
    lastModelValue = props.modelValue
    lastHiddenKey = hiddenKey

    if (modelChanged && hiddenChanged) {
      measureThumb(false)
      startThumbSync(260, false)
    } else if (hiddenChanged) {
      startThumbSync(260, true)
    } else if (modelChanged) {
      stopThumbSync()
      measureThumb(false)
    } else {
      measureThumb(!hasMeasured)
    }
  },
  { flush: 'post', deep: true },
)
</script>

<template>
  <div
    ref="containerRef"
    class="ae-segmented"
    :class="[
      `ae-segmented--${variant}`,
      `ae-segmented--${size}`,
      { 'is-block': block, 'is-floating': floating },
    ]"
    role="tablist"
    :aria-label="ariaLabel"
  >
    <span
      v-if="variant === 'pill'"
      class="ae-seg__thumb"
      :class="{ 'is-instant': thumb.instant }"
      :style="thumbStyle"
      aria-hidden="true"
    />
    <span
      v-for="item in items"
      :key="item.id"
      :ref="(el) => setSlotRef(item.id, el)"
      class="ae-segmented__slot"
      :class="{ 'is-hidden': item.hidden }"
      :aria-hidden="item.hidden || undefined"
    >
      <span class="ae-segmented__slot-inner">
        <button
          type="button"
          role="tab"
          class="ae-segmented__item"
          :class="{
            'is-active': item.id === modelValue,
            'is-disabled': item.disabled,
          }"
          :aria-selected="item.id === modelValue"
          :disabled="item.disabled || item.hidden"
          :tabindex="item.hidden ? -1 : 0"
          @click="select(item)"
        >
          <span
            v-if="item.dotColor"
            class="ae-segmented__dot"
            :style="{ backgroundColor: item.dotColor, color: item.dotColor }"
            aria-hidden="true"
          />
          <span class="ae-segmented__label">{{ item.label }}</span>
          <span v-if="item.count !== undefined" class="ae-segmented__count">{{ item.count }}</span>
        </button>
      </span>
    </span>
  </div>
</template>

<style scoped>
.ae-segmented {
  position: relative;
  display: inline-flex;
  align-items: center;
  gap: 2px;
  padding: 3px;
  box-sizing: border-box;
  background: rgba(255, 255, 255, 0.065);
  border: 1px solid rgba(255, 255, 255, 0.06);
  backdrop-filter: blur(18px);
  -webkit-backdrop-filter: blur(18px);
  box-shadow: none;
}

.ae-segmented.is-block {
  display: flex;
  width: 100%;
}

.ae-segmented--pill {
  border-radius: 999px;
}

.ae-segmented--pill.is-floating {
  background: rgba(14, 18, 26, 0.44);
  border: 1px solid rgba(255, 255, 255, 0.10);
  backdrop-filter: blur(20px) saturate(145%);
  -webkit-backdrop-filter: blur(20px) saturate(145%);
  box-shadow: 0 4px 18px rgba(0, 0, 0, 0.22);
}

.ae-segmented--pill.is-floating .ae-seg__thumb {
  background: rgba(255, 255, 255, 0.17);
  box-shadow: 0 2px 10px rgba(0, 0, 0, 0.22);
}

.ae-segmented--pill.is-floating .ae-segmented__item:not(.is-active) {
  color: rgba(241, 245, 249, 0.78);
}

.ae-segmented--tabs {
  border-radius: var(--ae-r-sm);
  background: rgba(255, 255, 255, 0.045);
  border-color: rgba(255, 255, 255, 0.05);
  box-shadow: none;
}

.ae-seg__thumb {
  position: absolute;
  top: 3px;
  bottom: 3px;
  left: 0;
  border-radius: 999px;
  pointer-events: none;
  z-index: 0;
  background: rgba(255, 255, 255, 0.14);
  box-shadow: 0 2px 10px rgba(0, 0, 0, 0.18);
  transition:
    transform 240ms cubic-bezier(0.22, 1, 0.36, 1),
    width 240ms cubic-bezier(0.22, 1, 0.36, 1),
    opacity 160ms ease;
  will-change: transform, width;
}

.ae-seg__thumb.is-instant {
  transition: none;
}

.ae-segmented__slot {
  position: relative;
  z-index: 1;
  display: inline-grid;
  grid-template-columns: 1fr;
  opacity: 1;
  transition:
    grid-template-columns 240ms cubic-bezier(0.22, 1, 0.36, 1),
    opacity 180ms ease,
    margin-right 240ms cubic-bezier(0.22, 1, 0.36, 1);
}

.ae-segmented.is-block .ae-segmented__slot {
  flex: 1 1 0;
}

.ae-segmented__slot.is-hidden {
  grid-template-columns: 0fr;
  opacity: 0;
  margin-right: -2px;
  pointer-events: none;
}

.ae-segmented.is-block .ae-segmented__slot.is-hidden {
  flex: 0 0 0;
}

.ae-segmented__slot-inner {
  overflow: hidden;
  min-width: 0;
  display: flex;
  align-items: center;
}

.ae-segmented__item {
  position: relative;
  z-index: 1;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  gap: 6px;
  margin: 0;
  border: none;
  background: transparent;
  color: var(--ae-text-secondary);
  font-family: var(--ae-font-sans);
  font-weight: 500;
  white-space: nowrap;
  cursor: pointer;
  user-select: none;
  transition:
    background-color var(--ae-dur-fast) var(--ae-ease),
    color var(--ae-dur-fast) var(--ae-ease),
    box-shadow var(--ae-dur-fast) var(--ae-ease);
}

.ae-segmented.is-block .ae-segmented__item {
  width: 100%;
}

/* Sizes */
.ae-segmented--sm .ae-segmented__item {
  height: 26px;
  padding: 0 11px;
  font-size: var(--ae-text-sm);
}

.ae-segmented--md .ae-segmented__item {
  height: 30px;
  padding: 0 14px;
  font-size: var(--ae-text-base);
}

.ae-segmented--pill .ae-segmented__item {
  border-radius: 999px;
  background: transparent !important;
  box-shadow: none;
}

.ae-segmented--tabs .ae-segmented__item {
  border-radius: 4px;
}

.ae-segmented__item:hover:not(:disabled):not(.is-active) {
  color: var(--ae-text-primary);
}

.ae-segmented--tabs .ae-segmented__item:hover:not(:disabled):not(.is-active) {
  background-color: rgba(255, 255, 255, 0.05);
}

.ae-segmented__item:focus-visible {
  outline: 2px solid var(--ae-accent);
  outline-offset: -2px;
}

.ae-segmented__item:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}

/* Active state — Pill (sliding thumb provides the surface) */
.ae-segmented--pill .ae-segmented__item.is-active {
  color: var(--ae-text-primary);
}

/* Active state — Tabs */
.ae-segmented--tabs .ae-segmented__item.is-active {
  background-color: var(--ae-control-fill);
  color: var(--ae-text-primary);
  box-shadow: none;
}

.ae-segmented--tabs .ae-segmented__item.is-active::after {
  content: '';
  position: absolute;
  left: 50%;
  bottom: 2px;
  width: 18px;
  height: 2px;
  border-radius: var(--ae-r-pill);
  background-color: var(--ae-accent);
  transform: translateX(-50%);
}

.ae-segmented__dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  flex-shrink: 0;
  opacity: 0.78;
  transition:
    opacity var(--ae-dur-fast) var(--ae-ease),
    transform var(--ae-dur-fast) var(--ae-ease),
    box-shadow var(--ae-dur-fast) var(--ae-ease);
}

.ae-segmented__item.is-active .ae-segmented__dot {
  opacity: 1;
  transform: scale(1.1);
  box-shadow: 0 0 8px currentColor;
}

.ae-segmented__count {
  font-family: var(--ae-font-mono);
  font-size: var(--ae-text-xs);
  font-variant-numeric: tabular-nums;
  color: var(--ae-text-tertiary);
}

.ae-segmented__item.is-active .ae-segmented__count {
  color: var(--ae-text-secondary);
}
</style>
