<script setup lang="ts">
import { onMounted, ref } from 'vue'
import {
  api,
  createDefaultGameConfig,
  type AfterLaunchAction,
  type CloseAction,
  type Config,
  type GameConfig,
  type GameMeta,
  type ThemeMode,
} from '../api'

const props = defineProps<{
  games: GameMeta[]
  config: Config
}>()

const emit = defineEmits<{
  'update-config': [cfg: Config]
}>()

const dataDir = ref('')
const feedback = ref<{ type: 'ok' | 'warn' | 'err'; text: string } | null>(null)
const busy = ref('')

onMounted(async () => {
  try {
    dataDir.value = await api.config.getDataDir()
  } catch (err) {
    feedback.value = { type: 'err', text: err instanceof Error ? err.message : String(err) }
  }
})

function updateConfig(next: Config) {
  emit('update-config', next)
}

function getGameCfg(gameId: string): GameConfig {
  return props.config.games[gameId] ?? createDefaultGameConfig(gameId)
}

function updateGamePath(gameId: string, key: 'gameDir' | 'launcherPath', value: string) {
  updateConfig({
    ...props.config,
    games: {
      ...props.config.games,
      [gameId]: {
        ...getGameCfg(gameId),
        [key]: value,
      },
    },
  })
}

function updateWindowConfig(patch: Partial<Config['window']>) {
  const nextWindow = {
    ...props.config.window,
    ...patch,
  }
  if (nextWindow.afterLaunch === 'quit') {
    nextWindow.reopenAfterGameExit = false
  }
  updateConfig({
    ...props.config,
    window: nextWindow,
  })
}

async function browseGameDir(game: GameMeta) {
  feedback.value = null
  const dir = await api.config.pickDirectory(`选择${game.name}游戏目录`)
  if (dir) {
    updateGamePath(game.id, 'gameDir', dir)
  } else if (api.isPreview) {
    feedback.value = {
      type: 'warn',
      text: '预览模式不支持系统目录选择对话框，请直接输入路径或点“自动检测”。',
    }
  }
}

async function browseLauncherPath(game: GameMeta) {
  feedback.value = null
  const file = await api.config.pickFile(`选择${game.name}官方启动器`, 'exe')
  if (file) {
    updateGamePath(game.id, 'launcherPath', file)
  } else if (api.isPreview) {
    feedback.value = { type: 'warn', text: '预览模式不支持系统文件选择对话框。' }
  }
}

async function autoDetect(game: GameMeta) {
  busy.value = game.id
  feedback.value = null
  try {
    const res = await api.launcher.detectGame(game.id)
    if (!res.found) {
      feedback.value = {
        type: 'warn',
        text: `未自动检测到${game.name}国服官服目录，请手动选择。`,
      }
      return
    }
    const current = getGameCfg(game.id)
    updateConfig({
      ...props.config,
      games: {
        ...props.config.games,
        [game.id]: {
          ...current,
          gameDir: res.gameDir || current.gameDir,
          launcherPath: res.launcherPath || current.launcherPath,
        },
      },
    })
    feedback.value = {
      type: 'ok',
      text: `已检测到${game.name}路径。`,
    }
  } catch (err) {
    feedback.value = { type: 'err', text: err instanceof Error ? err.message : String(err) }
  } finally {
    busy.value = ''
  }
}

async function onOpenDataDir() {
  feedback.value = null
  try {
    await api.config.openDataDir()
    if (api.isPreview) {
      feedback.value = { type: 'warn', text: '预览模式无法打开本地资源管理器。' }
    }
  } catch (err) {
    feedback.value = { type: 'err', text: err instanceof Error ? err.message : String(err) }
  }
}
</script>

<template>
  <div>
    <div class="page-header">
      <h1 class="page-title">设置</h1>
    </div>

    <div v-if="feedback" class="notice" :class="feedback.type" style="margin-bottom: 12px">
      {{ feedback.text }}
    </div>

    <!-- Dynamic game paths -->
    <section v-for="game in games" :key="game.id" class="card">
      <div class="row between" style="margin-bottom: 8px">
        <h3 style="margin: 0">{{ game.name }}（国服官服）</h3>
        <button :disabled="busy === game.id" @click="autoDetect(game)">自动检测</button>
      </div>
      <div class="field">
        <span class="label">游戏目录（包含 {{ game.exeName }}）</span>
        <div class="row">
          <input
            type="text"
            style="flex: 1"
            :value="getGameCfg(game.id).gameDir"
            :placeholder="`请选择包含 ${game.exeName} 的目录`"
            @input="updateGamePath(game.id, 'gameDir', ($event.target as HTMLInputElement).value)"
          />
          <button @click="browseGameDir(game)">浏览</button>
        </div>
      </div>
      <div class="field" style="margin-top: 8px">
        <span class="label">官方启动器路径（兜底用，可选）</span>
        <div class="row">
          <input
            type="text"
            style="flex: 1"
            :value="getGameCfg(game.id).launcherPath"
            placeholder="launcher.exe"
            @input="
              updateGamePath(game.id, 'launcherPath', ($event.target as HTMLInputElement).value)
            "
          />
          <button @click="browseLauncherPath(game)">浏览</button>
        </div>
      </div>
    </section>

    <!-- Window lifecycle & general -->
    <section class="card">
      <h3>窗口行为与常规</h3>
      <div class="grid-2">
        <div class="field">
          <span class="label">关闭窗口</span>
          <select
            :value="config.window.closeAction"
            @change="
              updateWindowConfig({
                closeAction: ($event.target as HTMLSelectElement).value as CloseAction,
              })
            "
          >
            <option value="quit">完全退出</option>
            <option value="tray">最小化到托盘</option>
          </select>
        </div>

        <div class="field">
          <span class="label">启动游戏后</span>
          <select
            :value="config.window.afterLaunch"
            @change="
              updateWindowConfig({
                afterLaunch: ($event.target as HTMLSelectElement).value as AfterLaunchAction,
              })
            "
          >
            <option value="tray">最小化到托盘</option>
            <option value="quit">完全退出</option>
            <option value="none">无操作</option>
          </select>
        </div>

        <label class="field-inline">
          <input
            type="checkbox"
            :disabled="config.window.afterLaunch === 'quit'"
            :checked="config.window.afterLaunch !== 'quit' && config.window.reopenAfterGameExit"
            @change="
              updateWindowConfig({
                reopenAfterGameExit: ($event.target as HTMLInputElement).checked,
              })
            "
          />
          游戏退出后重新显示启动器
        </label>

        <div class="field-inline">
          <span class="label">主题</span>
          <select
            :value="config.theme"
            @change="
              updateConfig({
                ...config,
                theme: ($event.target as HTMLSelectElement).value as ThemeMode,
              })
            "
          >
            <option value="system">跟随系统</option>
            <option value="light">浅色</option>
            <option value="dark">深色</option>
          </select>
        </div>
      </div>

      <div v-if="config.window.afterLaunch === 'quit'" class="notice warn">
        “启动游戏后”已设为完全退出，启动器进程将结束，因此无法在游戏退出后自动重新显示。
      </div>
    </section>

    <!-- Download -->
    <section class="card">
      <h3>下载设置</h3>
      <div class="grid-2">
        <div class="field">
          <span class="label">并发数</span>
          <input
            type="number"
            min="1"
            max="16"
            :value="config.download.maxConcurrency"
            @change="
              updateConfig({
                ...config,
                download: {
                  ...config.download,
                  maxConcurrency: Math.max(
                    1,
                    Math.min(16, Number(($event.target as HTMLInputElement).value) || 4),
                  ),
                },
              })
            "
          />
        </div>
        <div class="field">
          <span class="label">限速（KB/s，0 为不限速）</span>
          <input
            type="number"
            min="0"
            :value="config.download.speedLimitKBps"
            @change="
              updateConfig({
                ...config,
                download: {
                  ...config.download,
                  speedLimitKBps: Math.max(
                    0,
                    Number(($event.target as HTMLInputElement).value) || 0,
                  ),
                },
              })
            "
          />
        </div>
      </div>
    </section>

    <!-- Data dir -->
    <section class="card">
      <div class="row between">
        <div>
          <h3 style="margin: 0">数据目录</h3>
          <div class="mono muted" style="margin-top: 4px">{{ dataDir || './data' }}</div>
        </div>
        <button @click="onOpenDataDir">打开 data 目录</button>
      </div>
    </section>
  </div>
</template>
