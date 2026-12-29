<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  api,
  type BackgroundInfo,
  type GameMeta,
  type GameSummary,
  type HighlightItem,
  type PoolSummary,
  type SyncProgress,
} from '../api'
import {
  UiBadge,
  UiButton,
  UiDialog,
  UiInput,
  UiPanel,
  UiPityBar,
  UiSelect,
  type UiSelectOption,
} from './ui'

const props = defineProps<{
  gameMeta: GameMeta
  background?: BackgroundInfo
}>()

const emit = defineEmits<{
  back: []
}>()

const summary = ref<GameSummary | null>(null)
const selectedUID = ref('')
const poolColumnsRef = ref<HTMLElement | null>(null)
const canScrollLeft = ref(false)
const canScrollRight = ref(false)
const progress = ref<SyncProgress | null>(null)
const busy = ref(false)
const activeAction = ref<'' | 'sync' | 'sync-manual' | 'import' | 'export' | 'uid'>('')
const feedback = ref<{ type: 'ok' | 'warn' | 'err'; text: string } | null>(null)

// Compact modal one-time manual credential input for Endfield (Mode A: memory-only, NEVER persisted)
const showManualInput = ref(false)
const memoryInput = ref('')
const showCredentialPlain = ref(false)

let toastTimer: ReturnType<typeof setTimeout> | null = null
let poolResizeObserver: ResizeObserver | null = null

const gameId = computed(() => props.gameMeta.id)
const isEndfield = computed(() => gameId.value === 'endfield')
const credentialMode = computed(() => props.gameMeta.capabilities.gachaCredentialMode ?? 'webcache')

const viewTitle = computed(() => {
  if (gameId.value === 'genshin') return '祈愿记录'
  if (gameId.value === 'endfield') return '寻访记录'
  return '抽卡记录'
})

const highRankLabel = computed(() => (isEndfield.value ? '六星' : '五星'))
const highRankShort = computed(() => (isEndfield.value ? '6★' : '5★'))
const highRarity = computed<5 | 6>(() => (isEndfield.value ? 6 : 5))

const uidOptions = computed<UiSelectOption[]>(() =>
  (summary.value?.uids ?? []).map((u) => ({
    value: u,
    label: `UID ${u}`,
  })),
)

const totalPulls = computed(() => summary.value?.total ?? 0)

const totalHighRank = computed(() => {
  const pools = summary.value?.pools ?? []
  return pools.reduce((acc, p) => acc + (p.fiveStarCount || 0), 0)
})

const overallAverage = computed(() => {
  const pools = summary.value?.pools ?? []
  let sumPulls = 0
  let count = 0
  for (const p of pools) {
    if (p.fiveStarCount > 0 && p.avgFiveStar > 0) {
      sumPulls += p.fiveStarCount * p.avgFiveStar
      count += p.fiveStarCount
    }
  }
  return count > 0 ? (sumPulls / count).toFixed(1) : '--'
})

const isSyncing = computed(() => activeAction.value === 'sync' || activeAction.value === 'sync-manual')

const progressLabel = computed(() => {
  const p = progress.value
  if (!p) return '正在同步抽卡记录…'
  const base = p.message || `${p.stage}${p.pool ? ` · ${p.pool}` : ''}${p.page > 0 ? ` 第 ${p.page} 页` : ''}`
  return p.fetched > 0 ? `${base}（已拉取 ${p.fetched} 条）` : base
})

const feedbackVariant = computed<'ok' | 'warn' | 'danger'>(() => {
  if (feedback.value?.type === 'ok') return 'ok'
  if (feedback.value?.type === 'warn') return 'warn'
  return 'danger'
})

const feedbackBadgeText = computed(() => {
  if (feedback.value?.type === 'ok') return '完成'
  if (feedback.value?.type === 'warn') return '提示'
  return '异常'
})

// Pool ordering: active pools (total > 0) first (preserving official order), then 0-pull pools
const sortedPools = computed<PoolSummary[]>(() => {
  const pools = summary.value?.pools ?? []
  const withPulls = pools.filter((p) => p.total > 0)
  const empty = pools.filter((p) => p.total <= 0)
  return [...withPulls, ...empty]
})

const visiblePools = computed<PoolSummary[]>(() => sortedPools.value)

const isScrollMode = computed(() => visiblePools.value.length > 3)

function updateScrollArrows() {
  const el = poolColumnsRef.value
  if (!el || !isScrollMode.value) {
    canScrollLeft.value = false
    canScrollRight.value = false
    return
  }
  canScrollLeft.value = el.scrollLeft > 4
  canScrollRight.value = el.scrollLeft + el.clientWidth < el.scrollWidth - 4
}

function resetPoolScroll() {
  void nextTick(() => {
    const el = poolColumnsRef.value
    if (el) {
      el.scrollLeft = 0
    }
    updateScrollArrows()
  })
}

function stepColumn(dir: -1 | 1) {
  const el = poolColumnsRef.value
  if (!el) return
  const stride = 348 + 12
  const maxScroll = Math.max(0, el.scrollWidth - el.clientWidth)
  const maxIndex = Math.max(0, Math.ceil(maxScroll / stride))
  const currentIndex = Math.round(el.scrollLeft / stride)
  const targetIndex = Math.max(0, Math.min(maxIndex, currentIndex + dir))
  const targetLeft = Math.min(maxScroll, targetIndex * stride)
  el.scrollTo({ left: targetLeft, behavior: 'smooth' })
}

function poolHighRate(pool: PoolSummary): string {
  if (!pool.total || pool.total <= 0 || pool.fiveStarCount <= 0) return ''
  return `${((pool.fiveStarCount / pool.total) * 100).toFixed(2)}%`
}

function poolDateSpan(pool: PoolSummary): string {
  const dates: string[] = []
  for (const item of pool.items) {
    const raw = item.time?.trim()
    if (!raw) continue
    const match = raw.match(/^(\d{4})-(\d{2})-(\d{2})/)
    if (match) {
      dates.push(`${match[1].slice(2)}-${match[2]}-${match[3]}`)
    }
  }
  if (!dates.length) return '暂无出货记录'
  dates.sort()
  const oldest = dates[0]
  const newest = dates[dates.length - 1]
  return oldest === newest ? oldest : `${oldest} ~ ${newest}`
}

function resolvePullTag(item: HighlightItem): string | undefined {
  const ext = item as HighlightItem & {
    tag?: string
    isUp?: boolean
    isOffBanner?: boolean
    isNew?: boolean
  }
  if (typeof ext.tag === 'string' && ext.tag.trim()) return ext.tag.trim()
  if (ext.isUp === true) return 'UP'
  if (ext.isOffBanner === true) return '歪'
  if (ext.isNew === true) return 'NEW'
  return undefined
}

function clearToastTimer() {
  if (toastTimer) {
    clearTimeout(toastTimer)
    toastTimer = null
  }
}

watch(
  feedback,
  (next) => {
    clearToastTimer()
    if (next?.type === 'ok') {
      toastTimer = setTimeout(() => {
        feedback.value = null
        toastTimer = null
      }, 4000)
    }
  },
)

watch(poolColumnsRef, (el) => {
  poolResizeObserver?.disconnect()
  if (el && typeof ResizeObserver !== 'undefined') {
    poolResizeObserver = new ResizeObserver(() => {
      updateScrollArrows()
    })
    poolResizeObserver.observe(el)
  }
  updateScrollArrows()
})

watch([() => gameId.value, selectedUID, () => visiblePools.value.length], () => {
  resetPoolScroll()
})

onMounted(() => {
  updateScrollArrows()
})

onBeforeUnmount(() => {
  clearToastTimer()
  poolResizeObserver?.disconnect()
  poolResizeObserver = null
})

watch(showManualInput, (open) => {
  if (!open) {
    memoryInput.value = ''
    showCredentialPlain.value = false
  }
})

function applySummary(next: GameSummary) {
  summary.value = next
  if (next.uid) {
    selectedUID.value = next.uid
  } else if (next.uids && next.uids.length > 0 && !next.uids.includes(selectedUID.value)) {
    selectedUID.value = next.uids[0]
  } else if (!next.uids || next.uids.length === 0) {
    selectedUID.value = ''
  }
}

async function loadSummary() {
  feedback.value = null
  try {
    applySummary(await api.gacha.getSummary(gameId.value))
  } catch (err) {
    feedback.value = { type: 'err', text: err instanceof Error ? err.message : String(err) }
  }
}

async function onSelectUID(uid: string) {
  if (!uid || uid === selectedUID.value) return
  selectedUID.value = uid
  busy.value = true
  activeAction.value = 'uid'
  feedback.value = null
  try {
    applySummary(await api.gacha.getSummaryForUID(gameId.value, uid))
  } catch (err) {
    feedback.value = { type: 'err', text: err instanceof Error ? err.message : String(err) }
  } finally {
    busy.value = false
    activeAction.value = ''
  }
}

watch(
  () => gameId.value,
  () => {
    progress.value = null
    memoryInput.value = ''
    showManualInput.value = false
    showCredentialPlain.value = false
    selectedUID.value = ''
    void loadSummary()
  },
  { immediate: true },
)

async function onSyncGenshin() {
  busy.value = true
  activeAction.value = 'sync'
  feedback.value = null
  progress.value = null
  let lastProgress: SyncProgress | null = null
  try {
    applySummary(
      await api.gacha.syncGenshin((p) => {
        lastProgress = p
        progress.value = p
      }),
    )
    const lp = lastProgress as SyncProgress | null
    if (lp?.error) {
      feedback.value = { type: 'err', text: lp.error }
    } else {
      feedback.value = { type: 'ok', text: lp?.message || '抽卡同步完成。' }
    }
  } catch (err) {
    feedback.value = { type: 'err', text: err instanceof Error ? err.message : String(err) }
  } finally {
    busy.value = false
    activeAction.value = ''
  }
}

async function onImportUIGF() {
  busy.value = true
  activeAction.value = 'import'
  feedback.value = null
  const prevTotal = summary.value?.total ?? -1
  const prevUpdatedAt = summary.value?.updatedAt ?? ''
  const prevUIDCount = summary.value?.uids?.length ?? 0
  try {
    const next = await api.gacha.importGenshinUIGF()
    applySummary(next)
    const changed =
      next.total !== prevTotal ||
      next.updatedAt !== prevUpdatedAt ||
      (next.uids?.length ?? 0) !== prevUIDCount
    if (changed) {
      feedback.value = { type: 'ok', text: '已导入 UIGF v4.2 记录。' }
    }
  } catch (err) {
    feedback.value = { type: 'err', text: err instanceof Error ? err.message : String(err) }
  } finally {
    busy.value = false
    activeAction.value = ''
  }
}

async function onExportUIGF() {
  busy.value = true
  activeAction.value = 'export'
  feedback.value = null
  try {
    const outPath = await api.gacha.exportGenshinUIGF(selectedUID.value)
    if (!outPath) return
    feedback.value = { type: 'ok', text: `已导出 UIGF v4.2：${outPath}` }
  } catch (err) {
    feedback.value = { type: 'err', text: err instanceof Error ? err.message : String(err) }
  } finally {
    busy.value = false
    activeAction.value = ''
  }
}

async function onSyncEndfieldWebLogin() {
  busy.value = true
  activeAction.value = 'sync'
  feedback.value = null
  progress.value = null
  let lastProgress: SyncProgress | null = null
  try {
    applySummary(
      await api.gacha.syncEndfieldFromLog((p) => {
        lastProgress = p
        progress.value = p
      }),
    )
    const lp = lastProgress as SyncProgress | null
    if (lp?.error) {
      feedback.value = { type: 'err', text: lp.error }
    } else {
      feedback.value = { type: 'ok', text: lp?.message || '寻访记录同步完成。' }
    }
  } catch (err) {
    feedback.value = { type: 'err', text: err instanceof Error ? err.message : String(err) }
  } finally {
    busy.value = false
    activeAction.value = ''
  }
}

async function onSyncEndfieldInput() {
  const token = memoryInput.value
  if (!token.trim()) {
    feedback.value = { type: 'warn', text: '请先粘贴一次性抽卡链接、Token 或登录响应 JSON。' }
    return
  }
  busy.value = true
  activeAction.value = 'sync-manual'
  feedback.value = null
  progress.value = null
  let lastProgress: SyncProgress | null = null
  try {
    applySummary(
      await api.gacha.syncEndfieldWithInput(token, (p) => {
        lastProgress = p
        progress.value = p
      }),
    )
    const lp = lastProgress as SyncProgress | null
    if (lp?.error) {
      feedback.value = { type: 'err', text: lp.error }
    } else {
      feedback.value = { type: 'ok', text: lp?.message || '同步完成，一次性凭证已从内存清空。' }
      showManualInput.value = false
    }
  } catch (err) {
    feedback.value = { type: 'err', text: err instanceof Error ? err.message : String(err) }
  } finally {
    // Strict Mode A: always wipe credential from component memory immediately
    memoryInput.value = ''
    busy.value = false
    activeAction.value = ''
  }
}

async function onImportEndfieldJSON() {
  busy.value = true
  activeAction.value = 'import'
  feedback.value = null
  const prevTotal = summary.value?.total ?? -1
  const prevUpdatedAt = summary.value?.updatedAt ?? ''
  const prevUIDCount = summary.value?.uids?.length ?? 0
  try {
    const next = await api.gacha.importEndfieldJSON()
    applySummary(next)
    const changed =
      next.total !== prevTotal ||
      next.updatedAt !== prevUpdatedAt ||
      (next.uids?.length ?? 0) !== prevUIDCount
    if (changed) {
      feedback.value = { type: 'ok', text: '已导入 JSON 寻访记录。' }
    }
  } catch (err) {
    feedback.value = { type: 'err', text: err instanceof Error ? err.message : String(err) }
  } finally {
    busy.value = false
    activeAction.value = ''
  }
}

async function onExportEndfieldJSON() {
  busy.value = true
  activeAction.value = 'export'
  feedback.value = null
  try {
    const outPath = await api.gacha.exportEndfieldJSON(selectedUID.value)
    if (!outPath) return
    feedback.value = { type: 'ok', text: `已导出 JSON：${outPath}` }
  } catch (err) {
    feedback.value = { type: 'err', text: err instanceof Error ? err.message : String(err) }
  } finally {
    busy.value = false
    activeAction.value = ''
  }
}
</script>

<template>
  <div class="gacha-view">
    <div class="gacha-shell">
      <!-- Ultra-Clean 52px Single-Row Zero-Shift Toolbar -->
      <UiPanel variant="acrylic" padding="none" radius="lg" class="gacha-header">
        <div class="gacha-header__left">
          <UiButton
            variant="ghost"
            size="sm"
            icon-only
            class="gacha-back-btn"
            aria-label="返回游戏主页"
            @click="emit('back')"
          >
            <svg
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              stroke-width="2"
              stroke-linecap="round"
              stroke-linejoin="round"
              aria-hidden="true"
            >
              <line x1="19" y1="12" x2="5" y2="12" />
              <polyline points="12 19 5 12 12 5" />
            </svg>
          </UiButton>

          <h1 class="gacha-title">{{ viewTitle }}</h1>

          <div v-if="uidOptions.length > 0" class="gacha-uid-select">
            <UiSelect
              :model-value="selectedUID"
              :options="uidOptions"
              :disabled="busy"
              aria-label="切换 UID"
              @change="onSelectUID"
            />
          </div>

          <span class="gacha-sep" aria-hidden="true" />

          <div class="gacha-header__slot">
            <div v-if="isSyncing" class="gacha-sync-inline" role="status" aria-live="polite">
              <span class="gacha-sync-dot" aria-hidden="true" />
              <span class="gacha-sync-inline__text">{{ progressLabel }}</span>
            </div>
            <div v-else class="gacha-inline-stats">
              <span class="gacha-inline-stat">总 <strong class="mono">{{ totalPulls }}</strong> 抽</span>
              <span class="gacha-inline-dot" aria-hidden="true">·</span>
              <span class="gacha-inline-stat">
                {{ highRankShort }}
                <strong class="mono" :class="isEndfield ? 'is-rank-6' : 'is-rank-5'">{{ totalHighRank }}</strong>
              </span>
              <span class="gacha-inline-dot" aria-hidden="true">·</span>
              <span class="gacha-inline-stat">均 <strong class="mono">{{ overallAverage }}</strong></span>
            </div>
          </div>
        </div>

        <div class="gacha-header__actions">
          <template v-if="credentialMode === 'webcache'">
            <UiButton
              variant="accent"
              size="sm"
              :loading="activeAction === 'sync'"
              :disabled="busy && activeAction !== 'sync'"
              @click="onSyncGenshin"
            >
              同步抽卡
            </UiButton>
            <UiButton
              variant="subtle"
              size="sm"
              :loading="activeAction === 'import'"
              :disabled="busy && activeAction !== 'import'"
              @click="onImportUIGF"
            >
              导入 UIGF
            </UiButton>
            <UiButton
              variant="subtle"
              size="sm"
              :loading="activeAction === 'export'"
              :disabled="busy && activeAction !== 'export'"
              @click="onExportUIGF"
            >
              导出 UIGF
            </UiButton>
          </template>

          <template v-else>
            <UiButton
              variant="accent"
              size="sm"
              :loading="activeAction === 'sync'"
              :disabled="busy && activeAction !== 'sync'"
              @click="onSyncEndfieldWebLogin"
            >
              网页登录同步
            </UiButton>
            <UiButton
              variant="subtle"
              size="sm"
              :loading="activeAction === 'import'"
              :disabled="busy && activeAction !== 'import'"
              @click="onImportEndfieldJSON"
            >
              导入 JSON
            </UiButton>
            <UiButton
              variant="subtle"
              size="sm"
              :loading="activeAction === 'export'"
              :disabled="busy && activeAction !== 'export'"
              @click="onExportEndfieldJSON"
            >
              导出 JSON
            </UiButton>
            <UiButton
              variant="ghost"
              size="sm"
              :disabled="busy"
              @click="showManualInput = true"
            >
              手动凭证
            </UiButton>
          </template>
        </div>

        <!-- 0px-Height 2px Bottom Optical Scanline -->
        <div
          class="gacha-header__scanline"
          :class="{ 'is-active': isSyncing }"
          aria-hidden="true"
        >
          <span class="gacha-header__scanbar" />
        </div>
      </UiPanel>

      <!-- Equal-Height Locked Multi-Column Pool Stage -->
      <div v-if="summary && visiblePools.length" class="pool-stage">
        <div
          ref="poolColumnsRef"
          class="pool-columns"
          :class="{ 'is-scroll-mode': isScrollMode }"
          aria-label="卡池记录分栏"
          @scroll="updateScrollArrows"
        >
          <UiPanel
            v-for="pool in visiblePools"
            :key="pool.poolKey"
            variant="acrylic"
            padding="none"
            radius="lg"
            as="section"
            class="pool-col"
            :class="isScrollMode ? 'is-scroll' : 'is-fit'"
          >
            <!-- Fixed Column Header -->
            <div class="pool-col__head">
              <!-- Row 1: Pool Name + Date Span -->
              <div class="pool-col__title-row">
                <h2 class="pool-col__name">{{ pool.poolName }}</h2>
                <span class="pool-col__dates mono">{{ poolDateSpan(pool) }}</span>
              </div>

              <!-- Row 2: 3-Cell Equal-Width KPI Strip -->
              <div class="pool-col__kpis">
                <div class="kpi-cell">
                  <span class="kpi-label">总计抽数</span>
                  <strong class="kpi-value mono">{{ pool.total }}</strong>
                </div>

                <div class="kpi-cell">
                  <span class="kpi-label">{{ highRankShort }} 数量</span>
                  <strong class="kpi-value mono kpi-count">
                    {{ pool.fiveStarCount }}<span v-if="poolHighRate(pool)" class="kpi-rate">{{ poolHighRate(pool) }}</span>
                  </strong>
                </div>

                <div class="kpi-cell">
                  <span class="kpi-label">{{ highRankShort }} 平均</span>
                  <strong class="kpi-value mono" :class="isEndfield ? 'is-rank-6' : 'is-rank-5'">
                    {{ pool.fiveStarCount > 0 ? pool.avgFiveStar.toFixed(1) : '--' }}
                  </strong>
                </div>
              </div>
            </div>

            <!-- Independently Scrollable Single-Column Reverse-Chronological List -->
            <div class="pool-col__list">
              <UiPityBar
                dense
                is-current
                label="当前已垫"
                :count="pool.currentPity"
                :max="pool.maxPity"
                tag="已垫"
                :rarity="highRarity"
              />

              <template v-if="pool.items.length > 0">
                <UiPityBar
                  v-for="(item, idx) in pool.items"
                  :key="`${pool.poolKey}-${idx}-${item.time}-${item.name}`"
                  dense
                  :label="item.name"
                  :count="item.pity"
                  :max="pool.maxPity"
                  :tag="resolvePullTag(item)"
                  :rarity="highRarity"
                />
              </template>

              <div v-else class="pool-col__empty">
                暂无{{ highRankLabel }}出货记录
              </div>
            </div>
          </UiPanel>
        </div>

        <Transition name="fade">
          <button
            v-if="isScrollMode && canScrollLeft"
            type="button"
            class="pool-nav pool-nav--prev"
            aria-label="向左切换一列"
            @click="stepColumn(-1)"
          >
            <svg viewBox="0 0 16 16" fill="none" aria-hidden="true">
              <path
                d="M9.75 3.5 5.25 8l4.5 4.5"
                stroke="currentColor"
                stroke-width="1.8"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </svg>
          </button>
        </Transition>

        <Transition name="fade">
          <button
            v-if="isScrollMode && canScrollRight"
            type="button"
            class="pool-nav pool-nav--next"
            aria-label="向右切换一列"
            @click="stepColumn(1)"
          >
            <svg viewBox="0 0 16 16" fill="none" aria-hidden="true">
              <path
                d="M6.25 3.5 10.75 8l-4.5 4.5"
                stroke="currentColor"
                stroke-width="1.8"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </svg>
          </button>
        </Transition>
      </div>

      <UiPanel v-else variant="acrylic" padding="lg" radius="lg" class="gacha-empty-state">
        <p class="gacha-empty-state__title">暂无抽卡记录</p>
        <p class="gacha-empty-state__desc">
          点击上方同步按钮拉取本地最新记录，或导入历史记录文件进行统计分析。
        </p>
      </UiPanel>
    </div>

    <!-- Non-Layout-Shifting Fixed Floating Toast -->
    <Transition name="gacha-toast">
      <UiPanel
        v-if="feedback"
        variant="elevated"
        padding="sm"
        radius="md"
        class="gacha-toast"
        role="status"
      >
        <div class="gacha-toast__body">
          <UiBadge :variant="feedbackVariant" dot>{{ feedbackBadgeText }}</UiBadge>
          <span class="gacha-toast__text">{{ feedback.text }}</span>
        </div>
        <UiButton
          variant="ghost"
          size="sm"
          icon-only
          aria-label="关闭提示"
          @click="feedback = null"
        >
          <svg viewBox="0 0 16 16" fill="none" aria-hidden="true">
            <path
              d="M4.5 4.5 11.5 11.5M11.5 4.5 4.5 11.5"
              stroke="currentColor"
              stroke-width="1.5"
              stroke-linecap="round"
            />
          </svg>
        </UiButton>
      </UiPanel>
    </Transition>

    <!-- Endfield Mode A One-Time Credential Dialog (Zero Header Layout Shift) -->
    <UiDialog
      v-if="credentialMode === 'memory_input'"
      v-model:open="showManualInput"
      width="520px"
      title="手动输入一次性凭证"
      subtitle="Mode A 零落盘保障：仅在本次同步内存中一次性使用"
    >
      <div class="manual-dialog-body">
        <UiInput
          v-model="memoryInput"
          :type="showCredentialPlain ? 'text' : 'password'"
          mono
          placeholder="粘贴一次性抽卡链接、Token 或登录响应 JSON"
          aria-label="一次性抽卡凭证"
          :disabled="busy"
          @keydown.enter="onSyncEndfieldInput"
        >
          <template #suffix>
            <UiButton
              variant="ghost"
              size="sm"
              icon-only
              :aria-label="showCredentialPlain ? '隐藏凭证文本' : '显示凭证文本'"
              @click="showCredentialPlain = !showCredentialPlain"
            >
              <svg v-if="showCredentialPlain" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                <path
                  d="M2.2 8s2.2-3.6 5.8-3.6S13.8 8 13.8 8s-2.2 3.6-5.8 3.6S2.2 8 2.2 8Z"
                  stroke="currentColor"
                  stroke-width="1.35"
                />
                <circle cx="8" cy="8" r="1.7" stroke="currentColor" stroke-width="1.35" />
              </svg>
              <svg v-else viewBox="0 0 16 16" fill="none" aria-hidden="true">
                <path
                  d="M2.2 8s2.2-3.6 5.8-3.6S13.8 8 13.8 8s-2.2 3.6-5.8 3.6S2.2 8 2.2 8Z"
                  stroke="currentColor"
                  stroke-width="1.35"
                  stroke-opacity="0.7"
                />
                <path
                  d="M3 13 13 3"
                  stroke="currentColor"
                  stroke-width="1.35"
                  stroke-linecap="round"
                />
              </svg>
            </UiButton>
          </template>
        </UiInput>

        <p class="manual-dialog-note">
          凭证绝不写入磁盘、日志或配置文件，本次同步结束后（无论成功或失败）都会立即从内存清空。
        </p>

        <div class="manual-dialog-actions">
          <UiButton
            variant="ghost"
            size="md"
            :disabled="busy"
            @click="showManualInput = false"
          >
            取消
          </UiButton>
          <UiButton
            variant="accent"
            size="md"
            :loading="activeAction === 'sync-manual'"
            :disabled="busy || !memoryInput.trim()"
            @click="onSyncEndfieldInput"
          >
            开始同步
          </UiButton>
        </div>
      </div>
    </UiDialog>
  </div>
</template>

<style scoped>
/* Outer Fixed-Viewport Shell — Fits 1120x660 with Zero Window Scrollbar */
.gacha-view {
  position: relative;
  width: 100%;
  height: 100%;
  overflow: hidden;
  box-sizing: border-box;
  padding: 52px 24px 18px;
  display: flex;
  justify-content: center;
  background: transparent;
  font-family: var(--ae-font-sans);
  color: var(--ae-text-primary);
}

.gacha-shell {
  width: 100%;
  max-width: 1068px;
  height: 100%;
  min-height: 0;
  display: flex;
  flex-direction: column;
  gap: 12px;
  overflow: visible;
}

.mono {
  font-family: var(--ae-font-mono);
  font-variant-numeric: tabular-nums;
}

.is-rank-5 {
  color: var(--ae-rank-5);
}

.is-rank-6 {
  color: var(--ae-rank-6);
}

/* Ultra-Clean 52px Single-Row Zero-Shift Toolbar */
.gacha-header {
  height: 52px;
  padding: 0 14px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  position: relative;
  overflow: hidden;
  flex-shrink: 0;
  box-sizing: border-box;
  background-color: rgba(18, 23, 34, 0.48);
  border-color: rgba(255, 255, 255, 0.065);
  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.24);
}

.gacha-header__left {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
  flex: 1 1 auto;
}

.gacha-back-btn {
  margin-left: -4px;
  color: var(--ae-text-secondary);
  flex-shrink: 0;
}

.gacha-back-btn:hover:not(:disabled) {
  color: var(--ae-text-primary);
}

.gacha-title {
  margin: 0;
  font-size: 15.5px;
  font-weight: 650;
  letter-spacing: -0.01em;
  line-height: 1.2;
  color: var(--ae-text-primary);
  white-space: nowrap;
  flex-shrink: 0;
}

.gacha-uid-select {
  width: 146px;
  flex-shrink: 0;
}

.gacha-sep {
  width: 1px;
  height: 16px;
  background-color: rgba(255, 255, 255, 0.12);
  flex-shrink: 0;
}

.gacha-header__slot {
  flex: 1 1 auto;
  min-width: 0;
  height: 22px;
  display: flex;
  align-items: center;
  overflow: hidden;
}

.gacha-inline-stats {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  font-size: 12.5px;
  color: var(--ae-text-secondary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.gacha-inline-stat strong {
  font-weight: 650;
  color: var(--ae-text-primary);
}

.gacha-inline-stat strong.is-rank-5 {
  color: var(--ae-rank-5);
}

.gacha-inline-stat strong.is-rank-6 {
  color: var(--ae-rank-6);
}

.gacha-inline-dot {
  color: var(--ae-text-tertiary);
}

.gacha-sync-inline {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  min-width: 0;
  max-width: 100%;
  height: 22px;
  line-height: 22px;
}

.gacha-sync-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background-color: var(--ae-accent);
  flex-shrink: 0;
  box-shadow: 0 0 8px var(--ae-accent-soft);
  animation: gacha-pulse 1.2s ease-in-out infinite;
}

.gacha-sync-inline__text {
  font-family: var(--ae-font-mono);
  font-size: 12px;
  font-variant-numeric: tabular-nums;
  color: var(--ae-text-primary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

@keyframes gacha-pulse {
  0%, 100% {
    opacity: 0.45;
    transform: scale(0.88);
  }
  50% {
    opacity: 1;
    transform: scale(1.1);
  }
}

.gacha-header__actions {
  display: flex;
  align-items: center;
  gap: 7px;
  flex-shrink: 0;
}

/* 0px-Height 2px Bottom Optical Scanline */
.gacha-header__scanline {
  position: absolute;
  left: 0;
  right: 0;
  bottom: 0;
  height: 2px;
  pointer-events: none;
  overflow: hidden;
  opacity: 0;
  transition: opacity 180ms ease;
}

.gacha-header__scanline.is-active {
  opacity: 1;
}

.gacha-header__scanbar {
  display: block;
  width: 38%;
  height: 100%;
  background: var(--ae-optical-shimmer);
  border-radius: 999px;
  animation: ae-indeterminate 1.45s cubic-bezier(0.4, 0, 0.2, 1) infinite;
}

/* Equal-Height Locked Multi-Column Pool Stage */
.pool-stage {
  position: relative;
  flex: 1 1 auto;
  min-height: 0;
  display: flex;
}

.pool-columns {
  flex: 1 1 auto;
  min-width: 0;
  min-height: 0;
  display: flex;
  align-items: stretch;
  gap: 12px;
  overflow-x: auto;
  overflow-y: hidden;
  scroll-behavior: smooth;
}

.pool-columns.is-scroll-mode {
  scroll-snap-type: x mandatory;
}

.pool-nav {
  position: absolute;
  top: 50%;
  transform: translateY(-50%);
  z-index: 20;
  width: 32px;
  height: 54px;
  padding: 0;
  border-radius: 999px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  background: var(--ae-control-fill);
  backdrop-filter: blur(20px) saturate(140%);
  -webkit-backdrop-filter: blur(20px) saturate(140%);
  border: 1px solid rgba(255, 255, 255, 0.09);
  box-shadow: var(--ae-shadow-sm);
  color: var(--ae-text-secondary);
  cursor: pointer;
  transition:
    background-color 140ms var(--ae-ease),
    border-color 140ms var(--ae-ease),
    color 140ms var(--ae-ease),
    transform 140ms var(--ae-ease);
}

.pool-nav svg {
  width: 16px;
  height: 16px;
  display: block;
}

.pool-nav:hover {
  background: var(--ae-control-fill-hover);
  border-color: rgba(255, 255, 255, 0.16);
  color: var(--ae-text-primary);
}

.pool-nav:active {
  background: var(--ae-control-fill-active);
}

.pool-nav--prev {
  left: -16px;
}

.pool-nav--next {
  right: -16px;
}

.fade-enter-active,
.fade-leave-active {
  transition: opacity 160ms var(--ae-ease);
}

.fade-enter-from,
.fade-leave-to {
  opacity: 0;
}

.pool-col {
  display: flex;
  flex-direction: column;
  min-height: 0;
  overflow: hidden;
  isolation: isolate;
  clip-path: inset(0 round var(--ae-r-lg));
  scroll-snap-align: start;
  scroll-snap-stop: always;
  background-color: rgba(18, 23, 34, 0.48);
  border-color: rgba(255, 255, 255, 0.065);
  box-shadow: none;
}

.pool-col.is-fit {
  flex: 1 1 0;
  min-width: 0;
  height: 100%;
}

.pool-col.is-scroll {
  flex: 0 0 348px;
  width: 348px;
  height: 100%;
}

/* Fixed Column Header */
.pool-col__head {
  padding: 12px 14px 10px;
  border-bottom: 1px solid rgba(255, 255, 255, 0.065);
  display: flex;
  flex-direction: column;
  gap: 8px;
  flex-shrink: 0;
}

.pool-col__title-row {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 8px;
  min-width: 0;
}

.pool-col__name {
  margin: 0;
  font-size: 14.5px;
  font-weight: 650;
  letter-spacing: 0.01em;
  line-height: 1.25;
  color: var(--ae-text-primary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  min-width: 0;
}

.pool-col__dates {
  font-size: 11px;
  color: var(--ae-text-tertiary);
  white-space: nowrap;
  flex-shrink: 0;
}

/* 3-Cell Equal-Width KPI Strip */
.pool-col__kpis {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 8px;
}

.kpi-cell {
  background: rgba(255, 255, 255, 0.032);
  border: 1px solid rgba(255, 255, 255, 0.045);
  border-radius: 6px;
  padding: 6px 8px;
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.kpi-label {
  font-size: 10.5px;
  line-height: 1.2;
  color: rgba(216, 224, 238, 0.56);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.kpi-value {
  font-size: 13.5px;
  font-weight: 650;
  line-height: 1.2;
  color: var(--ae-text-primary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.kpi-value.is-rank-5 {
  color: var(--ae-rank-5);
}

.kpi-value.is-rank-6 {
  color: var(--ae-rank-6);
}

.kpi-count {
  display: inline-flex;
  align-items: baseline;
  min-width: 0;
}

.kpi-rate {
  margin-left: 4px;
  font-size: 10px;
  font-weight: 500;
  color: rgba(216, 224, 238, 0.52);
  white-space: nowrap;
}

/* Independently Scrollable Single-Column Reverse-Chronological List */
.pool-col__list {
  flex: 1 1 auto;
  min-height: 0;
  overflow-y: auto;
  padding: 8px 10px 12px;
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.pool-col__list::-webkit-scrollbar {
  width: 5px;
}

.pool-col__list::-webkit-scrollbar-track {
  background: transparent;
}

.pool-col__list::-webkit-scrollbar-thumb {
  background-color: rgba(255, 255, 255, 0.14);
  border-radius: var(--ae-r-pill);
}

.pool-col__list::-webkit-scrollbar-thumb:hover {
  background-color: rgba(255, 255, 255, 0.24);
}

.pool-col__empty {
  flex: 1 1 auto;
  min-height: 96px;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: var(--ae-text-sm);
  color: rgba(216, 224, 238, 0.52);
}

/* Empty State */
.gacha-empty-state {
  text-align: center;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 6px;
  flex: 1 1 auto;
  min-height: 0;
  background-color: rgba(18, 23, 34, 0.48);
  border-color: rgba(255, 255, 255, 0.065);
  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.24);
}

.gacha-empty-state__title {
  margin: 0;
  font-size: var(--ae-text-md);
  font-weight: 600;
  color: var(--ae-text-primary);
}

.gacha-empty-state__desc {
  margin: 0;
  font-size: var(--ae-text-sm);
  color: var(--ae-text-secondary);
}

/* Fixed Floating Toast (Zero Layout Shift) */
.gacha-toast {
  position: fixed;
  top: 56px;
  right: 24px;
  z-index: 60;
  max-width: min(440px, calc(100vw - 48px));
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.gacha-toast__body {
  display: flex;
  align-items: center;
  gap: 9px;
  min-width: 0;
}

.gacha-toast__text {
  font-size: var(--ae-text-sm);
  color: var(--ae-text-primary);
  line-height: 1.4;
  word-break: break-word;
}

.gacha-toast-enter-active,
.gacha-toast-leave-active {
  transition:
    opacity var(--ae-dur-fast) var(--ae-ease),
    transform var(--ae-dur-fast) var(--ae-ease);
}

.gacha-toast-enter-from,
.gacha-toast-leave-to {
  opacity: 0;
  transform: translateY(-6px);
}

/* Endfield Manual Credential Dialog */
.manual-dialog-body {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.manual-dialog-note {
  margin: 0;
  font-size: var(--ae-text-xs);
  color: var(--ae-text-tertiary);
  line-height: 1.45;
}

.manual-dialog-actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 8px;
  margin-top: 2px;
}
</style>
