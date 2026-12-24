/**
 * The top bar. A flex row, so the parts can never overlap: the search field
 * takes what's left and steps down as the bar narrows (full pill -> pill
 * without the shortcut hint -> icon button), and "Up next" drops its label.
 * Each step is a Motion layout animation (spring, no bounce), so the bar
 * re-flows smoothly instead of jumping. Radii are inline pixels so layout
 * transforms don't distort the pills.
 */
import { GearSixIcon, BooksIcon, ListIcon, MagnifyingGlassIcon, VinylRecordIcon } from "@phosphor-icons/react"
import { AnimatePresence, m, type Transition } from "motion/react"
import { useLayoutEffect, useRef, useState } from "react"
import { FairPlayMark } from "@/components/brand/fair-play-mark"
import { PersonAvatar, personNote } from "@/components/people/PersonAvatar"
import { useFreshRecord, useRecordAllowed } from "@/hooks/use-record"
import { useIdentity } from "@/providers/identity"

export type BarDensity = "full" | "compact" | "icon"

/**
 * Bar content widths (px, padding excluded) at which the search pill sheds
 * detail. Measured: wordmark with mark 117, name and settings pill up to 186, "Up next" pill 84 plus a
 * 70px label, Library and Track Record 40 each, gaps 32; the search pill wants about 280 with its hint and 200
 * without. Decided from the bar's own width, never the search slot's, so a
 * step can't feed back into the next decision.
 */
export function densityFor(width: number, hasQueueButton: boolean): BarDensity {
  const queue = hasQueueButton ? 154 : 0
  if (width >= 692 + queue) return "full"
  if (width >= 532 + queue) return "compact"
  return "icon"
}

const LAYOUT: Transition = { type: "spring", duration: 0.35, bounce: 0 }
const FADE: Transition = { duration: 0.15, ease: [0.19, 1, 0.22, 1] }
const PILL = { borderRadius: 9999 }
// One half of the split button: the shared pill owns border and radius; each half its own hover and press.
const segmentClass =
  "group/segment flex items-center outline-none transition-[background-color,color] duration-150 ease-out hover:bg-accent hover:text-accent-foreground focus-visible:bg-accent focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:ring-inset active:bg-accent/80 aria-expanded:bg-accent aria-expanded:text-accent-foreground"
const pillClass =
  "flex items-center border border-border/70 bg-card/55 text-muted-foreground backdrop-blur-md outline-none transition-[background-color,color] duration-150 ease-out hover:bg-accent hover:text-accent-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50 active:scale-[0.97]"

interface TopBarProps {
  queueCount: number
  /** The queue lives in a sheet; tests can drop the button. */
  showQueueToggle?: boolean
  queueOpen: boolean
  onSearch: () => void
  onQueue: () => void
}

export function TopBar({ queueCount, showQueueToggle = true, queueOpen, onSearch, onQueue }: TopBarProps) {
  const { identity, setJoinOpen, panel, setPanel } = useIdentity()
  const records = useRecordAllowed()
  const freshRecord = useFreshRecord()
  const barRef = useRef<HTMLElement>(null)
  const [width, setWidth] = useState(1440)

  useLayoutEffect(() => {
    const bar = barRef.current
    if (!bar || typeof ResizeObserver === "undefined") return // keeps the full bar where it can't measure
    const observer = new ResizeObserver(([entry]) => setWidth(entry.contentRect.width))
    observer.observe(bar)
    return () => observer.disconnect()
  }, [])

  const density = densityFor(width, showQueueToggle)
  const label = density !== "icon"

  return (
    <header ref={barRef} className="relative z-10 flex h-[var(--bar-height)] items-center gap-3 px-4 sm:gap-4 sm:px-6 lg:px-10" data-density={density}>
      <m.a layout="position" transition={LAYOUT} href="/" className="flex shrink-0 items-center gap-1.5 rounded-sm pb-0.5 font-heading text-xl font-semibold tracking-[-0.015em] whitespace-nowrap text-primary outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50">
        <FairPlayMark className="size-8 translate-y-px" />
        Fair Play
      </m.a>

      <div className="hidden min-w-0 flex-1 justify-center sm:flex">
        <m.button
          layout
          transition={LAYOUT}
          type="button"
          onClick={onSearch}
          aria-haspopup="dialog"
          aria-label={label ? undefined : "Search music"}
          style={PILL}
          className={`${pillClass} h-11 gap-3 ${label ? "w-full max-w-[34rem] pr-2 pl-4" : "w-11 justify-center"}`}
        >
          <m.span layout="position" transition={LAYOUT} className="grid shrink-0 place-items-center"><MagnifyingGlassIcon className="size-5" aria-hidden="true" /></m.span>
          <AnimatePresence initial={false}>
            {label && (
              <m.span key="label" layout="position" transition={LAYOUT} initial={{ opacity: 0 }} animate={{ opacity: 1, transition: FADE }} exit={{ opacity: 0, transition: { duration: 0.1 } }} className="flex-1 truncate text-left">
                Search music…
              </m.span>
            )}
            {density === "full" && (
              <m.kbd key="kbd" layout="position" transition={LAYOUT} initial={{ opacity: 0 }} animate={{ opacity: 1, transition: FADE }} exit={{ opacity: 0, transition: { duration: 0.1 } }} className="rounded-md border border-border px-2 py-0.5 font-sans text-xs text-muted-foreground">
                /
              </m.kbd>
            )}
          </AnimatePresence>
        </m.button>
      </div>

      <m.div layout="position" transition={LAYOUT} className="ml-auto flex shrink-0 items-center gap-2 sm:ml-0">
        {showQueueToggle && (
          <m.button
            layout
            transition={LAYOUT}
            type="button"
            style={PILL}
            aria-expanded={queueOpen}
            aria-label={density === "full" ? undefined : `Up next, ${queueCount} waiting`}
            onClick={onQueue}
            className={`${pillClass} hidden h-10 gap-2 px-4 text-foreground sm:flex`}
          >
            <ListIcon className="size-4 shrink-0" aria-hidden="true" />
            <AnimatePresence initial={false}>
              {density === "full" && (
                <m.span key="label" layout="position" transition={LAYOUT} initial={{ opacity: 0 }} animate={{ opacity: 1, transition: FADE }} exit={{ opacity: 0, transition: { duration: 0.1 } }} className="text-sm font-medium whitespace-nowrap">
                  Up next
                </m.span>
              )}
            </AnimatePresence>
            <m.span layout="position" transition={LAYOUT} className="text-sm text-muted-foreground tabular-nums">{queueCount}</m.span>
          </m.button>
        )}
        {/* A split button: your name (change it) and the gear (settings), in one pill. */}
        <button
          id="library-trigger"
          type="button"
          aria-label="Library"
          title="Library"
          aria-haspopup="dialog"
          aria-expanded={panel === "library"}
          onClick={() => setPanel("library")}
          className={`${pillClass} size-10 justify-center rounded-full`}
        >
          <BooksIcon className="size-5" aria-hidden="true" />
        </button>
        {/* Phones find Track Record on the profile: their bar has no room for it. */}
        {records && (
          <button
            id="records-trigger"
            type="button"
            aria-label={freshRecord ? "Track Record, new" : "Track Record"}
            title="Track Record"
            aria-haspopup="dialog"
            aria-expanded={panel === "records"}
            onClick={() => setPanel("records")}
            className={`${pillClass} relative hidden size-10 justify-center rounded-full sm:flex`}
          >
            <VinylRecordIcon className="size-5" aria-hidden="true" />
            {freshRecord && <span aria-hidden="true" className="absolute top-0.5 right-0.5 size-2.5 rounded-full bg-primary ring-2 ring-background" />}
          </button>
        )}
        <m.div
          layout
          transition={LAYOUT}
          role="group"
          aria-label="You"
          style={PILL}
          className="flex h-10 items-stretch overflow-hidden border border-border/70 bg-card/55 backdrop-blur-md"
        >
          <button
            type="button"
            onClick={() => (identity ? setPanel("profile") : setJoinOpen(true))}
            aria-haspopup="dialog"
            aria-expanded={panel === "profile"}
            aria-label={identity ? `You are ${identity.name}${personNote(identity)}. Profile` : "Who’s choosing?"}
            className={`${segmentClass} min-w-0 max-w-16 gap-2 pr-3 pl-2.5 text-sm font-medium text-foreground min-[360px]:max-w-24 sm:max-w-44`}
          >
            {identity && <PersonAvatar person={identity} className="size-6" />}
            <span className={identity ? "truncate" : "truncate pl-1.5"}>{identity ? identity.name : "Who’s choosing?"}</span>
          </button>
          <span aria-hidden="true" className="my-2 w-px bg-border/70" />
          <button
            id="settings-trigger"
            type="button"
            aria-label="Settings"
            aria-haspopup="dialog"
            aria-expanded={panel === "settings"}
            onClick={() => setPanel("settings")}
            className={`${segmentClass} w-10 justify-center pr-1 text-muted-foreground`}
          >
            <GearSixIcon className="size-[18px] transition-transform duration-300 ease-out group-aria-expanded/segment:rotate-45" aria-hidden="true" />
          </button>
        </m.div>
      </m.div>
    </header>
  )
}
