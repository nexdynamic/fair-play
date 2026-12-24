/**
 * Track Record's card pieces: the card itself (an LED palette's ground, with
 * a vibe panel or a cover behind it), staged entrances, and the type and
 * small charts the cards share.
 */
import { cn } from "cn"
import { m, useReducedMotion } from "motion/react"
import type { ReactNode } from "react"
import { Art } from "@/components/library/parts"
import { ServiceIcon } from "@/components/brand/service-icon"
import { DotMeter, DotText } from "@/components/stats/dots"
import { LedMatrix } from "@/components/vibes/LedMatrix"
import type { Look, Palette } from "@/components/vibes/led"
import { glowOf, storyLook, storyPalette } from "./palette"

/** Content that settles into place a beat after the card arrives. */
export function Rise({ children, delay = 0, className }: { children: ReactNode; delay?: number; className?: string }) {
  const still = useReducedMotion()
  return (
    <m.div className={className} initial={{ opacity: 0, y: still ? 0 : 14 }} animate={{ opacity: 1, y: 0 }}
      transition={{ type: "spring", duration: 0.6, bounce: 0, delay }}>
      {children}
    </m.div>
  )
}

export const Label = ({ children, className }: { children: ReactNode; className?: string }) =>
  <p className={cn("text-sm text-white/80", className)}>{children}</p>

export const Title = ({ children, className }: { children: ReactNode; className?: string }) =>
  <h3 className={cn("font-heading text-[clamp(1.75rem,4.6cqh,2.6rem)] -mb-[0.14em] pb-[0.14em] text-balance [overflow-wrap:anywhere]", className, "leading-[1.04]")}>{children}</h3>

export const Body = ({ children, className }: { children: ReactNode; className?: string }) =>
  <p className={cn("mt-3 text-[1.0625rem] leading-snug text-pretty text-white/80", className)}>{children}</p>

export const Note = ({ children, className }: { children: ReactNode; className?: string }) =>
  <p className={cn("border-t border-white/12 pt-4 text-sm text-pretty text-white/80", className)}>{children}</p>

export function Stat({ value, label }: { value: ReactNode; label: string }) {
  return (
    <div className="min-w-0">
      <p className="line-clamp-2 pb-[0.14em] font-heading text-[1.625rem] leading-[1.04] text-balance tabular-nums">{value}</p>
      <p className="mt-0.5 text-[0.8125rem] text-white/70">{label}</p>
    </div>
  )
}

/**
 * One story card. `led` runs a vibe LED panel down from the top, over most of
 * the card or as a band; `image` sets a cover there. Both have gone completely
 * by the time the words start, and are dimmed behind the label.
 */
export function Card({ palette: given, panel, led = "tall", energy = 0.45, image, children }: {
  palette: Palette; panel?: Look; led?: "tall" | "band"; energy?: number; image?: string; children: ReactNode
}) {
  const still = !!useReducedMotion()
  const palette = storyPalette(given)
  return (
    <div className="relative isolate flex size-full flex-col overflow-hidden text-white sm:rounded-[1.75rem] shadow-[0_30px_80px_-30px_rgb(0_0_0/0.9)] [container-type:size]"
      style={{ background: palette.ground }}>
      <span className="absolute inset-0 -z-2" style={{ background: glowOf(palette) }} />
      {image && (
        <span className="absolute inset-x-0 top-0 -z-1 aspect-square [mask:linear-gradient(to_bottom,black_40%,transparent_86%)]">
          <Art src={image} title="" className="size-full text-[0px]" />
          <span className="absolute inset-0 bg-linear-to-b from-black/55 to-transparent to-35%" />
        </span>
      )}
      {panel && (
        <LedMatrix look={storyLook(panel)} energy={energy} still={still} cols={26}
          className={cn("absolute inset-x-0 top-0 -z-1 w-full",
            led === "tall" ? "h-[56%] [mask:linear-gradient(to_bottom,rgb(0_0_0/0.08)_16%,black_36%,black_45%,transparent_96%)]"
              : "h-[36%] [mask:linear-gradient(to_bottom,rgb(0_0_0/0.08)_26%,black_52%,transparent_96%)]")} />
      )}
      <div className="flex min-h-0 flex-1 flex-col p-[clamp(1.25rem,4cqw,1.75rem)] pt-12">{children}</div>
    </div>
  )
}

/** A small LED panel with words at its foot, on the ground's own colour like the vibe cards. */
export function Tile({ look: given, cols, energy = 0.4, className, children }: {
  look: Look; cols?: number; energy?: number; className?: string; children: ReactNode
}) {
  const still = !!useReducedMotion()
  const look = storyLook(given)
  return (
    <div className={cn("relative isolate flex size-full flex-col justify-end overflow-hidden rounded-2xl p-3.5", className)} style={{ background: look.palette.ground }}>
      <LedMatrix look={look} energy={energy} still={still} cols={cols} className="absolute inset-0 -z-2 size-full" />
      <span className="absolute inset-0 -z-1" style={{ background: `linear-gradient(to top, ${look.palette.ground} 48%, transparent 88%)` }} />
      {children}
    </div>
  )
}

/** A headline count: the number in LEDs with its word beside it. */
export function Tally({ value, word, palette }: { value: number; word: string; palette: Palette }) {
  const text = String(value)
  return (
    <p className="flex items-end gap-3">
      <span className="block" style={{ width: `${text.length * 3.1}rem` }}><DotText text={text} ink={palette.ink} dim={palette.dim} pad={0} /></span>
      <span className="pb-1 text-[1.0625rem] leading-none text-white/80">{word}</span>
    </p>
  )
}

export interface RankedItem {
  name: string
  sub?: string
  value: number
  art?: string
}

/** Runners-up under a winner: number, name (with a meter or a subtitle), count. */
export function Ranked({ items, palette, start = 2 }: { items: RankedItem[]; palette: Palette; start?: number }) {
  const max = Math.max(1, ...items.map((item) => item.value))
  return (
    <ol className="grid gap-3">
      {items.map((item, i) => (
        <Rise key={`${item.name}-${i}`} delay={0.25 + i * 0.07}>
          <li className="grid grid-cols-[1.25rem_minmax(0,1fr)_auto] items-center gap-x-3">
            <span className="text-sm text-white/65 tabular-nums">{i + start}</span>
            <div className="flex min-w-0 items-center gap-3">
              {item.art !== undefined && <Art src={item.art || undefined} title={item.name} className="size-10 rounded-md text-sm" />}
              <div className="min-w-0 flex-1">
                <p className="truncate font-medium">{item.name}</p>
                {item.sub
                  ? <p className="truncate text-sm text-white/70">{item.sub}</p>
                  : <div className="mt-1.5"><DotMeter value={item.value} max={max} ink={palette.ink} dim={palette.dim} delay={0.4 + i * 0.08} /></div>}
              </div>
            </div>
            <span className="text-sm text-white/65 tabular-nums">{item.value.toLocaleString()}</span>
          </li>
        </Rise>
      ))}
    </ol>
  )
}

export interface LegendItem {
  label: string
  value: string
  color: string
  icon?: string
}

export function Legend({ items }: { items: LegendItem[] }) {
  return (
    <ul className="grid grid-cols-2 gap-x-4 gap-y-2 text-sm">
      {items.map((item) => (
        <li key={item.label} className="flex min-w-0 items-center gap-2">
          {item.icon
            ? <ServiceIcon service={item.icon} className="size-3.5 shrink-0" />
            : <span aria-hidden="true" className="size-2.5 shrink-0 rounded-full" style={{ background: item.color }} />}
          <span className="truncate text-white/80">{item.label}</span>
          <span className="ml-auto text-white/50 tabular-nums">{item.value}</span>
        </li>
      ))}
    </ul>
  )
}

/** Labels under a row of evenly spaced bars. */
export function Axis({ labels, highlight = [] }: { labels: string[]; highlight?: number[] }) {
  return (
    <div aria-hidden="true" className="mt-2 grid text-center text-xs text-white/65 tabular-nums" style={{ gridTemplateColumns: `repeat(${labels.length}, minmax(0, 1fr))` }}>
      {labels.map((label, i) => <span key={`${label}-${i}`} className={cn(highlight.includes(i) && "text-white")}>{label}</span>)}
    </div>
  )
}

/** A cover tilted onto the card, for a track that is the story. */
export function Cover({ src, title, className }: { src: string; title: string; className?: string }) {
  return <Art src={src || undefined} title={title} className={cn("aspect-square rounded-2xl text-6xl shadow-[0_24px_50px_-18px_rgb(0_0_0/0.9)]", className)} />
}
