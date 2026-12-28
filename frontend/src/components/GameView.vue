<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  api,
  createDefaultGameConfig,
  formatBytes,
  getFPSUnlockConfig,
  getRenderMode,
  type Config,
  type FPSUnlockConfig,
  type GameConfig,
  type GameMeta,
  type GameStatus,
  type TaskProgress,
  type VersionInfo,
} from '../api'
import GachaView from './GachaView.vue'

const props = defineProps<{
  gameMeta: GameMeta
  config: Config
}>()

const emit = defineEmits<{
  'update-config': [cfg: Config]
  'open-settings': []
}>()

const activeTab = ref<'launch' | 'gacha'>('launch')
const status = ref<GameStatus | null>(null)
const versionInfo = ref<VersionInfo | null>(null)
const taskProgress = ref<TaskProgress | null>(null)
const busyAction = ref('')
const feedback = ref<{ type: 'ok' | 'warn' | 'err'; text: string } | null>(null)

// FPS unlock confirmation modal state
const showFpsModal = ref(false)
const customFpsInput = ref('120')

const gameId = computed(() => props.gameMeta.id)
const caps = computed(() => props.gameMeta.capabilities)

const gameCfg = computed<GameConfig>(
  () => props.config.games[gameId.value] ?? createDefaultGameConfig(gameId.value),
)

const renderMode = computed(() => getRenderMode(gameCfg.value))
const fpsUnlock = computed<FPSUnlockConfig>(() => getFPSUnlockConfig(gameCfg.value))

const RENDER_MODE_LABELS: Record<string, string> = {
  vulkan: 'Vulkan 优先（推荐）',
  dx11: 'DirectX 11 优先（显卡兼容性最佳）',
}

const STAGE_LABELS: Record<string, string> = {
  fetching_manifest: '获取更新清单',
  verifying: '校验文件',
  downloading: '下载中',
  extracting: '解压中',
  staging: '准备更新文件',
  patching: '应用差分补丁',
  replacing: '写入游戏文件',
  completed: '已完成',
  cancelled: '已取消',
  failed: '失败',
}

function renderModeLabel(mode: string): string {
  return RENDER_MODE_LABELS[mode] ?? mode
}

function stageLabel(stage: string): string {
  return STAGE_LABELS[stage] ?? (stage || '处理中')
}

const gameTitle = computed(() => `${props.gameMeta.name}（国服官服）`)

const isProgressIndeterminate = computed(() => {
  const p = taskProgress.value
  return Boolean(p && p.totalFiles === 0 && p.totalBytes === 0)
})

const progressMetaText = computed(() => {
  const p = taskProgress.value
  if (!p) return ''
  if (p.totalFiles === 0 && p.totalBytes === 0) return '处理中...'
  const parts: string[] = []
  if (p.totalFiles > 0) {
    parts.push(`${p.completedFiles}/${p.totalFiles}`)
  }
  if (p.totalBytes > 0) {
    parts.push(`${formatBytes(p.downloadedBytes)} / ${formatBytes(p.totalBytes)}`)
  }
  if (p.speedBytesPerSec > 0) {
    parts.push(`${formatBytes(p.speedBytesPerSec)}/s`)
  }
  return parts.join(' · ')
})

const progressPercent = computed(() => {
  const p = taskProgress.value
  if (!p) return 0
  if (p.totalBytes > 0) return Math.min(100, Math.round((p.downloadedBytes / p.totalBytes) * 100))
  if (p.totalFiles > 0) return Math.min(100, Math.round((p.completedFiles / p.totalFiles) * 100))
  return 0
})

const versionStatusLabel = computed(() => {
  const s = versionInfo.value?.status
  if (s === 'up_to_date') return { text: '已是最新', cls: 'ok' }
  if (s === 'update_available') return { text: '有可用更新', cls: 'warn' }
  if (s === 'not_installed') return { text: '未检测到安装', cls: 'warn' }
  if (s === 'error') return { text: '检查失败', cls: 'err' }
  return null
})

async function refreshStatus() {
  try {
    status.value = await api.launcher.getStatus(gameId.value)
  } catch (err) {
    feedback.value = { type: 'err', text: err instanceof Error ? err.message : String(err) }
  }
}

watch(
  () => [gameId.value, gameCfg.value.gameDir],
  () => {
    feedback.value = null
    versionInfo.value = null
    taskProgress.value = null
    if (!caps.value.gacha && activeTab.value === 'gacha') {
      activeTab.value = 'launch'
    }
    void refreshStatus()
  },
  { immediate: true },
)

watch(
  () => fpsUnlock.value.targetFPS,
  (fps) => {
    customFpsInput.value = String(fps || 120)
  },
  { immediate: true },
)

function patchGameCfg(patch: Partial<GameConfig>) {
  emit('update-config', {
    ...props.config,
    games: {
      ...props.config.games,
      [gameId.value]: {
        ...gameCfg.value,
        ...patch,
      },
    },
  })
}

function patchExtra(patch: Record<string, any>) {
  patchGameCfg({
    extra: {
      ...(gameCfg.value.extra ?? {}),
      ...patch,
    },
  })
}

function patchFpsUnlock(patch: Partial<FPSUnlockConfig>) {
  patchExtra({
    fpsUnlock: {
      ...fpsUnlock.value,
      ...patch,
    },
  })
}

function onToggleFpsUnlock(event: Event) {
  const checked = (event.target as HTMLInputElement).checked
  if (!checked) {
    patchFpsUnlock({ enabled: false })
    return
  }
  // Always require explicit confirmation dialog before enabling FPS unlock.
  ;(event.target as HTMLInputElement).checked = false
  showFpsModal.value = true
}

function confirmEnableFpsUnlock() {
  showFpsModal.value = false
  patchFpsUnlock({ enabled: true, acknowledgedRisk: true })
}

function cancelEnableFpsUnlock() {
  showFpsModal.value = false
}

function setPresetFps(fps: number) {
  customFpsInput.value = String(fps)
  patchFpsUnlock({ targetFPS: fps })
}

function applyCustomFps() {
  const val = Number.parseInt(customFpsInput.value, 10)
  if (!Number.isFinite(val) || val < 60 || val > 360) {
    feedback.value = { type: 'warn', text: '目标帧率请输入 60 ~ 360 之间的整数。' }
    return
  }
  patchFpsUnlock({ targetFPS: val })
  feedback.value = null
}

async function onRefreshStatus() {
  busyAction.value = 'refresh'
  feedback.value = null
  try {
    status.value = await api.launcher.getStatus(gameId.value)
  } catch (err) {
    feedback.value = { type: 'err', text: err instanceof Error ? err.message : String(err) }
  } finally {
    busyAction.value = ''
  }
}

async function onAutoDetect() {
  busyAction.value = 'detect'
  feedback.value = null
  try {
    const res = await api.launcher.detectGame(gameId.value)
    if (!res.found) {
      feedback.value = {
        type: 'warn',
        text: `未自动检测到${props.gameMeta.name}国服官服目录，请前往设置手动选择。`,
      }
      return
    }
    const nextCfg: Config = {
      ...props.config,
      games: {
        ...props.config.games,
        [gameId.value]: {
          ...gameCfg.value,
          gameDir: res.gameDir || gameCfg.value.gameDir,
          launcherPath: res.launcherPath || gameCfg.value.launcherPath,
        },
      },
    }
    emit('update-config', nextCfg)
    status.value = await api.launcher.getStatus(gameId.value)
    feedback.value = { type: 'ok', text: `已检测到${props.gameMeta.name}路径。` }
  } catch (err) {
    feedback.value = { type: 'err', text: err instanceof Error ? err.message : String(err) }
  } finally {
    busyAction.value = ''
  }
}

async function onLaunchGame() {
  busyAction.value = 'launch'
  feedback.value = null
  try {
    const saved = await api.config.saveConfig(props.config)
    emit('update-config', saved)
    const cfg = saved.games[gameId.value] ?? gameCfg.value
    const msg = await api.launcher.launchGame({
      game: gameId.value,
      runAsAdmin: cfg.runAsAdmin,
      borderless: cfg.borderless,
      width: Number(cfg.width) > 0 ? Number(cfg.width) : 0,
      height: Number(cfg.height) > 0 ? Number(cfg.height) : 0,
      renderMode:
        caps.value.renderModes && caps.value.renderModes.length > 0
          ? getRenderMode(cfg)
          : undefined,
      extraArgs: cfg.extraArgs || '',
      fpsUnlockEnabled: caps.value.fpsUnlock ? getFPSUnlockConfig(cfg).enabled : false,
      targetFPS: caps.value.fpsUnlock ? getFPSUnlockConfig(cfg).targetFPS : undefined,
      fpsUnlockAcknowledgedRisk: caps.value.fpsUnlock
        ? getFPSUnlockConfig(cfg).acknowledgedRisk
        : false,
    })
    feedback.value = { type: 'ok', text: msg || '已发起启动。' }
    await refreshStatus()
  } catch (err) {
    feedback.value = { type: 'err', text: err instanceof Error ? err.message : String(err) }
  } finally {
    busyAction.value = ''
  }
}

async function onOpenOfficialLauncher() {
  busyAction.value = 'launcher'
  feedback.value = null
  try {
    await api.launcher.openOfficialLauncher(gameId.value)
    feedback.value = { type: 'ok', text: '已打开官方启动器。' }
  } catch (err) {
    feedback.value = { type: 'err', text: err instanceof Error ? err.message : String(err) }
  } finally {
    busyAction.value = ''
  }
}

async function onCheckUpdate() {
  busyAction.value = 'check'
  feedback.value = null
  try {
    versionInfo.value = await api.updater.checkUpdate(gameId.value)
  } catch (err) {
    feedback.value = { type: 'err', text: err instanceof Error ? err.message : String(err) }
  } finally {
    busyAction.value = ''
  }
}

async function onUpdateGame() {
  busyAction.value = 'update'
  feedback.value = null
  taskProgress.value = null
  let lastProgress: TaskProgress | null = null
  try {
    await api.updater.updateGame(gameId.value, (p) => {
      lastProgress = p
      taskProgress.value = p
    })
    if (!(lastProgress as TaskProgress | null)?.error) {
      feedback.value = { type: 'ok', text: '更新完成。' }
    }
  } catch (err) {
    feedback.value = { type: 'err', text: err instanceof Error ? err.message : String(err) }
  } finally {
    busyAction.value = ''
  }
}

async function onVerifyRepair() {
  busyAction.value = 'verify'
  feedback.value = null
  taskProgress.value = null
  let lastProgress: TaskProgress | null = null
  try {
    await api.updater.verifyAndRepair(gameId.value, (p) => {
      lastProgress = p
      taskProgress.value = p
    })
    if (!(lastProgress as TaskProgress | null)?.error) {
      feedback.value = { type: 'ok', text: '校验与修复完成。' }
    }
  } catch (err) {
    feedback.value = { type: 'err', text: err instanceof Error ? err.message : String(err) }
  } finally {
    busyAction.value = ''
  }
}

async function onCancelTask() {
  await api.updater.cancelTask(gameId.value)
}
</script>

<template>
  <div>
    <div class="page-header">
      <h1 class="page-title">{{ gameTitle }}</h1>
      <div class="tabs">
        <button
          class="tab-btn"
          :class="{ active: activeTab === 'launch' }"
          @click="activeTab = 'launch'"
        >
          启动与更新
        </button>
        <button
          v-if="caps.gacha"
          class="tab-btn"
          :class="{ active: activeTab === 'gacha' }"
          @click="activeTab = 'gacha'"
        >
          抽卡记录
        </button>
      </div>
    </div>

    <div v-if="feedback" class="notice" :class="feedback.type" style="margin-bottom: 12px">
      {{ feedback.text }}
    </div>

    <template v-if="activeTab === 'launch'">
      <!-- Game status & actions -->
      <section class="card">
        <div class="row between">
          <div>
            <div class="row">
              <strong>游戏路径</strong>
              <span v-if="status?.running" class="badge ok">运行中</span>
              <span v-else-if="status?.installed" class="badge ok">已就绪</span>
              <span v-else class="badge warn">未配置</span>
              <span v-if="status?.version" class="badge">v{{ status.version }}</span>
            </div>
            <div class="mono muted" style="margin-top: 4px">
              {{ gameCfg.gameDir || '尚未设置游戏目录' }}
            </div>
          </div>
          <div class="row">
            <button :disabled="Boolean(busyAction)" @click="onRefreshStatus">刷新状态</button>
            <button v-if="!status?.installed" :disabled="Boolean(busyAction)" @click="onAutoDetect">
              自动检测
            </button>
            <button v-if="!status?.installed" @click="emit('open-settings')">前往设置</button>
            <button :disabled="Boolean(busyAction)" @click="onOpenOfficialLauncher">
              打开官方启动器
            </button>
            <button
              class="primary"
              :disabled="Boolean(busyAction) || !status?.installed || status?.running"
              @click="onLaunchGame"
            >
              {{ busyAction === 'launch' ? '启动中…' : status?.running ? '运行中' : '启动游戏' }}
            </button>
          </div>
        </div>
      </section>

      <!-- Launch options -->
      <section class="card">
        <h3>启动参数</h3>
        <div class="grid-2">
          <div class="row">
            <label class="field-inline">
              <input
                type="checkbox"
                :checked="gameCfg.borderless"
                @change="patchGameCfg({ borderless: ($event.target as HTMLInputElement).checked })"
              />
              无边框窗口
            </label>
            <label class="field-inline">
              <input
                type="checkbox"
                :checked="gameCfg.runAsAdmin"
                @change="patchGameCfg({ runAsAdmin: ($event.target as HTMLInputElement).checked })"
              />
              以管理员运行
            </label>
          </div>

          <div class="field-inline">
            <span class="label">分辨率</span>
            <input
              type="number"
              style="width: 84px"
              min="0"
              placeholder="默认"
              :value="gameCfg.width > 0 ? gameCfg.width : ''"
              @change="
                patchGameCfg({
                  width: Math.max(0, Number(($event.target as HTMLInputElement).value.trim()) || 0),
                })
              "
            />
            <span>×</span>
            <input
              type="number"
              style="width: 84px"
              min="0"
              placeholder="默认"
              :value="gameCfg.height > 0 ? gameCfg.height : ''"
              @change="
                patchGameCfg({
                  height: Math.max(
                    0,
                    Number(($event.target as HTMLInputElement).value.trim()) || 0,
                  ),
                })
              "
            />
            <span class="muted">留空则沿用游戏内分辨率设置</span>
          </div>
        </div>

        <div v-if="caps.renderModes && caps.renderModes.length > 0" class="field-inline" style="margin-top: 10px">
          <span class="label">渲染模式</span>
          <select
            :value="renderMode"
            @change="patchExtra({ renderMode: ($event.target as HTMLSelectElement).value })"
          >
            <option v-for="mode in caps.renderModes" :key="mode" :value="mode">
              {{ renderModeLabel(mode) }}
            </option>
          </select>
        </div>

        <div class="field" style="margin-top: 10px">
          <span class="label">附加启动参数（可选）</span>
          <input
            type="text"
            :value="gameCfg.extraArgs"
            placeholder="例如：-monitor 1"
            @input="patchGameCfg({ extraArgs: ($event.target as HTMLInputElement).value })"
          />
        </div>
      </section>

      <!-- Capability-gated FPS Unlock -->
      <section v-if="caps.fpsUnlock" class="card">
        <div class="row between">
          <h3>解锁帧率</h3>
          <label class="field-inline">
            <input
              type="checkbox"
              :checked="fpsUnlock.enabled"
              @change="onToggleFpsUnlock"
            />
            <span>{{ fpsUnlock.enabled ? '已启用' : '默认关闭' }}</span>
          </label>
        </div>

        <div class="row" style="margin-top: 8px">
          <span class="label">目标帧率</span>
          <button
            v-for="fps in [60, 90, 120]"
            :key="fps"
            :class="{ primary: fpsUnlock.targetFPS === fps }"
            @click="setPresetFps(fps)"
          >
            {{ fps }}
          </button>
          <span class="label" style="margin-left: 4px">自定义</span>
          <input
            v-model="customFpsInput"
            type="number"
            min="60"
            max="360"
            style="width: 76px"
            @keyup.enter="applyCustomFps"
          />
          <button @click="applyCustomFps">应用</button>
        </div>

        <div class="notice warn">
          开启需要管理员权限（启动时触发系统 UAC 提权），并会在游戏运行期间通过无界面后台进程（<code>Aether.exe genshin --fps-unlock</code>）修改运行中游戏进程内存，存在理论 ToS 风险。若游戏版本更新导致特征码不匹配，将自动安全退出且绝不盲写内存。
        </div>
      </section>

      <!-- Capability-gated Version check / update / verify -->
      <section v-if="caps.updater" class="card">
        <div class="row between">
          <div class="row">
            <h3 style="margin: 0">版本与校验</h3>
            <span v-if="versionStatusLabel" class="badge" :class="versionStatusLabel.cls">
              {{ versionStatusLabel.text }}
            </span>
          </div>
          <div class="row">
            <button :disabled="Boolean(busyAction)" @click="onCheckUpdate">检查更新</button>
            <button
              :disabled="Boolean(busyAction) || !status?.installed"
              @click="onUpdateGame"
            >
              更新游戏
            </button>
            <button
              :disabled="Boolean(busyAction) || !status?.installed"
              @click="onVerifyRepair"
            >
              校验修复
            </button>
            <button
              v-if="busyAction === 'update' || busyAction === 'verify'"
              class="danger"
              @click="onCancelTask"
            >
              取消
            </button>
          </div>
        </div>

        <div v-if="versionInfo" class="muted" style="margin-top: 8px">
          本地版本：{{ versionInfo.localVersion || '未知' }} / 最新版本：{{ versionInfo.remoteVersion || '未知' }}
          <div v-if="versionInfo.error" class="notice err">{{ versionInfo.error }}</div>
          <div v-if="versionInfo.fallbackHint" class="notice warn">
            {{ versionInfo.fallbackHint }}
          </div>
        </div>

        <div v-if="taskProgress" style="margin-top: 10px">
          <div class="row between muted" style="margin-bottom: 4px">
            <span>
              {{ stageLabel(taskProgress.stage) }}
              <template v-if="taskProgress.currentFile"> · {{ taskProgress.currentFile }}</template>
            </span>
            <span>{{ progressMetaText }}</span>
          </div>
          <div class="progress" :class="{ indeterminate: isProgressIndeterminate }">
            <span :style="isProgressIndeterminate ? undefined : { width: `${progressPercent}%` }" />
          </div>
          <div v-if="taskProgress.error" class="notice err">
            {{ taskProgress.error }}（如持续失败建议使用“打开官方启动器”兜底）
          </div>
        </div>
      </section>
    </template>

    <GachaView v-else-if="caps.gacha" :game-meta="gameMeta" />

    <!-- FPS Unlock Risk Warning Modal -->
    <div v-if="showFpsModal" class="modal-backdrop" @click.self="cancelEnableFpsUnlock">
      <div class="modal">
        <h3>确认启用{{ gameMeta.name }}解锁帧率？</h3>
        <p>启用前请了解以下风险与行为说明：</p>
        <ul>
          <li>需要管理员权限（启动时将触发系统 <strong>UAC 提权</strong>）。</li>
          <li>游戏运行期间将通过无界面后台进程（<code>Aether.exe genshin --fps-unlock</code>）修改运行中 <code>{{ gameMeta.exeName }}</code> 进程内存，存在<strong>理论上的服务条款（ToS）风险</strong>，请自行承担。</li>
          <li>若游戏版本更新导致特征码不匹配，将自动安全退出且<strong>绝不盲写内存</strong>。</li>
        </ul>
        <div class="row" style="justify-content: flex-end">
          <button @click="cancelEnableFpsUnlock">取消</button>
          <button class="primary" @click="confirmEnableFpsUnlock">我已知晓风险并启用</button>
        </div>
      </div>
    </div>
  </div>
</template>
