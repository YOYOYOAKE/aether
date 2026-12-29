<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  api,
  createDefaultConfig,
  DEFAULT_GAME_METAS,
  type BackgroundInfo,
  type Config,
  type GameMeta,
  type WindowMaterial,
} from './api'
import GachaView from './components/GachaView.vue'
import GameView from './components/GameView.vue'
import SettingsView from './components/SettingsView.vue'
import {
  UiBadge,
  UiButton,
  UiDialog,
  UiPanel,
  UiSegmented,
  type UiSegmentedItem,
} from './components/ui'
import { useGameTasks } from './composables/useGameTasks'
import {
  applyAccentPalette,
  createFallbackPalette,
  extractAccentFromImage,
} from './utils/extractAccent'

type ActiveView = 'home' | 'gacha' | 'settings'

const config = ref<Config>(createDefaultConfig())
const games = ref<GameMeta[]>(DEFAULT_GAME_METAS)
const activeGameId = ref<string>('genshin')
const activeView = ref<ActiveView>('home')
const settingsScope = ref<'launcher' | string>('launcher')
const loading = ref(true)
const errorMsg = ref('')
const showCloseConfirm = ref(false)
const closingBusy = ref(false)

const { hasActiveTask, cancelAllTasks } = useGameTasks()

// Shared in-memory background cache for instant game switching and cross-view sync
const backgrounds = ref<Record<string, BackgroundInfo>>({})
const inflightBackgrounds = new Set<string>()
let accentExtractSeq = 0

const activeGameMeta = computed<GameMeta | null>(
  () => games.value.find((g) => g.id === activeGameId.value) ?? games.value[0] ?? null,
)

const activeMaterial = computed<WindowMaterial>(() => config.value.window?.material ?? 'mica')

const activeBackground = computed<BackgroundInfo | undefined>(
  () => backgrounds.value[activeGameId.value],
)

const isAtmosphericView = computed(() => activeView.value !== 'home')

const isMicaTranslucentSettings = computed(
  () =>
    activeView.value === 'settings' &&
    (activeMaterial.value === 'mica' || activeMaterial.value === 'acrylic') &&
    !api.isPreview,
)

const bgTransitionKey = computed(() => {
  const url = activeBackground.value?.dataUrl || ''
  return `${activeGameId.value}-${url.length}-${url.slice(0, 40)}`
})

function gameFallbackAccent(gameId: string): string {
  if (gameId === 'endfield') return '#e0be68'
  return '#9bb7e8'
}

const topbarSegmentedItems = computed<UiSegmentedItem[]>(() => {
  const gameItems: UiSegmentedItem[] = games.value.map((g) => ({
    id: g.id,
    label: g.name,
    dotColor: gameFallbackAccent(g.id),
    hidden: false,
  }))
  return [
    {
      id: 'launcher',
      label: '启动器',
      dotColor: '#f1f5f9',
      hidden: activeView.value !== 'settings',
    },
    ...gameItems,
  ]
})

const topbarSegmentedValue = computed<string>(() =>
  activeView.value === 'settings' ? settingsScope.value : activeGameId.value,
)

// Always enforce unified Dark Optical Fluent theme & sync window material
watch(
  [activeMaterial, activeGameId],
  ([material, gameId]) => {
    const root = document.documentElement
    root.setAttribute('data-theme', 'dark')
    root.setAttribute('data-material', material)
    root.setAttribute('data-game', gameId || 'genshin')
    if (api.isPreview) {
      root.setAttribute('data-preview', 'true')
    } else {
      root.removeAttribute('data-preview')
    }
  },
  { immediate: true },
)

// Dynamic adaptive cover accent extraction -> :root CSS variables
watch(
  [activeGameId, () => activeBackground.value?.dataUrl ?? ''],
  async ([gameId, dataUrl]) => {
    const seq = ++accentExtractSeq
    const fallbackHex = gameFallbackAccent(gameId)
    if (!dataUrl) {
      applyAccentPalette(createFallbackPalette(fallbackHex))
      return
    }
    const palette = await extractAccentFromImage(dataUrl, fallbackHex)
    if (seq !== accentExtractSeq) return
    applyAccentPalette(palette)
  },
  { immediate: true },
)

async function ensureBackground(gameId: string, force = false): Promise<void> {
  if (!gameId) return
  if (!force && (backgrounds.value[gameId] || inflightBackgrounds.has(gameId))) return
  inflightBackgrounds.add(gameId)
  try {
    const info = await api.background.getBackground(gameId)
    backgrounds.value = {
      ...backgrounds.value,
      [gameId]: info,
    }
  } catch {
    if (!backgrounds.value[gameId]) {
      backgrounds.value = {
        ...backgrounds.value,
        [gameId]: { gameId, dataUrl: '', isCustom: false, source: '' },
      }
    }
  } finally {
    inflightBackgrounds.delete(gameId)
  }
}

async function handleBackgroundUpdated(info: BackgroundInfo) {
  backgrounds.value = {
    ...backgrounds.value,
    [info.gameId]: info,
  }
  // Keep in-memory config synced with extra.customBackground persisted by Go BackgroundService
  try {
    config.value = await api.config.getConfig()
  } catch {
    // Non-fatal
  }
}

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms))
}

async function loadInitialState() {
  loading.value = true
  errorMsg.value = ''
  try {
    const [loadedConfig, loadedGames] = await Promise.all([
      api.config.getConfig(),
      api.config.listGames(),
    ])
    config.value = loadedConfig
    games.value = [...loadedGames].sort((a, b) => a.order - b.order || a.id.localeCompare(b.id))
    const hasLast = games.value.some((g) => g.id === loadedConfig.lastGame)
    const initialGame = hasLast ? loadedConfig.lastGame : (games.value[0]?.id ?? 'genshin')
    activeGameId.value = initialGame

    // Preload active game's local cached cover (bounded so reveal is never blocked)
    await Promise.race([ensureBackground(initialGame), sleep(160)])

    // Warm remaining games quietly in background for instant switching & Settings preview
    for (const g of games.value) {
      if (g.id !== initialGame) {
        void ensureBackground(g.id)
      }
    }
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : String(err)
  } finally {
    loading.value = false
  }
}

async function saveConfig(next: Config) {
  errorMsg.value = ''
  try {
    config.value = await api.config.saveConfig(next)
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : String(err)
  }
}

async function selectGame(gameId: string) {
  const meta = games.value.find((g) => g.id === gameId)
  if (!meta) return
  activeGameId.value = gameId
  void ensureBackground(gameId)

  if (activeView.value === 'settings') {
    activeView.value = 'home'
  } else if (activeView.value === 'gacha' && !meta.capabilities.gacha) {
    activeView.value = 'home'
  }

  if (config.value.lastGame !== gameId) {
    await saveConfig({ ...config.value, lastGame: gameId })
  }
}

function openSettings(scope: 'launcher' | string) {
  settingsScope.value = scope
  activeView.value = 'settings'
  for (const g of games.value) {
    void ensureBackground(g.id)
  }
}

async function onTopbarSelect(id: string) {
  if (activeView.value === 'settings') {
    if (id === 'launcher') {
      settingsScope.value = 'launcher'
      return
    }
    settingsScope.value = id
    activeGameId.value = id
    void ensureBackground(id)
    if (config.value.lastGame !== id) {
      await saveConfig({ ...config.value, lastGame: id })
    }
    return
  }
  await selectGame(id)
}

function goHome() {
  activeView.value = 'home'
}

function toggleSettingsView() {
  if (activeView.value === 'settings') {
    goHome()
    return
  }
  openSettings('launcher')
}

function minimizeWindow() {
  void window.mygo?.window.minimize()
}

function closeWindow() {
  if (hasActiveTask.value && config.value.window.closeAction !== 'tray') {
    showCloseConfirm.value = true
    return
  }
  void window.mygo?.window.close()
}

async function confirmForceClose() {
  closingBusy.value = true
  try {
    await cancelAllTasks()
  } catch {
    // Proceed with closing even if cancellation reports already-stopped
  } finally {
    closingBusy.value = false
    showCloseConfirm.value = false
  }
  void window.mygo?.window.close()
}

function onWindowKeydown(event: KeyboardEvent) {
  if (event.key !== 'Escape' || event.defaultPrevented) return
  if (activeView.value === 'home' || showCloseConfirm.value) return
  if (document.querySelector('[role="dialog"], [role="listbox"]')) return

  const target = event.target as HTMLElement | null
  if (target) {
    const tag = target.tagName
    if (
      tag === 'INPUT' ||
      tag === 'TEXTAREA' ||
      tag === 'SELECT' ||
      target.isContentEditable ||
      (target.getAttribute('role') === 'combobox' && target.getAttribute('aria-expanded') === 'true')
    ) {
      return
    }
  }

  event.preventDefault()
  goHome()
}

onMounted(async () => {
  window.addEventListener('keydown', onWindowKeydown)
  await loadInitialState()
  await nextTick()
  // Plan A anti-white-flash handshake
  requestAnimationFrame(() => {
    requestAnimationFrame(() => {
      void api.window.reveal()
    })
  })
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onWindowKeydown)
})
</script>

<template>
  <div class="app-shell">
    <!-- Persistent Continuous Background Space Across ALL Views -->
    <div
      class="shared-backdrop"
      :class="{
        'is-atmospheric': isAtmosphericView,
        'is-mica-settings': isMicaTranslucentSettings,
      }"
      aria-hidden="true"
    >
      <!-- Rich Dark Ambient Fallback -->
      <div class="shared-ambient" :class="`ambient-${activeGameId}`" />

      <!-- Full-Bleed Cover with Smooth Cross-Fade & Atmospheric Blur Transition -->
      <div class="shared-cover-layer">
        <Transition name="bg-fade">
          <img
            v-if="activeBackground?.dataUrl"
            :key="bgTransitionKey"
            :src="activeBackground.dataUrl"
            class="shared-cover-img"
            alt=""
            draggable="false"
          />
        </Transition>
      </div>

      <!-- Home View Feather-Soft Top & Bottom Vignettes so floating controls & logos stay legible -->
      <div class="shared-home-vignette" :class="{ 'is-visible': activeView === 'home' }" />
    </div>

    <!-- Global Floating Frameless Topbar -->
    <header class="topbar app-drag">
      <div class="topbar-left">
        <div class="brand-mark" aria-label="Aether">
          <!-- Custom Newton's Rings Optical Lens SVG Mark (Always Rock-Steady Across All Views) -->
          <svg
            class="brand-logo"
            viewBox="0 0 32 32"
            fill="none"
            xmlns="http://www.w3.org/2000/svg"
            aria-hidden="true"
          >
            <defs>
              <radialGradient id="aether-lens-bg" cx="50%" cy="46%" r="54%">
                <stop offset="0%" stop-color="#141C2E" />
                <stop offset="100%" stop-color="#090C12" />
              </radialGradient>
              <linearGradient
                id="aether-ring-1"
                x1="4"
                y1="6"
                x2="28"
                y2="26"
                gradientUnits="userSpaceOnUse"
              >
                <stop offset="0%" stop-color="#7DD3FC" />
                <stop offset="48%" stop-color="#C4B5FD" />
                <stop offset="100%" stop-color="#FCD34D" />
              </linearGradient>
              <linearGradient
                id="aether-ring-2"
                x1="27"
                y1="7"
                x2="6"
                y2="26"
                gradientUnits="userSpaceOnUse"
              >
                <stop offset="0%" stop-color="#67E8F9" stop-opacity="0.92" />
                <stop offset="52%" stop-color="#F0ABFC" stop-opacity="0.78" />
                <stop offset="100%" stop-color="#93C5FD" stop-opacity="0.88" />
              </linearGradient>
            </defs>
            <circle
              cx="16"
              cy="16"
              r="14.5"
              fill="url(#aether-lens-bg)"
              stroke="rgba(255,255,255,0.22)"
              stroke-width="1"
            />
            <!-- Narrowing concentric interference rings (sqrt progression) -->
            <circle cx="16" cy="16" r="12.1" stroke="rgba(226,232,240,0.28)" stroke-width="0.65" />
            <circle
              cx="16"
              cy="16"
              r="10.1"
              stroke="url(#aether-ring-2)"
              stroke-width="0.95"
              stroke-opacity="0.72"
            />
            <circle
              cx="16"
              cy="16"
              r="7.5"
              stroke="url(#aether-ring-1)"
              stroke-width="1.25"
              stroke-opacity="0.92"
            />
            <circle cx="16" cy="16" r="4.1" stroke="#E0F2FE" stroke-width="1.35" stroke-opacity="0.95" />
            <circle cx="16" cy="16" r="1.45" fill="#07090F" />
          </svg>
        </div>

        <UiBadge v-if="api.isPreview" variant="glass" size="sm" mono>PREVIEW</UiBadge>
      </div>

      <!-- True Geometric Center View & Game Switcher (Always Visible) -->
      <nav class="topbar-center app-no-drag" aria-label="视图与游戏切换">
        <UiSegmented
          :items="topbarSegmentedItems"
          :model-value="topbarSegmentedValue"
          variant="pill"
          size="sm"
          floating
          aria-label="视图与游戏切换"
          @update:model-value="onTopbarSelect"
        />
      </nav>

      <!-- Right Tools & Classic Flat Full-Height Win11 Window Controls -->
      <div class="topbar-right app-no-drag">
        <div
          class="topbar-settings-slot"
          :class="{ 'is-hidden': activeView === 'gacha' }"
          :inert="activeView === 'gacha'"
          :aria-hidden="activeView === 'gacha'"
        >
          <UiButton
            variant="ghost"
            size="sm"
            icon-only
            class="topbar-settings-btn"
            :class="{ 'is-active': activeView === 'settings' }"
            :aria-label="activeView === 'settings' ? '返回游戏主页' : '应用设置'"
            :aria-pressed="activeView === 'settings'"
            @click="toggleSettingsView"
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
              <circle cx="12" cy="12" r="3" />
              <path
                d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1Z"
              />
            </svg>
          </UiButton>

          <span class="topbar-divider" aria-hidden="true" />
        </div>

        <div class="win-controls">
          <button type="button" class="win-btn" aria-label="最小化" @click="minimizeWindow">
            <svg width="10" height="10" viewBox="0 0 10 10" aria-hidden="true">
              <path d="M1 5.5h8" stroke="currentColor" stroke-width="1.15" />
            </svg>
          </button>
          <button type="button" class="win-btn win-btn--close" aria-label="关闭" @click="closeWindow">
            <svg width="10" height="10" viewBox="0 0 10 10" aria-hidden="true">
              <path
                d="M1.5 1.5l7 7m0-7l-7 7"
                stroke="currentColor"
                stroke-width="1.2"
                stroke-linecap="round"
              />
            </svg>
          </button>
        </div>
      </div>
    </header>

    <!-- Non-layout-shifting Global Error Toast -->
    <Transition name="fade">
      <UiPanel
        v-if="errorMsg"
        variant="elevated"
        padding="sm"
        radius="md"
        class="global-toast"
        role="alert"
      >
        <span class="global-toast__dot" aria-hidden="true" />
        <span class="global-toast__text selectable">{{ errorMsg }}</span>
        <UiButton variant="ghost" size="sm" icon-only aria-label="关闭提示" @click="errorMsg = ''">
          <svg viewBox="0 0 16 16" fill="none" aria-hidden="true">
            <path d="M4 4l8 8M12 4l-8 8" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
          </svg>
        </UiButton>
      </UiPanel>
    </Transition>

    <!-- Main View Stage -->
    <main v-if="!loading" class="app-stage">
      <!-- Keep GameView mounted via v-show so active download/verify tasks persist across view switches -->
      <GameView
        v-if="activeGameMeta"
        v-show="activeView === 'home'"
        :game-meta="activeGameMeta"
        :config="config"
        :background="activeBackground"
        @update-config="saveConfig"
        @open-gacha="activeView = 'gacha'"
        @open-game-settings="openSettings(activeGameId)"
        @background-updated="handleBackgroundUpdated"
      />

      <GachaView
        v-if="activeView === 'gacha' && activeGameMeta?.capabilities.gacha"
        :game-meta="activeGameMeta"
        :background="activeBackground"
        @back="goHome"
      />

      <SettingsView
        v-if="activeView === 'settings'"
        :scope="settingsScope"
        :config="config"
        :games="games"
        :backgrounds="backgrounds"
        @update-config="saveConfig"
        @background-updated="handleBackgroundUpdated"
        @back="goHome"
      />
    </main>

    <!-- Active-Update Close Confirmation Dialog -->
    <UiDialog
      v-model:open="showCloseConfirm"
      width="440px"
      title="当前仍有未完成的任务"
      subtitle="关闭应用将中止正在进行的更新或校验任务"
    >
      <p class="close-confirm-body">
        检测到游戏文件更新或校验修复仍在运行。直接退出将中止当前任务并保留已下载的缓存片段，确认要现在退出 Aether 吗？
      </p>
      <template #footer>
        <UiButton variant="subtle" :disabled="closingBusy" @click="showCloseConfirm = false">
          继续运行
        </UiButton>
        <UiButton variant="danger" :loading="closingBusy" @click="confirmForceClose">
          中止任务并退出
        </UiButton>
      </template>
    </UiDialog>
  </div>
</template>

<style scoped>
.app-shell {
  position: relative;
  width: 100vw;
  height: 100vh;
  overflow: hidden;
  background: transparent;
}

/* ==========================================================================
   Persistent Shared Background Canvas
   ========================================================================== */
.shared-backdrop {
  position: fixed;
  inset: 0;
  z-index: 0;
  overflow: hidden;
  pointer-events: none;
  background-color: var(--ae-bg-base);
  transition: background-color var(--ae-dur-slow) ease;
}

.shared-ambient {
  position: absolute;
  inset: 0;
  background:
    radial-gradient(circle at 22% 24%, rgba(155, 183, 232, 0.20) 0%, transparent 56%),
    radial-gradient(circle at 78% 72%, rgba(118, 162, 224, 0.14) 0%, transparent 60%),
    linear-gradient(155deg, #101726 0%, #0b0f18 58%, #090c14 100%);
  transition: opacity var(--ae-dur-slow) ease;
}

.shared-ambient.ambient-endfield {
  background:
    radial-gradient(circle at 24% 26%, rgba(224, 190, 104, 0.18) 0%, transparent 54%),
    radial-gradient(circle at 76% 74%, rgba(232, 123, 69, 0.12) 0%, transparent 58%),
    linear-gradient(155deg, #16151c 0%, #0d1017 58%, #090c13 100%);
}

.shared-cover-layer {
  position: absolute;
  inset: 0;
  transform: scale(1);
  filter: none;
  opacity: 1;
  will-change: transform, filter, opacity;
  transition:
    filter 320ms ease,
    transform 320ms ease,
    opacity 320ms ease;
}

.shared-backdrop.is-atmospheric .shared-cover-layer {
  filter: blur(44px) brightness(0.46) saturate(1.15);
  transform: scale(1.06);
}

.shared-cover-img {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  object-fit: cover;
  object-position: center;
  user-select: none;
}

/* Home feather-soft top & bottom vignettes (zero hard bar line) */
.shared-home-vignette {
  position: absolute;
  inset: 0;
  opacity: 0;
  background:
    linear-gradient(
      to bottom,
      rgba(8, 11, 18, 0.42) 0%,
      rgba(8, 11, 18, 0.14) 46px,
      transparent 92px
    ),
    linear-gradient(
      to top,
      rgba(8, 11, 18, 0.78) 0%,
      rgba(8, 11, 18, 0.32) 14%,
      transparent 28%
    );
  transition: opacity 320ms ease;
}

.shared-home-vignette.is-visible {
  opacity: 1;
}

/* ==========================================================================
   Global Floating Frameless Topbar
   ========================================================================== */
.topbar {
  position: fixed;
  top: 0;
  left: 0;
  right: 0;
  height: var(--ae-topbar-height);
  z-index: 40;
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0 0 0 10px;
  user-select: none;
  background: transparent;
  border: none;
  box-shadow: none;
}

.topbar-left {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.brand-mark {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 24px;
  height: 24px;
  padding: 0;
  margin: 0;
  pointer-events: none;
}

.brand-logo {
  width: 24px;
  height: 24px;
  flex-shrink: 0;
  filter: drop-shadow(0 2px 6px rgba(0, 0, 0, 0.42));
}

.topbar-center {
  position: absolute;
  left: 50%;
  transform: translateX(-50%);
  display: flex;
  align-items: center;
  max-width: min(620px, 58vw);
  transition:
    opacity 220ms var(--ae-ease),
    transform 220ms var(--ae-ease);
}

.topbar-right {
  display: flex;
  align-items: center;
  height: 100%;
  gap: 6px;
}

.topbar-settings-slot {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  transition:
    opacity 180ms var(--ae-ease),
    transform 180ms var(--ae-ease);
}

.topbar-settings-slot.is-hidden {
  opacity: 0;
  transform: scale(0.92);
  pointer-events: none;
}

.topbar-settings-btn {
  color: rgba(241, 245, 249, 0.84);
}

.topbar-settings-btn :deep(svg) {
  filter: drop-shadow(0 1px 3px rgba(0, 0, 0, 0.45));
}

.topbar-settings-btn:hover {
  background-color: rgba(255, 255, 255, 0.12);
  color: var(--ae-text-primary);
}

.topbar-settings-btn.is-active {
  background-color: rgba(255, 255, 255, 0.14);
  color: var(--ae-text-primary);
}

.topbar-divider {
  width: 1px;
  height: 14px;
  background-color: rgba(255, 255, 255, 0.16);
  margin: 0 2px;
  flex-shrink: 0;
}

/* Classic Flat Full-Height Win11 Window Controls (Minimize + Close ONLY) */
.win-controls {
  display: flex;
  align-items: stretch;
  height: 100%;
}

.win-btn {
  appearance: none;
  border: none;
  border-radius: 0;
  margin: 0;
  padding: 0;
  width: 46px;
  height: 100%;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  background: transparent;
  color: rgba(241, 245, 249, 0.84);
  cursor: pointer;
  transition:
    background-color var(--ae-dur-fast) var(--ae-ease),
    color var(--ae-dur-fast) var(--ae-ease);
}

.win-btn svg {
  filter: drop-shadow(0 1px 3px rgba(0, 0, 0, 0.45));
}

.win-btn:hover {
  background-color: rgba(255, 255, 255, 0.12);
  color: var(--ae-text-primary);
}

.win-btn:active {
  background-color: rgba(255, 255, 255, 0.04);
}

.win-btn--close:hover {
  background-color: #c42b1c;
  color: #ffffff;
}

.win-btn--close:active {
  background-color: #a62417;
  color: #ffffff;
}

/* ==========================================================================
   Main View Stage & Global Toast
   ========================================================================== */
.app-stage {
  position: relative;
  z-index: 1;
  width: 100%;
  height: 100%;
}

.global-toast {
  position: fixed;
  top: 56px;
  left: 50%;
  transform: translateX(-50%);
  z-index: 90;
  display: flex;
  align-items: center;
  gap: 10px;
  max-width: min(560px, calc(100vw - 48px));
  padding: 8px 8px 8px 14px;
}

.global-toast__dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background-color: var(--ae-danger);
  flex-shrink: 0;
}

.global-toast__text {
  font-size: var(--ae-text-sm);
  color: var(--ae-text-primary);
  line-height: 1.4;
}

.close-confirm-body {
  margin: 0;
  font-size: var(--ae-text-base);
  line-height: 1.6;
  color: var(--ae-text-secondary);
}
</style>
