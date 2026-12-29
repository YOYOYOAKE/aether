<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import {
  api,
  createDefaultGameConfig,
  getFPSUnlockConfig,
  getRenderMode,
  type BackgroundInfo,
  type Config,
  type GameConfig,
  type GameMeta,
} from '../api'
import { useGameTasks } from '../composables/useGameTasks'
import {
  UiBadge,
  UiButton,
  UiPanel,
  UiProgress,
} from './ui'

const props = defineProps<{
  gameMeta: GameMeta
  config: Config
  background?: BackgroundInfo
}>()

const emit = defineEmits<{
  'update-config': [cfg: Config]
  'open-gacha': []
  'open-game-settings': []
}>()

const {
  statusByGame,
  versionByGame,
  taskByGame,
  busyByGame,
  setBusy,
  refreshStatus: refreshSharedStatus,
  startUpdate: runStartUpdate,
  cancelTask,
  dismissTask,
  stageLabel,
  isTaskRunningFor,
  taskProgressPercent,
  taskIsIndeterminate,
  taskProgressMeta,
} = useGameTasks()

const feedback = ref<{ type: 'ok' | 'warn' | 'err'; text: string } | null>(null)
let feedbackTimer: ReturnType<typeof setTimeout> | null = null

const gameId = computed(() => props.gameMeta.id)
const caps = computed(() => props.gameMeta.capabilities)

const gameCfg = computed<GameConfig>(
  () => props.config.games[gameId.value] ?? createDefaultGameConfig(gameId.value),
)

const status = computed(() => statusByGame.value[gameId.value] ?? null)
const versionInfo = computed(() => versionByGame.value[gameId.value] ?? null)
const taskProgress = computed(() => taskByGame.value[gameId.value] ?? null)
const busyAction = computed(() => busyByGame.value[gameId.value] ?? '')

function setFeedback(next: { type: 'ok' | 'warn' | 'err'; text: string } | null) {
  if (feedbackTimer) {
    clearTimeout(feedbackTimer)
    feedbackTimer = null
  }
  feedback.value = next
  if (next && next.type === 'ok') {
    feedbackTimer = setTimeout(() => {
      feedback.value = null
      feedbackTimer = null
    }, 4500)
  }
}

const isTaskRunning = computed(() => isTaskRunningFor(gameId.value))

const showTaskStrip = computed(() => {
  const p = taskProgress.value
  if (!p) return false
  return isTaskRunning.value || !p.done || Boolean(p.error)
})

const isProgressIndeterminate = computed(() => taskIsIndeterminate(taskProgress.value))

const progressPercent = computed(() => taskProgressPercent(taskProgress.value))

const progressMetaText = computed(() => taskProgressMeta(taskProgress.value))

const hasAvailableUpdate = computed(() => versionInfo.value?.status === 'update_available')

const primaryActionLabel = computed(() => {
  if (status.value?.installed) {
    if (busyAction.value === 'launch') return '启动中…'
    return '启动游戏'
  }
  if (busyAction.value === 'detect') return '定位中…'
  return '定位游戏'
})

async function refreshStatus(targetId = gameId.value) {
  try {
    await refreshSharedStatus(targetId)
  } catch (err) {
    setFeedback({ type: 'err', text: err instanceof Error ? err.message : String(err) })
  }
}

watch(
  () => [gameId.value, gameCfg.value.gameDir] as const,
  ([id]) => {
    setFeedback(null)
    void refreshStatus(id)
  },
  { immediate: true },
)

async function onLocateGame() {
  const id = gameId.value
  const name = props.gameMeta.name
  setBusy(id, 'detect')
  setFeedback(null)
  try {
    const res = await api.launcher.detectGame(id)
    if (res.found) {
      const current = props.config.games[id] ?? createDefaultGameConfig(id)
      const nextCfg: Config = {
        ...props.config,
        games: {
          ...props.config.games,
          [id]: {
            ...current,
            gameDir: res.gameDir || current.gameDir,
            launcherPath: res.launcherPath || current.launcherPath,
          },
        },
      }
      emit('update-config', nextCfg)
      await refreshStatus(id)
      setFeedback({ type: 'ok', text: `已自动探测到${name}目录。` })
      return
    }

    const picked = await api.config.pickDirectory(`选择${name}游戏目录`)
    if (!picked) {
      return
    }
    const current = props.config.games[id] ?? createDefaultGameConfig(id)
    const nextCfg: Config = {
      ...props.config,
      games: {
        ...props.config.games,
        [id]: {
          ...current,
          gameDir: picked,
        },
      },
    }
    emit('update-config', nextCfg)
    await refreshStatus(id)
    setFeedback({ type: 'ok', text: `已定位${name}目录。` })
  } catch (err) {
    setFeedback({ type: 'err', text: err instanceof Error ? err.message : String(err) })
  } finally {
    setBusy(id, '')
  }
}

async function onLaunchGame() {
  const id = gameId.value
  setBusy(id, 'launch')
  setFeedback(null)
  try {
    const saved = await api.config.saveConfig(props.config)
    emit('update-config', saved)
    const cfg = saved.games[id] ?? gameCfg.value
    const msg = await api.launcher.launchGame({
      game: id,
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
    setFeedback({ type: 'ok', text: msg || '已发起启动。' })
    await refreshStatus(id)
  } catch (err) {
    setFeedback({ type: 'err', text: err instanceof Error ? err.message : String(err) })
  } finally {
    setBusy(id, '')
  }
}

async function onPrimaryAction() {
  if (!status.value?.installed) {
    await onLocateGame()
    return
  }
  await onLaunchGame()
}

async function onOpenOfficialLauncher() {
  const id = gameId.value
  setBusy(id, 'launcher')
  setFeedback(null)
  try {
    await api.launcher.openOfficialLauncher(id)
    setFeedback({ type: 'ok', text: '已唤起官方启动器。' })
  } catch (err) {
    setFeedback({ type: 'err', text: err instanceof Error ? err.message : String(err) })
  } finally {
    setBusy(id, '')
  }
}

async function startUpdate(targetId = gameId.value) {
  setFeedback(null)
  const res = await runStartUpdate(targetId)
  if (res.ok) {
    setFeedback({ type: 'ok', text: '更新完成。' })
  }
}

async function onCancelTask() {
  await cancelTask(gameId.value)
}

function dismissTaskStrip() {
  dismissTask(gameId.value)
}

onUnmounted(() => {
  if (feedbackTimer) clearTimeout(feedbackTimer)
})
</script>

<template>
  <section class="hero-stage" aria-label="游戏主页">
    <!-- Non-layout-shifting Floating Feedback Toast -->
    <Transition name="fade">
      <UiPanel
        v-if="feedback"
        variant="elevated"
        padding="sm"
        radius="md"
        class="hero-toast"
        role="status"
      >
        <span class="hero-toast__dot" :class="`is-${feedback.type}`" aria-hidden="true" />
        <span class="hero-toast__text">{{ feedback.text }}</span>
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

    <!-- Bottom HUD Overlay: Left Status + Live Task / Right Floating Dock -->
    <div class="hero-hud">
      <!-- Bottom-Left HUD (Aligned on exact centerline of 46px dock when idle) -->
      <div class="hero-left" :class="{ 'has-task': showTaskStrip && taskProgress }">
        <div
          v-if="
            status?.installed &&
            (status?.version || (hasAvailableUpdate && versionInfo?.remoteVersion))
          "
          class="hero-badges"
        >
          <UiBadge v-if="status?.version" variant="glass" size="md" mono class="hud-version-badge">
            v{{ status.version }}
          </UiBadge>

          <button
            v-if="hasAvailableUpdate && versionInfo?.remoteVersion"
            type="button"
            class="hud-update-trigger"
            :disabled="Boolean(busyAction)"
            @click="startUpdate()"
          >
            <UiBadge variant="warn" size="md" mono>
              新版本 v{{ versionInfo.remoteVersion }}
            </UiBadge>
          </button>
        </div>

        <!-- Inline Matte Elevated Task Progress Panel -->
        <Transition name="fade">
          <UiPanel
            v-if="showTaskStrip && taskProgress"
            variant="elevated"
            padding="sm"
            radius="md"
            class="task-panel"
          >
            <div class="task-panel__top">
              <div class="task-panel__stage">
                <span class="task-panel__label">{{ stageLabel(taskProgress.stage) }}</span>
                <span
                  v-if="taskProgress.currentFile"
                  class="task-panel__file mono"
                >
                  · {{ taskProgress.currentFile }}
                </span>
              </div>

              <div class="task-panel__right">
                <span v-if="progressMetaText" class="task-panel__meta mono">
                  {{ progressMetaText }}
                </span>
                <UiButton
                  v-if="isTaskRunning"
                  variant="danger"
                  size="sm"
                  @click="onCancelTask"
                >
                  取消
                </UiButton>
                <UiButton
                  v-else
                  variant="ghost"
                  size="sm"
                  icon-only
                  aria-label="关闭进度条"
                  @click="dismissTaskStrip"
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
              :value="progressPercent"
              :indeterminate="isProgressIndeterminate"
              :optical="!taskProgress.error"
              :tone="taskProgress.error ? 'danger' : 'accent'"
              size="sm"
            />

            <div v-if="taskProgress.error" class="task-panel__error">
              <span class="task-panel__error-text selectable">{{ taskProgress.error }}</span>
              <UiButton variant="subtle" size="sm" @click="onOpenOfficialLauncher">
                打开官方启动器
              </UiButton>
            </div>
          </UiPanel>
        </Transition>
      </div>

      <!-- Bottom-Right Floating Dock (46px Independent Pill Controls) -->
      <div class="hero-dock">
        <UiButton
          v-if="caps.gacha"
          variant="glass"
          size="lg"
          pill
          class="dock-pill-btn"
          @click="emit('open-gacha')"
        >
          <svg
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            stroke-width="1.9"
            stroke-linecap="round"
            stroke-linejoin="round"
            aria-hidden="true"
          >
            <polygon
              points="12 2 15.09 8.26 22 9.27 17 14.14 18.18 21.02 12 17.77 5.82 21.02 7 14.14 2 9.27 8.91 8.26 12 2"
            />
          </svg>
          <span>抽卡记录</span>
        </UiButton>

        <UiButton
          variant="glass"
          size="lg"
          pill
          icon-only
          class="dock-pill-btn dock-icon-btn"
          aria-label="游戏设置"
          @click="emit('open-game-settings')"
        >
          <svg
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            stroke-width="1.85"
            stroke-linecap="round"
            stroke-linejoin="round"
            aria-hidden="true"
          >
            <circle cx="12" cy="12" r="3" />
            <path
              d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1Z"
            />
          </svg>
        </UiButton>

        <UiButton
          v-if="status?.installed && hasAvailableUpdate"
          variant="glass"
          size="lg"
          pill
          class="dock-pill-btn"
          :disabled="Boolean(busyAction)"
          @click="startUpdate()"
        >
          更新游戏
        </UiButton>

        <!-- Seamless Independent Primary Action Pill -->
        <UiButton
          v-if="status?.installed && status?.running"
          variant="glass"
          size="lg"
          pill
          disabled
          class="dock-primary-btn dock-primary-btn--running"
        >
          <span class="dock-live-dot" aria-hidden="true" />
          <span>游戏运行中</span>
        </UiButton>

        <UiButton
          v-else
          variant="accent"
          size="lg"
          pill
          class="dock-primary-btn"
          :loading="busyAction === 'launch' || busyAction === 'detect'"
          :disabled="Boolean(busyAction)"
          @click="onPrimaryAction"
        >
          <svg
            v-if="status?.installed && busyAction !== 'launch'"
            viewBox="0 0 16 16"
            fill="currentColor"
            aria-hidden="true"
          >
            <path
              d="M4.2 2.8a.9.9 0 0 1 1.35-.78l7.6 4.7a.9.9 0 0 1 0 1.56l-7.6 4.7A.9.9 0 0 1 4.2 12.2V2.8Z"
            />
          </svg>
          <svg
            v-else-if="!status?.installed && busyAction !== 'detect'"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            stroke-width="2.1"
            stroke-linecap="round"
            stroke-linejoin="round"
            aria-hidden="true"
          >
            <circle cx="11" cy="11" r="7" />
            <line x1="21" y1="21" x2="16.65" y2="16.65" />
          </svg>
          <span>{{ primaryActionLabel }}</span>
        </UiButton>
      </div>
    </div>
  </section>
</template>

<style scoped>
.hero-stage {
  position: relative;
  width: 100%;
  height: 100%;
  overflow: hidden;
  background: transparent;
}

/* Floating Feedback Toast */
.hero-toast {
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

.hero-toast__dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  flex-shrink: 0;
}

.hero-toast__dot.is-ok {
  background-color: var(--ae-ok);
}

.hero-toast__dot.is-warn {
  background-color: var(--ae-warn);
}

.hero-toast__dot.is-err {
  background-color: var(--ae-danger);
}

.hero-toast__text {
  font-size: var(--ae-text-sm);
  color: var(--ae-text-primary);
  line-height: 1.4;
}

/* ==========================================================================
   Bottom HUD Overlay
   ========================================================================== */
.hero-hud {
  position: absolute;
  left: 28px;
  right: 28px;
  bottom: 26px;
  z-index: 10;
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  gap: 20px;
  pointer-events: none;
}

.hero-left {
  display: flex;
  flex-direction: column;
  justify-content: center;
  gap: 10px;
  min-height: 46px;
  min-width: 0;
  max-width: min(460px, 48vw);
  pointer-events: auto;
}

.hero-left.has-task {
  justify-content: flex-end;
}

.hero-badges {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.hud-version-badge {
  background-color: var(--ae-acrylic);
  backdrop-filter: var(--ae-blur-acrylic);
  -webkit-backdrop-filter: var(--ae-blur-acrylic);
  box-shadow: var(--ae-shadow-sm);
}

.hud-update-trigger {
  appearance: none;
  border: none;
  padding: 0;
  margin: 0;
  background: transparent;
  cursor: pointer;
  display: inline-flex;
  border-radius: var(--ae-r-pill);
  transition: transform var(--ae-dur-fast) var(--ae-ease), opacity var(--ae-dur-fast) var(--ae-ease);
}

.hud-update-trigger:hover:not(:disabled) {
  transform: translateY(-1px);
}

.hud-update-trigger:disabled {
  cursor: not-allowed;
  opacity: 0.5;
}

/* Inline Matte Elevated Task Panel */
.task-panel {
  width: min(440px, 46vw);
  display: flex;
  flex-direction: column;
  gap: 9px;
}

.task-panel__top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  min-width: 0;
}

.task-panel__stage {
  display: flex;
  align-items: baseline;
  gap: 4px;
  min-width: 0;
  font-size: var(--ae-text-sm);
  color: var(--ae-text-primary);
}

.task-panel__label {
  font-weight: 500;
  white-space: nowrap;
  flex-shrink: 0;
}

.task-panel__file {
  color: var(--ae-text-tertiary);
  font-size: var(--ae-text-xs);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.task-panel__right {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
}

.task-panel__meta {
  font-size: var(--ae-text-xs);
  color: var(--ae-text-secondary);
  white-space: nowrap;
}

.task-panel__error {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding-top: 2px;
}

.task-panel__error-text {
  font-size: var(--ae-text-xs);
  color: var(--ae-danger);
  line-height: 1.4;
}

/* Bottom-Right Floating Dock (46px unified height) */
.hero-dock {
  display: flex;
  align-items: center;
  gap: 10px;
  height: 46px;
  flex-shrink: 0;
  pointer-events: auto;
}

.dock-pill-btn {
  height: 46px;
  background-color: var(--ae-acrylic);
  border-color: rgba(255, 255, 255, 0.08);
  box-shadow: var(--ae-shadow-md);
}

.dock-pill-btn:hover:not(:disabled) {
  background-color: var(--ae-acrylic-hover);
  border-color: rgba(255, 255, 255, 0.14);
}

.dock-pill-btn:active:not(:disabled) {
  background-color: var(--ae-acrylic-strong);
}

.hero-dock .dock-pill-btn.dock-icon-btn {
  width: 46px;
  height: 46px;
  min-width: 46px;
  padding: 0;
  flex-shrink: 0;
}

.dock-icon-btn :deep(svg) {
  width: 17px;
  height: 17px;
}

.dock-primary-btn {
  height: 46px;
  width: 156px;
  padding: 0 20px;
  box-shadow: var(--ae-shadow-capsule);
}

.dock-primary-btn--running {
  width: 156px;
  padding: 0 18px;
  background-color: rgba(16, 21, 32, 0.78);
  border-color: rgba(255, 255, 255, 0.10);
  color: var(--ae-text-primary);
  box-shadow: var(--ae-shadow-capsule);
}

.dock-primary-btn--running:disabled {
  color: var(--ae-text-primary);
  cursor: default;
}

.dock-live-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background-color: var(--ae-ok);
  box-shadow: 0 0 8px rgba(70, 184, 129, 0.7);
  flex-shrink: 0;
  animation: ae-pulse-dot 2.2s ease-in-out infinite;
}
</style>
