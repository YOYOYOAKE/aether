<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  applyAccentPalette,
  createFallbackPalette,
  extractAccentFromImage,
  type AccentPalette,
} from '../../utils/extractAccent'
import {
  UiBadge,
  UiButton,
  UiDialog,
  UiInput,
  UiNavList,
  UiPanel,
  UiPityBar,
  UiProgress,
  UiSegmented,
  UiSelect,
  UiSwitch,
  type UiNavItem,
  type UiSegmentedItem,
  type UiSelectOption,
} from './index'

type GameId = 'genshin' | 'endfield'
type BoardId = 'tokens' | 'composite'

const activeGame = ref<GameId>('genshin')
const activeBoard = ref<BoardId>('tokens')

// Backdrop image & adaptive accent extraction
const bgLoaded = ref(false)
const bgUrl = computed(() => `/__bg/${activeGame.value}.webp`)
const fallbackAccentByGame: Record<GameId, string> = {
  genshin: '#9bb7e8',
  endfield: '#e0be68',
}
const activePalette = ref<AccentPalette>(createFallbackPalette(fallbackAccentByGame.genshin))
let extractSeq = 0

async function syncAdaptiveAccent(game: GameId) {
  const seq = ++extractSeq
  const fallbackHex = fallbackAccentByGame[game]
  const palette = await extractAccentFromImage(`/__bg/${game}.webp`, fallbackHex)
  if (seq !== extractSeq) return
  activePalette.value = palette
  applyAccentPalette(palette, document.documentElement)
}

const accentMetaLabel = computed(() =>
  activePalette.value.isFallback
    ? `默认回退 · ${activePalette.value.hex}`
    : `智能取色 · ${activePalette.value.hex}`,
)

const boardTabs: UiSegmentedItem[] = [
  { id: 'tokens', label: '01 · 基础控件与规范' },
  { id: 'composite', label: '02 · 复合场景（游戏设置弹窗 + 抽卡条形列）' },
]

const gameTabs: UiSegmentedItem[] = [
  { id: 'genshin', label: '原神', dotColor: '#9bb7e8' },
  { id: 'endfield', label: '终末地', dotColor: '#e0be68' },
]

// Board 1 interactive showcase state
const demoQuery = ref('')
const demoPath = ref('D:\\Games\\Genshin Impact\\YuanShen.exe')
const demoPreset = ref('cn_gf01')
const demoSwitchOff = ref(false)
const demoSwitchOn = ref(true)
const demoPillTab = ref('genshin')
const demoRankTab = ref('high')
const demoDockRunning = ref(false)

const presetOptions = computed<UiSelectOption[]>(() =>
  activeGame.value === 'endfield'
    ? [
        { value: 'vulkan', label: 'Vulkan 优先（推荐）' },
        { value: 'dx11', label: 'DirectX 11 优先' },
        { value: 'auto', label: '自动选择图形接口' },
      ]
    : [
        { value: 'cn_gf01', label: '官方客户端（YuanShen）' },
        { value: 'cn_qd01', label: '哔哩哔哩渠道客户端' },
        { value: 'os_global', label: '国际服客户端（Global）' },
      ],
)

watch(
  activeGame,
  (game) => {
    bgLoaded.value = false
    demoPreset.value = game === 'endfield' ? 'vulkan' : 'cn_gf01'
    demoPath.value =
      game === 'endfield'
        ? 'D:\\Games\\Arknights Endfield\\Endfield.exe'
        : 'D:\\Games\\Genshin Impact\\YuanShen.exe'
    void syncAdaptiveAccent(game)
  },
  { immediate: true },
)

const demoRankTabs = computed<UiSegmentedItem[]>(() =>
  activeGame.value === 'endfield'
    ? [
        { id: 'high', label: '6★ 干员', count: 5 },
        { id: 'mid', label: '5★ 统计', count: 26 },
      ]
    : [
        { id: 'high', label: '5★ 角色', count: 5 },
        { id: 'mid', label: '4★ 统计', count: 28 },
      ],
)

const typographySteps = [
  { size: '26px', token: '--ae-text-2xl', weight: '600', sample: 'Aether 启动器' },
  { size: '19px', token: '--ae-text-xl', weight: '600', sample: '游戏设置与抽卡分析' },
  { size: '14px', token: '--ae-text-md', weight: '500', sample: '主操作按钮与分区标题' },
  { size: '13.5px', token: '--ae-text-base', weight: '400', sample: 'WinUI 3 正文、表单输入与列表项' },
  { size: '12px', token: '--ae-text-sm', weight: '400', sample: '辅助说明文本与统计指标标签' },
  { size: '11px', token: '--ae-text-xs', weight: '500', sample: 'UP · MONO 0123456789' },
]

const raritySwatches = [
  { name: 'Accent', token: 'var(--ae-accent)', desc: '游戏强调' },
  { name: '6★ Ember', token: 'var(--ae-rank-6)', desc: '六星炽橙' },
  { name: '5★ Gold', token: 'var(--ae-rank-5)', desc: '五星暖金' },
  { name: '4★ Purple', token: 'var(--ae-rank-4)', desc: '四星柔紫' },
  { name: '3★ Blue', token: 'var(--ae-rank-3)', desc: '三星雾蓝' },
]

const semanticSwatches = [
  { name: 'Early', token: 'var(--ae-pity-early)', desc: '欧气绿' },
  { name: 'Mid', token: 'var(--ae-pity-mid)', desc: '平稳青' },
  { name: 'Late', token: 'var(--ae-pity-late)', desc: '保底红' },
  { name: 'OK', token: 'var(--ae-ok)', desc: '运行正常' },
  { name: 'Warn', token: 'var(--ae-warn)', desc: '注意提醒' },
  { name: 'Danger', token: 'var(--ae-danger)', desc: '危险操作' },
]

// Board 2 composite scene state — Settings Panel
const settingsSection = ref('launch')
const settingsNav: UiNavItem[] = [
  { id: 'launch', label: '启动路径' },
  { id: 'display', label: '画面参数' },
  { id: 'update', label: '更新与背景' },
  { id: 'gacha', label: '抽卡数据源' },
]

const gameExePath = computed({
  get: () =>
    activeGame.value === 'genshin'
      ? 'D:\\Games\\Genshin Impact\\YuanShen.exe'
      : 'D:\\Games\\Arknights Endfield\\Endfield.exe',
  set: () => {},
})
const displayMode = ref('borderless')
const displayModeOptions: UiSelectOption[] = [
  { value: 'borderless', label: '无边框窗口（推荐）' },
  { value: 'fullscreen', label: '独占全屏' },
  { value: 'windowed', label: '标准窗口 1920 × 1080' },
]
const launchArgs = computed({
  get: () =>
    activeGame.value === 'endfield'
      ? '-force-vulkan -popupwindow -screen-width 2560 -screen-height 1440'
      : '-popupwindow -screen-width 2560 -screen-height 1440',
  set: () => {},
})
const autoMinimize = ref(true)
const enableHdr = ref(false)
const autoCheckUpdate = ref(true)
const dialogOpen = ref(false)

// Board 2 composite scene state — Gacha Panel
const gachaTab = ref('high')
const gachaTabs = computed<UiSegmentedItem[]>(() =>
  activeGame.value === 'genshin'
    ? [
        { id: 'high', label: '5★', count: 5 },
        { id: 'mid', label: '4★', count: 28 },
      ]
    : [
        { id: 'high', label: '6★', count: 5 },
        { id: 'mid', label: '5★', count: 26 },
      ],
)

interface DemoPityItem {
  label: string
  count: number
  max: number
  tag?: string
  tagTone?: 'up' | 'off' | 'accent' | 'neutral'
  isCurrent?: boolean
  rarity?: 3 | 4 | 5 | 6
}

const pityRows = computed<DemoPityItem[]>(() => {
  if (gachaTab.value === 'mid') {
    const midRarity: 4 | 5 = activeGame.value === 'endfield' ? 5 : 4
    return [
      { label: '当前已垫', count: 6, max: 10, tag: '垫抽', tagTone: 'accent', isCurrent: true, rarity: midRarity },
      { label: activeGame.value === 'genshin' ? '行秋' : '佩丽卡', count: 3, max: 10, tag: 'UP', rarity: midRarity },
      { label: activeGame.value === 'genshin' ? '祭礼剑' : '工业重刃', count: 8, max: 10, rarity: midRarity },
      { label: activeGame.value === 'genshin' ? '班尼特' : '陈千语', count: 10, max: 10, tag: 'UP', rarity: midRarity },
      { label: activeGame.value === 'genshin' ? '西风长枪' : '脉冲短铳', count: 5, max: 10, rarity: midRarity },
      { label: activeGame.value === 'genshin' ? '菲谢尔' : '狼卫', count: 9, max: 10, rarity: midRarity },
    ]
  }
  if (activeGame.value === 'endfield') {
    return [
      { label: '当前已垫', count: 31, max: 80, tag: '小保底', tagTone: 'accent', isCurrent: true, rarity: 6 },
      { label: '伊冯', count: 12, max: 80, tag: 'UP', rarity: 6 },
      { label: '安洁莉娜', count: 74, max: 80, tag: 'UP', rarity: 6 },
      { label: '余烬', count: 52, max: 80, tag: '歪', rarity: 6 },
      { label: '莱万汀', count: 26, max: 80, tag: 'UP', rarity: 6 },
      { label: '骏卫', count: 69, max: 80, tag: 'UP', rarity: 6 },
    ]
  }
  return [
    { label: '当前已垫', count: 34, max: 90, tag: '大保底', tagTone: 'accent', isCurrent: true, rarity: 5 },
    { label: '芙宁娜', count: 14, max: 90, tag: 'UP', rarity: 5 },
    { label: '希诺宁', count: 78, max: 90, tag: 'UP', rarity: 5 },
    { label: '莫娜', count: 58, max: 90, tag: '歪', rarity: 5 },
    { label: '玛薇卡', count: 29, max: 90, tag: 'UP', rarity: 5 },
    { label: '那维莱特', count: 81, max: 90, tag: 'UP', rarity: 5 },
  ]
})

const gachaSummary = computed(() =>
  activeGame.value === 'genshin'
    ? {
        title: '角色活动祈愿',
        rankLabel: '5★',
        rankClass: 'is-rank-5',
        subRankLabel: '4★',
        subRankClass: 'is-rank-4',
        lowRankLabel: '3★',
        lowRankClass: 'is-rank-3',
        avg: '52.0',
        total: 294,
        mid: 28,
        low: 261,
      }
    : {
        title: '特许寻访 · 角色',
        rankLabel: '6★',
        rankClass: 'is-rank-6',
        subRankLabel: '5★',
        subRankClass: 'is-rank-5',
        lowRankLabel: '4★',
        lowRankClass: 'is-rank-4',
        avg: '46.6',
        total: 264,
        mid: 26,
        low: 233,
      },
)
</script>

<template>
  <div class="sg-root" :data-game="activeGame">
    <!-- Unified Dark Optical Atmosphere Backdrop -->
    <div class="sg-backdrop" aria-hidden="true">
      <div class="sg-backdrop__fallback" :class="`is-${activeGame}`" />
      <img
        :key="activeGame"
        v-show="bgLoaded"
        class="sg-backdrop__img"
        :src="bgUrl"
        alt=""
        @load="bgLoaded = true"
        @error="bgLoaded = false"
      />
      <div class="sg-backdrop__scrim" />
    </div>

    <!-- Top Navigation Bar -->
    <header class="sg-topbar">
      <div class="sg-brand">
        <span class="sg-brand__ring" aria-hidden="true" />
        <span class="sg-brand__name">Aether</span>
        <UiBadge variant="glass" mono>Dark Optical Fluent</UiBadge>
      </div>

      <UiSegmented
        v-model="activeBoard"
        :items="boardTabs"
        size="sm"
        variant="pill"
        aria-label="设计系统展板切换"
      />

      <UiSegmented
        v-model="activeGame"
        :items="gameTabs"
        size="sm"
        variant="pill"
        aria-label="游戏强调色切换"
      />
    </header>

    <!-- Board 1: Core Tokens & Controls -->
    <main v-if="activeBoard === 'tokens'" class="sg-stage sg-stage--tokens">
      <!-- Left Column: Typography, Palette, Progress & Badges -->
      <div class="sg-col sg-col--compact">
        <UiPanel variant="acrylic" padding="none" class="sg-card sg-card--compact">
          <div class="sg-section-head">
            <span class="sg-section-title">字体层级 · Typography</span>
            <span class="sg-section-meta">6-Step Scale · Segoe UI Variable</span>
          </div>
          <div class="sg-type-list">
            <div v-for="step in typographySteps" :key="step.size" class="sg-type-row">
              <span class="sg-type-spec">{{ step.size }}</span>
              <span
                class="sg-type-sample"
                :style="{ fontSize: step.size, fontWeight: step.weight }"
                :class="{ 'is-mono': step.size === '11px' }"
              >
                {{ step.sample }}
              </span>
              <span class="sg-type-token">{{ step.token }}</span>
            </div>
          </div>
        </UiPanel>

        <UiPanel variant="acrylic" padding="none" class="sg-card sg-card--compact">
          <div class="sg-section-head">
            <span class="sg-section-title">色彩与稀有度 · Palette &amp; 4-Tier Rarity</span>
            <span class="sg-section-meta">{{ accentMetaLabel }}</span>
          </div>
          <div class="sg-swatches sg-swatches--5">
            <div v-for="swatch in raritySwatches" :key="swatch.name" class="sg-swatch">
              <span class="sg-swatch__chip" :style="{ backgroundColor: swatch.token }" />
              <span class="sg-swatch__name">{{ swatch.name }}</span>
              <span class="sg-swatch__desc">{{ swatch.desc }}</span>
            </div>
          </div>
          <div class="sg-swatches sg-swatches--6">
            <div v-for="swatch in semanticSwatches" :key="swatch.name" class="sg-swatch">
              <span class="sg-swatch__chip" :style="{ backgroundColor: swatch.token }" />
              <span class="sg-swatch__name">{{ swatch.name }}</span>
              <span class="sg-swatch__desc">{{ swatch.desc }}</span>
            </div>
          </div>
          <div class="sg-shimmer-row">
            <span class="sg-shimmer-label">Newton's Rings · --ae-optical-shimmer</span>
            <div class="sg-shimmer-bar" />
          </div>
        </UiPanel>

        <UiPanel variant="acrylic" padding="none" class="sg-card sg-card--compact">
          <div class="sg-section-head">
            <span class="sg-section-title">进度条与微徽章 · Progress &amp; Badges</span>
            <span class="sg-section-meta">Optical + 4-Tier Rarity</span>
          </div>
          <div class="sg-progress-stack">
            <UiProgress :value="68" optical label="抽卡记录同步中（光学薄膜光泽）" show-value size="sm" />
            <UiProgress indeterminate label="正在检索本地客户端日志…" size="sm" />
          </div>
          <div class="sg-badge-row">
            <UiBadge variant="glass">默认玻璃</UiBadge>
            <UiBadge variant="accent" dot>{{ activeGame === 'genshin' ? '原神强调' : '终末地强调' }}</UiBadge>
            <UiBadge variant="ok" dot>运行中</UiBadge>
            <UiBadge variant="warn" dot>需更新</UiBadge>
            <UiBadge variant="danger">路径失效</UiBadge>
            <UiBadge variant="ember" mono>6★ 0.80%</UiBadge>
            <UiBadge variant="gold" mono>5★ 1.62%</UiBadge>
            <UiBadge variant="purple" mono>4★ 13.4%</UiBadge>
          </div>
        </UiPanel>
      </div>

      <!-- Right Column: Buttons, Independent Dock, Inputs, Select, Switch, Segmented -->
      <div class="sg-col sg-col--compact">
        <UiPanel variant="acrylic" padding="none" class="sg-card sg-card--compact">
          <div class="sg-section-head">
            <span class="sg-section-title">按钮与独立悬浮 Dock · Buttons &amp; Floating Dock</span>
            <span class="sg-section-meta">Accent · Glass · Subtle · Ghost · Danger</span>
          </div>

          <div class="sg-btn-grid">
            <UiButton variant="accent">主要 Accent</UiButton>
            <UiButton variant="glass">亚克力 Glass</UiButton>
            <UiButton variant="subtle">次级 Subtle</UiButton>
            <UiButton variant="ghost">幽灵 Ghost</UiButton>
            <UiButton variant="danger">危险 Danger</UiButton>
            <UiButton variant="glass" optical-rim pill>光学镶边</UiButton>
            <UiButton variant="subtle" loading>同步中</UiButton>
            <UiButton variant="subtle" disabled>已禁用</UiButton>
            <UiButton variant="glass" icon-only aria-label="设置">
              <svg viewBox="0 0 20 20" fill="none">
                <circle cx="10" cy="10" r="2.6" stroke="currentColor" stroke-width="1.5" />
                <path
                  d="M10 3.2v1.6m0 10.4v1.6M3.2 10h1.6m10.4 0h1.6M5.2 5.2l1.1 1.1m7.4 7.4 1.1 1.1M14.8 5.2l-1.1 1.1m-7.4 7.4-1.1 1.1"
                  stroke="currentColor"
                  stroke-width="1.5"
                  stroke-linecap="round"
                />
              </svg>
            </UiButton>
          </div>

          <div class="sg-dock-row">
            <div class="sg-dock-item">
              <span class="sg-micro-label">独立 46px 悬浮 Dock（点击启动切换运行态）</span>
              <div class="sg-dock-group">
                <UiButton
                  variant="glass"
                  size="lg"
                  pill
                  class="sg-dock-glass"
                  @click="activeBoard = 'composite'"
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
                  class="sg-dock-glass sg-dock-icon"
                  aria-label="游戏设置"
                  @click="activeBoard = 'composite'"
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
                  v-if="!demoDockRunning"
                  variant="accent"
                  size="lg"
                  pill
                  class="sg-dock-primary"
                  @click="demoDockRunning = true"
                >
                  <svg viewBox="0 0 16 16" fill="currentColor" aria-hidden="true">
                    <path
                      d="M4.2 2.8a.9.9 0 0 1 1.35-.78l7.6 4.7a.9.9 0 0 1 0 1.56l-7.6 4.7A.9.9 0 0 1 4.2 12.2V2.8Z"
                    />
                  </svg>
                  <span>启动游戏</span>
                </UiButton>

                <UiButton
                  v-else
                  variant="glass"
                  size="lg"
                  pill
                  class="sg-dock-primary sg-dock-running"
                  @click="demoDockRunning = false"
                >
                  <span class="sg-live-dot" aria-hidden="true" />
                  <span>游戏运行中</span>
                </UiButton>
              </div>
            </div>
          </div>
        </UiPanel>

        <UiPanel variant="acrylic" padding="none" class="sg-card sg-card--compact">
          <div class="sg-section-head">
            <span class="sg-section-title">WinUI 3 表单控件 · Input, Select &amp; Switch</span>
            <span class="sg-section-meta">1.5px 底边线聚焦切换强调色</span>
          </div>

          <div class="sg-form-grid">
            <div class="sg-field">
              <label class="sg-field__label">默认输入（垂直居中 + 聚焦底边线）</label>
              <UiInput v-model="demoQuery" placeholder="搜索角色、武器或自定义参数…" />
            </div>

            <div class="sg-field">
              <label class="sg-field__label">{{ activeGame === 'endfield' ? '图形接口（UiSelect）' : '客户端类型（UiSelect）' }}</label>
              <UiSelect v-model="demoPreset" :options="presetOptions" aria-label="启动预设选择" />
            </div>

            <div class="sg-field sg-field--full">
              <label class="sg-field__label">带内联图标与等宽路径（Mono + #suffix）</label>
              <UiInput v-model="demoPath" mono>
                <template #suffix>
                  <UiButton variant="ghost" size="sm" icon-only aria-label="选择目录">
                    <svg viewBox="0 0 16 16" fill="none">
                      <path
                        d="M2.2 4.4A1.2 1.2 0 0 1 3.4 3.2h3.1l1.2 1.3h4.9a1.2 1.2 0 0 1 1.2 1.2v6a1.2 1.2 0 0 1-1.2 1.2H3.4a1.2 1.2 0 0 1-1.2-1.2V4.4Z"
                        stroke="currentColor"
                        stroke-width="1.35"
                        stroke-linejoin="round"
                      />
                    </svg>
                  </UiButton>
                </template>
              </UiInput>
            </div>
          </div>

          <div class="sg-switch-row">
            <UiSwitch v-model="demoSwitchOff" label="开机自动静默启动（Off）" />
            <UiSwitch v-model="demoSwitchOn" label="启用无边框全屏（On）" />
          </div>
        </UiPanel>

        <UiPanel variant="acrylic" padding="none" class="sg-card sg-card--compact">
          <div class="sg-section-head">
            <span class="sg-section-title">分段切换 · UiSegmented (Pill &amp; Tabs)</span>
            <span class="sg-section-meta">顶栏游戏切换 + 抽卡星级分段</span>
          </div>
          <div class="sg-seg-row">
            <UiSegmented
              v-model="demoPillTab"
              :items="gameTabs"
              variant="pill"
              size="md"
              aria-label="胶囊分段示例"
            />
            <div class="sg-seg-tabs-wrap">
              <UiSegmented
                v-model="demoRankTab"
                :items="demoRankTabs"
                variant="tabs"
                size="md"
                block
                aria-label="星级分段示例"
              />
            </div>
          </div>
        </UiPanel>
      </div>
    </main>

    <!-- Board 2: Composite Real-World Scenes -->
    <main v-else class="sg-stage sg-stage--composite">
      <!-- Left: Centered Game Settings Acrylic Panel (Split-pane, ZERO box-in-box nesting) -->
      <UiPanel variant="elevated" padding="none" class="sg-settings-panel">
        <div class="sg-settings-panel__head">
          <div class="sg-settings-panel__title-group">
            <h2 class="sg-settings-panel__title">
              游戏设置 · {{ activeGame === 'genshin' ? '原神' : '明日方舟：终末地' }}
            </h2>
            <span class="sg-settings-panel__sub">WinUI 3 开放式双栏布局 · 无嵌套卡片框</span>
          </div>
          <UiButton variant="subtle" size="sm" @click="dialogOpen = true">弹窗实测</UiButton>
        </div>

        <div class="sg-settings-panel__body">
          <aside class="sg-settings-panel__rail">
            <UiNavList v-model="settingsSection" :items="settingsNav" aria-label="设置分类">
              <template #icon="{ item }">
                <svg v-if="item.id === 'launch'" viewBox="0 0 16 16" fill="none">
                  <path d="M2.5 4.2A1.2 1.2 0 0 1 3.7 3h2.9l1.2 1.2h4.5a1.2 1.2 0 0 1 1.2 1.2v6.1a1.2 1.2 0 0 1-1.2 1.2H3.7a1.2 1.2 0 0 1-1.2-1.2V4.2Z" stroke="currentColor" stroke-width="1.35" />
                </svg>
                <svg v-else-if="item.id === 'display'" viewBox="0 0 16 16" fill="none">
                  <rect x="2" y="3" width="12" height="8.2" rx="1.4" stroke="currentColor" stroke-width="1.35" />
                  <path d="M5.5 13.5h5M8 11.2v2.3" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" />
                </svg>
                <svg v-else-if="item.id === 'update'" viewBox="0 0 16 16" fill="none">
                  <rect x="2.2" y="3" width="11.6" height="10" rx="1.5" stroke="currentColor" stroke-width="1.35" />
                  <circle cx="5.8" cy="6.4" r="1.1" fill="currentColor" />
                  <path d="M3.2 11.5 6.4 8.4l2.2 2 1.9-1.8 2.3 2.9" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round" />
                </svg>
                <svg v-else viewBox="0 0 16 16" fill="none">
                  <path d="M3 11.8 6.3 8.5l2.3 2.1L13 5.2" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" stroke-linejoin="round" />
                  <path d="M10.4 5.2H13v2.6" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" stroke-linejoin="round" />
                </svg>
              </template>
            </UiNavList>
          </aside>

          <section class="sg-settings-panel__content">
            <template v-if="settingsSection === 'launch' || settingsSection === 'display'">
              <div class="sg-open-group">
                <h3 class="sg-open-heading">
                  {{ settingsSection === 'launch' ? '客户端可执行文件' : '显示与图形接口' }}
                </h3>
                <UiInput v-model="gameExePath" mono readonly>
                  <template #suffix>
                    <UiButton variant="ghost" size="sm" icon-only aria-label="浏览路径">
                      <svg viewBox="0 0 16 16" fill="none">
                        <path
                          d="M2.2 4.4A1.2 1.2 0 0 1 3.4 3.2h3.1l1.2 1.3h4.9a1.2 1.2 0 0 1 1.2 1.2v6a1.2 1.2 0 0 1-1.2 1.2H3.4a1.2 1.2 0 0 1-1.2-1.2V4.4Z"
                          stroke="currentColor"
                          stroke-width="1.35"
                          stroke-linejoin="round"
                        />
                      </svg>
                    </UiButton>
                  </template>
                </UiInput>
                <p class="sg-open-hint">自动检测本地安装目录，支持手动指定主程序可执行文件。</p>
              </div>

              <div class="sg-open-divider" />

              <div class="sg-open-group">
                <h3 class="sg-open-heading">
                  {{ activeGame === 'endfield' ? '显示模式、图形接口与启动参数' : '显示模式与启动参数' }}
                </h3>
                <div class="sg-open-row-2">
                  <UiSelect v-model="displayMode" :options="displayModeOptions" aria-label="显示模式" />
                  <UiSelect v-model="demoPreset" :options="presetOptions" aria-label="图形接口或客户端预设" />
                </div>
                <UiInput v-model="launchArgs" mono placeholder="自定义命令行参数…" />
              </div>

              <div class="sg-open-divider" />

              <div class="sg-open-toggles">
                <div class="sg-toggle-line">
                  <div>
                    <div class="sg-toggle-line__title">启动后最小化到托盘</div>
                    <div class="sg-toggle-line__desc">降低后台显存占用，游戏退出后自动恢复窗口</div>
                  </div>
                  <UiSwitch v-model="autoMinimize" />
                </div>
                <div class="sg-toggle-line">
                  <div>
                    <div class="sg-toggle-line__title">强制启用 Windows Auto HDR</div>
                    <div class="sg-toggle-line__desc">仅在支持 HDR10 的高动态显示器下生效</div>
                  </div>
                  <UiSwitch v-model="enableHdr" />
                </div>
              </div>
            </template>

            <template v-else>
              <div class="sg-open-group">
                <h3 class="sg-open-heading">
                  {{ settingsSection === 'update' ? '官方封面背景与客户端更新' : '本地日志与抽卡数据源' }}
                </h3>
                <UiSelect v-model="demoPreset" :options="presetOptions" aria-label="预设" />
                <UiProgress :value="84" optical label="官方高清背景与本地缓存完整度" show-value />
              </div>

              <div class="sg-open-divider" />

              <div class="sg-open-toggles">
                <div class="sg-toggle-line">
                  <div>
                    <div class="sg-toggle-line__title">启动时自动同步最新官方封面</div>
                    <div class="sg-toggle-line__desc">缓存至本地 `/__bg/` 目录，离线亦保留暗调光雾氛围</div>
                  </div>
                  <UiSwitch v-model="autoCheckUpdate" />
                </div>
                <div class="sg-toggle-line">
                  <div>
                    <div class="sg-toggle-line__title">启动前自动增量检查数据</div>
                    <div class="sg-toggle-line__desc">自动读取本地日志缓存，无需手动抓包</div>
                  </div>
                  <UiSwitch v-model="autoMinimize" />
                </div>
              </div>
            </template>
          </section>
        </div>

        <footer class="sg-settings-panel__foot">
          <UiBadge variant="ok" dot>配置已校验</UiBadge>
          <div class="sg-settings-panel__actions">
            <UiButton variant="subtle">恢复默认</UiButton>
            <UiButton variant="accent">保存更改</UiButton>
          </div>
        </footer>
      </UiPanel>

      <!-- Right: Gacha Statistics Acrylic Column -->
      <UiPanel variant="acrylic" padding="md" class="sg-gacha-col">
        <div class="sg-gacha-head">
          <div>
            <h2 class="sg-gacha-head__title">{{ gachaSummary.title }}</h2>
            <p class="sg-gacha-head__sub">统计区间 · 2025.10 — 2026.12</p>
          </div>
          <UiBadge variant="accent" mono>总计 {{ gachaSummary.total }} 抽</UiBadge>
        </div>

        <div class="sg-gacha-metrics">
          <div class="sg-metric">
            <span class="sg-metric__label">{{ gachaSummary.rankLabel }} 平均</span>
            <span class="sg-metric__value" :class="gachaSummary.rankClass">{{ gachaSummary.avg }}</span>
          </div>
          <div class="sg-metric">
            <span class="sg-metric__label">总抽数</span>
            <span class="sg-metric__value">{{ gachaSummary.total }}</span>
          </div>
          <div class="sg-metric">
            <span class="sg-metric__label">{{ gachaSummary.subRankLabel }}</span>
            <span class="sg-metric__value" :class="gachaSummary.subRankClass">{{ gachaSummary.mid }}</span>
          </div>
          <div class="sg-metric">
            <span class="sg-metric__label">{{ gachaSummary.lowRankLabel }}</span>
            <span class="sg-metric__value" :class="gachaSummary.lowRankClass">{{ gachaSummary.low }}</span>
          </div>
        </div>

        <UiSegmented
          v-model="gachaTab"
          :items="gachaTabs"
          variant="tabs"
          size="sm"
          block
          aria-label="星级记录切换"
        />

        <div class="sg-pity-list">
          <UiPityBar
            v-for="row in pityRows"
            :key="row.label + row.count"
            :label="row.label"
            :count="row.count"
            :max="row.max"
            :tag="row.tag"
            :tag-tone="row.tagTone"
            :is-current="row.isCurrent"
            :rarity="row.rarity"
          />
        </div>

        <div class="sg-gacha-legend">
          <span class="sg-legend-item"><i class="is-early" />≤45% 欧气</span>
          <span class="sg-legend-item"><i class="is-mid" />46–72% 平稳</span>
          <span class="sg-legend-item"><i class="is-late" />≥73% 保底</span>
        </div>
      </UiPanel>
    </main>

    <!-- Live UiDialog verification modal -->
    <UiDialog
      v-model:open="dialogOpen"
      title="确认清除本地缓存"
      subtitle="UiDialog · Centered WinUI 3 Dark Acrylic Modal (Esc 可关闭)"
      width="440px"
    >
      <p class="sg-dialog-copy">
        此操作仅清理本地临时封面与日志索引缓存，不会影响已保存的抽卡历史与游戏本体文件。
      </p>
      <template #footer>
        <UiButton variant="subtle" @click="dialogOpen = false">取消</UiButton>
        <UiButton variant="accent" @click="dialogOpen = false">确认清理</UiButton>
      </template>
    </UiDialog>
  </div>
</template>

<style scoped>
.sg-root {
  position: relative;
  width: 100vw;
  height: 100vh;
  min-height: 660px;
  overflow: hidden;
  display: flex;
  flex-direction: column;
  background-color: var(--ae-bg-base);
  color: var(--ae-text-primary);
  font-family: var(--ae-font-sans);
  box-sizing: border-box;
}

/* Blurred Atmosphere Backdrop */
.sg-backdrop {
  position: absolute;
  inset: 0;
  z-index: 0;
  overflow: hidden;
  pointer-events: none;
}

.sg-backdrop__fallback {
  position: absolute;
  inset: -40px;
  transition: background var(--ae-dur-slow) var(--ae-ease);
}

.sg-backdrop__fallback.is-genshin {
  background:
    radial-gradient(ellipse 68% 62% at 18% 22%, rgba(92, 134, 212, 0.36) 0%, transparent 65%),
    radial-gradient(ellipse 62% 56% at 84% 78%, rgba(132, 114, 210, 0.28) 0%, transparent 64%),
    radial-gradient(ellipse 46% 42% at 54% 44%, rgba(72, 152, 186, 0.18) 0%, transparent 68%),
    #0c1018;
}

.sg-backdrop__fallback.is-endfield {
  background:
    radial-gradient(ellipse 68% 62% at 20% 24%, rgba(202, 156, 62, 0.30) 0%, transparent 65%),
    radial-gradient(ellipse 62% 56% at 82% 76%, rgba(84, 118, 146, 0.26) 0%, transparent 64%),
    radial-gradient(ellipse 48% 44% at 54% 46%, rgba(164, 112, 54, 0.16) 0%, transparent 68%),
    #0c1018;
}

.sg-backdrop__img {
  position: absolute;
  inset: -48px;
  width: calc(100% + 96px);
  height: calc(100% + 96px);
  object-fit: cover;
  filter: var(--ae-blur-atmosphere);
  transform: scale(1.04);
}

.sg-backdrop__scrim {
  position: absolute;
  inset: 0;
  background: radial-gradient(
    ellipse 86% 80% at 50% 35%,
    rgba(12, 16, 24, 0.12) 0%,
    rgba(12, 16, 24, 0.48) 100%
  );
}

/* Top Bar */
.sg-topbar {
  position: relative;
  z-index: 2;
  height: 46px;
  flex-shrink: 0;
  padding: 0 20px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
  background-color: rgba(14, 18, 28, 0.46);
  backdrop-filter: blur(22px) saturate(140%);
  -webkit-backdrop-filter: blur(22px) saturate(140%);
  border-bottom: 1px solid var(--ae-border-subtle);
}

.sg-brand {
  display: inline-flex;
  align-items: center;
  gap: 9px;
}

.sg-brand__ring {
  width: 18px;
  height: 18px;
  border-radius: 50%;
  background: var(--ae-optical-shimmer);
  padding: 2px;
  box-sizing: border-box;
  -webkit-mask:
    radial-gradient(farthest-side, transparent calc(100% - 2.5px), #fff calc(100% - 2px));
  mask:
    radial-gradient(farthest-side, transparent calc(100% - 2.5px), #fff calc(100% - 2px));
}

.sg-brand__name {
  font-size: var(--ae-text-md);
  font-weight: 600;
  letter-spacing: 0.02em;
  color: var(--ae-text-primary);
}

/* Stage Layout */
.sg-stage {
  position: relative;
  z-index: 1;
  flex: 1 1 auto;
  min-height: 0;
  padding: 12px 20px 14px;
  box-sizing: border-box;
  overflow: auto;
}

.sg-stage--tokens {
  display: grid;
  grid-template-columns: 1fr 1.06fr;
  gap: 14px;
  align-items: start;
}

.sg-col {
  display: flex;
  flex-direction: column;
  gap: 10px;
  min-width: 0;
}

.sg-card {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.sg-card--compact {
  padding: 10px 12px;
}

.sg-section-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 10px;
  padding-bottom: 5px;
  border-bottom: 1px solid var(--ae-border-subtle);
}

.sg-section-title {
  font-size: var(--ae-text-sm);
  font-weight: 600;
  color: var(--ae-text-primary);
  letter-spacing: 0.015em;
}

.sg-section-meta {
  font-family: var(--ae-font-mono);
  font-size: var(--ae-text-xs);
  color: var(--ae-text-tertiary);
}

/* Typography Table */
.sg-type-list {
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.sg-type-row {
  display: grid;
  grid-template-columns: 44px 1fr auto;
  align-items: baseline;
  gap: 10px;
}

.sg-type-spec {
  font-family: var(--ae-font-mono);
  font-size: var(--ae-text-xs);
  color: var(--ae-accent);
  font-variant-numeric: tabular-nums;
}

.sg-type-sample {
  color: var(--ae-text-primary);
  line-height: 1.18;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.sg-type-sample.is-mono {
  font-family: var(--ae-font-mono);
  color: var(--ae-text-secondary);
}

.sg-type-token {
  font-family: var(--ae-font-mono);
  font-size: var(--ae-text-xs);
  color: var(--ae-text-tertiary);
}

/* Color Swatches */
.sg-swatches {
  display: grid;
  gap: 6px;
}

.sg-swatches--5 {
  grid-template-columns: repeat(5, minmax(0, 1fr));
}

.sg-swatches--6 {
  grid-template-columns: repeat(6, minmax(0, 1fr));
}

.sg-swatch {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.sg-swatch__chip {
  height: 18px;
  border-radius: 5px;
  border: 1px solid rgba(255, 255, 255, 0.06);
  box-shadow: none;
}

.sg-swatch__name {
  font-size: var(--ae-text-xs);
  font-weight: 600;
  color: var(--ae-text-primary);
  line-height: 1.15;
  white-space: nowrap;
}

.sg-swatch__desc {
  font-size: 10px;
  color: var(--ae-text-tertiary);
  line-height: 1.1;
}

.sg-shimmer-row {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding-top: 1px;
}

.sg-shimmer-label {
  font-family: var(--ae-font-mono);
  font-size: 10.5px;
  color: var(--ae-text-tertiary);
}

.sg-shimmer-bar {
  height: 6px;
  border-radius: var(--ae-r-pill);
  background: var(--ae-optical-shimmer);
}

/* Progress & Badges */
.sg-progress-stack {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.sg-badge-row {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
  padding-top: 1px;
}

/* Buttons & Independent Floating Dock */
.sg-btn-grid {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 7px;
}

.sg-dock-row {
  display: flex;
  align-items: flex-end;
  justify-content: flex-start;
  gap: 12px;
  padding-top: 6px;
  border-top: 1px solid var(--ae-border-subtle);
}

.sg-dock-item {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.sg-dock-group {
  display: flex;
  align-items: center;
  gap: 10px;
  height: 46px;
}

.sg-dock-glass {
  height: 46px;
  background-color: var(--ae-acrylic);
  border-color: rgba(255, 255, 255, 0.08);
  box-shadow: var(--ae-shadow-md);
}

.sg-dock-icon {
  width: 46px;
  height: 46px;
  padding: 0;
}

.sg-dock-icon :deep(svg) {
  width: 17px;
  height: 17px;
}

.sg-dock-primary {
  height: 46px;
  min-width: 156px;
  padding: 0 26px;
  box-shadow: var(--ae-shadow-capsule);
}

.sg-dock-running {
  padding: 0 22px;
  background-color: rgba(16, 21, 32, 0.78);
  border-color: rgba(255, 255, 255, 0.10);
  color: var(--ae-text-primary);
}

.sg-live-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background-color: var(--ae-ok);
  box-shadow: 0 0 8px rgba(70, 184, 129, 0.7);
  flex-shrink: 0;
  animation: ae-pulse-dot 2.2s ease-in-out infinite;
}

.sg-micro-label {
  font-size: var(--ae-text-xs);
  color: var(--ae-text-tertiary);
}

/* Form Showcase */
.sg-form-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 9px;
}

.sg-field {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}

.sg-field--full {
  grid-column: 1 / -1;
}

.sg-field__label {
  font-size: var(--ae-text-xs);
  color: var(--ae-text-secondary);
}

.sg-switch-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding-top: 3px;
}

/* Segmented Row */
.sg-seg-row {
  display: flex;
  align-items: center;
  gap: 14px;
}

.sg-seg-tabs-wrap {
  flex: 1 1 auto;
  min-width: 0;
}

/* ==========================================================================
   Board 2: Composite Real-World Scenes
   ========================================================================== */
.sg-stage--composite {
  display: grid;
  grid-template-columns: 1.32fr 0.88fr;
  gap: 18px;
  align-items: stretch;
  padding: 16px 22px 18px;
}

/* Left: Elevated Centered Settings Acrylic Panel */
.sg-settings-panel {
  display: flex;
  flex-direction: column;
  overflow: hidden;
  min-height: 0;
}

.sg-settings-panel__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 14px 18px;
  border-bottom: 1px solid var(--ae-border-subtle);
  flex-shrink: 0;
}

.sg-settings-panel__title-group {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.sg-settings-panel__title {
  margin: 0;
  font-size: var(--ae-text-xl);
  font-weight: 600;
  color: var(--ae-text-primary);
  line-height: 1.2;
}

.sg-settings-panel__sub {
  font-size: var(--ae-text-xs);
  color: var(--ae-text-tertiary);
}

.sg-settings-panel__body {
  flex: 1 1 auto;
  min-height: 0;
  display: grid;
  grid-template-columns: 184px 1fr;
}

.sg-settings-panel__rail {
  padding: 12px 10px;
  border-right: 1px solid var(--ae-border-subtle);
  background-color: rgba(12, 16, 24, 0.22);
}

.sg-settings-panel__content {
  padding: 16px 20px;
  display: flex;
  flex-direction: column;
  gap: 14px;
  overflow-y: auto;
}

.sg-open-group {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.sg-open-heading {
  margin: 0;
  font-size: var(--ae-text-md);
  font-weight: 600;
  color: var(--ae-text-primary);
}

.sg-open-hint {
  margin: 0;
  font-size: var(--ae-text-sm);
  color: var(--ae-text-tertiary);
}

.sg-open-row-2 {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 10px;
}

.sg-open-divider {
  height: 1px;
  background-color: var(--ae-border-subtle);
}

.sg-open-toggles {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.sg-toggle-line {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
}

.sg-toggle-line__title {
  font-size: var(--ae-text-base);
  color: var(--ae-text-primary);
  font-weight: 500;
}

.sg-toggle-line__desc {
  font-size: var(--ae-text-sm);
  color: var(--ae-text-tertiary);
  margin-top: 2px;
}

.sg-settings-panel__foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 12px 18px;
  border-top: 1px solid var(--ae-border-subtle);
  flex-shrink: 0;
}

.sg-settings-panel__actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

/* Right: Gacha Acrylic Column */
.sg-gacha-col {
  display: flex;
  flex-direction: column;
  gap: 13px;
  min-height: 0;
}

.sg-gacha-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 10px;
}

.sg-gacha-head__title {
  margin: 0;
  font-size: var(--ae-text-xl);
  font-weight: 600;
  color: var(--ae-text-primary);
  line-height: 1.2;
}

.sg-gacha-head__sub {
  margin: 3px 0 0;
  font-size: var(--ae-text-xs);
  color: var(--ae-text-tertiary);
  font-family: var(--ae-font-mono);
}

.sg-gacha-metrics {
  display: grid;
  grid-template-columns: repeat(4, 1fr);
  gap: 8px;
  padding: 10px 0;
  border-top: 1px solid var(--ae-border-subtle);
  border-bottom: 1px solid var(--ae-border-subtle);
}

.sg-metric {
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.sg-metric__label {
  font-size: var(--ae-text-xs);
  color: var(--ae-text-tertiary);
}

.sg-metric__value {
  font-family: var(--ae-font-mono);
  font-size: var(--ae-text-xl);
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  line-height: 1.1;
  color: var(--ae-text-primary);
}

.sg-metric__value.is-rank-6 {
  color: var(--ae-rank-6);
}

.sg-metric__value.is-rank-5 {
  color: var(--ae-rank-5);
}

.sg-metric__value.is-rank-4 {
  color: var(--ae-rank-4);
}

.sg-metric__value.is-rank-3 {
  color: var(--ae-rank-3);
}

.sg-pity-list {
  display: flex;
  flex-direction: column;
  gap: 5px;
  flex: 1 1 auto;
  min-height: 0;
}

.sg-gacha-legend {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 14px;
  padding-top: 4px;
  border-top: 1px solid var(--ae-border-subtle);
}

.sg-legend-item {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: var(--ae-text-xs);
  color: var(--ae-text-tertiary);
}

.sg-legend-item i {
  display: inline-block;
  width: 8px;
  height: 8px;
  border-radius: 3px;
}

.sg-legend-item i.is-early {
  background-color: var(--ae-pity-early);
}
.sg-legend-item i.is-mid {
  background-color: var(--ae-pity-mid);
}
.sg-legend-item i.is-late {
  background-color: var(--ae-pity-late);
}

.sg-dialog-copy {
  margin: 0;
  font-size: var(--ae-text-base);
  line-height: 1.55;
  color: var(--ae-text-secondary);
}
</style>
