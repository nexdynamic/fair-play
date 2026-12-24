import { describe, expect, it } from "vitest"
import { paletteFromPixels } from "@/lib/palette/extract"
import { contrast, parseOklch } from "@/lib/theme/color"
import { COVERS } from "@/test/covers"
import { paletteOfArt, STORY, storyPalette } from "./palette"

const colour = (value = "") => {
  const parsed = parseOklch(value)
  if (!parsed) throw new Error(`not a colour: ${value}`)
  return parsed
}
const fromCover = (pixels: Uint8ClampedArray) => {
  const art = paletteFromPixels(pixels)
  if (!art) throw new Error("no palette")
  return paletteOfArt(art)
}

describe("story palettes from covers", () => {
  const covers = Object.entries(COVERS).filter(([name]) => name !== "transparent")

  it.each(covers)("keeps white and LED ink readable on every light of %s", (_name, pixels) => {
    const palette = fromCover(pixels)
    const white = { l: 1, c: 0, h: 0 }
    const ink = colour(palette.ink)
    for (const ground of [palette.ground, palette.glow, palette.fill]) {
      expect(contrast(white, colour(ground))).toBeGreaterThan(6)
      expect(contrast(ink, colour(ground))).toBeGreaterThan(4.5)
    }
  })

  it("follows the cover's hue", () => {
    const hue = (pixels: Uint8ClampedArray) => colour(fromCover(pixels).ground).h
    expect(hue(COVERS.warmOrange)).toBeLessThan(90)
    expect(hue(COVERS.coolBlue)).toBeGreaterThan(220)
  })

  it("leaves a story palette as it is", () => {
    expect(storyPalette(STORY.rose)).toBe(STORY.rose)
  })
})
