import { computed, ref } from 'vue'
import {
  api,
  formatBytes,
  type GameStatus,
  type TaskProgress,
  type VersionInfo,
} from '../api'

export interface TaskActionResult {
  ok: boolean
  error?: string
}

// Module-level shared reactive state so GameView, SettingsView, and App stay in sync
export const statusByGame = ref<Record<string, GameStatus | null>>({})
export const versionByGame = ref<Record<string, VersionInfo | null>>({})
export const taskByGame = ref<Record<string, TaskProgress | null>>({})
export const busyByGame = ref<Record<string, string>>({})
export const dirSizeByGame = ref<Record<string, number | null>>({})
export const dirSizeLoadingByGame = ref<Record<string, boolean>>({})

export const hasActiveTask = computed(() =>
  Object.values(busyByGame.value).some(
    (a) => a === 'update' || a === 'verify' || a === 'integrity',
  ),
)

export const STAGE_LABELS: Record<string, string> = {
  fetching_manifest: '获取更新清单',
  verifying: '校验文件',
  downloading: '下载中',
  extracting: '解压中',
  staging: '准备更新文件',
  patching: '应用差分补丁',
  replacing: '写入游戏文件',
  completed: '已完成',
  done: '已完成',
  cancelled: '已取消',
  failed: '失败',
}

export function stageLabel(stage: string): string {
  return STAGE_LABELS[stage] ?? (stage || '处理中')
}

export function isTaskRunningFor(gameId: string): boolean {
  const action = busyByGame.value[gameId]
  return action === 'update' || action === 'verify' || action === 'integrity'
}

export function taskProgressPercent(p: TaskProgress | null): number {
  if (!p) return 0
  if (p.totalBytes > 0) return Math.min(100, Math.round((p.downloadedBytes / p.totalBytes) * 100))
  if (p.totalFiles > 0) return Math.min(100, Math.round((p.completedFiles / p.totalFiles) * 100))
  return p.done && !p.error ? 100 : 0
}

export function taskIsIndeterminate(p: TaskProgress | null): boolean {
  return Boolean(p && p.totalFiles === 0 && p.totalBytes === 0 && !p.done)
}

export function taskProgressMeta(p: TaskProgress | null): string {
  if (!p) return ''
  if (p.totalFiles === 0 && p.totalBytes === 0) return p.done ? '' : '处理中…'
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
}

export function setBusy(id: string, action: string): void {
  busyByGame.value = { ...busyByGame.value, [id]: action }
}

export function setTask(id: string, progress: TaskProgress | null): void {
  taskByGame.value = { ...taskByGame.value, [id]: progress }
}

export async function refreshStatus(id: string): Promise<GameStatus | null> {
  const res = await api.launcher.getStatus(id)
  statusByGame.value = { ...statusByGame.value, [id]: res }
  return res
}

export async function refreshDirSize(id: string): Promise<number> {
  dirSizeLoadingByGame.value = { ...dirSizeLoadingByGame.value, [id]: true }
  try {
    const size = await api.launcher.getGameDirSize(id)
    dirSizeByGame.value = { ...dirSizeByGame.value, [id]: size }
    return size
  } catch {
    dirSizeByGame.value = { ...dirSizeByGame.value, [id]: null }
    return 0
  } finally {
    dirSizeLoadingByGame.value = { ...dirSizeLoadingByGame.value, [id]: false }
  }
}

export async function checkUpdate(id: string): Promise<VersionInfo> {
  setBusy(id, 'check')
  try {
    const info = await api.updater.checkUpdate(id)
    versionByGame.value = { ...versionByGame.value, [id]: info }
    return info
  } finally {
    setBusy(id, '')
  }
}

export async function startUpdate(id: string): Promise<TaskActionResult> {
  setBusy(id, 'update')
  setTask(id, {
    game: id,
    stage: 'fetching_manifest',
    currentFile: '',
    completedFiles: 0,
    totalFiles: 0,
    downloadedBytes: 0,
    totalBytes: 0,
    speedBytesPerSec: 0,
    done: false,
  })
  let lastProgress: TaskProgress | null = null
  try {
    await api.updater.updateGame(id, (p) => {
      lastProgress = p
      setTask(id, p)
    })
    const lp = lastProgress as TaskProgress | null
    if (lp?.error) {
      return { ok: false, error: lp.error }
    }
    setTask(id, null)
    await refreshStatus(id).catch(() => null)
    const curVer = versionByGame.value[id]
    if (curVer && curVer.remoteVersion) {
      versionByGame.value = {
        ...versionByGame.value,
        [id]: { ...curVer, localVersion: curVer.remoteVersion, status: 'up_to_date' },
      }
    }
    return { ok: true }
  } catch (err) {
    const msg = err instanceof Error ? err.message : String(err)
    const current = (lastProgress as TaskProgress | null) ?? taskByGame.value[id]
    const errorText = current?.error || msg
    setTask(id, {
      game: id,
      stage: current?.stage === 'cancelled' ? 'cancelled' : 'failed',
      currentFile: current?.currentFile ?? '',
      completedFiles: current?.completedFiles ?? 0,
      totalFiles: current?.totalFiles ?? 0,
      downloadedBytes: current?.downloadedBytes ?? 0,
      totalBytes: current?.totalBytes ?? 0,
      speedBytesPerSec: 0,
      done: true,
      error: errorText,
    })
    return { ok: false, error: errorText }
  } finally {
    setBusy(id, '')
  }
}

export async function startVerify(id: string): Promise<TaskActionResult> {
  setBusy(id, 'verify')
  setTask(id, {
    game: id,
    stage: 'verifying',
    currentFile: '',
    completedFiles: 0,
    totalFiles: 0,
    downloadedBytes: 0,
    totalBytes: 0,
    speedBytesPerSec: 0,
    done: false,
  })
  let lastProgress: TaskProgress | null = null
  try {
    await api.updater.verifyAndRepair(id, (p) => {
      lastProgress = p
      setTask(id, p)
    })
    const lp = lastProgress as TaskProgress | null
    if (lp?.error) {
      return { ok: false, error: lp.error }
    }
    setTask(id, null)
    await refreshStatus(id).catch(() => null)
    return { ok: true }
  } catch (err) {
    const msg = err instanceof Error ? err.message : String(err)
    const current = (lastProgress as TaskProgress | null) ?? taskByGame.value[id]
    const errorText = current?.error || msg
    setTask(id, {
      game: id,
      stage: current?.stage === 'cancelled' ? 'cancelled' : 'failed',
      currentFile: current?.currentFile ?? '',
      completedFiles: current?.completedFiles ?? 0,
      totalFiles: current?.totalFiles ?? 0,
      downloadedBytes: current?.downloadedBytes ?? 0,
      totalBytes: current?.totalBytes ?? 0,
      speedBytesPerSec: 0,
      done: true,
      error: errorText,
    })
    return { ok: false, error: errorText }
  } finally {
    setBusy(id, '')
  }
}

export async function startVerifyIntegrity(id: string): Promise<TaskActionResult> {
  setBusy(id, 'integrity')
  setTask(id, {
    game: id,
    stage: 'verifying',
    currentFile: '',
    completedFiles: 0,
    totalFiles: 0,
    downloadedBytes: 0,
    totalBytes: 0,
    speedBytesPerSec: 0,
    done: false,
  })
  let lastProgress: TaskProgress | null = null
  try {
    await api.updater.verifyIntegrity(id, (p) => {
      lastProgress = p
      setTask(id, p)
    })
    const lp = lastProgress as TaskProgress | null
    if (lp?.error) {
      return { ok: false, error: lp.error }
    }
    setTask(id, null)
    return { ok: true }
  } catch (err) {
    const msg = err instanceof Error ? err.message : String(err)
    const current = (lastProgress as TaskProgress | null) ?? taskByGame.value[id]
    const errorText = current?.error || msg
    setTask(id, {
      game: id,
      stage: current?.stage === 'cancelled' ? 'cancelled' : 'failed',
      currentFile: current?.currentFile ?? '',
      completedFiles: current?.completedFiles ?? 0,
      totalFiles: current?.totalFiles ?? 0,
      downloadedBytes: current?.downloadedBytes ?? 0,
      totalBytes: current?.totalBytes ?? 0,
      speedBytesPerSec: 0,
      done: true,
      error: errorText,
    })
    return { ok: false, error: errorText }
  } finally {
    setBusy(id, '')
  }
}

export async function cancelTask(id: string): Promise<void> {
  await api.updater.cancelTask(id)
}

export async function cancelAllTasks(): Promise<void> {
  const activeIds = Object.entries(busyByGame.value)
    .filter(([, action]) => action === 'update' || action === 'verify' || action === 'integrity')
    .map(([id]) => id)
  await Promise.all(activeIds.map((id) => api.updater.cancelTask(id)))
}

export function dismissTask(id: string): void {
  if (!isTaskRunningFor(id)) {
    setTask(id, null)
  }
}

export function useGameTasks() {
  return {
    statusByGame,
    versionByGame,
    taskByGame,
    busyByGame,
    dirSizeByGame,
    dirSizeLoadingByGame,
    hasActiveTask,
    STAGE_LABELS,
    stageLabel,
    isTaskRunningFor,
    taskProgressPercent,
    taskIsIndeterminate,
    taskProgressMeta,
    setBusy,
    setTask,
    refreshStatus,
    refreshDirSize,
    checkUpdate,
    startUpdate,
    startVerify,
    startVerifyIntegrity,
    cancelTask,
    cancelAllTasks,
    dismissTask,
  }
}
