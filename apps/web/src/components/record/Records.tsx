/**
 * Track Record's shelf: a sleeve for every month and year with a story, the
 * newest finished one out in front. Sleeves are LED panels in the month's own
 * colours, and the record slides out as you reach for one.
 */
import { cn } from "cn"
import { m, useReducedMotion } from "motion/react"
import { lazy, Suspense, useEffect, useState } from "react"
import { Empty } from "@/components/library/parts"
import { PanelDialog } from "@/components/shell/PanelDialog"
import { Button } from "@/components/ui/button"
import { SkeletonReveal } from "@/components/ui/skeleton"
import { DotText } from "@/components/stats/dots"
import type { Look } from "@/components/vibes/led"
import { useLatched } from "@/hooks/use-latched"
import { useRecordPeriods, useSeenRecords } from "@/hooks/use-record"
import type { RecordPeriod } from "@/lib/api/types"
import { useIdentity } from "@/providers/identity"
import { monthName } from "./copy"
import { Disc } from "./Disc"
import { glowOf, STORY, type StoryPalette } from "./palette"

const loadStory = () => import("./RecordStory")
const RecordStory = lazy(() => loadStory().then((module) => ({ default: module.RecordStory })))

const P = STORY
type RecordLook = Look & { palette: StoryPalette }
/** A look for each month, January first: cold, then green, then hot, then embers. */
const MONTHS: Omit<RecordLook, "seed">[] = [
  { pattern: "crystal", palette: P.ice, bpm: 70 }, { pattern: "silk", palette: P.rose, bpm: 90 }, { pattern: "wave", palette: P.moss, bpm: 100 },
  { pattern: "rain", palette: P.teal, bpm: 100 }, { pattern: "orbit", palette: P.lime, bpm: 110 }, { pattern: "ripple", palette: P.cyan, bpm: 110 },
  { pattern: "pulse", palette: P.amber, bpm: 120 }, { pattern: "swirl", palette: P.coral, bpm: 110 }, { pattern: "bars", palette: P.peach, bpm: 100 },
  { pattern: "checker", palette: P.violet, bpm: 100 }, { pattern: "scan", palette: P.magenta, bpm: 90 }, { pattern: "mosaic", palette: P.sky, bpm: 80 },
]

export function periodLook(period: RecordPeriod): RecordLook {
  const seed = Number(period.id.replace("-", "")) % 97
  if (period.kind === "year") return { pattern: "mosaic", palette: P.gold, bpm: 100, seed }
  return { ...MONTHS[Number(period.id.slice(5, 7)) - 1], seed }
}

export const periodName = (period: RecordPeriod) => (period.kind === "year" ? period.id : monthName(period.id))
const sleeveText = (period: RecordPeriod) =>
  period.kind === "year" ? period.id : new Date(`${period.id}-01T12:00:00Z`).toLocaleDateString("en-GB", { month: "short", timeZone: "UTC" }).slice(0, 3).toUpperCase()

/** Holds the story a sleeve opened. The story's code loads with the first one. */
export function useStory() {
  const [open, setOpen] = useState<RecordPeriod | null>(null)
  const shown = useLatched(open)
  const { markSeen } = useSeenRecords()
  // Fetched as soon as there is something to play, so a tap opens at once.
  useEffect(() => { void loadStory() }, [])
  const play = (period: RecordPeriod) => {
    setOpen(period)
    if (period.complete) markSeen(period.id)
  }
  const story = shown && (
    <Suspense fallback={open && (
      <div role="status" className="fixed inset-0 z-60 grid place-items-center bg-black/80">
        <Disc art={shown.art[0]} palette={periodLook(shown).palette} spinning className="w-56" />
        <span className="sr-only">Loading the story</span>
      </div>
    )}>
      <RecordStory range={open} art={shown.art[0]} look={periodLook(shown)} onClose={() => setOpen(null)} />
    </Suspense>
  )
  return { play, story }
}

/** A sleeve with its record behind it. */
export function Sleeve({ period, fresh, large, onOpen }: { period: RecordPeriod; fresh?: boolean; large?: boolean; onOpen: (period: RecordPeriod) => void }) {
  const still = !!useReducedMotion()
  const [hot, setHot] = useState(false)
  const look = periodLook(period)
  const name = periodName(period)
  const reach = () => { setHot(true); void loadStory() }
  return (
    <button type="button" onClick={() => onOpen(period)} aria-label={`${name}${period.complete ? "" : " so far"}${fresh ? ", new" : ""}`}
      onPointerEnter={reach} onPointerLeave={() => setHot(false)} onFocus={reach} onBlur={() => setHot(false)}
      className="group/sleeve block w-full min-w-0 rounded-2xl text-left outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50">
      <span className={cn("relative block", large ? "mr-[28%]" : "mr-[16%]")}>
        <Disc art={period.art[0]} palette={look.palette} spinning={hot && !still}
          className={cn("absolute inset-y-[3%] right-0 h-[94%] transition-transform duration-500 ease-[cubic-bezier(0.2,0.8,0.2,1)] motion-reduce:transition-none",
            large ? "translate-x-[34%] group-hover/sleeve:translate-x-[42%] group-focus-visible/sleeve:translate-x-[42%]" : "translate-x-[16%] group-hover/sleeve:translate-x-[24%] group-focus-visible/sleeve:translate-x-[24%]")} />
        <span className="relative isolate block aspect-square overflow-hidden rounded-[0.875rem] text-white shadow-[0_24px_50px_-20px_rgb(0_0_0/0.9)]" style={{ background: look.palette.ground }}>
          <span className="absolute inset-0 -z-1" style={{ background: glowOf(look.palette) }} />
          <span className="absolute inset-x-[15%] inset-y-0 grid items-center"><DotText text={sleeveText(period)} ink={look.palette.ink} dim={look.palette.dim} pad={0} /></span>
          {fresh && <span className="absolute top-3 left-3 rounded-full bg-white px-2 py-0.5 text-xs font-medium text-black">New</span>}
        </span>
      </span>
      {!large && (
        <span className="mt-3 grid">
          <span className="truncate font-medium">{name}</span>
          {!period.complete && <span className="truncate text-sm text-muted-foreground">So far</span>}
        </span>
      )}
    </button>
  )
}

/** The newest finished month or year stands in front, or the running month before there is one. */
const frontOf = (periods: RecordPeriod[]): RecordPeriod | undefined =>
  periods.find((period) => period.complete) ?? periods.find((period) => period.kind === "month") ?? periods[0]

function Shelf({ periods, onOpen }: { periods: RecordPeriod[]; onOpen: (period: RecordPeriod) => void }) {
  const { seen } = useSeenRecords()
  const front = frontOf(periods)
  if (!front) return null
  const look = periodLook(front)
  const rest = periods.filter((period) => period !== front)
  return (
    <div className="grid gap-16 sm:gap-20">
      <section aria-label={periodName(front)} className="grid items-center gap-8 md:grid-cols-[minmax(0,24rem)_minmax(0,1fr)] md:gap-14">
        <Sleeve period={front} large onOpen={onOpen} fresh={front.complete && !seen.includes(front.id)} />
        <div className="grid justify-items-start gap-8">
          <h3 className="font-heading text-[clamp(2.75rem,7vw,5rem)] leading-[0.98] text-balance">{periodName(front)}{front.complete ? "" : " so far"}</h3>
          <Button size="xl" onClick={() => onOpen(front)} onPointerEnter={() => void loadStory()}
            className="text-black transition-transform active:scale-[0.97]" style={{ background: look.palette.ink }}>Play the record</Button>
        </div>
      </section>
      {rest.length > 0 && (
        <ul aria-label="Records" className="grid grid-cols-2 gap-x-6 gap-y-10 sm:grid-cols-[repeat(auto-fill,minmax(11rem,1fr))]">
          {rest.map((period, i) => (
            <m.li key={period.id} className="min-w-0" initial={{ opacity: 0, y: 10 }} animate={{ opacity: 1, y: 0 }}
              transition={{ type: "spring", duration: 0.5, bounce: 0, delay: Math.min(i, 8) * 0.04 }}>
              <Sleeve period={period} onOpen={onOpen} />
            </m.li>
          ))}
        </ul>
      )}
    </div>
  )
}

function ShelfSkeleton() {
  return (
    <div className="grid items-center gap-8 md:grid-cols-[minmax(0,24rem)_minmax(0,1fr)] md:gap-14">
      <div className="mr-[28%] aspect-square rounded-[0.875rem] bg-foreground/8" />
      <div className="grid gap-4"><div className="h-16 w-3/4 rounded-2xl bg-foreground/8" /><div className="h-12 w-40 rounded-full bg-foreground/8" /></div>
    </div>
  )
}

/** Every record, as a panel of its own. */
export function RecordsDialog() {
  const { identity, panel, setPanel } = useIdentity()
  const periods = useRecordPeriods()
  const { play, story } = useStory()
  const open = panel === "records" && identity !== null
  const front = periods.data && frontOf(periods.data.periods)
  // The story opens inside the panel's own dialog, so closing it lands back here.
  return (
      <PanelDialog open={open} onOpenChange={(next) => setPanel(next ? "records" : null)} title="Track Record" layout="fill"
        returnFocus={() => document.getElementById("records-trigger")}>
        {/* A calm backdrop in the front sleeve's colour, instead of the artwork behind the panel. */}
        <span aria-hidden="true" className="absolute inset-0 -z-1 transition-colors duration-500"
          style={{ backgroundColor: front ? `color-mix(in oklab, ${periodLook(front).palette.ground} 55%, #0b0a10)` : "#0b0a10" }} />
        <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain [scrollbar-gutter:stable]">
          <div className="mx-auto w-full max-w-[84rem] px-5 pt-6 pb-[max(5rem,env(safe-area-inset-bottom))] sm:px-10 sm:pt-10">
            {!periods.isPending && !periods.data ? (
              <Empty action={<Button variant="player" onClick={() => void periods.refetch()}>Try again</Button>}>Couldn’t load the records.</Empty>
            ) : periods.data?.periods.length === 0 ? (
              <Empty>The first record is still being made.</Empty>
            ) : (
              <SkeletonReveal pending={periods.isPending} label="Loading the records" skeleton={<ShelfSkeleton />}>
                {periods.data && <Shelf periods={periods.data.periods} onOpen={play} />}
              </SkeletonReveal>
            )}
          </div>
        </div>
        {story}
      </PanelDialog>
  )
}

/** The newest few on your profile, where phones find them. */
export function RecordsRow({ limit = 4 }: { limit?: number }) {
  const { setPanel } = useIdentity()
  const periods = useRecordPeriods()
  const { seen } = useSeenRecords()
  const { play, story } = useStory()
  const list = periods.data?.periods ?? []
  if (!list.length) return null
  return (
    <section aria-labelledby="records-row" className="grid grid-cols-[minmax(0,1fr)] gap-5">
      <div className="flex items-center justify-between gap-3">
        <h2 id="records-row" className="font-heading text-[1.375rem] leading-tight">Track Record</h2>
        <Button variant="ghost" size="sm" className="text-muted-foreground" onClick={() => setPanel("records")}>See all</Button>
      </div>
      <ul aria-label="Records" className="-m-2 flex gap-5 overflow-x-auto p-2 [scrollbar-width:none]">
        {list.slice(0, limit).map((period) => (
          <li key={period.id} className="w-40 shrink-0 sm:w-48">
            <Sleeve period={period} onOpen={play} fresh={period.complete && !seen.includes(period.id) && period === list.find((p) => p.complete)} />
          </li>
        ))}
      </ul>
      {story}
    </section>
  )
}
