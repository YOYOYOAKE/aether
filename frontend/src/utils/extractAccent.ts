export interface AccentPalette {
  hex: string        // --ae-accent
  hoverHex: string   // --ae-accent-hover
  pressedHex: string // --ae-accent-pressed
  inkHex: string     // --ae-accent-ink (#0f1522)
  softRgba: string   // --ae-accent-soft (rgba(..., 0.16))
  hue: number        // 0..360
  isFallback: boolean
}

const DEFAULT_FALLBACK_HEX = '#9bb7e8'
const ACCENT_INK_HEX = '#0f1522'
const SAMPLE_SIZE = 48
const HUE_BUCKETS = 24
const MIN_CHROMATIC_WEIGHT = 1.5

const paletteCache = new Map<string, AccentPalette>()

function clamp(value: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, value))
}

function rgbToHex(r: number, g: number, b: number): string {
  const toByte = (v: number) => clamp(Math.round(v), 0, 255).toString(16).padStart(2, '0')
  return `#${toByte(r)}${toByte(g)}${toByte(b)}`
}

function hexToRgb(hex: string): [number, number, number] {
  const cleaned = hex.trim().replace(/^#/, '')
  const full =
    cleaned.length === 3
      ? cleaned
          .split('')
          .map((ch) => ch + ch)
          .join('')
      : cleaned
  if (!/^[0-9a-fA-F]{6}$/.test(full)) {
    return [155, 183, 232] // #9bb7e8
  }
  return [
    parseInt(full.slice(0, 2), 16),
    parseInt(full.slice(2, 4), 16),
    parseInt(full.slice(4, 6), 16),
  ]
}

function rgbToHsl(r255: number, g255: number, b255: number): [number, number, number] {
  const r = r255 / 255
  const g = g255 / 255
  const b = b255 / 255

  const max = Math.max(r, g, b)
  const min = Math.min(r, g, b)
  const l = (max + min) / 2

  if (max === min) {
    return [0, 0, l]
  }

  const d = max - min
  const s = l > 0.5 ? d / (2 - max - min) : d / (max + min)

  let h = 0
  switch (max) {
    case r:
      h = (g - b) / d + (g < b ? 6 : 0)
      break
    case g:
      h = (b - r) / d + 2
      break
    default:
      h = (r - g) / d + 4
      break
  }

  return [h * 60, s, l]
}

function hslToRgb(hDeg: number, s: number, l: number): [number, number, number] {
  const h = (((hDeg % 360) + 360) % 360) / 360
  if (s === 0) {
    const v = Math.round(l * 255)
    return [v, v, v]
  }

  const q = l < 0.5 ? l * (1 + s) : l + s - l * s
  const p = 2 * l - q

  const hue2rgb = (t: number) => {
    let tt = t
    if (tt < 0) tt += 1
    if (tt > 1) tt -= 1
    if (tt < 1 / 6) return p + (q - p) * 6 * tt
    if (tt < 1 / 2) return q
    if (tt < 2 / 3) return p + (q - p) * (2 / 3 - tt) * 6
    return p
  }

  return [
    Math.round(hue2rgb(h + 1 / 3) * 255),
    Math.round(hue2rgb(h) * 255),
    Math.round(hue2rgb(h - 1 / 3) * 255),
  ]
}

function buildPaletteFromHsl(hue: number, s: number, l: number, isFallback: boolean): AccentPalette {
  const normalizedHue = ((hue % 360) + 360) % 360
  const [r, g, b] = hslToRgb(normalizedHue, s, l)
  const [hr, hg, hb] = hslToRgb(normalizedHue, s, clamp(l + 0.06, 0, 1))
  const [pr, pg, pb] = hslToRgb(normalizedHue, s, clamp(l - 0.06, 0, 1))

  return {
    hex: rgbToHex(r, g, b),
    hoverHex: rgbToHex(hr, hg, hb),
    pressedHex: rgbToHex(pr, pg, pb),
    inkHex: ACCENT_INK_HEX,
    softRgba: `rgba(${r}, ${g}, ${b}, 0.16)`,
    hue: Math.round(normalizedHue),
    isFallback,
  }
}

export function createFallbackPalette(fallbackHex: string = DEFAULT_FALLBACK_HEX): AccentPalette {
  const [r, g, b] = hexToRgb(fallbackHex)
  const [h, s, l] = rgbToHsl(r, g, b)
  const [hr, hg, hb] = hslToRgb(h, s, clamp(l + 0.06, 0, 1))
  const [pr, pg, pb] = hslToRgb(h, s, clamp(l - 0.06, 0, 1))

  return {
    hex: rgbToHex(r, g, b),
    hoverHex: rgbToHex(hr, hg, hb),
    pressedHex: rgbToHex(pr, pg, pb),
    inkHex: ACCENT_INK_HEX,
    softRgba: `rgba(${r}, ${g}, ${b}, 0.16)`,
    hue: Math.round(((h % 360) + 360) % 360),
    isFallback: true,
  }
}

function loadImage(src: string): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    const img = new Image()
    if (!src.startsWith('data:')) {
      img.crossOrigin = 'anonymous'
    }
    img.decoding = 'async'
    img.onload = () => resolve(img)
    img.onerror = () => reject(new Error(`Failed to load image: ${src}`))
    img.src = src
  })
}

interface HueBucket {
  weight: number
  sinSum: number
  cosSum: number
  satSum: number
}

function extractPaletteFromPixels(data: Uint8ClampedArray, fallbackHex: string): AccentPalette {
  const buckets: HueBucket[] = Array.from({ length: HUE_BUCKETS }, () => ({
    weight: 0,
    sinSum: 0,
    cosSum: 0,
    satSum: 0,
  }))

  for (let i = 0; i < data.length; i += 4) {
    const alpha = data[i + 3] ?? 0
    if (alpha < 128) continue

    const r = data[i] ?? 0
    const g = data[i + 1] ?? 0
    const b = data[i + 2] ?? 0

    const [h, s, l] = rgbToHsl(r, g, b)
    if (s < 0.18 || l < 0.18 || l > 0.84) continue

    const lumWeight = 1 - Math.abs(l - 0.5) * 1.35
    if (lumWeight <= 0) continue

    const weight = Math.pow(s, 1.4) * lumWeight
    const bucketIdx = Math.floor((((h % 360) + 360) % 360) / 15) % HUE_BUCKETS
    const bucket = buckets[bucketIdx]
    if (!bucket) continue

    const rad = (h * Math.PI) / 180
    bucket.weight += weight
    bucket.sinSum += Math.sin(rad) * weight
    bucket.cosSum += Math.cos(rad) * weight
    bucket.satSum += s * weight
  }

  let winner: HueBucket | null = null
  for (const bucket of buckets) {
    if (!winner || bucket.weight > winner.weight) {
      winner = bucket
    }
  }

  if (!winner || winner.weight < MIN_CHROMATIC_WEIGHT) {
    return createFallbackPalette(fallbackHex)
  }

  let meanHue = (Math.atan2(winner.sinSum, winner.cosSum) * 180) / Math.PI
  if (meanHue < 0) meanHue += 360

  const avgSat = winner.satSum / winner.weight
  const normalizedS = clamp(avgSat * 0.85, 0.36, 0.56)
  const normalizedL = clamp(0.71 + (normalizedS < 0.42 ? 0.03 : 0), 0.68, 0.75)

  return buildPaletteFromHsl(meanHue, normalizedS, normalizedL, false)
}

export async function extractAccentFromImage(
  src: string,
  fallbackHex: string = DEFAULT_FALLBACK_HEX,
): Promise<AccentPalette> {
  const trimmed = src.trim()
  if (!trimmed) {
    return createFallbackPalette(fallbackHex)
  }

  const cacheKey = `${trimmed}|${fallbackHex}`
  const cached = paletteCache.get(cacheKey)
  if (cached) {
    return cached
  }

  try {
    const img = await loadImage(trimmed)
    const canvas = document.createElement('canvas')
    canvas.width = SAMPLE_SIZE
    canvas.height = SAMPLE_SIZE
    const ctx = canvas.getContext('2d', { willReadFrequently: true })
    if (!ctx) {
      return createFallbackPalette(fallbackHex)
    }

    ctx.drawImage(img, 0, 0, SAMPLE_SIZE, SAMPLE_SIZE)
    const { data } = ctx.getImageData(0, 0, SAMPLE_SIZE, SAMPLE_SIZE)
    const palette = extractPaletteFromPixels(data, fallbackHex)
    paletteCache.set(cacheKey, palette)
    return palette
  } catch {
    return createFallbackPalette(fallbackHex)
  }
}

export function applyAccentPalette(
  palette: AccentPalette,
  target: HTMLElement = document.documentElement,
): void {
  const [r, g, b] = hexToRgb(palette.hex)
  target.style.setProperty('--ae-accent', palette.hex)
  target.style.setProperty('--ae-accent-hover', palette.hoverHex)
  target.style.setProperty('--ae-accent-pressed', palette.pressedHex)
  target.style.setProperty('--ae-accent-ink', palette.inkHex)
  target.style.setProperty('--ae-accent-soft', palette.softRgba)
  target.style.setProperty('--ae-accent-border', `rgba(${r}, ${g}, ${b}, 0.36)`)
}
