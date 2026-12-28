<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, type GameMeta, type GameSummary, type SyncProgress } from '../api'

const props = defineProps<{
  gameMeta: GameMeta
}>()

const summary = ref<GameSummary | null>(null)
const selectedUID = ref('')
const progress = ref<SyncProgress | null>(null)
const busy = ref(false)
const feedback = ref<{ type: 'ok' | 'warn' | 'err'; text: string } | null>(null)

// One-time credential input for memory_input games (memory only, NEVER saved to disk or config).
const memoryInput = ref('')

const gameId = computed(() => props.gameMeta.id)
const credentialMode = computed(() => props.gameMeta.capabilities.gachaCredentialMode ?? 'webcache')
const highRankLabel = computed(() => (gameId.value === 'genshin' ? '五星' : '六星'))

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

async function onChangeUID(event: Event) {
  const uid = (event.target as HTMLSelectElement).value
  if (!uid) return
  selectedUID.value = uid
  busy.value = true
  feedback.value = null
  try {
    applySummary(await api.gacha.getSummaryForUID(gameId.value, uid))
  } catch (err) {
    feedback.value = { type: 'err', text: err instanceof Error ? err.message : String(err) }
  } finally {
    busy.value = false
  }
}

watch(
  () => gameId.value,
  () => {
    progress.value = null
    memoryInput.value = ''
    selectedUID.value = ''
    void loadSummary()
  },
  { immediate: true },
)

function pityPercent(current: number, max: number): number {
  if (!max || max <= 0) return 0
  return Math.min(100, Math.round((current / max) * 100))
}

function pityBarClass(current: number, max: number): string {
  const pct = pityPercent(current, max)
  if (pct >= 80) return 'danger'
  if (pct >= 60) return 'warn'
  return ''
}

function chipClass(pity: number, max: number): string {
  if (!max) return ''
  if (pity <= max * 0.4) return 'early'
  if (pity >= max * 0.8) return 'late'
  return ''
}

async function onSyncGenshin() {
  busy.value = true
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
  }
}

async function onImportUIGF() {
  busy.value = true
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
      feedback.value = { type: 'ok', text: '已导入 UIGF v4.2。' }
    }
  } catch (err) {
    feedback.value = { type: 'err', text: err instanceof Error ? err.message : String(err) }
  } finally {
    busy.value = false
  }
}

async function onExportUIGF() {
  busy.value = true
  feedback.value = null
  try {
    const outPath = await api.gacha.exportGenshinUIGF(selectedUID.value)
    if (!outPath) return
    feedback.value = { type: 'ok', text: `已导出 UIGF v4.2：${outPath}` }
  } catch (err) {
    feedback.value = { type: 'err', text: err instanceof Error ? err.message : String(err) }
  } finally {
    busy.value = false
  }
}

async function onSyncEndfieldLog() {
  busy.value = true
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
      feedback.value = { type: 'ok', text: lp?.message || '抽卡同步完成。' }
    }
  } catch (err) {
    feedback.value = { type: 'err', text: err instanceof Error ? err.message : String(err) }
  } finally {
    busy.value = false
  }
}

async function onSyncEndfieldInput() {
  const token = memoryInput.value
  if (!token.trim()) {
    feedback.value = { type: 'warn', text: '请先粘贴一次性抽卡链接或 Token。' }
    return
  }
  busy.value = true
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
      feedback.value = { type: 'ok', text: lp?.message || '同步完成，输入已清空。' }
    }
  } catch (err) {
    feedback.value = { type: 'err', text: err instanceof Error ? err.message : String(err) }
  } finally {
    // Always wipe credential from component state immediately after call.
    memoryInput.value = ''
    busy.value = false
  }
}

async function onImportEndfieldJSON() {
  busy.value = true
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
      feedback.value = { type: 'ok', text: '已导入 JSON。' }
    }
  } catch (err) {
    feedback.value = { type: 'err', text: err instanceof Error ? err.message : String(err) }
  } finally {
    busy.value = false
  }
}

async function onExportEndfieldJSON() {
  busy.value = true
  feedback.value = null
  try {
    const outPath = await api.gacha.exportEndfieldJSON(selectedUID.value)
    if (!outPath) return
    feedback.value = { type: 'ok', text: `已导出 JSON：${outPath}` }
  } catch (err) {
    feedback.value = { type: 'err', text: err instanceof Error ? err.message : String(err) }
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div>
    <!-- Actions -->
    <section class="card">
      <div class="row between">
        <div>
          <strong>抽卡同步与导入导出</strong>
          <div class="muted row" style="margin-top: 2px">
            <span>总抽数：<strong>{{ summary?.total ?? 0 }}</strong></span>
            <template v-if="summary && summary.uids && summary.uids.length > 1">
              <span>· UID:</span>
              <select
                :value="selectedUID"
                :disabled="busy"
                style="padding: 2px 6px; font-size: 12px"
                @change="onChangeUID"
              >
                <option v-for="u in summary.uids" :key="u" :value="u">{{ u }}</option>
              </select>
            </template>
            <template v-else-if="summary?.uid">
              <span>· UID: {{ summary.uid }}</span>
            </template>
            <template v-if="summary?.updatedAt">
              <span>· 更新于 {{ summary.updatedAt.slice(0, 19).replace('T', ' ') }}</span>
            </template>
          </div>
        </div>

        <div v-if="credentialMode === 'webcache'" class="row">
          <button class="primary" :disabled="busy" @click="onSyncGenshin">同步抽卡</button>
          <button :disabled="busy" @click="onImportUIGF">导入 UIGF v4.2</button>
          <button :disabled="busy" @click="onExportUIGF">导出 UIGF v4.2</button>
        </div>

        <div v-else class="row">
          <button class="primary" :disabled="busy" @click="onSyncEndfieldLog">
            自动读取日志同步
          </button>
          <button :disabled="busy" @click="onImportEndfieldJSON">导入 JSON</button>
          <button :disabled="busy" @click="onExportEndfieldJSON">导出 JSON</button>
        </div>
      </div>

      <!-- One-time paste input for memory_input mode -->
      <div v-if="credentialMode === 'memory_input'" style="margin-top: 10px">
        <div class="row">
          <input
            v-model="memoryInput"
            type="password"
            autocomplete="off"
            placeholder="粘贴一次性抽卡链接或 Token"
            style="flex: 1; min-width: 220px"
          />
          <button :disabled="busy || !memoryInput.trim()" @click="onSyncEndfieldInput">
            使用一次性凭证同步
          </button>
        </div>
        <div class="muted" style="margin-top: 4px">
          安全说明：凭证<strong>仅内存使用、不落盘</strong>，同步后立即丢弃并清空输入框。
        </div>
      </div>

      <div v-if="progress && !progress.done" class="muted" style="margin-top: 8px">
        {{ progress.message || `${progress.stage} ${progress.pool} 第 ${progress.page} 页` }}
        <template v-if="progress.fetched > 0">（已拉取 {{ progress.fetched }} 条）</template>
      </div>
      <div v-if="feedback" class="notice" :class="feedback.type">{{ feedback.text }}</div>
    </section>

    <!-- Pools summary -->
    <div v-if="summary && summary.pools.length" class="pool-grid">
      <section v-for="pool in summary.pools" :key="pool.poolKey" class="card" style="margin: 0">
        <div class="row between">
          <strong>{{ pool.poolName }}</strong>
          <span class="muted">共 {{ pool.total }} 抽</span>
        </div>

        <div class="row between muted" style="margin: 8px 0 4px">
          <span>当前垫数：<strong>{{ pool.currentPity }}</strong> / {{ pool.maxPity }}</span>
          <span>
            {{ highRankLabel }}：{{ pool.fiveStarCount }}
            <template v-if="pool.avgFiveStar > 0">
              （平均 {{ pool.avgFiveStar.toFixed(1) }} 抽）
            </template>
          </span>
        </div>

        <div class="progress" :class="pityBarClass(pool.currentPity, pool.maxPity)">
          <span :style="{ width: `${pityPercent(pool.currentPity, pool.maxPity)}%` }" />
        </div>

        <div v-if="pool.items && pool.items.length" class="highlight-list">
          <span
            v-for="(item, idx) in pool.items"
            :key="`${pool.poolKey}-${idx}-${item.time}`"
            class="highlight-chip"
            :class="chipClass(item.pity, pool.maxPity)"
            :title="item.time"
          >
            {{ item.name }} ({{ item.pity }})
          </span>
        </div>
        <div v-else class="muted" style="margin-top: 8px">暂无{{ highRankLabel }}记录</div>
      </section>
    </div>

    <div v-else class="card muted">暂无抽卡数据。</div>
  </div>
</template>
