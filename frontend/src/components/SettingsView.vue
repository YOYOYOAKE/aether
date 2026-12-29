<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  api,
  createDefaultGameConfig,
  getFPSUnlockConfig,
  getRenderMode,
  type AfterLaunchAction,
  type BackgroundInfo,
  type CloseAction,
  type Config,
  type FPSUnlockConfig,
  type GameConfig,
  type GameMeta,
  type WindowMaterial,
} from '../api'
import { useGameTasks } from '../composables/useGameTasks'
import {
  UiBadge,
  UiButton,
  UiDialog,
  UiInput,
  UiNavList,
  UiPanel,
  UiProgress,
  UiSegmented,
  UiSelect,
  UiSettingGroup,
  UiSettingRow,
  UiSwitch,
  type UiNavItem,
  type UiSegmentedItem,
  type UiSelectOption,
} from './ui'

type LauncherTab = 'general' | 'download' | 'about'
type GameTab = 'launch' | 'graphics' | 'maintenance'

const props = defineProps<{
  scope: 'launcher' | string
  config: Config
  games: GameMeta[]
  backgrounds: Record<string, BackgroundInfo>
}>()

const emit = defineEmits<{
  'update-config': [cfg: Config]
  'background-updated': [info: BackgroundInfo]
  back: []
}>()

function cloneConfig(cfg: Config): Config {
  return JSON.parse(JSON.stringify(cfg)) as Config
}

const launcherTab = ref<LauncherTab>('general')
const gameTab = ref<GameTab>('launch')
const draft = ref<Config>(cloneConfig(props.config))
const dataDir = ref('')
const busy = ref('')
const saving = ref(false)
const dirty = ref(false)
const feedback = ref<{ type: 'ok' | 'warn' | 'err'; text: string } | null>(null)
const showFpsModal = ref(false)

const {
  statusByGame,
  versionByGame,
  taskByGame,
  busyByGame,
  refreshStatus: refreshSharedStatus,
  checkUpdate: runCheckUpdate,
  startUpdate: runStartUpdate,
  startVerify: runStartVerify,
  cancelTask,
  dismissTask,
  stageLabel,
  isTaskRunningFor,
  taskProgressPercent,
  taskIsIndeterminate,
  taskProgressMeta,
} = useGameTasks()

// String mirrors for number & text inputs so typing never jumps cursor
const maxConcurrencyInput = ref(String(props.config.download?.maxConcurrency ?? 4))
const speedLimitInput = ref(String(props.config.download?.speedLimitKBps ?? 0))
const widthInput = ref('')
const heightInput = ref('')
const extraArgsInput = ref('')
const customFpsInput = ref('120')

let debounceTimer: ReturnType<typeof setTimeout> | null = null
let feedbackTimer: ReturnType<typeof setTimeout> | null = null

function setFeedback(next: { type: 'ok' | 'warn' | 'err'; text: string } | null) {
  if (feedbackTimer) {
    clearTimeout(feedbackTimer)
    feedbackTimer = null
  }
  feedback.value = next
  if (next && (next.type === 'ok' || next.type === 'warn')) {
    feedbackTimer = setTimeout(() => {
      feedback.value = null
      feedbackTimer = null
    }, 4000)
  }
}

const isLauncherScope = computed(() => props.scope === 'launcher')
const activeGameMeta = computed(
  () => props.games.find((g) => g.id === props.scope) ?? props.games[0] ?? null,
)
const activeGameId = computed(() => activeGameMeta.value?.id ?? '')
const activeGameCaps = computed(() => activeGameMeta.value?.capabilities ?? null)
const activeGameCfg = computed<GameConfig>(() =>
  activeGameMeta.value
    ? (draft.value.games[activeGameMeta.value.id] ??
      createDefaultGameConfig(activeGameMeta.value.id))
    : createDefaultGameConfig('genshin'),
)
const gameStatus = computed(() =>
  activeGameId.value ? (statusByGame.value[activeGameId.value] ?? null) : null,
)
const versionInfo = computed(() =>
  activeGameId.value ? (versionByGame.value[activeGameId.value] ?? null) : null,
)
const activeGameTask = computed(() =>
  activeGameId.value ? (taskByGame.value[activeGameId.value] ?? null) : null,
)
const activeGameBusy = computed(() =>
  activeGameId.value ? (busyByGame.value[activeGameId.value] ?? '') : '',
)
const activeTaskRunning = computed(() =>
  Boolean(activeGameId.value && isTaskRunningFor(activeGameId.value)),
)
const showActiveTaskStrip = computed(() => {
  const p = activeGameTask.value
  if (!p) return false
  return activeTaskRunning.value || !p.done || Boolean(p.error)
})
const activeTaskPercent = computed(() => taskProgressPercent(activeGameTask.value))
const activeTaskIndeterminate = computed(() => taskIsIndeterminate(activeGameTask.value))
const activeTaskMetaText = computed(() => taskProgressMeta(activeGameTask.value))
const hasAvailableUpdate = computed(() => versionInfo.value?.status === 'update_available')
const hasGraphicsTab = computed(() =>
  Boolean(activeGameCaps.value?.renderModes?.length || activeGameCaps.value?.fpsUnlock),
)
const graphicsTabSubtitle = computed(() => {
  const hasRenderModes = Boolean(activeGameCaps.value?.renderModes?.length)
  const hasFpsUnlock = Boolean(activeGameCaps.value?.fpsUnlock)
  if (hasRenderModes && hasFpsUnlock) return '图形渲染接口与帧率上限偏好'
  if (hasRenderModes) return '选择游戏客户端的首选图形渲染接口'
  if (hasFpsUnlock) return '自定义游戏目标帧率上限与提权策略'
  return '图形渲染接口与帧率上限偏好'
})
const renderMode = computed(() => getRenderMode(activeGameCfg.value))
const fpsUnlock = computed<FPSUnlockConfig>(() => getFPSUnlockConfig(activeGameCfg.value))

const LAUNCHER_NAV_ITEMS: UiNavItem[] = [
  { id: 'general', label: '常规与窗口' },
  { id: 'download', label: '下载与存储' },
  { id: 'about', label: '关于 Aether' },
]

const GAME_NAV_ITEMS = computed<UiNavItem[]>(() => {
  const items: UiNavItem[] = [{ id: 'launch', label: '启动与路径' }]
  if (hasGraphicsTab.value) {
    items.push({ id: 'graphics', label: '画面与帧率' })
  }
  items.push({
    id: 'maintenance',
    label: '维护与封面',
    badge: hasAvailableUpdate.value ? '新版' : undefined,
  })
  return items
})

const currentNavModel = computed(() => (isLauncherScope.value ? launcherTab.value : gameTab.value))
const currentNavItems = computed(() =>
  isLauncherScope.value ? LAUNCHER_NAV_ITEMS : GAME_NAV_ITEMS.value,
)

function onNavSelect(id: string) {
  if (isLauncherScope.value) {
    launcherTab.value = id as LauncherTab
  } else {
    gameTab.value = id as GameTab
  }
}

const MATERIAL_ITEMS: UiSegmentedItem[] = [
  { id: 'mica', label: 'Win11 Mica' },
  { id: 'acrylic', label: '亚克力' },
  { id: 'solid', label: '纯色' },
]

const CLOSE_ACTION_OPTIONS: UiSelectOption[] = [
  { value: 'quit', label: '完全退出' },
  { value: 'tray', label: '最小化到托盘' },
]

const AFTER_LAUNCH_OPTIONS: UiSelectOption[] = [
  { value: 'tray', label: '最小化到托盘' },
  { value: 'quit', label: '完全退出' },
  { value: 'none', label: '无操作' },
]

const RENDER_MODE_LABELS: Record<string, string> = {
  vulkan: 'Vulkan 优先（推荐）',
  dx11: 'DirectX 11 优先',
}

const renderModeOptions = computed<UiSelectOption[]>(() =>
  (activeGameCaps.value?.renderModes ?? []).map((mode) => ({
    value: mode,
    label: RENDER_MODE_LABELS[mode] ?? mode,
  })),
)

const activeBackground = computed(() =>
  activeGameId.value ? (props.backgrounds[activeGameId.value] ?? null) : null,
)

const reopenDisabled = computed(() => draft.value.window.afterLaunch === 'quit')

const materialModel = computed<string>({
  get: () => draft.value.window.material || 'mica',
  set: (val) => {
    const mat: WindowMaterial = val === 'acrylic' || val === 'solid' ? val : 'mica'
    draft.value = {
      ...draft.value,
      window: {
        ...draft.value.window,
        material: mat,
      },
    }
    void persistNow()
  },
})

const closeActionModel = computed<string>({
  get: () => draft.value.window.closeAction || 'quit',
  set: (val) => {
    const closeAction: CloseAction = val === 'tray' ? 'tray' : 'quit'
    draft.value = {
      ...draft.value,
      window: {
        ...draft.value.window,
        closeAction,
      },
    }
    void persistNow()
  },
})

const afterLaunchModel = computed<string>({
  get: () => draft.value.window.afterLaunch || 'tray',
  set: (val) => {
    const afterLaunch: AfterLaunchAction =
      val === 'quit' || val === 'none' ? val : 'tray'
    draft.value = {
      ...draft.value,
      window: {
        ...draft.value.window,
        afterLaunch,
        reopenAfterGameExit:
          afterLaunch === 'quit' ? false : draft.value.window.reopenAfterGameExit,
      },
    }
    void persistNow()
  },
})

const reopenModel = computed<boolean>({
  get: () => !reopenDisabled.value && Boolean(draft.value.window.reopenAfterGameExit),
  set: (val) => {
    if (reopenDisabled.value) return
    draft.value = {
      ...draft.value,
      window: {
        ...draft.value.window,
        reopenAfterGameExit: val,
      },
    }
    void persistNow()
  },
})

function syncGameInputs() {
  const cfg = activeGameCfg.value
  widthInput.value = cfg.width > 0 ? String(cfg.width) : ''
  heightInput.value = cfg.height > 0 ? String(cfg.height) : ''
  extraArgsInput.value = cfg.extraArgs ?? ''
  customFpsInput.value = String(getFPSUnlockConfig(cfg).targetFPS || 120)
}

watch(
  () => props.config,
  (next) => {
    if (dirty.value || saving.value) return
    draft.value = cloneConfig(next)
    maxConcurrencyInput.value = String(next.download?.maxConcurrency ?? 4)
    speedLimitInput.value = String(next.download?.speedLimitKBps ?? 0)
    syncGameInputs()
  },
  { deep: true },
)

watch(
  () => props.scope,
  (nextScope) => {
    setFeedback(null)
    showFpsModal.value = false
    if (nextScope !== 'launcher') {
      if (gameTab.value === 'graphics' && !hasGraphicsTab.value) {
        gameTab.value = 'launch'
      }
      syncGameInputs()
      if (activeGameId.value) {
        void refreshGameStatus(activeGameId.value, false)
      }
    }
  },
  { immediate: true },
)

onMounted(async () => {
  try {
    dataDir.value = await api.config.getDataDir()
  } catch (err) {
    setFeedback({ type: 'err', text: err instanceof Error ? err.message : String(err) })
  }
})

onBeforeUnmount(() => {
  if (feedbackTimer) {
    clearTimeout(feedbackTimer)
    feedbackTimer = null
  }
  if (debounceTimer) {
    clearTimeout(debounceTimer)
    debounceTimer = null
    if (dirty.value) {
      void persistNow()
    }
  }
})

function normalizeDraft(cfg: Config): Config {
  const next = cloneConfig(cfg)
  const parsedConc = Number(maxConcurrencyInput.value)
  const clampedConc = Number.isFinite(parsedConc)
    ? Math.max(1, Math.min(16, Math.round(parsedConc)))
    : 4
  const parsedSpeed = Number(speedLimitInput.value)
  const clampedSpeed = Number.isFinite(parsedSpeed)
    ? Math.max(0, Math.round(parsedSpeed))
    : 0

  next.download = {
    maxConcurrency: clampedConc,
    speedLimitKBps: clampedSpeed,
  }
  if (next.window.afterLaunch === 'quit') {
    next.window.reopenAfterGameExit = false
  }
  return next
}

async function persistNow() {
  if (debounceTimer) {
    clearTimeout(debounceTimer)
    debounceTimer = null
  }
  const payload = normalizeDraft(draft.value)
  maxConcurrencyInput.value = String(payload.download.maxConcurrency)
  speedLimitInput.value = String(payload.download.speedLimitKBps)

  saving.value = true
  try {
    const saved = await api.config.saveConfig(payload)
    draft.value = cloneConfig(saved)
    dirty.value = false
    emit('update-config', saved)
  } catch (err) {
    setFeedback({ type: 'err', text: err instanceof Error ? err.message : String(err) })
  } finally {
    saving.value = false
  }
}

async function persistAndNotifyStatus(gameId: string) {
  await persistNow()
  await refreshGameStatus(gameId, false)
}

function scheduleAutoSave() {
  dirty.value = true
  if (debounceTimer) clearTimeout(debounceTimer)
  debounceTimer = setTimeout(() => {
    debounceTimer = null
    void persistNow()
  }, 550)
}

function onConcurrencyInput(val: string) {
  maxConcurrencyInput.value = val
  scheduleAutoSave()
}

function onSpeedLimitInput(val: string) {
  speedLimitInput.value = val
  scheduleAutoSave()
}

function getGameCfg(gameId: string): GameConfig {
  return draft.value.games[gameId] ?? createDefaultGameConfig(gameId)
}

function setGamePath(
  gameId: string,
  key: 'gameDir' | 'launcherPath',
  value: string,
  immediate = false,
) {
  draft.value = {
    ...draft.value,
    games: {
      ...draft.value.games,
      [gameId]: {
        ...getGameCfg(gameId),
        [key]: value,
      },
    },
  }
  if (immediate) {
    void persistNow()
  } else {
    scheduleAutoSave()
  }
}

function patchActiveGame(patch: Partial<GameConfig>, immediate = false) {
  const id = activeGameId.value
  if (!id) return
  draft.value = {
    ...draft.value,
    games: {
      ...draft.value.games,
      [id]: {
        ...getGameCfg(id),
        ...patch,
      },
    },
  }
  if (immediate) {
    void persistNow()
  } else {
    scheduleAutoSave()
  }
}

function patchActiveExtra(patch: Record<string, unknown>, immediate = true) {
  patchActiveGame(
    {
      extra: {
        ...(activeGameCfg.value.extra ?? {}),
        ...patch,
      },
    },
    immediate,
  )
}

function patchFpsUnlock(patch: Partial<FPSUnlockConfig>) {
  patchActiveExtra(
    {
      fpsUnlock: {
        ...fpsUnlock.value,
        ...patch,
      },
    },
    true,
  )
}

function parseDimension(raw: string): number {
  const trimmed = raw.trim()
  if (!trimmed) return 0
  const parsed = Number.parseInt(trimmed, 10)
  if (!Number.isFinite(parsed) || parsed <= 0) return 0
  return parsed
}

function commitWidth() {
  const next = parseDimension(widthInput.value)
  widthInput.value = next > 0 ? String(next) : ''
  if (next !== activeGameCfg.value.width) {
    patchActiveGame({ width: next }, true)
  }
}

function commitHeight() {
  const next = parseDimension(heightInput.value)
  heightInput.value = next > 0 ? String(next) : ''
  if (next !== activeGameCfg.value.height) {
    patchActiveGame({ height: next }, true)
  }
}

function commitExtraArgs() {
  if (extraArgsInput.value !== (activeGameCfg.value.extraArgs ?? '')) {
    patchActiveGame({ extraArgs: extraArgsInput.value }, true)
  }
}

async function refreshGameStatus(gameId: string, showBusy = true) {
  if (!gameId) return
  if (showBusy) {
    busy.value = 'refresh'
    setFeedback(null)
  }
  try {
    await refreshSharedStatus(gameId)
  } catch (err) {
    if (showBusy) {
      setFeedback({ type: 'err', text: err instanceof Error ? err.message : String(err) })
    }
  } finally {
    if (showBusy) busy.value = ''
  }
}

async function browseGameDir(game: GameMeta) {
  setFeedback(null)
  try {
    const dir = await api.config.pickDirectory(`选择${game.name}游戏目录`)
    if (dir) {
      setGamePath(game.id, 'gameDir', dir, false)
      await persistAndNotifyStatus(game.id)
    } else if (api.isPreview) {
      setFeedback({
        type: 'warn',
        text: '预览模式不支持系统目录选择对话框，请直接输入路径或使用自动探测。',
      })
    }
  } catch (err) {
    setFeedback({ type: 'err', text: err instanceof Error ? err.message : String(err) })
  }
}

async function browseLauncherPath(game: GameMeta) {
  setFeedback(null)
  try {
    const file = await api.config.pickFile(`选择${game.name}官方启动器`, 'exe')
    if (file) {
      setGamePath(game.id, 'launcherPath', file, true)
    } else if (api.isPreview) {
      setFeedback({ type: 'warn', text: '预览模式不支持系统文件选择对话框。' })
    }
  } catch (err) {
    setFeedback({ type: 'err', text: err instanceof Error ? err.message : String(err) })
  }
}

async function autoDetect(game: GameMeta) {
  busy.value = 'detect'
  setFeedback(null)
  try {
    const res = await api.launcher.detectGame(game.id)
    if (!res.found) {
      setFeedback({
        type: 'warn',
        text: `未自动检测到${game.name}国服官服目录，请手动选择。`,
      })
      return
    }
    const current = getGameCfg(game.id)
    draft.value = {
      ...draft.value,
      games: {
        ...draft.value.games,
        [game.id]: {
          ...current,
          gameDir: res.gameDir || current.gameDir,
          launcherPath: res.launcherPath || current.launcherPath,
        },
      },
    }
    await persistAndNotifyStatus(game.id)
  } catch (err) {
    setFeedback({ type: 'err', text: err instanceof Error ? err.message : String(err) })
  } finally {
    busy.value = ''
  }
}

function onToggleFpsUnlock(nextEnabled: boolean) {
  if (!nextEnabled) {
    patchFpsUnlock({ enabled: false })
    return
  }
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
    setFeedback({ type: 'warn', text: '目标帧率请输入 60 ~ 360 之间的整数。' })
    return
  }
  patchFpsUnlock({ targetFPS: val })
}

async function onCheckUpdate(gameId: string) {
  setFeedback(null)
  try {
    const info = await runCheckUpdate(gameId)
    if (info.status === 'update_available') {
      setFeedback({
        type: 'warn',
        text: `发现新版本 v${info.remoteVersion}（当前 v${info.localVersion || '未知'}）。`,
      })
    } else if (info.status === 'up_to_date') {
      setFeedback({ type: 'ok', text: `已是最新版本 v${info.localVersion || info.remoteVersion}。` })
    } else if (info.error) {
      setFeedback({ type: 'err', text: info.error })
    } else if (info.fallbackHint) {
      setFeedback({ type: 'warn', text: info.fallbackHint })
    }
  } catch (err) {
    setFeedback({ type: 'err', text: err instanceof Error ? err.message : String(err) })
  }
}

async function onStartGameUpdate(gameId: string) {
  setFeedback(null)
  const res = await runStartUpdate(gameId)
  if (res.ok) {
    setFeedback({ type: 'ok', text: '更新完成。' })
  } else if (res.error) {
    setFeedback({ type: 'err', text: res.error })
  }
}

async function onStartGameVerify(gameId: string) {
  setFeedback(null)
  const res = await runStartVerify(gameId)
  if (res.ok) {
    setFeedback({ type: 'ok', text: '校验与修复完成。' })
  } else if (res.error) {
    setFeedback({ type: 'err', text: res.error })
  }
}

async function onOpenOfficialLauncher(gameId: string) {
  busy.value = 'launcher'
  setFeedback(null)
  try {
    await api.launcher.openOfficialLauncher(gameId)
    setFeedback({ type: 'ok', text: '已唤起官方启动器。' })
  } catch (err) {
    setFeedback({ type: 'err', text: err instanceof Error ? err.message : String(err) })
  } finally {
    busy.value = ''
  }
}

async function pickCover(game: GameMeta) {
  busy.value = 'cover'
  setFeedback(null)
  try {
    const info = await api.background.pickCustomBackground(game.id)
    if (info.dataUrl || info.isCustom) {
      emit('background-updated', info)
    } else if (api.isPreview) {
      setFeedback({ type: 'warn', text: '预览模式不支持本地图片选择对话框。' })
    }
  } catch (err) {
    setFeedback({ type: 'err', text: err instanceof Error ? err.message : String(err) })
  } finally {
    busy.value = ''
  }
}

async function resetCover(game: GameMeta) {
  busy.value = 'reset'
  setFeedback(null)
  try {
    const info = await api.background.resetBackground(game.id)
    emit('background-updated', info)
  } catch (err) {
    setFeedback({ type: 'err', text: err instanceof Error ? err.message : String(err) })
  } finally {
    busy.value = ''
  }
}

async function onOpenDataDir() {
  setFeedback(null)
  try {
    await api.config.openDataDir()
    if (api.isPreview) {
      setFeedback({ type: 'warn', text: '预览模式无法打开本地资源管理器。' })
    }
  } catch (err) {
    setFeedback({ type: 'err', text: err instanceof Error ? err.message : String(err) })
  }
}
</script>

<template>
  <div class="settings-view">
    <!-- Non-layout-shifting Floating Feedback Toast -->
    <Transition name="fade">
      <UiPanel
        v-if="feedback"
        variant="elevated"
        padding="sm"
        radius="md"
        class="settings-toast"
        role="status"
      >
        <span class="settings-toast__dot" :class="`is-${feedback.type}`" aria-hidden="true" />
        <span class="settings-toast__text">{{ feedback.text }}</span>
        <UiButton
          variant="ghost"
          size="sm"
          icon-only
          aria-label="关闭提示"
          @click="setFeedback(null)"
        >
          <svg viewBox="0 0 16 16" fill="none" aria-hidden="true">
            <path
              d="M4 4l8 8M12 4l-8 8"
              stroke="currentColor"
              stroke-width="1.5"
              stroke-linecap="round"
            />
          </svg>
        </UiButton>
      </UiPanel>
    </Transition>

    <div class="settings-shell">
      <!-- Two-Column Open WinUI 3 Body -->
      <div class="settings-body">
        <!-- Left Navigation Rail (204px) -->
        <aside class="settings-rail">
          <div class="settings-rail__header">
            <div class="settings-rail__title-row">
              <UiButton
                variant="ghost"
                size="sm"
                icon-only
                class="rail-back-btn"
                aria-label="返回游戏主页"
                @click="emit('back')"
              >
                <svg viewBox="0 0 16 16" fill="none" aria-hidden="true">
                  <path
                    d="M9.8 3.5 5.3 8l4.5 4.5"
                    stroke="currentColor"
                    stroke-width="1.6"
                    stroke-linecap="round"
                    stroke-linejoin="round"
                  />
                </svg>
              </UiButton>
              <h1 class="settings-rail__title">
                {{ isLauncherScope ? '启动器设置' : (activeGameMeta?.name ?? '游戏设置') }}
              </h1>
            </div>
            <span class="settings-rail__sub">
              {{ isLauncherScope ? 'Aether 全局配置' : '国服官服 · 游戏设置' }}
            </span>
          </div>

          <UiNavList
            :model-value="currentNavModel"
            :items="currentNavItems"
            :aria-label="isLauncherScope ? '启动器设置导航' : '游戏设置导航'"
            @update:model-value="onNavSelect"
          >
            <template #icon="{ item }">
              <!-- Launcher: general -->
              <svg v-if="item.id === 'general'" viewBox="0 0 16 16" fill="none">
                <rect x="2" y="2.6" width="12" height="10.8" rx="1.8" stroke="currentColor" stroke-width="1.35" />
                <path d="M2 5.6h12" stroke="currentColor" stroke-width="1.35" />
                <circle cx="4.3" cy="4.1" r="0.6" fill="currentColor" />
                <circle cx="6.4" cy="4.1" r="0.6" fill="currentColor" />
              </svg>
              <!-- Launcher: download -->
              <svg v-else-if="item.id === 'download'" viewBox="0 0 16 16" fill="none">
                <path
                  d="M8 2.4v7.4m0 0L5.2 7m2.8 2.8L10.8 7"
                  stroke="currentColor"
                  stroke-width="1.35"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                />
                <path
                  d="M2.6 11.2v1.2a1.2 1.2 0 0 0 1.2 1.2h8.4a1.2 1.2 0 0 0 1.2-1.2v-1.2"
                  stroke="currentColor"
                  stroke-width="1.35"
                  stroke-linecap="round"
                />
              </svg>
              <!-- Game: launch (play triangle) -->
              <svg v-else-if="item.id === 'launch'" viewBox="0 0 16 16" fill="none">
                <path
                  d="M4.6 3.1a.8.8 0 0 1 1.2-.68l7 4.9a.8.8 0 0 1 0 1.36l-7 4.9a.8.8 0 0 1-1.2-.68V3.1Z"
                  stroke="currentColor"
                  stroke-width="1.3"
                  stroke-linejoin="round"
                />
              </svg>
              <!-- Game: graphics (monitor) -->
              <svg v-else-if="item.id === 'graphics'" viewBox="0 0 16 16" fill="none">
                <rect x="2" y="2.8" width="12" height="8.4" rx="1.5" stroke="currentColor" stroke-width="1.35" />
                <path d="M5.6 13.4h4.8M8 11.2v2.2" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" />
              </svg>
              <!-- Game: maintenance (refresh/sync circle) -->
              <svg v-else-if="item.id === 'maintenance'" viewBox="0 0 16 16" fill="none">
                <path
                  d="M12.9 6.6A5.2 5.2 0 0 0 4.3 4.3L2.8 5.8M3.1 9.4a5.2 5.2 0 0 0 8.6 2.3l1.5-1.5"
                  stroke="currentColor"
                  stroke-width="1.3"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                />
                <path
                  d="M2.8 3.2v2.6h2.6M13.2 12.8v-2.6h-2.6"
                  stroke="currentColor"
                  stroke-width="1.3"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                />
              </svg>
              <!-- Launcher: about -->
              <svg v-else viewBox="0 0 16 16" fill="none">
                <circle cx="8" cy="8" r="5.8" stroke="currentColor" stroke-width="1.35" />
                <circle cx="8" cy="8" r="2.7" stroke="currentColor" stroke-width="1.2" stroke-opacity="0.72" />
                <circle cx="8" cy="8" r="0.85" fill="currentColor" />
              </svg>
            </template>
          </UiNavList>
        </aside>

        <!-- Right Breathable Open Pane -->
        <section class="settings-pane">
          <!-- ==================== LAUNCHER SCOPE ==================== -->
          <template v-if="isLauncherScope">
            <!-- TAB 1: General & Window -->
            <template v-if="launcherTab === 'general'">
              <header class="pane-head">
                <h2 class="pane-title">常规与窗口</h2>
                <p class="pane-sub">统一深色光学 Fluent 材质与启动器窗口生命周期</p>
              </header>

              <UiSettingGroup title="外观材质">
                <UiSettingRow
                  label="窗口材质"
                  description="Win11 Mica 透出桌面色温；亚克力呈现磨砂质感；纯色关闭半透明"
                >
                  <UiSegmented
                    v-model="materialModel"
                    :items="MATERIAL_ITEMS"
                    variant="pill"
                    size="sm"
                    aria-label="窗口材质"
                  />
                </UiSettingRow>
              </UiSettingGroup>

              <UiSettingGroup title="窗口与生命周期">
                <UiSettingRow
                  label="关闭窗口时"
                  description="点击窗口右上角关闭按钮后的默认行为"
                >
                  <div class="control-select">
                    <UiSelect
                      v-model="closeActionModel"
                      :options="CLOSE_ACTION_OPTIONS"
                      aria-label="关闭窗口时"
                    />
                  </div>
                </UiSettingRow>

                <UiSettingRow
                  label="启动游戏后"
                  description="成功拉起游戏客户端进程后的启动器状态"
                >
                  <div class="control-select">
                    <UiSelect
                      v-model="afterLaunchModel"
                      :options="AFTER_LAUNCH_OPTIONS"
                      aria-label="启动游戏后"
                    />
                  </div>
                </UiSettingRow>

                <UiSettingRow
                  label="游戏退出后重新显示"
                  :description="
                    reopenDisabled
                      ? '“启动游戏后”已设为完全退出，启动器进程将结束，无法自动重新显示'
                      : '监测到游戏进程结束后自动恢复显示 Aether 主窗口'
                  "
                  :warn-description="reopenDisabled"
                >
                  <UiSwitch v-model="reopenModel" :disabled="reopenDisabled" />
                </UiSettingRow>
              </UiSettingGroup>
            </template>

            <!-- TAB 2: Download & Storage -->
            <template v-else-if="launcherTab === 'download'">
              <header class="pane-head">
                <h2 class="pane-title">下载与存储</h2>
                <p class="pane-sub">客户端更新网络并发控制与便携数据目录</p>
              </header>

              <UiSettingGroup title="网络与并发">
                <UiSettingRow
                  label="最大并发下载数"
                  description="同时下载分片或校验文件的并发连接数量（1 – 16）"
                >
                  <div class="control-number">
                    <UiInput
                      :model-value="maxConcurrencyInput"
                      size="sm"
                      align="center"
                      type="number"
                      mono
                      placeholder="4"
                      aria-label="最大并发下载数"
                      @update:model-value="onConcurrencyInput"
                      @blur="persistNow"
                    />
                  </div>
                </UiSettingRow>

                <UiSettingRow
                  label="下载限速 (KB/s)"
                  description="限制更新器峰值下载带宽，设为 0 表示不限速"
                >
                  <div class="control-number">
                    <UiInput
                      :model-value="speedLimitInput"
                      size="sm"
                      align="center"
                      type="number"
                      mono
                      placeholder="0"
                      aria-label="下载限速"
                      @update:model-value="onSpeedLimitInput"
                      @blur="persistNow"
                    />
                  </div>
                </UiSettingRow>
              </UiSettingGroup>

              <UiSettingGroup title="便携数据目录">
                <UiSettingRow
                  label="数据存储位置"
                  description="所有配置文件、封面缓存与抽卡记录均存放于此目录，零注册表残留"
                >
                  <UiButton variant="subtle" size="sm" @click="onOpenDataDir">
                    打开 data 目录
                  </UiButton>
                  <template #extra>
                    <div class="datadir-path selectable">
                      {{ dataDir || './data' }}
                    </div>
                  </template>
                </UiSettingRow>
              </UiSettingGroup>
            </template>

            <!-- TAB 3: About Aether -->
            <template v-else>
              <div class="about-stage">
                <!-- Approved Circular Newton's Rings Optical Lens SVG Logo (64x64) -->
                <svg
                  class="about-logo"
                  width="64"
                  height="64"
                  viewBox="0 0 64 64"
                  fill="none"
                  xmlns="http://www.w3.org/2000/svg"
                  aria-label="Aether Newton's Rings Logo"
                >
                  <defs>
                    <radialGradient id="about-lens-bg" cx="50%" cy="46%" r="54%">
                      <stop offset="0%" stop-color="#141C2E" />
                      <stop offset="100%" stop-color="#090C12" />
                    </radialGradient>
                    <linearGradient
                      id="about-ring-1"
                      x1="8"
                      y1="12"
                      x2="56"
                      y2="52"
                      gradientUnits="userSpaceOnUse"
                    >
                      <stop offset="0%" stop-color="#7DD3FC" />
                      <stop offset="48%" stop-color="#C4B5FD" />
                      <stop offset="100%" stop-color="#FCD34D" />
                    </linearGradient>
                    <linearGradient
                      id="about-ring-2"
                      x1="54"
                      y1="14"
                      x2="12"
                      y2="52"
                      gradientUnits="userSpaceOnUse"
                    >
                      <stop offset="0%" stop-color="#67E8F9" stop-opacity="0.92" />
                      <stop offset="52%" stop-color="#F0ABFC" stop-opacity="0.78" />
                      <stop offset="100%" stop-color="#93C5FD" stop-opacity="0.88" />
                    </linearGradient>
                  </defs>
                  <circle
                    cx="32"
                    cy="32"
                    r="29"
                    fill="url(#about-lens-bg)"
                    stroke="rgba(255,255,255,0.22)"
                    stroke-width="1.6"
                  />
                  <circle cx="32" cy="32" r="24.2" stroke="rgba(226,232,240,0.28)" stroke-width="1.15" />
                  <circle
                    cx="32"
                    cy="32"
                    r="20.2"
                    stroke="url(#about-ring-2)"
                    stroke-width="1.75"
                    stroke-opacity="0.76"
                  />
                  <circle
                    cx="32"
                    cy="32"
                    r="15"
                    stroke="url(#about-ring-1)"
                    stroke-width="2.3"
                    stroke-opacity="0.94"
                  />
                  <circle cx="32" cy="32" r="8.2" stroke="#E0F2FE" stroke-width="2.4" stroke-opacity="0.96" />
                  <circle cx="32" cy="32" r="2.9" fill="#07090F" />
                </svg>

                <h2 class="about-title">Aether</h2>
                <p class="about-desc">轻量、便携、零账号体系的 Windows 游戏启动器</p>

                <div class="about-badges">
                  <UiBadge variant="glass">Dark Optical Fluent</UiBadge>
                  <UiBadge variant="glass">零云账号</UiBadge>
                  <UiBadge variant="glass">单目录便携</UiBadge>
                </div>

                <div class="about-group">
                  <UiSettingGroup title="便携运行环境">
                    <UiSettingRow
                      label="数据目录"
                      description="配置、背景封面与抽卡历史均完整保存于本地目录，无需安装或注册表写入，拷贝即可迁移。"
                    >
                      <UiButton variant="subtle" size="sm" @click="onOpenDataDir">
                        打开 data 目录
                      </UiButton>
                      <template #extra>
                        <div class="datadir-path selectable">
                          {{ dataDir || './data' }}
                        </div>
                      </template>
                    </UiSettingRow>
                  </UiSettingGroup>
                </div>
              </div>
            </template>
          </template>

          <!-- ==================== PER-GAME SCOPE ==================== -->
          <template v-else-if="activeGameMeta">
            <!-- GAME TAB 1: Launch & Paths -->
            <template v-if="gameTab === 'launch'">
              <header class="pane-head">
                <h2 class="pane-title">启动与路径</h2>
                <p class="pane-sub">游戏安装路径、官方启动器与启动参数</p>
              </header>

              <UiSettingGroup title="安装路径">
                <UiSettingRow
                  stacked
                  label="游戏安装目录"
                  :description="activeGameMeta.exeName"
                >
                  <div class="path-input-row">
                    <UiInput
                      class="path-input-row__input"
                      size="sm"
                      mono
                      placeholder="请选择游戏安装目录"
                      :model-value="activeGameCfg.gameDir"
                      :aria-label="`${activeGameMeta.name} 游戏安装目录`"
                      @update:model-value="setGamePath(activeGameMeta.id, 'gameDir', $event)"
                      @blur="persistAndNotifyStatus(activeGameMeta.id)"
                    />
                    <UiButton
                      variant="subtle"
                      size="sm"
                      class="path-input-row__btn"
                      :disabled="Boolean(busy)"
                      @click="browseGameDir(activeGameMeta)"
                    >
                      浏览
                    </UiButton>
                    <UiButton
                      variant="subtle"
                      size="sm"
                      class="path-input-row__btn"
                      :loading="busy === 'detect'"
                      :disabled="Boolean(busy) && busy !== 'detect'"
                      @click="autoDetect(activeGameMeta)"
                    >
                      自动探测
                    </UiButton>
                    <UiButton
                      variant="subtle"
                      size="sm"
                      class="path-input-row__btn"
                      :loading="busy === 'refresh'"
                      :disabled="Boolean(busy) && busy !== 'refresh'"
                      @click="refreshGameStatus(activeGameMeta.id)"
                    >
                      刷新状态
                    </UiButton>
                  </div>
                </UiSettingRow>

                <UiSettingRow stacked label="官方启动器路径">
                  <div class="path-input-row">
                    <UiInput
                      class="path-input-row__input"
                      size="sm"
                      mono
                      placeholder="可选：launcher.exe 路径"
                      :model-value="activeGameCfg.launcherPath"
                      :aria-label="`${activeGameMeta.name} 官方启动器路径`"
                      @update:model-value="setGamePath(activeGameMeta.id, 'launcherPath', $event)"
                      @blur="persistNow()"
                    />
                    <UiButton
                      variant="subtle"
                      size="sm"
                      class="path-input-row__btn"
                      :disabled="Boolean(busy)"
                      @click="browseLauncherPath(activeGameMeta)"
                    >
                      浏览
                    </UiButton>
                  </div>
                </UiSettingRow>
              </UiSettingGroup>

              <UiSettingGroup title="启动行为">
                <UiSettingRow
                  label="无边框窗口"
                  description="使用无边框全屏窗口模式启动游戏"
                >
                  <UiSwitch
                    :model-value="activeGameCfg.borderless"
                    @update:model-value="patchActiveGame({ borderless: $event }, true)"
                  />
                </UiSettingRow>

                <UiSettingRow
                  label="以管理员运行"
                  description="启动游戏时请求系统管理员权限"
                >
                  <UiSwitch
                    :model-value="activeGameCfg.runAsAdmin"
                    @update:model-value="patchActiveGame({ runAsAdmin: $event }, true)"
                  />
                </UiSettingRow>
              </UiSettingGroup>

              <UiSettingGroup title="窗口与参数">
                <UiSettingRow
                  label="窗口分辨率"
                  description="留空沿用游戏内设置"
                >
                  <div class="res-row">
                    <UiInput
                      v-model="widthInput"
                      size="sm"
                      align="center"
                      type="number"
                      mono
                      placeholder="默认"
                      aria-label="窗口宽度"
                      class="res-input"
                      @blur="commitWidth"
                      @keydown.enter="commitWidth"
                    />
                    <span class="res-row__sep" aria-hidden="true">×</span>
                    <UiInput
                      v-model="heightInput"
                      size="sm"
                      align="center"
                      type="number"
                      mono
                      placeholder="默认"
                      aria-label="窗口高度"
                      class="res-input"
                      @blur="commitHeight"
                      @keydown.enter="commitHeight"
                    />
                  </div>
                </UiSettingRow>

                <UiSettingRow
                  stacked
                  label="附加启动参数"
                  description="传递给游戏客户端的额外命令行参数"
                >
                  <UiInput
                    v-model="extraArgsInput"
                    size="sm"
                    mono
                    placeholder="例如：-monitor 1"
                    aria-label="附加启动参数"
                    @blur="commitExtraArgs"
                    @keydown.enter="commitExtraArgs"
                  />
                </UiSettingRow>
              </UiSettingGroup>
            </template>

            <!-- GAME TAB 2: Graphics & FPS -->
            <template v-else-if="gameTab === 'graphics'">
              <header class="pane-head">
                <h2 class="pane-title">画面与帧率</h2>
                <p class="pane-sub">{{ graphicsTabSubtitle }}</p>
              </header>

              <UiSettingGroup
                v-if="activeGameCaps?.renderModes?.length"
                title="图形接口"
              >
                <UiSettingRow
                  label="渲染模式"
                  description="保存后于下次启动游戏时生效"
                >
                  <div class="control-select-wide">
                    <UiSelect
                      :model-value="renderMode"
                      :options="renderModeOptions"
                      aria-label="渲染模式"
                      @update:model-value="patchActiveExtra({ renderMode: $event })"
                    />
                  </div>
                </UiSettingRow>
              </UiSettingGroup>

              <template v-if="activeGameCaps?.fpsUnlock">
                <UiSettingGroup title="帧率解锁">
                  <UiSettingRow
                    label="解锁帧率上限"
                    description="启动游戏后自动应用目标帧率"
                  >
                    <UiSwitch
                      :model-value="fpsUnlock.enabled"
                      @update:model-value="onToggleFpsUnlock"
                    />
                  </UiSettingRow>

                  <UiSettingRow label="预设帧率">
                    <div class="fps-preset-row">
                      <UiButton
                        v-for="fps in [60, 90, 120]"
                        :key="fps"
                        :variant="fpsUnlock.targetFPS === fps ? 'accent' : 'subtle'"
                        size="sm"
                        pill
                        class="mono"
                        @click="setPresetFps(fps)"
                      >
                        {{ fps }}
                      </UiButton>
                    </div>
                  </UiSettingRow>

                  <UiSettingRow
                    label="自定义帧率"
                    description="范围 60 – 360 FPS"
                  >
                    <div class="fps-custom-controls">
                      <UiInput
                        v-model="customFpsInput"
                        size="sm"
                        align="center"
                        type="number"
                        mono
                        placeholder="120"
                        aria-label="自定义目标帧率"
                        class="fps-custom-input"
                        @keydown.enter="applyCustomFps"
                      />
                      <UiButton variant="subtle" size="sm" @click="applyCustomFps">应用</UiButton>
                    </div>
                  </UiSettingRow>
                </UiSettingGroup>

                <p class="calm-notice">
                  启用需触发系统 UAC 管理员提权，并通过后台无界面进程（<span class="mono">Aether.exe genshin --fps-unlock</span>）修改运行中游戏内存，存在理论 ToS 风险；版本特征码不匹配时将自动安全退出且绝不盲写。
                </p>
              </template>
            </template>

            <!-- GAME TAB 3: Maintenance & Cover -->
            <template v-else>
              <header class="pane-head">
                <h2 class="pane-title">维护与封面</h2>
                <p class="pane-sub">版本检查、文件修复与主页封面背景</p>
              </header>

              <UiSettingGroup title="版本与维护">
                <UiSettingRow
                  label="客户端状态"
                  :description="gameStatus?.installed ? '国服官服已就绪' : '尚未检测到本地客户端'"
                >
                  <div class="version-summary">
                    <UiBadge
                      v-if="gameStatus?.installed && gameStatus?.version"
                      variant="glass"
                      size="sm"
                      mono
                    >
                      本地 v{{ gameStatus.version }}
                    </UiBadge>
                    <UiBadge
                      v-else-if="!gameStatus?.installed"
                      variant="glass"
                      size="sm"
                    >
                      未安装
                    </UiBadge>
                    <UiBadge
                      v-if="versionInfo?.remoteVersion"
                      :variant="hasAvailableUpdate ? 'warn' : 'ok'"
                      size="sm"
                      mono
                    >
                      {{
                        hasAvailableUpdate
                          ? `可更新 v${versionInfo.remoteVersion}`
                          : `最新 v${versionInfo.remoteVersion}`
                      }}
                    </UiBadge>
                  </div>
                </UiSettingRow>

                <UiSettingRow stacked label="维护操作">
                  <div class="maintenance-row">
                    <UiButton
                      v-if="activeGameCaps?.updater"
                      variant="subtle"
                      size="sm"
                      :loading="activeGameBusy === 'check'"
                      :disabled="Boolean(busy) || (Boolean(activeGameBusy) && activeGameBusy !== 'check')"
                      @click="onCheckUpdate(activeGameMeta.id)"
                    >
                      检查更新
                    </UiButton>
                    <UiButton
                      v-if="activeGameCaps?.updater"
                      :variant="hasAvailableUpdate ? 'accent' : 'subtle'"
                      size="sm"
                      :loading="activeGameBusy === 'update'"
                      :disabled="Boolean(busy) || (Boolean(activeGameBusy) && activeGameBusy !== 'update') || !gameStatus?.installed"
                      @click="onStartGameUpdate(activeGameMeta.id)"
                    >
                      更新游戏
                    </UiButton>
                    <UiButton
                      v-if="activeGameCaps?.updater"
                      variant="subtle"
                      size="sm"
                      :loading="activeGameBusy === 'verify'"
                      :disabled="Boolean(busy) || (Boolean(activeGameBusy) && activeGameBusy !== 'verify') || !gameStatus?.installed"
                      @click="onStartGameVerify(activeGameMeta.id)"
                    >
                      校验修复
                    </UiButton>
                    <UiButton
                      variant="subtle"
                      size="sm"
                      :loading="busy === 'launcher'"
                      :disabled="Boolean(busy) && busy !== 'launcher'"
                      @click="onOpenOfficialLauncher(activeGameMeta.id)"
                    >
                      打开官方启动器
                    </UiButton>
                  </div>
                </UiSettingRow>

                <UiSettingRow v-if="showActiveTaskStrip && activeGameTask" stacked>
                  <div class="settings-task">
                    <div class="settings-task__top">
                      <div class="settings-task__stage">
                        <span class="settings-task__label">{{ stageLabel(activeGameTask.stage) }}</span>
                        <span v-if="activeGameTask.currentFile" class="settings-task__file mono">
                          · {{ activeGameTask.currentFile }}
                        </span>
                      </div>

                      <div class="settings-task__right">
                        <span v-if="activeTaskMetaText" class="settings-task__meta mono">
                          {{ activeTaskMetaText }}
                        </span>
                        <UiButton
                          v-if="activeTaskRunning"
                          variant="danger"
                          size="sm"
                          @click="cancelTask(activeGameMeta.id)"
                        >
                          取消
                        </UiButton>
                        <UiButton
                          v-else
                          variant="ghost"
                          size="sm"
                          icon-only
                          aria-label="关闭进度条"
                          @click="dismissTask(activeGameMeta.id)"
                        >
                          <svg viewBox="0 0 16 16" fill="none" aria-hidden="true">
                            <path
                              d="M4 4l8 8M12 4l-8 8"
                              stroke="currentColor"
                              stroke-width="1.5"
                              stroke-linecap="round"
                            />
                          </svg>
                        </UiButton>
                      </div>
                    </div>

                    <UiProgress
                      :value="activeTaskPercent"
                      :indeterminate="activeTaskIndeterminate"
                      :optical="!activeGameTask.error"
                      :tone="activeGameTask.error ? 'danger' : 'accent'"
                      size="sm"
                    />

                    <div v-if="activeGameTask.error" class="settings-task__error">
                      <span class="settings-task__error-text selectable">{{ activeGameTask.error }}</span>
                      <UiButton
                        variant="subtle"
                        size="sm"
                        :disabled="Boolean(busy) && busy !== 'launcher'"
                        @click="onOpenOfficialLauncher(activeGameMeta.id)"
                      >
                        打开官方启动器
                      </UiButton>
                    </div>
                  </div>
                </UiSettingRow>
              </UiSettingGroup>

              <UiSettingGroup title="主页封面">
                <UiSettingRow stacked>
                  <div class="cover-preview-row">
                    <div class="cover-thumb">
                      <img
                        v-if="activeBackground?.dataUrl"
                        :src="activeBackground.dataUrl"
                        :alt="`${activeGameMeta.name} 封面预览`"
                        draggable="false"
                      />
                      <svg
                        v-else
                        class="cover-thumb__icon"
                        viewBox="0 0 16 16"
                        fill="none"
                        aria-hidden="true"
                      >
                        <rect
                          x="2"
                          y="3"
                          width="12"
                          height="10"
                          rx="1.6"
                          stroke="currentColor"
                          stroke-width="1.25"
                        />
                        <circle cx="5.6" cy="6.4" r="1.1" fill="currentColor" />
                        <path
                          d="M3 11.4 6.1 8.4l2.1 2 1.9-1.8 2.8 2.8"
                          stroke="currentColor"
                          stroke-width="1.2"
                          stroke-linecap="round"
                          stroke-linejoin="round"
                        />
                      </svg>
                    </div>

                    <div class="cover-meta">
                      <div class="cover-meta__top">
                        <UiBadge
                          :variant="activeBackground?.isCustom ? 'accent' : 'glass'"
                          size="sm"
                        >
                          {{ activeBackground?.isCustom ? '自定义封面' : '官方默认' }}
                        </UiBadge>
                      </div>
                      <p class="cover-hint">
                        支持 PNG、JPG 与 WebP 图片，更换后自动提取主题强调色
                      </p>
                      <div class="cover-actions">
                        <UiButton
                          variant="subtle"
                          size="sm"
                          :loading="busy === 'cover'"
                          :disabled="Boolean(busy) && busy !== 'cover'"
                          @click="pickCover(activeGameMeta)"
                        >
                          更换本地封面
                        </UiButton>
                        <UiButton
                          v-if="activeBackground?.isCustom"
                          variant="ghost"
                          size="sm"
                          :loading="busy === 'reset'"
                          :disabled="Boolean(busy) && busy !== 'reset'"
                          @click="resetCover(activeGameMeta)"
                        >
                          恢复官方默认
                        </UiButton>
                      </div>
                    </div>
                  </div>
                </UiSettingRow>
              </UiSettingGroup>
            </template>
          </template>
        </section>
      </div>
    </div>

    <!-- Mandatory FPS Unlock Risk & UAC Confirmation Dialog -->
    <UiDialog
      v-model:open="showFpsModal"
      width="480px"
      :title="`确认启用${activeGameMeta?.name ?? ''}解锁帧率？`"
      subtitle="启用前请仔细阅读以下安全与权限说明"
    >
      <ul class="fps-risk-list">
        <li>需要管理员权限（启动时将触发系统 <strong>UAC 提权</strong>）。</li>
        <li>
          游戏运行期间将通过无界面后台进程（<span class="mono">Aether.exe genshin --fps-unlock</span>）修改运行中
          <span class="mono">{{ activeGameMeta?.exeName ?? 'YuanShen.exe' }}</span> 进程内存，存在<strong>理论上的服务条款（ToS）风险</strong>，请自行承担。
        </li>
        <li>
          若游戏版本更新导致特征码不匹配，将自动安全退出且<strong>绝不盲写内存</strong>。
        </li>
      </ul>
      <template #footer>
        <UiButton variant="subtle" @click="cancelEnableFpsUnlock">取消</UiButton>
        <UiButton variant="accent" @click="confirmEnableFpsUnlock">我已知晓风险并启用</UiButton>
      </template>
    </UiDialog>
  </div>
</template>

<style scoped>
.settings-view {
  position: relative;
  width: 100%;
  height: 100%;
  background: transparent;
  box-sizing: border-box;
  padding: 56px 28px 24px;
  display: flex;
  justify-content: center;
  align-items: stretch;
  overflow: hidden;
  font-family: var(--ae-font-sans);
  color: var(--ae-text-primary);
}

.settings-shell {
  width: 100%;
  max-width: 880px;
  height: 100%;
  min-height: 0;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  background: transparent;
}

.settings-body {
  flex: 1 1 auto;
  min-height: 0;
  display: grid;
  grid-template-columns: 204px 1fr;
}

/* Left Navigation Rail */
.settings-rail {
  display: flex;
  flex-direction: column;
  gap: 16px;
  padding: 20px 16px 20px 4px;
  border-right: 1px solid rgba(255, 255, 255, 0.09);
  background: transparent;
  box-sizing: border-box;
}

.settings-rail__header {
  padding: 0 6px;
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.settings-rail__title-row {
  display: flex;
  align-items: center;
  gap: 4px;
  min-width: 0;
}

.rail-back-btn {
  flex-shrink: 0;
  margin-left: -6px;
}

.settings-rail__title {
  margin: 0;
  font-size: var(--ae-text-lg);
  font-weight: 650;
  color: var(--ae-text-primary);
  line-height: 1.25;
  text-shadow: 0 1px 2px rgba(0, 0, 0, 0.25);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.settings-rail__sub {
  padding-left: 26px;
  font-size: var(--ae-text-xs);
  color: rgba(216, 224, 238, 0.62);
}

/* Right Open Breathable Pane */
.settings-pane {
  flex: 1 1 auto;
  min-width: 0;
  min-height: 0;
  overflow-y: auto;
  overflow-x: hidden;
  padding: 20px 8px 24px 32px;
  box-sizing: border-box;
  display: flex;
  flex-direction: column;
  gap: 18px;
}

.settings-pane::-webkit-scrollbar {
  width: 6px;
}

.settings-pane::-webkit-scrollbar-track {
  background: transparent;
}

.settings-pane::-webkit-scrollbar-thumb {
  background-color: rgba(255, 255, 255, 0.14);
  border-radius: var(--ae-r-pill);
}

.settings-pane::-webkit-scrollbar-thumb:hover {
  background-color: rgba(255, 255, 255, 0.24);
}

.pane-head {
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.pane-title {
  margin: 0;
  font-size: var(--ae-text-xl);
  font-weight: 650;
  color: var(--ae-text-primary);
  line-height: 1.25;
  text-shadow: 0 1px 2px rgba(0, 0, 0, 0.25);
}

.pane-sub {
  margin: 0;
  font-size: var(--ae-text-sm);
  color: rgba(216, 224, 238, 0.66);
}

/* Floating Feedback Toast */
.settings-toast {
  position: fixed;
  top: 56px;
  right: 24px;
  z-index: 60;
  display: flex;
  align-items: center;
  gap: 10px;
  max-width: min(460px, calc(100vw - 48px));
  padding: 7px 8px 7px 14px;
}

.settings-toast__dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  flex-shrink: 0;
}

.settings-toast__dot.is-ok {
  background-color: var(--ae-ok);
}

.settings-toast__dot.is-warn {
  background-color: var(--ae-warn);
}

.settings-toast__dot.is-err {
  background-color: var(--ae-danger);
}

.settings-toast__text {
  font-size: var(--ae-text-sm);
  color: var(--ae-text-primary);
  line-height: 1.4;
}

/* Control Widths */
.control-select {
  width: 190px;
}

.control-select-wide {
  width: 196px;
}

.control-number {
  width: 92px;
}

.datadir-path {
  font-family: var(--ae-font-mono);
  font-size: var(--ae-text-sm);
  color: rgba(232, 238, 248, 0.86);
  word-break: break-all;
  line-height: 1.45;
  padding: 8px 10px;
  border-radius: var(--ae-r-sm);
  background-color: var(--ae-input-well);
  border: 1px solid rgba(255, 255, 255, 0.08);
}

/* Game Scope Controls */
.path-input-row {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  min-width: 0;
}

.path-input-row__input {
  flex: 1 1 auto;
  min-width: 0;
}

.path-input-row__btn {
  flex-shrink: 0;
}

.res-row {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

.res-input {
  width: 76px;
}

.res-row__sep {
  color: var(--ae-text-tertiary);
  font-size: var(--ae-text-sm);
  user-select: none;
}

.fps-preset-row {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.fps-custom-controls {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

.fps-custom-input {
  width: 76px;
}

.calm-notice {
  margin: -4px 0 0;
  font-size: var(--ae-text-xs);
  line-height: 1.6;
  color: rgba(216, 224, 238, 0.62);
  padding: 0 2px;
}

.version-summary {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 6px;
}

.maintenance-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}

.settings-task {
  display: flex;
  flex-direction: column;
  gap: 9px;
  width: 100%;
  min-width: 0;
}

.settings-task__top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  min-width: 0;
}

.settings-task__stage {
  display: flex;
  align-items: baseline;
  gap: 4px;
  min-width: 0;
  font-size: var(--ae-text-sm);
  color: var(--ae-text-primary);
}

.settings-task__label {
  font-weight: 500;
  white-space: nowrap;
  flex-shrink: 0;
}

.settings-task__file {
  color: var(--ae-text-tertiary);
  font-size: var(--ae-text-xs);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.settings-task__right {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
}

.settings-task__meta {
  font-size: var(--ae-text-xs);
  color: var(--ae-text-secondary);
  white-space: nowrap;
}

.settings-task__error {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding-top: 2px;
}

.settings-task__error-text {
  font-size: var(--ae-text-xs);
  color: var(--ae-danger);
  line-height: 1.4;
}

.cover-preview-row {
  display: flex;
  align-items: center;
  gap: 16px;
  width: 100%;
  min-width: 0;
}

.cover-thumb {
  width: 164px;
  height: 92px;
  border-radius: var(--ae-r-md);
  overflow: hidden;
  flex-shrink: 0;
  background: radial-gradient(
    ellipse 85% 85% at 30% 30%,
    rgba(155, 183, 232, 0.2),
    rgba(12, 16, 24, 0.72)
  );
  border: 1px solid rgba(255, 255, 255, 0.1);
  display: flex;
  align-items: center;
  justify-content: center;
}

.cover-thumb img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}

.cover-thumb__icon {
  width: 28px;
  height: 28px;
  color: rgba(216, 224, 238, 0.42);
}

.cover-meta {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 8px;
  min-width: 0;
}

.cover-meta__top {
  display: flex;
  align-items: center;
  gap: 8px;
}

.cover-hint {
  margin: 0;
  font-size: var(--ae-text-xs);
  color: rgba(216, 224, 238, 0.65);
  line-height: 1.5;
}

.cover-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

/* FPS Risk Modal Copy */
.fps-risk-list {
  margin: 0;
  padding-left: 18px;
  display: flex;
  flex-direction: column;
  gap: 10px;
  font-size: var(--ae-text-sm);
  line-height: 1.6;
  color: var(--ae-text-secondary);
}

.fps-risk-list strong {
  color: var(--ae-text-primary);
  font-weight: 600;
}

/* About Tab Showcase */
.about-stage {
  flex: 1 1 auto;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  text-align: center;
  padding: 16px 12px;
  gap: 10px;
}

.about-logo {
  display: block;
  filter: drop-shadow(0 8px 22px rgba(0, 0, 0, 0.36));
}

.about-title {
  margin: 4px 0 0;
  font-size: var(--ae-text-2xl);
  font-weight: 650;
  letter-spacing: 0.02em;
  color: var(--ae-text-primary);
  line-height: 1.15;
  text-shadow: 0 1px 3px rgba(0, 0, 0, 0.28);
}

.about-desc {
  margin: 0;
  font-size: var(--ae-text-base);
  color: rgba(226, 232, 244, 0.8);
}

.about-badges {
  display: flex;
  align-items: center;
  justify-content: center;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 2px;
}

.about-group {
  width: 100%;
  max-width: 540px;
  margin-top: 10px;
  text-align: left;
}
</style>
