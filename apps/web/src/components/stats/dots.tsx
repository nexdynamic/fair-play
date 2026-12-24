/**
 * Dot-matrix charts and lettering for stats. One canvas lights round dots at
 * three levels (off, dim, lit) or in a colour, like the vibe cards' LED
 * panels, and shares their animation loop.
 */
import { cn } from "cn"
import { useReducedMotion } from "motion/react"
import { useEffect, useLayoutEffect, useMemo, useRef } from "react"
import { onFrame } from "@/components/vibes/led"

export type Lit = 0 | 1 | 2 | string

/** Cells of empty margin drawn around the grid for glow to fade into. */
const BLEED = 1

/** 0..1 over `duration` seconds after `delay`, easing out. */
export const grow = (t: number, delay = 0, duration = 0.9) => {
  const x = Math.min(1, Math.max(0, (t - delay) / duration))
  return 1 - (1 - x) ** 3
}

/** A dot that dips for a moment now and then, so lit panels feel alive. */
const twinkle = (col: number, row: number, t: number) =>
  ((Math.imul(col, 73856093) ^ Math.imul(row, 19349663) ^ Math.imul(Math.floor(t * 3), 83492791)) >>> 0) % 61 === 0

interface FieldProps {
  cols: number
  rows: number
  /** Level of one dot at time t (seconds since it appeared). */
  at: (col: number, row: number, t: number) => Lit
  ink: string
  dim: string
  glow?: boolean
  /** Pixels per dot; fills the width when left out. */
  size?: number
  className?: string
}

export function DotField({ cols, rows, at, ink, dim, glow = true, size, className }: FieldProps) {
  const canvas = useRef<HTMLCanvasElement>(null)
  const still = !!useReducedMotion()
  const atRef = useRef(at)
  useLayoutEffect(() => { atRef.current = at })

  useEffect(() => {
    const element = canvas.current
    const ctx = element?.getContext("2d")
    if (!element || !ctx) return
    let width = 0
    let height = 0
    const start = performance.now()
    const paint = (t: number) => {
      ctx.clearRect(0, 0, width, height)
      // One cell of bleed on every side, so glow fades out instead of meeting the canvas edge.
      const cell = width / (cols + BLEED * 2)
      const radius = cell * 0.36
      const off = new Path2D()
      const half = new Path2D()
      const lit = new Path2D()
      const coloured = new Map<string, Path2D>()
      for (let row = 0; row < rows; row++) {
        for (let col = 0; col < cols; col++) {
          const level = atRef.current(col, row, t)
          let path: Path2D
          if (level === 0) path = off
          else if (level === 1) path = half
          else if (level === 2) path = lit
          else {
            path = coloured.get(level) ?? new Path2D()
            coloured.set(level, path)
          }
          const x = (col + BLEED + 0.5) * cell
          const y = (row + BLEED + 0.5) * cell
          path.moveTo(x + radius, y)
          path.arc(x, y, radius, 0, Math.PI * 2)
        }
      }
      ctx.fillStyle = dim
      ctx.globalAlpha = 0.18
      ctx.fill(off)
      ctx.globalAlpha = 0.9
      ctx.fill(half)
      ctx.globalAlpha = 1
      if (glow) ctx.shadowBlur = cell * 0.7
      ctx.fillStyle = ink
      ctx.shadowColor = ink
      ctx.fill(lit)
      coloured.forEach((path, colour) => {
        ctx.fillStyle = colour
        ctx.shadowColor = colour
        ctx.fill(path)
      })
      ctx.shadowBlur = 0
    }
    const resize = new ResizeObserver(([entry]) => {
      const ratio = Math.min(window.devicePixelRatio || 1, 2)
      width = Math.round(entry.contentRect.width * ratio)
      height = Math.round(entry.contentRect.height * ratio)
      element.width = width
      element.height = height
      if (width && height) paint(still ? 60 : (performance.now() - start) / 1000)
    })
    resize.observe(element)
    if (still) return () => resize.disconnect()
    const stop = onFrame((now) => { if (width && height) paint((now - start) / 1000) })
    return () => {
      stop()
      resize.disconnect()
    }
  }, [cols, rows, ink, dim, glow, still])

  return (
    <span aria-hidden="true" className={cn("relative block", className)} style={{ aspectRatio: `${cols} / ${rows}`, width: size ? cols * size : "100%", maxWidth: "100%" }}>
      <canvas ref={canvas} className="pointer-events-none absolute"
        style={{
          left: `${(-BLEED / cols) * 100}%`, width: `${((cols + BLEED * 2) / cols) * 100}%`,
          top: `${(-BLEED / rows) * 100}%`, height: `${((rows + BLEED * 2) / rows) * 100}%`,
        }} />
    </span>
  )
}

// A 5×7 LED font: seven rows of five bits per glyph.
const FONT: Record<string, string> = {
  "0": "01110 10001 10011 10101 11001 10001 01110", "1": "00100 01100 00100 00100 00100 00100 01110",
  "2": "01110 10001 00001 00010 00100 01000 11111", "3": "11111 00010 00100 00010 00001 10001 01110",
  "4": "00010 00110 01010 10010 11111 00010 00010", "5": "11111 10000 11110 00001 00001 10001 01110",
  "6": "00110 01000 10000 11110 10001 10001 01110", "7": "11111 00001 00010 00100 01000 01000 01000",
  "8": "01110 10001 10001 01110 10001 10001 01110", "9": "01110 10001 10001 01111 00001 00010 01100",
  A: "01110 10001 10001 11111 10001 10001 10001", B: "11110 10001 10001 11110 10001 10001 11110",
  C: "01110 10001 10000 10000 10000 10001 01110", D: "11100 10010 10001 10001 10001 10010 11100",
  E: "11111 10000 10000 11110 10000 10000 11111", F: "11111 10000 10000 11110 10000 10000 10000",
  G: "01110 10001 10000 10111 10001 10001 01111", H: "10001 10001 10001 11111 10001 10001 10001",
  I: "01110 00100 00100 00100 00100 00100 01110", J: "00111 00010 00010 00010 00010 10010 01100",
  K: "10001 10010 10100 11000 10100 10010 10001", L: "10000 10000 10000 10000 10000 10000 11111",
  M: "10001 11011 10101 10101 10001 10001 10001", N: "10001 10001 11001 10101 10011 10001 10001",
  O: "01110 10001 10001 10001 10001 10001 01110", P: "11110 10001 10001 11110 10000 10000 10000",
  Q: "01110 10001 10001 10001 10101 10010 01101", R: "11110 10001 10001 11110 10100 10010 10001",
  S: "01111 10000 10000 01110 00001 00001 11110", T: "11111 00100 00100 00100 00100 00100 00100",
  U: "10001 10001 10001 10001 10001 10001 01110", V: "10001 10001 10001 10001 10001 01010 00100",
  W: "10001 10001 10001 10101 10101 10101 01010", X: "10001 10001 01010 00100 01010 10001 10001",
  Y: "10001 10001 01010 00100 00100 00100 00100", Z: "11111 00001 00010 00100 01000 10000 11111",
  "%": "11000 11001 00010 00100 01000 10011 00011", "+": "00000 00100 00100 11111 00100 00100 00000",
  "-": "00000 00000 00000 11111 00000 00000 00000", ".": "00000 00000 00000 00000 00000 01100 01100",
  ":": "00000 01100 01100 00000 01100 01100 00000", "!": "00100 00100 00100 00100 00100 00000 00100",
  "?": "01110 10001 00001 00010 00100 00000 00100", "/": "00001 00010 00010 00100 01000 01000 10000",
  "'": "00100 00100 01000 00000 00000 00000 00000", " ": "00000 00000 00000 00000 00000 00000 00000",
}

function bitmapOf(text: string, pad: number): boolean[][] {
  const lines = text.toUpperCase().split("\n")
  const width = Math.max(...lines.map((line) => line.length * 6 - 1)) + pad * 2
  const height = lines.length * 9 - 2 + pad * 2
  const grid = Array.from({ length: height }, () => Array<boolean>(width).fill(false))
  lines.forEach((line, l) => {
    const left = pad + Math.floor((width - pad * 2 - (line.length * 6 - 1)) / 2)
    ;[...line].forEach((char, i) => {
      const rows = (FONT[char] ?? FONT[" "]).split(" ")
      rows.forEach((bits, r) => [...bits].forEach((bit, c) => {
        if (bit === "1") grid[pad + l * 9 + r][left + i * 6 + c] = true
      }))
    })
  })
  return grid
}

/** Text spelled in LED dots, sweeping on from the left. Lines split on "\n". Only the letters' own dots are drawn: an unlit grid behind them muddies the shapes. */
export function DotText({ text, ink, dim, pad = 1, delay = 0.15, size, className }: { text: string; ink: string; dim: string; pad?: number; delay?: number; size?: number; className?: string }) {
  const bitmap = useMemo(() => bitmapOf(text, pad), [text, pad])
  const cols = bitmap[0].length
  return (
    <>
      <span className="sr-only">{text.replaceAll("\n", " ")}</span>
      <DotField cols={cols} rows={bitmap.length} ink={ink} dim={dim} size={size} className={className}
        at={(col, row, t) => {
          if (!bitmap[row][col]) return "transparent"
          const on = delay + (col / cols) * 0.7
          if (t < on) return "transparent"
          if (t < on + 0.12) return 1
          return twinkle(col, row, t) ? 1 : 2
        }} />
    </>
  )
}

/** Vertical bars that rise in turn; `colors` paints each bar, `highlight` picks bars out in `accent`. */
export function DotBars({ values, rows = 14, bar = 2, gap = 1, ink, dim, accent, highlight = [], colors, delay = 0.2 }: {
  values: number[]; rows?: number; bar?: number; gap?: number; ink: string; dim: string; accent?: string; highlight?: number[]; colors?: string[]; delay?: number
}) {
  const max = Math.max(1, ...values)
  const step = bar + gap
  return (
    <DotField cols={values.length * step - gap} rows={rows} ink={ink} dim={dim}
      at={(col, row, t) => {
        if (col % step >= bar) return 0
        const i = Math.floor(col / step)
        const height = Math.round((values[i] / max) * rows * grow(t, delay + i * 0.05))
        const fromBottom = rows - row
        if (fromBottom > height) return 0
        if (colors) return colors[i]
        if (accent && highlight.includes(i)) return accent
        return fromBottom === height ? 2 : 1
      }} />
  )
}

/** A single row of dots filled to `value / max`. */
export function DotMeter({ value, max, cols = 32, ink, dim, delay = 0.3 }: { value: number; max: number; cols?: number; ink: string; dim: string; delay?: number }) {
  return (
    <DotField cols={cols} rows={1} ink={ink} dim={dim} glow={false}
      at={(col, _row, t) => {
        const filled = Math.round((Math.min(value, max) / Math.max(max, 1)) * cols * grow(t, delay))
        return col < filled ? (col === filled - 1 ? 2 : 1) : 0
      }} />
  )
}

/** Dots shared out between parts by size, filling in reading order. */
export function Waffle({ parts, cols = 10, rows = 10, dim, ink = "#fff", delay = 0.2 }: { parts: { value: number; color: string }[]; cols?: number; rows?: number; dim: string; ink?: string; delay?: number }) {
  const total = Math.max(1, parts.reduce((sum, part) => sum + part.value, 0))
  return (
    <DotField cols={cols} rows={rows} ink={ink} dim={dim}
      at={(col, row, t) => {
        const i = row * cols + col
        const share = (i + 0.5) / (cols * rows)
        if (share > grow(t, delay, 1.4)) return 0
        let run = 0
        for (const part of parts) {
          run += part.value / total
          if (share <= run) return part.color
        }
        return 0
      }} />
  )
}

/** A ring of dots lit clockwise from the top to `share`. */
export function DotRing({ share, ink, dim, size = 25 }: { share: number; ink: string; dim: string; size?: number }) {
  const centre = (size - 1) / 2
  return (
    <DotField cols={size} rows={size} ink={ink} dim={dim}
      at={(col, row, t) => {
        const d = Math.hypot(col - centre, row - centre)
        if (d < centre - 2.6 || d > centre + 0.4) return 0
        const turn = (Math.atan2(col - centre, centre - row) / (Math.PI * 2) + 1) % 1
        return turn < share * grow(t, 0.2, 1.4) ? 2 : 1
      }} />
  )
}

/** Two circles of dots that drift together; the overlap lights white. */
export function DotVenn({ a, b, overlap = 0.38, dim }: { a: string; b: string; overlap?: number; dim: string }) {
  const cols = 36
  const rows = 19
  return (
    <DotField cols={cols} rows={rows} ink="#fff" dim={dim}
      at={(col, row, t) => {
        const g = grow(t, 0.2, 1.4)
        const radius = 8
        const reach = radius * 2 * (1 - overlap)
        const left = cols / 2 - (reach / 2) * g - 10 * (1 - g)
        const right = cols / 2 + (reach / 2) * g + 10 * (1 - g)
        const inA = Math.hypot(col + 0.5 - left, row + 0.5 - rows / 2) < radius
        const inB = Math.hypot(col + 0.5 - right, row + 0.5 - rows / 2) < radius
        if (inA && inB) return 2
        if (inA) return a
        if (inB) return b
        return 0
      }} />
  )
}

const HEART = ["0110110", "1111111", "1111111", "0111110", "0011100", "0001000"]

/** A heart of dots that beats twice, rests, and beats again. */
export function DotHeart({ ink, shine, dim, scale = 3 }: { ink: string; shine: string; dim: string; scale?: number }) {
  const cols = 7 * scale + 4
  const rows = 6 * scale + 4
  return (
    <DotField cols={cols} rows={rows} ink={ink} dim={dim}
      at={(col, row, t) => {
        const beat = t % 1.6
        const pulse = Math.exp(-((beat - 0.15) ** 2) / 0.006) + 0.6 * Math.exp(-((beat - 0.42) ** 2) / 0.008)
        const size = (0.88 + pulse * 0.14) * grow(t, 0.1, 0.7)
        if (size <= 0) return 0
        const x = (col + 0.5 - cols / 2) / (scale * size) + 3.5
        const y = (row + 0.5 - rows / 2) / (scale * size) + 3
        if (x < 0 || y < 0 || HEART[Math.floor(y)]?.[Math.floor(x)] !== "1") return 0
        return (col + row) / (cols + rows) < 0.34 + pulse * 0.12 ? shine : ink
      }} />
  )
}

/** Days as dots, a row a week from Monday; busier days burn brighter. `offset` is the first day's weekday. */
export function DotDays({ counts, offset, ink, dim, best }: { counts: number[]; offset: number; ink: string; dim: string; best: string }) {
  const max = Math.max(1, ...counts)
  const weeks = Math.ceil((counts.length + offset) / 7)
  // Each day is a 3×3 block with a dot between blocks.
  return (
    <DotField cols={7 * 4 - 1} rows={weeks * 4 - 1} ink={ink} dim={dim}
      at={(col, row, t) => {
        if (col % 4 === 3 || row % 4 === 3) return "transparent"
        const day = Math.floor(row / 4) * 7 + Math.floor(col / 4) - offset
        if (day < 0 || day >= counts.length) return "transparent"
        const count = counts[day]
        if (!count || t < 0.2 + day * 0.03) return 0
        if (count === max) return best
        // Fill the block from the middle out as the day gets busier.
        const ring = Math.abs(col % 4 - 1) + Math.abs(row % 4 - 1)
        return ring <= Math.ceil((count / max) * 3) - 1 ? 2 : 1
      }} />
  )
}
