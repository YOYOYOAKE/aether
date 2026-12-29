<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  api,
  createDefaultGameConfig,
  formatBytes,
  getFPSUnlockConfig,
  getRenderMode,
  type AfterLaunchAction,
  type BackgroundInfo,
  type CloseAction,
  type Config,
  type FPSUnlockConfig,
  type GameConfig,
  type GameMeta,
  type UninstallInfo,
} from '../api'
import { useGameTasks } from '../composables/useGameTasks'
import {
  UiBadge,
  UiButton,
  UiDialog,
  UiInput,
  UiNavList,
  UiPanel,
  UiSegmented,
  UiSettingGroup,
  UiSettingRow,
  UiSlider,
  UiSwitch,
  type UiNavItem,
  type UiSegmentedItem,
} from './ui'

type LauncherTab = 'general' | 'about'
type GameTab = 'launch' | 'management' | 'cover'

const GITHUB_REPO_URL = 'https://github.com/YOYOYOAKE/aether'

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
const fpsRiskArmed = ref(false)
const fpsBounceOn = ref(false)
const showUninstallModal = ref(false)
const uninstallInfo = ref<UninstallInfo | null>(null)
const uninstallBusy = ref(false)

const {
  statusByGame,
  versionByGame,
  taskByGame,
  busyByGame,
  dirSizeByGame,
  dirSizeLoadingByGame,
  refreshStatus: refreshSharedStatus,
  refreshDirSize,
  checkUpdate: runCheckUpdate,
  startUpdate: runStartUpdate,
  startVerify: runStartVerify,
  cancelTask,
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
const fpsSliderValue = ref(120)

let debounceTimer: ReturnType<typeof setTimeout> | null = null
let feedbackTimer: ReturnType<typeof setTimeout> | null = null
let fpsBounceTimer: ReturnType<typeof setTimeout> | null = null

function clearFpsBounce() {
  if (fpsBounceTimer) {
    clearTimeout(fpsBounceTimer)
    fpsBounceTimer = null
  }
  fpsBounceOn.value = false
}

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
const activeTaskPercent = computed(() => taskProgressPercent(activeGameTask.value))
const activeTaskIndeterminate = computed(() => taskIsIndeterminate(activeGameTask.value))
const inPlaceTaskSummary = computed(() => {
  const t = activeGameTask.value
  if (!t) return ''
  const parts = [stageLabel(t.stage)]
  const meta = taskProgressMeta(t)
  if (meta) {
    parts.push(meta)
  } else if (t.currentFile) {
    parts.push(t.currentFile)
  }
  return parts.join(' · ')
})
const updateRowDescription = computed(() => {
  if (activeGameBusy.value === 'check') {
    return '正在检查官方最新版本…'
  }
  if (activeGameBusy.value === 'update' || activeGameBusy.value === 'verify') {
    return inPlaceTaskSummary.value || '正在处理游戏文件…'
  }
  return '检查并安装官方更新，或校验并修复本地游戏资源'
})
const activeDirSize = computed(() =>
  activeGameId.value ? (dirSizeByGame.value[activeGameId.value] ?? null) : null,
)
const activeDirSizeLoading = computed(() =>
  activeGameId.value ? Boolean(dirSizeLoadingByGame.value[activeGameId.value]) : false,
)
const hasAvailableUpdate = computed(() => versionInfo.value?.status === 'update_available')
const hasGraphicsControls = computed(() =>
  Boolean(activeGameCaps.value?.renderModes?.length || activeGameCaps.value?.fpsUnlock),
)
const graphicsGroupTitle = computed(() => {
  const hasRender = Boolean(activeGameCaps.value?.renderModes?.length)
  const hasFps = Boolean(activeGameCaps.value?.fpsUnlock)
  if (hasFps && !hasRender) return '解锁帧率上限'
  if (hasRender && !hasFps) return '画面渲染'
  return '画面与帧率'
})
const renderMode = computed(() => getRenderMode(activeGameCfg.value))
const fpsUnlock = computed<FPSUnlockConfig>(() => getFPSUnlockConfig(activeGameCfg.value))
const fpsSwitchVisualValue = computed(() => fpsUnlock.value.enabled || fpsBounceOn.value)

const LAUNCHER_NAV_ITEMS: UiNavItem[] = [
  { id: 'general', label: '常规' },
  { id: 'about', label: '关于' },
]

const GAME_NAV_ITEMS = computed<UiNavItem[]>(() => [
  { id: 'launch', label: '启动设置' },
  {
    id: 'management',
    label: '游戏管理',
    badge: hasAvailableUpdate.value ? '新版' : undefined,
  },
  { id: 'cover', label: '主页封面' },
])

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

const CLOSE_ACTION_ITEMS: UiSegmentedItem[] = [
  { id: 'quit', label: '完全退出' },
  { id: 'tray', label: '最小化到托盘' },
]

const AFTER_LAUNCH_ITEMS: UiSegmentedItem[] = [
  { id: 'tray', label: '最小化到托盘' },
  { id: 'quit', label: '完全退出' },
  { id: 'none', label: '无操作' },
]

const RENDER_MODE_LABELS: Record<string, string> = {
  vulkan: 'Vulkan',
  dx11: 'DirectX 11',
}

const renderModeItems = computed<UiSegmentedItem[]>(() =>
  (activeGameCaps.value?.renderModes ?? []).map((mode) => ({
    id: mode,
    label: RENDER_MODE_LABELS[mode] ?? mode,
  })),
)

const activeBackground = computed(() =>
  activeGameId.value ? (props.backgrounds[activeGameId.value] ?? null) : null,
)

const reopenDisabled = computed(() => draft.value.window.afterLaunch === 'quit')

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
  fpsSliderValue.value = Math.min(360, Math.max(60, getFPSUnlockConfig(cfg).targetFPS || 120))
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
    fpsRiskArmed.value = false
    clearFpsBounce()
    showUninstallModal.value = false
    if (nextScope !== 'launcher') {
      syncGameInputs()
      if (activeGameId.value) {
        void refreshGameStatus(activeGameId.value, false)
        if (gameTab.value === 'management') {
          void refreshDirSize(activeGameId.value)
        }
      }
    }
  },
  { immediate: true },
)

watch(
  () => [gameTab.value, activeGameId.value, activeGameCfg.value.gameDir] as const,
  ([tab, id]) => {
    if (!isLauncherScope.value && tab === 'management' && id) {
      void refreshDirSize(id)
    }
  },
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
  clearFpsBounce()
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
  if (gameTab.value === 'management') {
    void refreshDirSize(gameId)
  }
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
  key: 'gameDir',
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

async function onPathBarClick(game: GameMeta) {
  if (activeTaskRunning.value) return
  if (getGameCfg(game.id).gameDir) {
    await browseGameDir(game)
    return
  }
  setFeedback(null)
  try {
    const res = await api.launcher.detectGame(game.id)
    if (res.found && res.gameDir) {
      const current = getGameCfg(game.id)
      draft.value = {
        ...draft.value,
        games: {
          ...draft.value.games,
          [game.id]: {
            ...current,
            gameDir: res.gameDir || current.gameDir,
          },
        },
      }
      await persistAndNotifyStatus(game.id)
      return
    }
  } catch {
    // Fall through to manual directory picker
  }
  await browseGameDir(game)
}

function onToggleFpsUnlock(nextEnabled: boolean) {
  if (!nextEnabled) {
    fpsRiskArmed.value = false
    clearFpsBounce()
    patchFpsUnlock({ enabled: false })
    return
  }
  if (!fpsRiskArmed.value) {
    clearFpsBounce()
    fpsBounceOn.value = true
    fpsRiskArmed.value = true
    fpsBounceTimer = setTimeout(() => {
      fpsBounceOn.value = false
      fpsBounceTimer = null
    }, 180)
    return
  }
  fpsRiskArmed.value = false
  clearFpsBounce()
  patchFpsUnlock({ enabled: true, acknowledgedRisk: true })
}

function onFpsSliderInput(val: number) {
  fpsSliderValue.value = Math.min(360, Math.max(60, Math.round(val)))
}

function onFpsSliderCommit(val: number) {
  const clamped = Math.min(360, Math.max(60, Math.round(val)))
  fpsSliderValue.value = clamped
  patchFpsUnlock({ targetFPS: clamped })
}

async function onSmartUpdateGame(id: string) {
  setFeedback(null)
  try {
    const info = await runCheckUpdate(id)
    if (info.status === 'up_to_date') {
      setFeedback({
        type: 'ok',
        text: `当前已是最新版本 v${info.localVersion || info.remoteVersion}。`,
      })
      return
    }
    if (info.status === 'update_available') {
      await onStartGameUpdate(id)
      return
    }
    if (info.error) {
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

async function onOpenGameDir(gameId: string) {
  setFeedback(null)
  try {
    await api.launcher.openGameDir(gameId)
    if (api.isPreview) {
      setFeedback({ type: 'warn', text: '预览模式无法打开本地资源管理器。' })
    }
  } catch (err) {
    setFeedback({ type: 'err', text: err instanceof Error ? err.message : String(err) })
  }
}

async function onClearGameDir(gameId: string) {
  setFeedback(null)
  setGamePath(gameId, 'gameDir', '', false)
  await persistAndNotifyStatus(gameId)
  setFeedback({ type: 'ok', text: '已清除游戏目录路径配置（不会删除本地文件）。' })
}

async function onOpenUninstallModal(gameId: string) {
  uninstallBusy.value = true
  setFeedback(null)
  try {
    const info = await api.launcher.inspectUninstall(gameId)
    uninstallInfo.value = info
    showUninstallModal.value = true
  } catch (err) {
    setFeedback({ type: 'err', text: err instanceof Error ? err.message : String(err) })
  } finally {
    uninstallBusy.value = false
  }
}

async function onConfirmUninstall() {
  const info = uninstallInfo.value
  const id = activeGameId.value
  if (!info || !id || info.running) return
  uninstallBusy.value = true
  setFeedback(null)
  try {
    const confirmDelete = !info.hasOfficialUninstaller
    const msg = await api.launcher.uninstallGame(id, confirmDelete)
    showUninstallModal.value = false
    uninstallInfo.value = null
    if (confirmDelete) {
      const saved = await api.config.getConfig()
      draft.value = cloneConfig(saved)
      emit('update-config', saved)
      await refreshGameStatus(id, false)
      void refreshDirSize(id)
    }
    setFeedback({ type: 'ok', text: msg || '已完成卸载操作。' })
  } catch (err) {
    setFeedback({ type: 'err', text: err instanceof Error ? err.message : String(err) })
  } finally {
    uninstallBusy.value = false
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

async function onOpenGitHub() {
  setFeedback(null)
  try {
    await api.config.openExternalURL(GITHUB_REPO_URL)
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
              <!-- Game: launch (play triangle) -->
              <svg v-else-if="item.id === 'launch'" viewBox="0 0 16 16" fill="none">
                <path
                  d="M4.6 3.1a.8.8 0 0 1 1.2-.68l7 4.9a.8.8 0 0 1 0 1.36l-7 4.9a.8.8 0 0 1-1.2-.68V3.1Z"
                  stroke="currentColor"
                  stroke-width="1.3"
                  stroke-linejoin="round"
                />
              </svg>
              <!-- Game: management (folder/box) -->
              <svg v-else-if="item.id === 'management'" viewBox="0 0 16 16" fill="none">
                <path
                  d="M2.2 4.6A1.4 1.4 0 0 1 3.6 3.2h2.7l1.2 1.4h4.9a1.4 1.4 0 0 1 1.4 1.4v5.6a1.4 1.4 0 0 1-1.4 1.4H3.6a1.4 1.4 0 0 1-1.4-1.4V4.6Z"
                  stroke="currentColor"
                  stroke-width="1.3"
                  stroke-linejoin="round"
                />
              </svg>
              <!-- Game: cover (image) -->
              <svg v-else-if="item.id === 'cover'" viewBox="0 0 16 16" fill="none">
                <rect x="2" y="3" width="12" height="10" rx="1.6" stroke="currentColor" stroke-width="1.3" />
                <circle cx="5.6" cy="6.4" r="1.1" fill="currentColor" />
                <path
                  d="M3 11.4 6.1 8.4l2.1 2 1.9-1.8 2.8 2.8"
                  stroke="currentColor"
                  stroke-width="1.25"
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
            <!-- TAB 1: General -->
            <template v-if="launcherTab === 'general'">
              <header class="pane-head">
                <h2 class="pane-title">常规</h2>
              </header>

              <UiSettingGroup title="窗口行为">
                <UiSettingRow
                  label="关闭窗口时"
                  description="点击窗口右上角关闭按钮后的默认窗口行为"
                >
                  <UiSegmented
                    v-model="closeActionModel"
                    :items="CLOSE_ACTION_ITEMS"
                    variant="pill"
                    size="sm"
                    aria-label="关闭窗口时"
                  />
                </UiSettingRow>

                <UiSettingRow
                  label="启动游戏后"
                  description="启动游戏后的默认窗口行为"
                >
                  <UiSegmented
                    v-model="afterLaunchModel"
                    :items="AFTER_LAUNCH_ITEMS"
                    variant="pill"
                    size="sm"
                    aria-label="启动游戏后"
                  />
                </UiSettingRow>

                <UiSettingRow
                  label="游戏退出后重新显示"
                  :description="
                    reopenDisabled
                      ? '“启动游戏后”已设为完全退出，启动器进程将结束，无法自动重新显示'
                      : '游戏结束后恢复启动器主窗口显示'
                  "
                  :warn-description="reopenDisabled"
                >
                  <UiSwitch v-model="reopenModel" :disabled="reopenDisabled" />
                </UiSettingRow>
              </UiSettingGroup>

              <UiSettingGroup title="下载">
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

              <UiSettingGroup title="数据">
                <UiSettingRow
                  stacked
                  label="数据存储位置"
                  description="配置文件、游戏数据、封面缓存等的存储目录"
                >
                  <div class="mgmt-path-bar is-readonly">
                    <span class="mgmt-path-bar__text mono selectable">
                      {{ dataDir || './data' }}
                    </span>
                    <div class="mgmt-path-bar__actions">
                      <UiButton
                        variant="ghost"
                        size="sm"
                        icon-only
                        aria-label="打开数据目录"
                        @click="onOpenDataDir"
                      >
                        <svg viewBox="0 0 16 16" fill="none" aria-hidden="true">
                          <path
                            d="M6.2 3.2h6.6v6.6M12.6 3.4 4.2 11.8"
                            stroke="currentColor"
                            stroke-width="1.4"
                            stroke-linecap="round"
                            stroke-linejoin="round"
                          />
                        </svg>
                      </UiButton>
                    </div>
                  </div>
                </UiSettingRow>
              </UiSettingGroup>
            </template>

            <!-- TAB 2: About -->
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
                <p class="about-desc">轻量、美观、便携的 Windows 游戏启动器</p>

                <div class="about-badges">
                  <UiBadge v-for="g in props.games" :key="g.id" variant="glass">
                    {{ g.name }}
                  </UiBadge>
                </div>

                <button
                  type="button"
                  class="about-github-link"
                  @click="onOpenGitHub"
                >
                  <svg class="about-github-link__icon" viewBox="0 0 16 16" fill="currentColor" aria-hidden="true">
                    <path d="M8 1.2a6.8 6.8 0 0 0-2.15 13.25c.34.06.46-.15.46-.33v-1.26c-1.88.41-2.28-.8-2.28-.8-.31-.78-.75-.99-.75-.99-.61-.42.05-.41.05-.41.68.05 1.03.7 1.03.7.6 1.03 1.58.73 1.96.56.06-.44.24-.73.43-.9-1.5-.17-3.08-.75-3.08-3.34 0-.74.26-1.34.7-1.82-.07-.17-.3-.86.07-1.79 0 0 .57-.18 1.87.7a6.5 6.5 0 0 1 3.4 0c1.3-.88 1.87-.7 1.87-.7.37.93.14 1.62.07 1.79.44.48.7 1.08.7 1.82 0 2.6-1.58 3.17-3.09 3.34.24.21.46.62.46 1.26v1.87c0 .18.12.4.47.33A6.8 6.8 0 0 0 8 1.2Z" />
                  </svg>
                  <span class="about-github-link__repo mono">YOYOYOAKE/aether</span>
                  <svg class="about-github-link__arrow" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                    <path
                      d="M6.2 3.2h6.6v6.6M12.6 3.4 4.2 11.8"
                      stroke="currentColor"
                      stroke-width="1.4"
                      stroke-linecap="round"
                      stroke-linejoin="round"
                    />
                  </svg>
                </button>
              </div>
            </template>
          </template>

          <!-- ==================== PER-GAME SCOPE ==================== -->
          <template v-else-if="activeGameMeta">
            <!-- GAME TAB 1: Launch Settings (Unified Window, Args, Graphics & FPS) -->
            <template v-if="gameTab === 'launch'">
              <header class="pane-head">
                <h2 class="pane-title">启动设置</h2>
              </header>

              <UiSettingGroup title="启动与窗口">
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
                  label="无边框窗口"
                  description="隐藏窗口标题栏与边框"
                >
                  <UiSwitch
                    :model-value="activeGameCfg.borderless"
                    @update:model-value="patchActiveGame({ borderless: $event }, true)"
                  />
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

                <UiSettingRow
                  label="以管理员身份运行"
                  description="启动游戏时请求系统管理员权限"
                >
                  <UiSwitch
                    :model-value="activeGameCfg.runAsAdmin"
                    @update:model-value="patchActiveGame({ runAsAdmin: $event }, true)"
                  />
                </UiSettingRow>
              </UiSettingGroup>

              <UiSettingGroup v-if="hasGraphicsControls" :title="graphicsGroupTitle">
                <UiSettingRow
                  v-if="activeGameCaps?.renderModes?.length"
                  label="渲染模式"
                  description="保存后于下次启动游戏时生效"
                >
                  <UiSegmented
                    :model-value="renderMode"
                    :items="renderModeItems"
                    variant="pill"
                    size="sm"
                    aria-label="渲染模式"
                    @update:model-value="patchActiveExtra({ renderMode: $event })"
                  />
                </UiSettingRow>

                <template v-if="activeGameCaps?.fpsUnlock">
                  <UiSettingRow
                    label="启用解锁"
                    description="启动游戏后自动应用目标帧率"
                  >
                    <div class="fps-switch-wrap">
                      <Transition name="fade">
                        <span v-if="fpsRiskArmed && !fpsUnlock.enabled" class="fps-inline-warn">
                          需管理员权限且存在违规风险，再次点击确认启用
                        </span>
                      </Transition>
                      <UiSwitch
                        :model-value="fpsSwitchVisualValue"
                        @update:model-value="onToggleFpsUnlock"
                      />
                    </div>
                  </UiSettingRow>

                  <UiSettingRow
                    stacked
                    label="目标帧率"
                    description="拖动滑块、点击节点或按键盘左右方向键微调"
                  >
                    <UiSlider
                      block
                      :model-value="fpsSliderValue"
                      :min="60"
                      :max="360"
                      :step="1"
                      :marks="[60, 90, 120, 144, 180, 240, 360]"
                      unit="FPS"
                      :disabled="!fpsUnlock.enabled"
                      aria-label="目标帧率"
                      @update:model-value="onFpsSliderInput"
                      @change="onFpsSliderCommit"
                    />
                  </UiSettingRow>
                </template>
              </UiSettingGroup>
            </template>

            <!-- GAME TAB 2: Game Management -->
            <template v-else-if="gameTab === 'management'">
              <header class="pane-head">
                <h2 class="pane-title">游戏管理</h2>
              </header>

              <UiSettingGroup title="游戏安装目录">
                <UiSettingRow stacked>
                  <div class="mgmt-dir-block">
                    <div
                      class="mgmt-path-bar"
                      :class="{ 'is-locked': activeTaskRunning }"
                    >
                      <button
                        type="button"
                        class="mgmt-path-trigger"
                        :disabled="activeTaskRunning"
                        @click="onPathBarClick(activeGameMeta)"
                      >
                        <span
                          class="mgmt-path-bar__text mono"
                          :class="{ 'is-empty': !activeGameCfg.gameDir }"
                        >
                          {{ activeGameCfg.gameDir || '尚未定位游戏目录' }}
                        </span>
                      </button>
                      <div class="mgmt-path-bar__actions">
                        <UiButton
                          variant="ghost"
                          size="sm"
                          icon-only
                          aria-label="打开游戏目录"
                          :disabled="!activeGameCfg.gameDir"
                          @click="onOpenGameDir(activeGameMeta.id)"
                        >
                          <svg viewBox="0 0 16 16" fill="none" aria-hidden="true">
                            <path
                              d="M6.2 3.2h6.6v6.6M12.6 3.4 4.2 11.8"
                              stroke="currentColor"
                              stroke-width="1.4"
                              stroke-linecap="round"
                              stroke-linejoin="round"
                            />
                          </svg>
                        </UiButton>
                        <UiButton
                          variant="ghost"
                          size="sm"
                          icon-only
                          aria-label="清除游戏目录"
                          :disabled="!activeGameCfg.gameDir || activeTaskRunning"
                          @click="onClearGameDir(activeGameMeta.id)"
                        >
                          <svg viewBox="0 0 16 16" fill="none" aria-hidden="true">
                            <path
                              d="M4 4l8 8M12 4l-8 8"
                              stroke="currentColor"
                              stroke-width="1.4"
                              stroke-linecap="round"
                            />
                          </svg>
                        </UiButton>
                      </div>
                    </div>

                    <div v-if="activeGameCfg.gameDir" class="mgmt-path-meta">
                      <span class="mgmt-path-meta__size">
                        <template v-if="activeDirSizeLoading">
                          正在计算大小…
                        </template>
                        <template v-else-if="activeDirSize !== null">
                          大小 <span class="mono">{{ formatBytes(activeDirSize) }}</span>
                        </template>
                        <template v-else>
                          大小未知
                        </template>
                      </span>
                    </div>
                  </div>
                </UiSettingRow>
              </UiSettingGroup>

              <UiSettingGroup title="资源管理" class="mgmt-res-group">
                <UiSettingRow
                  label="更新与修复"
                  :description="updateRowDescription"
                >
                  <div class="mgmt-row-actions">
                    <template v-if="activeGameCaps?.updater">
                      <UiButton
                        v-if="activeGameBusy === 'update'"
                        variant="danger"
                        size="sm"
                        @click="cancelTask(activeGameMeta.id)"
                      >
                        取消
                      </UiButton>
                      <UiButton
                        v-else
                        :variant="hasAvailableUpdate ? 'accent' : 'subtle'"
                        size="sm"
                        :loading="activeGameBusy === 'check'"
                        :disabled="Boolean(activeGameBusy) || !gameStatus?.installed"
                        @click="onSmartUpdateGame(activeGameMeta.id)"
                      >
                        更新游戏
                      </UiButton>

                      <UiButton
                        v-if="activeGameBusy === 'verify'"
                        variant="danger"
                        size="sm"
                        @click="cancelTask(activeGameMeta.id)"
                      >
                        取消
                      </UiButton>
                      <UiButton
                        v-else
                        variant="subtle"
                        size="sm"
                        :disabled="Boolean(activeGameBusy) || !gameStatus?.installed"
                        @click="onStartGameVerify(activeGameMeta.id)"
                      >
                        校验修复
                      </UiButton>
                    </template>
                  </div>
                </UiSettingRow>

                <div
                  class="mgmt-res-progress"
                  :class="{ 'is-active': activeTaskRunning || activeGameBusy === 'check' }"
                  aria-hidden="true"
                >
                  <span
                    v-if="activeGameBusy === 'check' || activeTaskIndeterminate"
                    class="mgmt-res-progress__bar is-indeterminate"
                  />
                  <span
                    v-else
                    class="mgmt-res-progress__bar"
                    :style="{ width: `${activeTaskPercent}%` }"
                  />
                </div>
              </UiSettingGroup>

              <div class="mgmt-danger-footer">
                <button
                  type="button"
                  class="mgmt-uninstall-btn"
                  :disabled="!gameStatus?.installed || activeTaskRunning || uninstallBusy"
                  @click="onOpenUninstallModal(activeGameMeta.id)"
                >
                  <svg viewBox="0 0 16 16" fill="none" aria-hidden="true">
                    <path
                      d="M3 4.4h10M6.2 4.4V3.2a.8.8 0 0 1 .8-.8h2a.8.8 0 0 1 .8.8v1.2M4.4 4.4l.6 8.4a1.2 1.2 0 0 0 1.2 1.1h3.6a1.2 1.2 0 0 0 1.2-1.1l.6-8.4"
                      stroke="currentColor"
                      stroke-width="1.3"
                      stroke-linecap="round"
                      stroke-linejoin="round"
                    />
                  </svg>
                  <span>卸载游戏</span>
                </button>
              </div>
            </template>

            <!-- GAME TAB 3: Home Cover -->
            <template v-else>
              <header class="pane-head">
                <h2 class="pane-title">主页封面</h2>
              </header>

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

    <!-- Strict Game Uninstall Confirmation Dialog -->
    <UiDialog
      v-model:open="showUninstallModal"
      width="460px"
      :title="`卸载${activeGameMeta?.name ?? '游戏'}`"
      :subtitle="
        uninstallInfo?.running
          ? '检测到游戏正在运行'
          : uninstallInfo?.hasOfficialUninstaller
            ? '将调用官方卸载程序执行卸载'
            : '未检测到官方卸载程序，需要确认直接删除目录'
      "
    >
      <div v-if="uninstallInfo" class="uninstall-dialog-body">
        <p v-if="uninstallInfo.running" class="uninstall-warn">
          请先关闭正在运行的游戏进程，然后再执行卸载操作。
        </p>

        <template v-else-if="uninstallInfo.hasOfficialUninstaller">
          <p class="uninstall-desc">
            Aether 将启动官方卸载程序以安全卸载游戏：
          </p>
          <div class="uninstall-path mono selectable">
            {{ uninstallInfo.uninstallerPath }}
          </div>
          <p class="uninstall-hint">
            卸载完成后，可在游戏管理页刷新状态或清除目录路径配置。
          </p>
        </template>

        <template v-else>
          <p class="uninstall-warn">
            未在安装目录中找到官方卸载程序。确认后将<strong>永久删除</strong>以下目录及其全部内容，并清除启动器路径配置（不可恢复）：
          </p>
          <div class="uninstall-path mono selectable">
            {{ uninstallInfo.gameDir }}
          </div>
          <p class="uninstall-size">
            预计释放空间：<span class="mono">{{ formatBytes(uninstallInfo.sizeBytes) }}</span>
          </p>
        </template>
      </div>

      <template #footer>
        <UiButton
          variant="subtle"
          :disabled="uninstallBusy"
          @click="showUninstallModal = false"
        >
          取消
        </UiButton>
        <UiButton
          v-if="uninstallInfo && !uninstallInfo.running && uninstallInfo.hasOfficialUninstaller"
          variant="accent"
          :loading="uninstallBusy"
          @click="onConfirmUninstall"
        >
          启动官方卸载程序
        </UiButton>
        <UiButton
          v-else
          variant="danger"
          :loading="uninstallBusy"
          :disabled="!uninstallInfo || uninstallInfo.running"
          @click="onConfirmUninstall"
        >
          确认卸载并删除目录
        </UiButton>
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

.mgmt-dir-block {
  display: flex;
  flex-direction: column;
  gap: 8px;
  width: 100%;
  min-width: 0;
}

.mgmt-path-bar {
  width: 100%;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  height: 36px;
  padding: 0 6px 0 12px;
  border-radius: var(--ae-r-sm);
  background-color: var(--ae-input-well);
  border: 1px solid rgba(255, 255, 255, 0.08);
  min-width: 0;
  transition:
    border-color var(--ae-dur-fast) var(--ae-ease),
    background-color var(--ae-dur-fast) var(--ae-ease);
}

.mgmt-path-bar:hover:not(.is-locked):not(.is-readonly) {
  border-color: rgba(255, 255, 255, 0.16);
  background-color: var(--ae-input-well-hover);
}

.mgmt-path-trigger {
  flex: 1 1 auto;
  min-width: 0;
  height: 100%;
  background: transparent;
  border: none;
  padding: 0;
  margin: 0;
  text-align: left;
  cursor: pointer;
  display: flex;
  align-items: center;
  overflow: hidden;
  font-family: inherit;
}

.mgmt-path-trigger:disabled {
  cursor: not-allowed;
}

.mgmt-path-bar__text {
  min-width: 0;
  font-size: var(--ae-text-sm);
  color: rgba(232, 238, 248, 0.9);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.mgmt-path-bar__text.is-empty {
  font-family: var(--ae-font-sans);
  font-style: italic;
  color: var(--ae-text-tertiary);
}

.mgmt-path-bar__actions {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  flex-shrink: 0;
}

.mgmt-path-meta {
  display: flex;
  align-items: center;
  padding: 0 2px;
  font-size: var(--ae-text-xs);
  color: var(--ae-text-secondary);
}

.mgmt-path-meta__size {
  display: inline-flex;
  align-items: baseline;
  gap: 6px;
  color: rgba(216, 224, 238, 0.68);
}

.mgmt-res-group :deep(.ae-setting-group__card) {
  position: relative;
}

.mgmt-res-group :deep(.ae-setting-row__desc) {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.mgmt-res-progress {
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

.mgmt-res-progress.is-active {
  opacity: 1;
}

.mgmt-res-progress__bar {
  display: block;
  height: 100%;
  background: var(--ae-optical-shimmer);
  border-radius: 1px;
  transition: width 160ms var(--ae-ease);
}

.mgmt-res-progress__bar.is-indeterminate {
  width: 40%;
  animation: ae-indeterminate 1.4s var(--ae-ease) infinite;
}

.mgmt-row-actions {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

.mgmt-danger-footer {
  display: flex;
  justify-content: flex-end;
  padding: 2px 4px 0;
}

.mgmt-uninstall-btn {
  appearance: none;
  border: none;
  background: transparent;
  padding: 4px 6px;
  margin: 0;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-family: var(--ae-font-sans);
  font-size: var(--ae-text-xs);
  color: rgba(216, 224, 238, 0.56);
  cursor: pointer;
  border-radius: var(--ae-r-sm);
  transition: color var(--ae-dur-fast) var(--ae-ease), opacity var(--ae-dur-fast) var(--ae-ease);
}

.mgmt-uninstall-btn svg {
  width: 14px;
  height: 14px;
}

.mgmt-uninstall-btn:hover:not(:disabled) {
  color: var(--ae-danger);
}

.mgmt-uninstall-btn:disabled {
  opacity: 0.35;
  cursor: not-allowed;
}

.uninstall-dialog-body {
  display: flex;
  flex-direction: column;
  gap: 10px;
  font-size: var(--ae-text-sm);
  line-height: 1.55;
  color: var(--ae-text-secondary);
}

.uninstall-desc,
.uninstall-warn,
.uninstall-hint,
.uninstall-size {
  margin: 0;
}

.uninstall-warn strong {
  color: var(--ae-danger);
  font-weight: 600;
}

.uninstall-path {
  padding: 8px 10px;
  border-radius: var(--ae-r-sm);
  background-color: var(--ae-input-well);
  border: 1px solid rgba(255, 255, 255, 0.08);
  color: var(--ae-text-primary);
  font-size: var(--ae-text-xs);
  word-break: break-all;
}

.uninstall-hint {
  font-size: var(--ae-text-xs);
  color: var(--ae-text-tertiary);
}

.uninstall-size {
  font-size: var(--ae-text-xs);
  color: var(--ae-text-primary);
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

/* Inline FPS Risk Warning */
.fps-switch-wrap {
  display: inline-flex;
  align-items: center;
  gap: 12px;
}

.fps-inline-warn {
  font-size: var(--ae-text-xs);
  color: var(--ae-danger);
  white-space: nowrap;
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

.about-github-link {
  margin-top: 12px;
  appearance: none;
  display: inline-flex;
  align-items: center;
  gap: 8px;
  height: 34px;
  padding: 0 14px;
  border-radius: var(--ae-r-pill);
  border: 1px solid rgba(255, 255, 255, 0.12);
  background-color: rgba(255, 255, 255, 0.06);
  color: rgba(232, 238, 248, 0.88);
  font-family: var(--ae-font-sans);
  font-size: var(--ae-text-sm);
  cursor: pointer;
  transition:
    background-color var(--ae-dur-fast) var(--ae-ease),
    border-color var(--ae-dur-fast) var(--ae-ease),
    color var(--ae-dur-fast) var(--ae-ease);
}

.about-github-link:hover {
  background-color: rgba(255, 255, 255, 0.12);
  border-color: rgba(255, 255, 255, 0.22);
  color: var(--ae-text-primary);
}

.about-github-link:active {
  background-color: rgba(255, 255, 255, 0.08);
}

.about-github-link__icon {
  width: 15px;
  height: 15px;
  flex-shrink: 0;
}

.about-github-link__repo {
  font-size: var(--ae-text-xs);
  letter-spacing: 0.01em;
}

.about-github-link__arrow {
  width: 13px;
  height: 13px;
  color: rgba(216, 224, 238, 0.62);
  flex-shrink: 0;
  transition: color var(--ae-dur-fast) var(--ae-ease);
}

.about-github-link:hover .about-github-link__arrow {
  color: var(--ae-accent-light);
}
</style>
