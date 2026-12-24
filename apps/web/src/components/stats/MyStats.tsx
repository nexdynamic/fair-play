/**
 * Your own numbers, drawn on LED panels: what you put on, when, what it was,
 * how it went and what you did around the music. Only yours; the office's
 * numbers wait for Track Record.
 */
import { useTerms } from "@/hooks/use-instance"
import { cn } from "cn"
import type { ReactNode } from "react"
import { Art, Empty } from "@/components/library/parts"
import { SkeletonReveal } from "@/components/ui/skeleton"
import { Button } from "@/components/ui/button"
import { PALETTES, type Palette } from "@/components/vibes/led"
import { useMyStats } from "@/hooks/use-my-stats"
import type { MyStats, StatsPeriod } from "@/lib/api/types"
import { DotBars, DotMeter, DotRing, DotText, Waffle } from "./dots"

export const PERIODS: [StatsPeriod, string][] = [["month", "This month"], ["all", "All time"]]

const panelGrid = "grid grid-cols-1 gap-4 md:grid-cols-6"

function StatsSkeleton() {
  return (
    <div className={panelGrid}>
      {Array.from({ length: 6 }, (_, index) => (
        <div
          key={index}
          className={cn("h-64 rounded-[1.75rem] bg-foreground/[0.08]",
            index >= 4 ? "md:col-span-3" : index % 2 === 0 ? "md:col-span-4" : "md:col-span-2")}
        />
      ))}
    </div>
  )
}

export function MyStatsView({ person, period }: { person: string; period: StatsPeriod }) {
  const stats = useMyStats(person, period)
  if (!stats.isPending && !stats.data) {
    return <Empty action={<Button variant="player" onClick={() => void stats.refetch()}>Try again</Button>}>Couldn’t load your stats.</Empty>
  }
  // Keyed on the period so the panels light up again when it changes.
  return (
    <SkeletonReveal pending={stats.isPending} label="Loading your stats" skeleton={<StatsSkeleton />}>
      {stats.data && <Panels key={period} stats={stats.data} />}
    </SkeletonReveal>
  )
}

/** Seconds as the largest unit that reads well on a panel: 45M, 3.2H, 41H. */
export function duration(seconds: number) {
  const hours = seconds / 3600
  if (hours < 1) return `${Math.round(seconds / 60)}M`
  return `${hours < 10 ? hours.toFixed(1).replace(/\.0$/, "") : Math.round(hours)}H`
}

export function percent(share: number) {
  const value = share * 100
  if (value > 0 && value < 1) return `${value.toFixed(1)}%`
  return `${Math.round(value)}%`
}

/** Saturated colours for charts that split into parts, where LED pastels blur together. */
const VIVID = ["#FF3B5C", "#FF9F1A", "#FFE03D", "#2EE57A", "#25B8FF", "#A35BFF", "#FF4FD8"]

const WEEKDAYS = ["M", "T", "W", "T", "F", "S", "S"]

function Panels({ stats }: { stats: MyStats }) {
  const played = stats.requests > 0
  return (
    <div className={panelGrid}>
      <Headline stats={stats} />
      <Share stats={stats} />
      {played && <Hours hours={stats.hours} />}
      {played && <Weekdays weekdays={stats.weekdays} />}
      {played && <TopArtists stats={stats} />}
      {played && <TopTracks stats={stats} />}
      {stats.topGenres.length > 0 && <Genres stats={stats} />}
      {played && <Endings stats={stats} />}
      <Days stats={stats} />
      <Around stats={stats} />
      {stats.first && <First stats={stats} />}
    </div>
  )
}

function Panel({ title, palette, className, children }: { title: string; palette: Palette; className?: string; children: ReactNode }) {
  return (
    <section className={cn("grid min-w-0 content-start gap-4 rounded-[1.75rem] p-6 text-white shadow-[0_30px_80px_-40px_rgb(0_0_0/0.8)]", className)}
      style={{ background: palette.ground }}>
      <h3 className="text-sm text-white/60">{title}</h3>
      {children}
    </section>
  )
}

/** Labels under a DotBars chart, each centred on its bar. */
function BarLabels({ labels, bar, gap }: { labels: (string | null)[]; bar: number; gap: number }) {
  const cols = labels.length * (bar + gap) - gap
  return (
    <div aria-hidden="true" className="relative h-4 text-xs text-white/50 tabular-nums">
      {labels.map((label, i) => label && (
        // The end labels sit inside the chart instead of centring past its edges.
        <span key={i} className={cn("absolute whitespace-nowrap", i === 0 ? "" : i === labels.length - 1 ? "-translate-x-full" : "-translate-x-1/2")}
          style={{ left: i === 0 ? 0 : i === labels.length - 1 ? "100%" : `${((i * (bar + gap) + bar / 2) / cols) * 100}%` }}>{label}</span>
      ))}
    </div>
  )
}

function Headline({ stats }: { stats: MyStats }) {
  const palette = PALETTES.amber
  const facts: [string, string][] = [
    ["Heard", duration(stats.heard)],
    ["Artists", String(stats.artists)],
    ["Tracks", String(stats.tracks)],
  ]
  return (
    <Panel title="Requests played" palette={palette} className="md:col-span-4">
      <DotText text={String(stats.requests)} ink={palette.ink} dim={palette.dim} size={9} />
      <dl className="flex flex-wrap gap-x-8 gap-y-3">
        {facts.map(([label, value]) => (
          <div key={label} className="grid gap-1.5">
            <dt className="text-xs text-white/50">{label}</dt>
            <dd><DotText text={value} ink={palette.ink} dim={palette.dim} size={3.5} pad={0} delay={0.6} /></dd>
          </div>
        ))}
      </dl>
    </Panel>
  )
}

function Share({ stats }: { stats: MyStats }) {
  const { room } = useTerms()
  const palette = PALETTES.teal
  return (
    <Panel title={`Of the ${room}’s listening`} palette={palette} className="md:col-span-2">
      <div className="relative mx-auto w-full max-w-56">
        <DotRing share={stats.share} ink={palette.ink} dim={palette.dim} />
        <div className="absolute inset-0 grid place-items-center">
          <DotText text={percent(stats.share)} ink={palette.ink} dim={palette.dim} size={4} pad={0} delay={0.8} />
        </div>
      </div>
    </Panel>
  )
}

function Hours({ hours }: { hours: number[] }) {
  const palette = PALETTES.sky
  // Working hours, widened to take in anything played outside them.
  const used = hours.flatMap((count, hour) => (count > 0 ? [hour] : []))
  const from = Math.min(8, ...used)
  const to = Math.max(18, ...used)
  const shown = hours.slice(from, to + 1)
  const peak = shown.indexOf(Math.max(...shown))
  return (
    <Panel title="When you play" palette={palette} className="md:col-span-4">
      <div className="grid gap-2">
        <DotBars values={shown} rows={12} bar={2} gap={1} ink={palette.ink} dim={palette.dim} accent={PALETTES.amber.ink} highlight={[peak]} />
        <BarLabels bar={2} gap={1} labels={shown.map((_, i) => ((from + i) % 3 === 0 ? String(from + i).padStart(2, "0") : null))} />
      </div>
    </Panel>
  )
}

function Weekdays({ weekdays }: { weekdays: number[] }) {
  const palette = PALETTES.violet
  return (
    <Panel title="Days" palette={palette} className="md:col-span-2">
      <div className="grid gap-2">
        <DotBars values={weekdays} rows={12} bar={3} gap={2} ink={palette.ink} dim={palette.dim} />
        <BarLabels bar={3} gap={2} labels={WEEKDAYS} />
      </div>
    </Panel>
  )
}

function TopArtists({ stats }: { stats: MyStats }) {
  const palette = PALETTES.coral
  const top = stats.topArtists[0]?.plays ?? 1
  return (
    <Panel title="Top artists" palette={palette} className="md:col-span-3">
      <ol className="grid gap-3.5">
        {stats.topArtists.map((artist, i) => (
          <li key={artist.name} className="grid grid-cols-[2.75rem_minmax(0,1fr)_auto] items-center gap-x-3 gap-y-1.5">
            <Art src={artist.art} title={artist.name} className="row-span-2 size-11 rounded-full" />
            <span className="truncate">{artist.name}</span>
            <span className="text-sm text-white/60 tabular-nums">{artist.plays}</span>
            <div className="col-span-2"><DotMeter value={artist.plays} max={top} cols={40} ink={palette.ink} dim={palette.dim} delay={0.3 + i * 0.08} /></div>
          </li>
        ))}
      </ol>
    </Panel>
  )
}

function TopTracks({ stats }: { stats: MyStats }) {
  const palette = PALETTES.chalk
  return (
    <Panel title="Top tracks" palette={palette} className="md:col-span-3">
      <ol className="grid gap-3">
        {stats.topTracks.map((track, i) => (
          <li key={`${track.name}-${track.artist ?? ""}`} className="flex min-w-0 items-center gap-3">
            <DotText text={String(i + 1)} ink={palette.ink} dim={palette.dim} size={3} pad={0} delay={0.3 + i * 0.08} className="shrink-0" />
            <Art src={track.art} title={track.name} className="size-11 rounded-[0.625rem]" />
            <span className="grid min-w-0 flex-1">
              <span className="truncate">{track.name}</span>
              {track.artist && <span className="truncate text-sm text-white/60">{track.artist}</span>}
            </span>
            <span className="text-sm text-white/60 tabular-nums">{track.plays}</span>
          </li>
        ))}
      </ol>
    </Panel>
  )
}

function Genres({ stats }: { stats: MyStats }) {
  const palette = PALETTES.chalk
  const parts = stats.topGenres.map((genre, i) => ({ value: genre.plays, color: VIVID[i % VIVID.length] }))
  return (
    <Panel title="Genres" palette={palette} className="md:col-span-3">
      <div className="grid grid-cols-[minmax(0,10rem)_minmax(0,1fr)] items-center gap-6">
        <Waffle parts={parts} cols={10} rows={10} dim={palette.dim} />
        <ul className="grid gap-2 text-sm">
          {stats.topGenres.map((genre, i) => (
            <li key={genre.name} className="flex min-w-0 items-center gap-2.5">
              <i aria-hidden="true" className="size-2 shrink-0 rounded-[2px]" style={{ background: parts[i].color }} />
              <span className="truncate">{genre.name}</span>
              <span className="ml-auto text-white/60 tabular-nums">{genre.plays}</span>
            </li>
          ))}
        </ul>
      </div>
    </Panel>
  )
}

function Endings({ stats }: { stats: MyStats }) {
  const palette = PALETTES.moss
  const rest = stats.requests - stats.finished - stats.skipped
  const parts = [
    { label: "Played out", value: stats.finished, color: VIVID[3] },
    { label: "Skipped", value: stats.skipped, color: VIVID[1] },
    { label: "Cut short", value: rest, color: VIVID[4] },
    { label: "Wouldn’t play", value: stats.failed, color: VIVID[0] },
  ].filter((part) => part.value > 0)
  return (
    <Panel title="How they went" palette={palette} className="md:col-span-3">
      <Waffle parts={parts} cols={20} rows={5} dim={palette.dim} />
      <ul className="flex flex-wrap gap-x-5 gap-y-2 text-sm">
        {parts.map((part) => (
          <li key={part.label} className="flex items-center gap-2">
            <i aria-hidden="true" className="size-2 shrink-0 rounded-[2px]" style={{ background: part.color }} />
            {part.label}
            <span className="text-white/60 tabular-nums">{part.value}</span>
          </li>
        ))}
      </ul>
    </Panel>
  )
}

function Days({ stats }: { stats: MyStats }) {
  const palette = PALETTES.lime
  const values = stats.days.map((day) => day.plays)
  const labels = stats.days.map((day, i) => (i === 0 || i === stats.days.length - 1 ? shortDate(day.day) : null))
  return (
    <Panel title="Last 30 days" palette={palette} className="md:col-span-4">
      <div className="grid gap-2">
        <DotBars values={values} rows={10} bar={2} gap={1} ink={palette.ink} dim={palette.dim} />
        <BarLabels bar={2} gap={1} labels={labels} />
      </div>
      <dl className="flex flex-wrap gap-x-8 gap-y-3">
        <Fact label="Days with a request" value={stats.activeDays} palette={palette} />
        <Fact label="Longest run" value={stats.streak} palette={palette} />
      </dl>
    </Panel>
  )
}

function Fact({ label, value, palette }: { label: string; value: number | string; palette: Palette }) {
  return (
    <div className="grid content-start gap-1.5">
      <dt className="text-xs text-white/50">{label}</dt>
      <dd><DotText text={String(value)} ink={palette.ink} dim={palette.dim} size={3.5} pad={0} delay={0.5} /></dd>
    </div>
  )
}

function Around({ stats }: { stats: MyStats }) {
  const palette = PALETTES.magenta
  const facts: [string, number | string][] = [
    ["Skips", stats.skipsMade],
    ["Likes", stats.likesGiven],
    ["Vibes started", stats.vibesStarted],
    ["Vibes heard", duration(stats.vibeHeard)],
    ["Volume changes", stats.volumeChanges],
    ["Added to the library", stats.added],
  ]
  return (
    <Panel title="Around the music" palette={palette} className="md:col-span-2">
      <dl className="grid grid-cols-2 gap-x-4 gap-y-4">
        {facts.map(([label, value]) => <Fact key={label} label={label} value={value} palette={palette} />)}
      </dl>
    </Panel>
  )
}

function First({ stats }: { stats: MyStats }) {
  const first = stats.first
  if (!first) return null
  const palette = PALETTES.peach
  const when = new Date(first.at * 1000).toLocaleDateString(undefined, { day: "numeric", month: "long", year: "numeric" })
  return (
    <Panel title={stats.period === "all" ? "Your first request" : "First this month"} palette={palette} className="md:col-span-6">
      <div className="flex min-w-0 items-center gap-4">
        <Art src={first.art || undefined} title={first.title} className="size-16 rounded-xl" />
        <span className="grid min-w-0">
          <span className="truncate text-lg">{first.title}</span>
          <span className="truncate text-sm text-white/60">{[first.artist, when].filter(Boolean).join(", ")}</span>
        </span>
      </div>
    </Panel>
  )
}

function shortDate(day: string) {
  const [year, month, date] = day.split("-").map(Number)
  if (!year) return day
  return new Date(year, month - 1, date).toLocaleDateString(undefined, { day: "numeric", month: "short" })
}
