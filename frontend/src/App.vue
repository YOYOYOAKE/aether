<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import {
  api,
  createDefaultConfig,
  DEFAULT_GAME_METAS,
  type Config,
  type GameMeta,
  type ThemeMode,
} from './api'
import GameView from './components/GameView.vue'
import SettingsView from './components/SettingsView.vue'

const SETTINGS_PAGE = 'settings'

const config = ref<Config>(createDefaultConfig())
const games = ref<GameMeta[]>(DEFAULT_GAME_METAS)
const activePage = ref<string>('genshin')
const loading = ref(true)
const errorMsg = ref('')

const activeGameMeta = computed<GameMeta | null>(
  () => games.value.find((g) => g.id === activePage.value) ?? null,
)

function applyTheme(theme: ThemeMode) {
  document.documentElement.setAttribute('data-theme', theme)
}

watch(
  () => config.value.theme,
  (theme) => applyTheme(theme),
  { immediate: true },
)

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
    activePage.value = hasLast ? loadedConfig.lastGame : (games.value[0]?.id ?? SETTINGS_PAGE)
    applyTheme(loadedConfig.theme)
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

async function selectPage(page: string) {
  activePage.value = page
  const isGame = games.value.some((g) => g.id === page)
  if (isGame && config.value.lastGame !== page) {
    await saveConfig({ ...config.value, lastGame: page })
  }
}

function minimizeWindow() {
  void window.mygo?.window.minimize()
}

function toggleMaximizeWindow() {
  void window.mygo?.window.toggleMaximize()
}

function closeWindow() {
  void window.mygo?.window.close()
}

onMounted(async () => {
  await loadInitialState()
  await nextTick()
  requestAnimationFrame(() => {
    requestAnimationFrame(() => {
      void api.window.reveal()
    })
  })
})
</script>

<template>
  <div class="app-shell">
    <header class="titlebar">
      <div class="titlebar-title">
        <span>Aether</span>
        <small>国服官服轻量启动器</small>
      </div>
      <div class="titlebar-controls">
        <button class="win-btn" title="最小化" aria-label="最小化" @click="minimizeWindow">
          &#x2212;
        </button>
        <button
          class="win-btn"
          title="最大化 / 还原"
          aria-label="最大化或还原"
          @click="toggleMaximizeWindow"
        >
          &#x25A1;
        </button>
        <button class="win-btn close" title="关闭" aria-label="关闭" @click="closeWindow">
          &#x2715;
        </button>
      </div>
    </header>

    <div class="layout">
      <aside class="sidebar">
        <button
          v-for="g in games"
          :key="g.id"
          class="nav-btn"
          :class="{ active: activePage === g.id }"
          @click="selectPage(g.id)"
        >
          {{ g.name }}
        </button>

        <button
          class="nav-btn"
          :class="{ active: activePage === SETTINGS_PAGE }"
          @click="selectPage(SETTINGS_PAGE)"
        >
          设置
        </button>

        <div class="sidebar-footer">
          <div v-if="api.isPreview">预览模式（Mock）</div>
          <div v-else>本地便携模式</div>
        </div>
      </aside>

      <main class="main">
        <div v-if="errorMsg" class="notice err" style="margin-bottom: 12px">
          {{ errorMsg }}
        </div>
        <div v-if="loading" class="muted">正在加载配置…</div>
        <template v-else>
          <GameView
            v-if="activeGameMeta"
            :game-meta="activeGameMeta"
            :config="config"
            @update-config="saveConfig"
            @open-settings="selectPage(SETTINGS_PAGE)"
          />
          <SettingsView
            v-else
            :games="games"
            :config="config"
            @update-config="saveConfig"
          />
        </template>
      </main>
    </div>
  </div>
</template>
