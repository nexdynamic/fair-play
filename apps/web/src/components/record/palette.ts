/**
 * Track Record's own colours: deep grounds with a second hue of light falling
 * across them. A card showing a cover takes its colours from that cover
 * instead, sampled the way the player's room is.
 */
import { useEffect, useState } from "react"
import { loadImage } from "@/hooks/use-artwork"
import { extractPalette, isNeutral, paletteCache, rankedPicks, type ArtworkPalette } from "@/lib/palette/extract"
import { clamp, formatOklch } from "@/lib/theme/color"
import { PALETTES, type Look, type Palette } from "@/components/vibes/led"

export interface StoryPalette extends Palette {
  /** Light falling across the ground from the top right. */
  glow: string
  /** A quieter second light from the bottom left, for a cover's colours. */
  fill?: string
}

export const STORY: Record<keyof typeof PALETTES, StoryPalette> = {
  ice: { ground: "#04112C", glow: "#2FA8D8", ink: "#D3E8FF", dim: "#4C7AC7" },
  rose: { ground: "#260412", glow: "#E8593F", ink: "#FFC6D2", dim: "#BC4470" },
  moss: { ground: "#03170F", glow: "#7FAE2C", ink: "#D3F8B4", dim: "#34936A" },
  amber: { ground: "#240903", glow: "#E88A1A", ink: "#FFDC8C", dim: "#BA5C28" },
  violet: { ground: "#140733", glow: "#C43C98", ink: "#E8D2FF", dim: "#8152D6" },
  teal: { ground: "#031716", glow: "#1FA0A8", ink: "#B0F6E2", dim: "#22907F" },
  coral: { ground: "#260706", glow: "#E8702A", ink: "#FFC8AA", dim: "#C65038" },
  chalk: { ground: "#0F0E2B", glow: "#6E58D6", ink: "#F4F0FF", dim: "#6A62B8" },
  gold: { ground: "#1A072C", glow: "#D0732E", ink: "#FFE486", dim: "#9156B8" },
  cyan: { ground: "#021424", glow: "#16A3A8", ink: "#AEF4FF", dim: "#2184B0" },
  lime: { ground: "#031619", glow: "#6A9E2A", ink: "#E0FB88", dim: "#3F8E6A" },
  magenta: { ground: "#220520", glow: "#E0486E", ink: "#FFC4F1", dim: "#AE46A2" },
  sky: { ground: "#060E33", glow: "#6A4FE0", ink: "#CBDBFF", dim: "#5069D2" },
  peach: { ground: "#220813", glow: "#E8843F", ink: "#FFDFC4", dim: "#BC6472" },
}

const names = Object.keys(PALETTES) as (keyof typeof PALETTES)[]

/** A palette in the story's colours; one that is already comes back as it is. */
export function storyPalette(palette: Palette | StoryPalette): StoryPalette {
  if ("glow" in palette) return palette
  const name = names.find((key) => PALETTES[key].ink === palette.ink)
  return name ? STORY[name] : { ...palette, glow: palette.dim }
}

/** A vibe's look in the story's colours. */
export const storyLook = (look: Look): Look & { palette: StoryPalette } => ({ ...look, palette: storyPalette(look.palette) })

/** The light across a ground, for a layer over it. */
export const glowOf = (palette: StoryPalette) => [
  // A cover's lights are already the room's deep tones, so they need no thinning.
  `radial-gradient(120% 60% at 100% 0%, color-mix(in oklab, ${palette.glow} ${palette.fill ? 95 : 46}%, transparent), transparent 80%)`,
  ...(palette.fill ? [`radial-gradient(120% 55% at 0% 100%, color-mix(in oklab, ${palette.fill} 75%, transparent), transparent 85%)`] : []),
].join(", ")

/** A cover's own colours as a story palette: the room's pools for light, a deep ground, bright and dim dots. */
export function paletteOfArt({ clusters, room }: ArtworkPalette): StoryPalette {
  const [lead, second] = rankedPicks(clusters)
  const neutral = isNeutral(clusters)
  const chroma = (c: number, most: number) => (neutral ? Math.min(c, 0.012) : clamp(c, Math.min(0.04, most), most))
  return {
    ground: formatOklch(0.185, chroma(lead.C * 0.6, 0.08), lead.h),
    glow: room.pools[0].solid,
    fill: room.pools[1].solid,
    ink: formatOklch(0.92, chroma(second.C * 0.6, 0.075), second.h),
    dim: formatOklch(0.52, chroma(lead.C, 0.14), lead.h),
  }
}

const sampled = (src?: string) => {
  const found = src ? paletteCache.get(src) : undefined
  return found ? paletteOfArt(found) : null
}

/** Load and sample a cover ahead of its card, so the card opens in its colours. */
export const sampleArt = (src: string) => loadImage(src).then((img) => { extractPalette(img, src) }, () => {})

export type Tint = (src: string | undefined, fallback: Palette) => StoryPalette

/** Colours by cover for these covers, updating as they load. A cover that can't be read keeps the fallback. */
export function useTint(srcs: string[]): Tint {
  const [, setLoaded] = useState(0)
  const key = srcs.join("\n")
  useEffect(() => {
    let live = true
    for (const src of key ? key.split("\n") : []) {
      if (!paletteCache.has(src)) void sampleArt(src).then(() => { if (live) setLoaded((n) => n + 1) })
    }
    return () => { live = false }
  }, [key])
  return (src, fallback) => sampled(src) ?? storyPalette(fallback)
}
