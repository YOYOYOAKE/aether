/**
 * Thin API adapter wrapping the generated `./mygo` client.
 * Falls back to a safe in-memory mock when opened in a regular browser.
 */

import { Channel, isMyGo } from 'mygo-runtime'
import {
  BackgroundService as GoBackgroundService,
  ConfigService as GoConfigService,
  GachaService as GoGachaService,
  LauncherService as GoLauncherService,
  UpdaterService as GoUpdaterService,
  WindowService as GoWindowService,
  type BackgroundInfo as GoBackgroundInfo,
  type Config as GoConfig,
  type GameConfig as GoGameConfig,
  type GameMeta as GoGameMeta,
  type SyncProgress as GoSyncProgress,
  type TaskProgress as GoTaskProgress,
} from './mygo'

export type GameId = string
export type ThemeMode = 'system' | 'light' | 'dark'
export type WindowMaterial = 'mica' | 'acrylic' | 'solid'
export type CloseAction = 'quit' | 'tray'
export type AfterLaunchAction = 'quit' | 'tray' | 'none'
export type GachaCredentialMode = 'webcache' | 'memory_input'

export interface Capabilities {
  launch: boolean
  gacha: boolean
  gachaCredentialMode?: GachaCredentialMode
  updater: boolean
  fpsUnlock: boolean
  renderModes?: string[]
}

export interface GameMeta {
  id: string
  name: string
  exeName: string
  order: number
  capabilities: Capabilities
}

export interface WindowConfig {
  closeAction: CloseAction
  afterLaunch: AfterLaunchAction
  reopenAfterGameExit: boolean
  material: WindowMaterial
}

export interface DownloadConfig {
  maxConcurrency: number
  speedLimitKBps: number
}

export interface FPSUnlockConfig {
  enabled: boolean
  targetFPS: number
  acknowledgedRisk: boolean
}

export interface GameConfig {
  gameDir: string
  launcherPath: string
  runAsAdmin: boolean
  borderless: boolean
  width: number
  height: number
  extraArgs: string
  extra?: Record<string, any>
}

export interface Config {
  schemaVersion: number
  lastGame: string
  theme: ThemeMode
  window: WindowConfig
  download: DownloadConfig
  games: Record<string, GameConfig>
}

export interface GameStatus {
  game: GameId
  installed: boolean
  running: boolean
  gameDir: string
  exePath: string
  launcherPath: string
  version: string
  error?: string
}

export interface DetectResult {
  game: GameId
  found: boolean
  gameDir: string
  launcherPath: string
  source?: string
}

export interface LaunchOptions {
  game: GameId
  runAsAdmin: boolean
  borderless: boolean
  width: number
  height: number
  renderMode?: string
  extraArgs: string
  fpsUnlockEnabled?: boolean
  targetFPS?: number
  fpsUnlockAcknowledgedRisk?: boolean
}

export interface HighlightItem {
  name: string
  rank: number
  pity: number
  time: string
  pool?: string
  itemType?: string
}

export interface PoolSummary {
  poolKey: string
  poolName: string
  total: number
  currentPity: number
  maxPity: number
  fiveStarCount: number
  avgFiveStar: number
  items: HighlightItem[]
}

export interface GameSummary {
  game: GameId
  uid: string
  uids: string[]
  total: number
  updatedAt: string
  pools: PoolSummary[]
}

export interface SyncProgress {
  game: GameId
  stage: string
  pool: string
  page: number
  fetched: number
  message: string
  done: boolean
  error?: string
}

export type VersionStatus = 'up_to_date' | 'update_available' | 'not_installed' | 'error'

export interface VersionInfo {
  game: GameId
  localVersion: string
  remoteVersion: string
  status: VersionStatus
  fallbackHint?: string
  error?: string
}

export interface TaskProgress {
  game: GameId
  stage: string
  currentFile: string
  completedFiles: number
  totalFiles: number
  downloadedBytes: number
  totalBytes: number
  speedBytesPerSec: number
  done: boolean
  error?: string
}

export interface BackgroundInfo {
  gameId: string
  dataUrl: string
  isCustom: boolean
  source: string
}

export interface UninstallInfo {
  game: string
  gameDir: string
  sizeBytes: number
  running: boolean
  hasOfficialUninstaller: boolean
  uninstallerPath?: string
}

export interface WindowService {
  reveal(): Promise<void>
}

export interface ConfigService {
  getConfig(): Promise<Config>
  saveConfig(cfg: Config): Promise<Config>
  listGames(): Promise<GameMeta[]>
  getDataDir(): Promise<string>
  openDataDir(): Promise<void>
  pickDirectory(title: string): Promise<string>
  pickFile(title: string, filterExt?: string): Promise<string>
}

export interface LauncherService {
  getStatus(game: GameId): Promise<GameStatus>
  detectGame(game: GameId): Promise<DetectResult>
  launchGame(opts: LaunchOptions): Promise<string>
  openOfficialLauncher(game: GameId): Promise<void>
  openGameDir(gameId: string): Promise<void>
  getGameDirSize(gameId: string): Promise<number>
  inspectUninstall(gameId: string): Promise<UninstallInfo>
  uninstallGame(gameId: string, confirmDeleteDir: boolean): Promise<string>
}

export interface GachaService {
  getSummary(game: GameId): Promise<GameSummary>
  getSummaryForUID(game: GameId, uid: string): Promise<GameSummary>
  syncGenshin(onProgress?: (p: SyncProgress) => void): Promise<GameSummary>
  importGenshinUIGF(): Promise<GameSummary>
  exportGenshinUIGF(uid?: string): Promise<string>
  syncEndfieldFromLog(onProgress?: (p: SyncProgress) => void): Promise<GameSummary>
  syncEndfieldWithInput(rawInput: string, onProgress?: (p: SyncProgress) => void): Promise<GameSummary>
  importEndfieldJSON(): Promise<GameSummary>
  exportEndfieldJSON(uid?: string): Promise<string>
}

export interface UpdaterService {
  checkUpdate(game: GameId): Promise<VersionInfo>
  updateGame(game: GameId, onProgress?: (p: TaskProgress) => void): Promise<void>
  verifyAndRepair(game: GameId, onProgress?: (p: TaskProgress) => void): Promise<void>
  verifyIntegrity(gameId: string, onProgress?: (p: TaskProgress) => void): Promise<void>
  cancelTask(game: GameId): Promise<void>
}

export interface BackgroundService {
  getBackground(gameId: GameId): Promise<BackgroundInfo>
  pickCustomBackground(gameId: GameId): Promise<BackgroundInfo>
  resetBackground(gameId: GameId): Promise<BackgroundInfo>
}

export interface AetherAPI {
  isPreview: boolean
  window: WindowService
  config: ConfigService
  launcher: LauncherService
  gacha: GachaService
  updater: UpdaterService
  background: BackgroundService
}

export const DEFAULT_GAME_METAS: GameMeta[] = [
  {
    id: 'genshin',
    name: '原神',
    exeName: 'YuanShen.exe',
    order: 1,
    capabilities: {
      launch: true,
      gacha: true,
      gachaCredentialMode: 'webcache',
      updater: true,
      fpsUnlock: true,
    },
  },
  {
    id: 'endfield',
    name: '明日方舟：终末地',
    exeName: 'Endfield.exe',
    order: 2,
    capabilities: {
      launch: true,
      gacha: true,
      gachaCredentialMode: 'memory_input',
      updater: true,
      fpsUnlock: false,
      renderModes: ['vulkan', 'dx11'],
    },
  },
]

export function createDefaultGameConfig(gameId?: string): GameConfig {
  if (gameId === 'genshin') {
    return {
      gameDir: '',
      launcherPath: '',
      runAsAdmin: false,
      borderless: false,
      width: 0,
      height: 0,
      extraArgs: '',
      extra: {
        fpsUnlock: {
          enabled: false,
          targetFPS: 120,
          acknowledgedRisk: false,
        },
      },
    }
  }
  if (gameId === 'endfield') {
    return {
      gameDir: '',
      launcherPath: '',
      runAsAdmin: false,
      borderless: false,
      width: 0,
      height: 0,
      extraArgs: '',
      extra: {
        renderMode: 'vulkan',
      },
    }
  }
  return {
    gameDir: '',
    launcherPath: '',
    runAsAdmin: false,
    borderless: false,
    width: 0,
    height: 0,
    extraArgs: '',
    extra: {},
  }
}

export function createDefaultConfig(): Config {
  return {
    schemaVersion: 1,
    lastGame: 'genshin',
    theme: 'system',
    window: {
      closeAction: 'quit',
      afterLaunch: 'tray',
      reopenAfterGameExit: true,
      material: 'mica',
    },
    download: {
      maxConcurrency: 4,
      speedLimitKBps: 0,
    },
    games: {
      genshin: createDefaultGameConfig('genshin'),
      endfield: createDefaultGameConfig('endfield'),
    },
  }
}

export function getFPSUnlockConfig(cfg?: GameConfig): FPSUnlockConfig {
  const raw = cfg?.extra?.fpsUnlock
  return {
    enabled: Boolean(raw?.enabled),
    targetFPS: Number(raw?.targetFPS) || 120,
    acknowledgedRisk: Boolean(raw?.acknowledgedRisk),
  }
}

export function getRenderMode(cfg?: GameConfig): string {
  return cfg?.extra?.renderMode === 'dx11' ? 'dx11' : 'vulkan'
}

function normalizeMaterial(raw?: string): WindowMaterial {
  if (raw === 'acrylic' || raw === 'solid') return raw
  return 'mica'
}

function normalizeBackground(raw: GoBackgroundInfo | null | undefined, gameId: string): BackgroundInfo {
  return {
    gameId: raw?.gameId || gameId,
    dataUrl: raw?.dataUrl || '',
    isCustom: Boolean(raw?.isCustom),
    source: raw?.source || 'fallback',
  }
}

function emptySummary(game: GameId): GameSummary {
  return {
    game,
    uid: '',
    uids: [],
    total: 0,
    updatedAt: '',
    pools:
      game === 'genshin'
        ? [
            { poolKey: '301', poolName: '角色活动祈愿', total: 0, currentPity: 0, maxPity: 90, fiveStarCount: 0, avgFiveStar: 0, items: [] },
            { poolKey: '302', poolName: '武器活动祈愿', total: 0, currentPity: 0, maxPity: 80, fiveStarCount: 0, avgFiveStar: 0, items: [] },
            { poolKey: '200', poolName: '常驻祈愿', total: 0, currentPity: 0, maxPity: 90, fiveStarCount: 0, avgFiveStar: 0, items: [] },
            { poolKey: '500', poolName: '集录祈愿', total: 0, currentPity: 0, maxPity: 90, fiveStarCount: 0, avgFiveStar: 0, items: [] },
          ]
        : [
            { poolKey: 'character', poolName: '干员寻访', total: 0, currentPity: 0, maxPity: 80, fiveStarCount: 0, avgFiveStar: 0, items: [] },
            { poolKey: 'weapon', poolName: '武器寻访', total: 0, currentPity: 0, maxPity: 40, fiveStarCount: 0, avgFiveStar: 0, items: [] },
          ],
  }
}

function previewSummary(game: GameId): GameSummary {
  if (game === 'genshin') {
    return {
      game,
      uid: '100000000',
      uids: ['100000000'],
      total: 124,
      updatedAt: new Date().toISOString(),
      pools: [
        {
          poolKey: '301',
          poolName: '角色活动祈愿',
          total: 86,
          currentPity: 12,
          maxPity: 90,
          fiveStarCount: 1,
          avgFiveStar: 74,
          items: [{ name: '示例五星角色', rank: 5, pity: 74, time: '2026-12-01 20:00:00' }],
        },
        {
          poolKey: '302',
          poolName: '武器活动祈愿',
          total: 20,
          currentPity: 20,
          maxPity: 80,
          fiveStarCount: 0,
          avgFiveStar: 0,
          items: [],
        },
        {
          poolKey: '200',
          poolName: '常驻祈愿',
          total: 18,
          currentPity: 18,
          maxPity: 90,
          fiveStarCount: 0,
          avgFiveStar: 0,
          items: [],
        },
      ],
    }
  }
  return {
    game,
    uid: 'EF-000000',
    uids: ['EF-000000'],
    total: 52,
    updatedAt: new Date().toISOString(),
    pools: [
      {
        poolKey: 'character',
        poolName: '干员寻访',
        total: 42,
        currentPity: 6,
        maxPity: 80,
        fiveStarCount: 1,
        avgFiveStar: 36,
        items: [{ name: '示例六星干员', rank: 6, pity: 36, time: '2026-12-10 19:30:00' }],
      },
      {
        poolKey: 'weapon',
        poolName: '武器寻访',
        total: 10,
        currentPity: 10,
        maxPity: 40,
        fiveStarCount: 0,
        avgFiveStar: 0,
        items: [],
      },
    ],
  }
}

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms))
}

function normalizeConfig(raw: GoConfig): Config {
  const theme: ThemeMode =
    raw.theme === 'light' || raw.theme === 'dark' ? raw.theme : 'system'
  const closeAction: CloseAction =
    raw.window?.closeAction === 'tray' ? 'tray' : 'quit'
  const afterLaunch: AfterLaunchAction =
    raw.window?.afterLaunch === 'quit' || raw.window?.afterLaunch === 'none'
      ? raw.window.afterLaunch
      : 'tray'
  const material = normalizeMaterial(raw.window?.material)
  const games: Record<string, GameConfig> = {}
  for (const [id, g] of Object.entries(raw.games ?? {})) {
    games[id] = {
      gameDir: g.gameDir ?? '',
      launcherPath: g.launcherPath ?? '',
      runAsAdmin: Boolean(g.runAsAdmin),
      borderless: Boolean(g.borderless),
      width: Number(g.width) > 0 ? Number(g.width) : 0,
      height: Number(g.height) > 0 ? Number(g.height) : 0,
      extraArgs: g.extraArgs ?? '',
      extra: (g.extra as Record<string, any> | undefined) ?? {},
    }
  }
  return {
    schemaVersion: raw.schemaVersion || 1,
    lastGame: raw.lastGame || 'genshin',
    theme,
    window: {
      closeAction,
      afterLaunch,
      reopenAfterGameExit: afterLaunch === 'quit' ? false : Boolean(raw.window?.reopenAfterGameExit),
      material,
    },
    download: {
      maxConcurrency: raw.download?.maxConcurrency || 4,
      speedLimitKBps: raw.download?.speedLimitKBps ?? 0,
    },
    games,
  }
}

function toGoConfig(cfg: Config): GoConfig {
  const games: Record<string, GoGameConfig> = {}
  for (const [id, g] of Object.entries(cfg.games ?? {})) {
    games[id] = {
      gameDir: g.gameDir,
      launcherPath: g.launcherPath,
      runAsAdmin: g.runAsAdmin,
      borderless: g.borderless,
      width: g.width,
      height: g.height,
      extraArgs: g.extraArgs,
      extra: g.extra,
    }
  }
  return {
    schemaVersion: cfg.schemaVersion,
    lastGame: cfg.lastGame,
    theme: cfg.theme,
    window: {
      closeAction: cfg.window.closeAction,
      afterLaunch: cfg.window.afterLaunch,
      reopenAfterGameExit:
        cfg.window.afterLaunch === 'quit' ? false : cfg.window.reopenAfterGameExit,
      material: normalizeMaterial(cfg.window.material),
    },
    download: {
      maxConcurrency: cfg.download.maxConcurrency,
      speedLimitKBps: cfg.download.speedLimitKBps,
    },
    games,
  }
}

function fromGoMeta(m: GoGameMeta): GameMeta {
  const mode = m.capabilities.gachaCredentialMode
  const gachaCredentialMode: GachaCredentialMode | undefined =
    mode === 'webcache' || mode === 'memory_input' ? mode : undefined
  return {
    id: m.id,
    name: m.name,
    exeName: m.exeName,
    order: m.order,
    capabilities: {
      launch: Boolean(m.capabilities.launch),
      gacha: Boolean(m.capabilities.gacha),
      gachaCredentialMode,
      updater: Boolean(m.capabilities.updater),
      fpsUnlock: Boolean(m.capabilities.fpsUnlock),
      renderModes: m.capabilities.renderModes ? [...m.capabilities.renderModes] : undefined,
    },
  }
}

function toVersionStatus(raw: string): VersionStatus {
  if (raw === 'up_to_date' || raw === 'update_available' || raw === 'not_installed') {
    return raw
  }
  return 'error'
}

function createMyGoAPI(): AetherAPI {
  return {
    isPreview: false,
    window: {
      async reveal() {
        await GoWindowService.reveal()
      },
    },
    config: {
      async getConfig() {
        return normalizeConfig(await GoConfigService.getConfig())
      },
      async saveConfig(cfg) {
        return normalizeConfig(await GoConfigService.saveConfig(toGoConfig(cfg)))
      },
      async listGames() {
        const list = await GoConfigService.listGames()
        return list.map(fromGoMeta)
      },
      async getDataDir() {
        return await GoConfigService.getDataDir()
      },
      async openDataDir() {
        await GoConfigService.openDataDir()
      },
      async pickDirectory(title) {
        return await GoConfigService.pickDirectory(title)
      },
      async pickFile(title, filterExt = '') {
        return await GoConfigService.pickFile(title, filterExt)
      },
    },
    launcher: {
      async getStatus(game) {
        const s = await GoLauncherService.getStatus(game)
        return {
          game: s.gameId,
          installed: s.installed,
          running: s.running,
          gameDir: s.gameDir,
          exePath: s.exePath,
          launcherPath: s.launcherPath,
          version: s.version,
          error: s.error,
        }
      },
      async detectGame(game) {
        const d = await GoLauncherService.detectGame(game)
        return {
          game: d.gameId,
          found: d.found,
          gameDir: d.gameDir,
          launcherPath: d.launcherPath,
          source: d.source,
        }
      },
      async launchGame(opts) {
        const extra: Record<string, unknown> = {}
        if (opts.renderMode !== undefined) {
          extra.renderMode = opts.renderMode
        }
        if (
          opts.fpsUnlockEnabled !== undefined ||
          opts.targetFPS !== undefined ||
          opts.fpsUnlockAcknowledgedRisk !== undefined
        ) {
          const fpsExtra: Record<string, unknown> = {
            enabled: Boolean(opts.fpsUnlockEnabled),
            targetFPS: opts.targetFPS ?? 120,
          }
          if (opts.fpsUnlockAcknowledgedRisk !== undefined) {
            fpsExtra.acknowledgedRisk = Boolean(opts.fpsUnlockAcknowledgedRisk)
          }
          extra.fpsUnlock = fpsExtra
        }
        return await GoLauncherService.launchGame({
          gameId: opts.game,
          runAsAdmin: opts.runAsAdmin,
          borderless: opts.borderless,
          width: opts.width,
          height: opts.height,
          extraArgs: opts.extraArgs,
          extra: Object.keys(extra).length > 0 ? extra : undefined,
        })
      },
      async openOfficialLauncher(game) {
        await GoLauncherService.openOfficialLauncher(game)
      },
      async openGameDir(gameId) {
        await GoLauncherService.openGameDir(gameId)
      },
      async getGameDirSize(gameId) {
        return await GoLauncherService.getGameDirSize(gameId)
      },
      async inspectUninstall(gameId) {
        return await GoLauncherService.inspectUninstall(gameId)
      },
      async uninstallGame(gameId, confirmDeleteDir) {
        return await GoLauncherService.uninstallGame(gameId, confirmDeleteDir)
      },
    },
    gacha: {
      async getSummary(game) {
        return await GoGachaService.getSummary(game)
      },
      async getSummaryForUID(game, uid) {
        return await GoGachaService.getSummaryForUID(game, uid)
      },
      async syncGenshin(onProgress) {
        const ch = new Channel<GoSyncProgress>(onProgress)
        return await GoGachaService.syncGenshin(ch)
      },
      async importGenshinUIGF() {
        return await GoGachaService.importGenshinUIGF()
      },
      async exportGenshinUIGF(uid = '') {
        return await GoGachaService.exportGenshinUIGF(uid)
      },
      async syncEndfieldFromLog(onProgress) {
        const ch = new Channel<GoSyncProgress>(onProgress)
        return await GoGachaService.syncEndfieldFromLog(ch)
      },
      async syncEndfieldWithInput(rawInput, onProgress) {
        const ch = new Channel<GoSyncProgress>(onProgress)
        return await GoGachaService.syncEndfieldWithInput(rawInput, ch)
      },
      async importEndfieldJSON() {
        return await GoGachaService.importEndfieldJSON()
      },
      async exportEndfieldJSON(uid = '') {
        return await GoGachaService.exportEndfieldJSON(uid)
      },
    },
    updater: {
      async checkUpdate(game) {
        const v = await GoUpdaterService.checkUpdate(game)
        return {
          game: v.game,
          localVersion: v.localVersion,
          remoteVersion: v.remoteVersion,
          status: toVersionStatus(v.status),
          fallbackHint: v.fallbackHint,
          error: v.error,
        }
      },
      async updateGame(game, onProgress) {
        const ch = new Channel<GoTaskProgress>(onProgress)
        await GoUpdaterService.updateGame(game, ch)
      },
      async verifyAndRepair(game, onProgress) {
        const ch = new Channel<GoTaskProgress>(onProgress)
        await GoUpdaterService.verifyAndRepair(game, ch)
      },
      async verifyIntegrity(gameId, onProgress) {
        const ch = new Channel<GoTaskProgress>(onProgress)
        await GoUpdaterService.verifyIntegrity(gameId, ch)
      },
      async cancelTask(game) {
        await GoUpdaterService.cancelTask(game)
      },
    },
    background: {
      async getBackground(gameId) {
        const info = await GoBackgroundService.getBackground(gameId)
        return normalizeBackground(info, gameId)
      },
      async pickCustomBackground(gameId) {
        const info = await GoBackgroundService.pickCustomBackground(gameId)
        return normalizeBackground(info, gameId)
      },
      async resetBackground(gameId) {
        const info = await GoBackgroundService.resetBackground(gameId)
        return normalizeBackground(info, gameId)
      },
    },
  }
}

function clonePlain<T>(value: T): T {
  return JSON.parse(JSON.stringify(value)) as T
}

function normalizePreviewConfig(cfg: Config): Config {
  const next = clonePlain(cfg)
  if (!next.window) {
    next.window = {
      closeAction: 'quit',
      afterLaunch: 'tray',
      reopenAfterGameExit: true,
      material: 'mica',
    }
  } else {
    next.window.material = normalizeMaterial(next.window.material)
  }
  if (next.window.afterLaunch === 'quit') {
    next.window.reopenAfterGameExit = false
  }
  if (!next.games) {
    next.games = {}
  }
  for (const meta of DEFAULT_GAME_METAS) {
    if (!next.games[meta.id]) {
      next.games[meta.id] = createDefaultGameConfig(meta.id)
    }
  }
  return next
}

function createPreviewAPI(): AetherAPI {
  let state: Config = createDefaultConfig()
  const summaries: Record<GameId, GameSummary> = {
    genshin: previewSummary('genshin'),
    endfield: previewSummary('endfield'),
  }
  const cancelled = new Set<GameId>()

  const getGameCfg = (game: GameId): GameConfig =>
    state.games[game] ?? createDefaultGameConfig(game)

  async function simulateTask(
    game: GameId,
    stage: string,
    onProgress?: (p: TaskProgress) => void,
  ): Promise<void> {
    cancelled.delete(game)
    const totalFiles = 5
    const totalBytes = 50 * 1024 * 1024
    for (let i = 1; i <= totalFiles; i++) {
      if (cancelled.has(game)) {
        onProgress?.({
          game,
          stage: 'cancelled',
          currentFile: '',
          completedFiles: i - 1,
          totalFiles,
          downloadedBytes: Math.round(((i - 1) / totalFiles) * totalBytes),
          totalBytes,
          speedBytesPerSec: 0,
          done: true,
          error: '已取消',
        })
        return
      }
      onProgress?.({
        game,
        stage,
        currentFile: `pak_${i}.dat`,
        completedFiles: i - 1,
        totalFiles,
        downloadedBytes: Math.round(((i - 0.3) / totalFiles) * totalBytes),
        totalBytes,
        speedBytesPerSec: 12 * 1024 * 1024,
        done: false,
      })
      await sleep(180)
    }
    onProgress?.({
      game,
      stage: 'done',
      currentFile: '',
      completedFiles: totalFiles,
      totalFiles,
      downloadedBytes: totalBytes,
      totalBytes,
      speedBytesPerSec: 0,
      done: true,
    })
  }

  return {
    isPreview: true,
    window: {
      async reveal() {
        // Preview no-op
      },
    },
    config: {
      async getConfig() {
        return clonePlain(state)
      },
      async saveConfig(cfg) {
        state = normalizePreviewConfig(cfg)
        return clonePlain(state)
      },
      async listGames() {
        return clonePlain(DEFAULT_GAME_METAS)
      },
      async getDataDir() {
        return './data (浏览器预览模式)'
      },
      async openDataDir() {
        // Preview no-op
      },
      async pickDirectory(_title) {
        return ''
      },
      async pickFile(_title, _filterExt) {
        return ''
      },
    },
    launcher: {
      async getStatus(game) {
        const cfg = getGameCfg(game)
        const meta = DEFAULT_GAME_METAS.find((m) => m.id === game)
        const exe = meta?.exeName || `${game}.exe`
        return {
          game,
          installed: Boolean(cfg.gameDir),
          running: false,
          gameDir: cfg.gameDir,
          exePath: cfg.gameDir ? `${cfg.gameDir}\\${exe}` : '',
          launcherPath: cfg.launcherPath,
          version: cfg.gameDir ? (game === 'genshin' ? '7.3.0' : '1.0.0') : '',
        }
      },
      async detectGame(game) {
        if (game === 'genshin') {
          return {
            game,
            found: true,
            gameDir: 'C:\\Program Files\\miHoYo Launcher\\games\\Genshin Impact game',
            launcherPath: 'C:\\Program Files\\miHoYo Launcher\\launcher.exe',
            source: 'preview',
          }
        }
        return {
          game,
          found: true,
          gameDir: 'C:\\Program Files\\Hypergryph Launcher\\games\\Endfield',
          launcherPath: 'C:\\Program Files\\Hypergryph Launcher\\launcher.exe',
          source: 'preview',
        }
      },
      async launchGame(_opts) {
        throw new Error('当前为浏览器预览模式，请在桌面端运行以启动游戏。')
      },
      async openOfficialLauncher(_game) {
        throw new Error('当前为浏览器预览模式，无法唤起本地启动器。')
      },
      async openGameDir(_gameId) {
        // Preview no-op
      },
      async getGameDirSize(gameId) {
        const cfg = getGameCfg(gameId)
        if (!cfg.gameDir) return 0
        return gameId === 'genshin' ? 82400000000 : 48600000000
      },
      async inspectUninstall(gameId) {
        const cfg = getGameCfg(gameId)
        return {
          game: gameId,
          gameDir: cfg.gameDir,
          sizeBytes: cfg.gameDir ? (gameId === 'genshin' ? 82400000000 : 48600000000) : 0,
          running: false,
          hasOfficialUninstaller: false,
        }
      },
      async uninstallGame(gameId, confirmDeleteDir) {
        if (!confirmDeleteDir) {
          throw new Error('未找到官方卸载程序，请二次确认是否直接删除游戏目录')
        }
        const cfg = getGameCfg(gameId)
        state = {
          ...state,
          games: {
            ...state.games,
            [gameId]: { ...cfg, gameDir: '' },
          },
        }
        return '预览模式：已模拟清除游戏目录配置。'
      },
    },
    gacha: {
      async getSummary(game) {
        return clonePlain(summaries[game] ?? emptySummary(game))
      },
      async getSummaryForUID(game, uid) {
        const base = clonePlain(summaries[game] ?? emptySummary(game))
        if (uid) base.uid = uid
        return base
      },
      async syncGenshin(onProgress) {
        onProgress?.({
          game: 'genshin',
          stage: 'scanning',
          pool: '',
          page: 0,
          fetched: 0,
          message: '预览模式：模拟读取本地缓存…',
          done: false,
        })
        await sleep(250)
        onProgress?.({
          game: 'genshin',
          stage: 'done',
          pool: '301',
          page: 1,
          fetched: 0,
          message: '预览模式：同步完成（无真实请求）',
          done: true,
        })
        return clonePlain(summaries.genshin)
      },
      async importGenshinUIGF() {
        return clonePlain(summaries.genshin)
      },
      async exportGenshinUIGF(uid = '') {
        return uid
          ? `data/gacha/aether_genshin_${uid}_uigf_v4.2.json (预览)`
          : 'data/gacha/genshin-uigf-v4.2.json (预览)'
      },
      async syncEndfieldFromLog(onProgress) {
        onProgress?.({
          game: 'endfield',
          stage: 'scanning',
          pool: '',
          page: 0,
          fetched: 0,
          message: '预览模式：模拟网页登录同步…',
          done: false,
        })
        await sleep(250)
        onProgress?.({
          game: 'endfield',
          stage: 'done',
          pool: 'character',
          page: 1,
          fetched: 0,
          message: '预览模式：同步完成（凭证仅内存使用）',
          done: true,
        })
        return clonePlain(summaries.endfield)
      },
      async syncEndfieldWithInput(rawInput, onProgress) {
        if (!rawInput.trim()) {
          throw new Error('请先粘贴一次性抽卡链接或 Token。')
        }
        onProgress?.({
          game: 'endfield',
          stage: 'done',
          pool: 'character',
          page: 1,
          fetched: 0,
          message: '预览模式：已使用内存凭证完成模拟同步，输入已清空。',
          done: true,
        })
        return clonePlain(summaries.endfield)
      },
      async importEndfieldJSON() {
        return clonePlain(summaries.endfield)
      },
      async exportEndfieldJSON(uid = '') {
        return uid
          ? `data/gacha/aether_endfield_${uid}.json (预览)`
          : 'data/gacha/endfield.json (预览)'
      },
    },
    updater: {
      async checkUpdate(game) {
        const cfg = getGameCfg(game)
        if (!cfg.gameDir) {
          return {
            game,
            localVersion: '',
            remoteVersion: game === 'genshin' ? '7.3.0' : '1.0.0',
            status: 'not_installed',
            fallbackHint: '请先在设置中配置游戏目录，或点击自动探测。',
          }
        }
        return {
          game,
          localVersion: game === 'genshin' ? '7.3.0' : '1.0.0',
          remoteVersion: game === 'genshin' ? '7.3.0' : '1.0.0',
          status: 'up_to_date',
        }
      },
      async updateGame(game, onProgress) {
        await simulateTask(game, 'downloading', onProgress)
      },
      async verifyAndRepair(game, onProgress) {
        await simulateTask(game, 'verifying', onProgress)
      },
      async verifyIntegrity(gameId, onProgress) {
        await simulateTask(gameId, 'verifying', onProgress)
      },
      async cancelTask(game) {
        cancelled.add(game)
      },
    },
    background: {
      async getBackground(gameId) {
        return { gameId, dataUrl: '', isCustom: false, source: 'fallback' }
      },
      async pickCustomBackground(gameId) {
        return { gameId, dataUrl: '', isCustom: false, source: 'fallback' }
      },
      async resetBackground(gameId) {
        return { gameId, dataUrl: '', isCustom: false, source: 'fallback' }
      },
    },
  }
}

export const api: AetherAPI = isMyGo() ? createMyGoAPI() : createPreviewAPI()

export function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB']
  let val = bytes
  let idx = 0
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024
    idx++
  }
  return `${val.toFixed(idx === 0 ? 0 : 1)} ${units[idx]}`
}
