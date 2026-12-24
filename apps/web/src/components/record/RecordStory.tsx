/**
 * Track Record as a story: one card at a time over the blurred app, moving
 * on by itself. Tap the right of a card for the next, the left for the last,
 * or swipe; swipe down to close; press and hold to pause; arrow keys and space
 * do the same. On wide screens the chapters sit beside the card for jumping
 * around. A card that can't be drawn is skipped rather than ending the story.
 */
import { Dialog as DialogPrimitive } from "@base-ui/react/dialog"
import { ArrowCounterClockwiseIcon, PauseIcon, PlayIcon, XIcon } from "@phosphor-icons/react"
import { cn } from "cn"
import { AnimatePresence, m, useReducedMotion } from "motion/react"
import { Component, useCallback, useEffect, useMemo, useRef, useState, type PointerEvent, type ReactNode } from "react"
import { panelBackdrop } from "@/components/shell/PanelDialog"
import { Button } from "@/components/ui/button"
import { Dialog, DialogPortal } from "@/components/ui/dialog"
import type { Look } from "@/components/vibes/led"
import { useLatched } from "@/hooks/use-latched"
import { useRecord } from "@/hooks/use-record"
import type { RecordCard, RecordDeck } from "@/lib/api/types"
import { artIn, CARD_NAMES, CHAPTER_NAMES, knownKind, renderCard } from "./cards"
import { rangeTitle } from "./copy"
import { Disc } from "./Disc"
import { sampleArt, STORY } from "./palette"
import { Body, Card, Title } from "./parts"

/** Seconds a card stays up; the ones with more to take in stay longer. */
const SECONDS = 8
const LONGER: Record<string, number> = {
  cover: 5, genres: 10, listeners: 11, badges: 11, coincidences: 11, vibes: 9, "empty-room": 10, twins: 11,
  "you-sound": 10, "you-songs": 9, "you-clock": 10, "you-days": 10, "you-twin": 11, "you-change": 10, "you-persona": 12, wrap: 12,
}
const secondsFor = (card: RecordCard) => LONGER[card.kind] ?? SECONDS
/** Pixels a finger travels before it counts as a swipe. */
const SWIPE = 44
/** A press longer than this pauses instead of moving on. */
const HOLD_MS = 220

export interface RecordRange {
  from: string
  to: string
}

export function RecordStory({ range, art, look, onClose }: {
  range: RecordRange | null
  /** The record's label and colours while the story loads. */
  art?: string
  look?: Look
  onClose: () => void
}) {
  // Keep the last range through the closing fade.
  const shown = useLatched(range)
  const record = useRecord(shown)
  const title = shown ? `Track Record, ${rangeTitle(shown.from, shown.to)}` : "Track Record"
  return (
    <Dialog open={!!range} onOpenChange={(open) => { if (!open) onClose() }}>
      <DialogPortal>
        {/* Opened from Settings, so nested: Base UI drops nested backdrops unless forced. */}
        <DialogPrimitive.Backdrop forceRender className={cn(panelBackdrop, "bg-black/60")} />
        <DialogPrimitive.Popup
          className="dark fixed inset-0 z-50 flex items-center justify-center text-white outline-none transition-opacity duration-300 ease-out data-ending-style:opacity-0 data-starting-style:opacity-0 motion-reduce:transition-none">
          <DialogPrimitive.Title className="sr-only">{title}</DialogPrimitive.Title>
          <DialogPrimitive.Close render={<Button variant="glass" size="icon-lg" className="absolute top-[max(1rem,env(safe-area-inset-top))] right-4 z-30 sm:right-6" />}>
            <XIcon aria-hidden="true" />
            <span className="sr-only">Close</span>
          </DialogPrimitive.Close>
          {record.data ? (
            <Player key={`${record.data.from}-${record.data.to}`} deck={record.data} onClose={onClose} />
          ) : (
            <Frame>
              <Card palette={look?.palette ?? STORY.chalk}>
                {record.isError ? (
                  <div className="my-auto">
                    <Title>Couldn’t tell this story</Title>
                    <Body>{record.error instanceof Error ? record.error.message : "Try again in a moment."}</Body>
                    <Button variant="glass" size="lg" className="mt-6" onClick={() => void record.refetch()}>Try again</Button>
                  </div>
                ) : (
                  <div role="status" className="m-auto w-[62%]">
                    <Disc art={art} palette={(look ?? { palette: STORY.chalk }).palette} spinning />
                    <span className="sr-only">Loading the story</span>
                  </div>
                )}
              </Card>
            </Frame>
          )}
        </DialogPrimitive.Popup>
      </DialogPortal>
    </Dialog>
  )
}

/** The card's box: a tall card centred on wide screens, the whole screen on a phone. */
function Frame({ children, className }: { children: ReactNode; className?: string }) {
  return (
    <div className={cn("relative h-dvh w-full sm:aspect-[9/16] sm:h-[min(48rem,calc(100dvh-5rem))] sm:w-auto", className)}>
      {children}
    </div>
  )
}

/** Shows nothing and moves on when a card can't be drawn. */
class CardBoundary extends Component<{ children: ReactNode; onError: () => void }, { failed: boolean }> {
  state = { failed: false }
  static getDerivedStateFromError() { return { failed: true } }
  componentDidCatch() { this.props.onError() }
  render() { return this.state.failed ? null : this.props.children }
}

function Player({ deck, onClose }: { deck: RecordDeck; onClose: () => void }) {
  const still = !!useReducedMotion()
  const [broken, setBroken] = useState<string[]>([])
  const cards = useMemo(() => deck.cards.filter((card) => knownKind(card.kind) && !broken.includes(card.id)), [deck, broken])
  const [at, setAt] = useState({ index: 0, dir: 1, run: 0 })
  // Reduced motion starts paused: nothing moves on until asked.
  const [paused, setPaused] = useState(still)
  const [held, setHeld] = useState(false)
  const [away, setAway] = useState(() => document.hidden)
  const press = useRef<{ at: number; x: number; y: number } | null>(null)
  const holdTimer = useRef<number | undefined>(undefined)

  const go = useCallback((step: number) => {
    setAt(({ index, run }) => ({ index: Math.max(0, Math.min(cards.length - 1, index + step)), dir: step, run }))
  }, [cards.length])
  const jump = (index: number) => setAt((current) => ({ index, dir: index >= current.index ? 1 : -1, run: current.run }))
  const replay = () => { setAt(({ run }) => ({ index: 0, dir: -1, run: run + 1 })); setPaused(still) }

  useEffect(() => {
    const change = () => setAway(document.hidden)
    document.addEventListener("visibilitychange", change)
    return () => document.removeEventListener("visibilitychange", change)
  }, [])

  // The chapter list keeps the card on show in the middle.
  const list = useRef<HTMLDivElement>(null)
  useEffect(() => {
    const box = list.current
    const current = box?.querySelector<HTMLElement>("[aria-current]")
    if (box && current) box.scrollTo?.({ top: current.offsetTop - box.clientHeight / 2, behavior: still ? "auto" : "smooth" })
  }, [at.index, still])

  // The next two cards' covers load ahead of them.
  useEffect(() => {
    for (const next of cards.slice(at.index + 1, at.index + 3)) {
      for (const src of artIn(next.data).slice(0, 9)) void sampleArt(src)
    }
  }, [cards, at.index])

  useEffect(() => {
    const key = (event: KeyboardEvent) => {
      if (event.target instanceof HTMLElement && event.target.closest("input, textarea, select")) return
      if (event.key === "ArrowRight") go(1)
      else if (event.key === "ArrowLeft") go(-1)
      else if (event.key === " " && !(event.target instanceof HTMLElement && event.target.closest("button, a"))) {
        event.preventDefault()
        setPaused((p) => !p)
      }
    }
    // Capture: the dialog's focus handling stops keys bubbling to the window.
    window.addEventListener("keydown", key, true)
    return () => window.removeEventListener("keydown", key, true)
  }, [go])
  useEffect(() => () => window.clearTimeout(holdTimer.current), [])

  const index = Math.min(at.index, cards.length - 1)
  const card = cards.at(index)
  const last = index === cards.length - 1
  const running = !paused && !held && !away
  const slide = still ? 0 : 60

  // Press and hold pauses; a quick tap on either side moves.
  const down = (event: PointerEvent<HTMLDivElement>) => {
    if (event.button !== 0 || (event.target instanceof HTMLElement && event.target.closest("button, a"))) return
    press.current = { at: performance.now(), x: event.clientX, y: event.clientY }
    holdTimer.current = window.setTimeout(() => setHeld(true), HOLD_MS)
  }
  const up = (event: PointerEvent<HTMLDivElement>) => {
    window.clearTimeout(holdTimer.current)
    const start = press.current
    press.current = null
    if (held) setHeld(false)
    if (start) {
      const x = event.clientX - start.x
      const y = event.clientY - start.y
      if (y > SWIPE * 2 && y > Math.abs(x) * 1.5) { onClose(); return }
      if (Math.abs(x) > SWIPE && Math.abs(x) > Math.abs(y)) { go(x < 0 ? 1 : -1); return }
      if (Math.abs(x) > 10 || Math.abs(y) > 10) return
    }
    if (held || !start || performance.now() - start.at > HOLD_MS) return
    const box = event.currentTarget.getBoundingClientRect()
    go(start.x - box.left < box.width * 0.3 ? -1 : 1)
  }
  const cancel = () => {
    window.clearTimeout(holdTimer.current)
    press.current = null
    setHeld(false)
  }

  if (!card) {
    return (
      <Frame>
        <Card palette={STORY.chalk}>
          <div className="my-auto"><Title>Couldn’t tell this story</Title></div>
        </Card>
      </Frame>
    )
  }
  const chapters = deck.chapters.map((chapter) => ({ chapter, cards: cards.flatMap((c, i) => (c.chapter === chapter ? [i] : [])) }))
    .filter((group) => group.cards.length > 0)

  return (
    <div className="flex size-full items-center justify-center gap-10 sm:size-auto">
      <Frame>
        {/* Progress: a segment per chapter; the current one opens into its cards, the card on show filling. */}
        <div className="pointer-events-none absolute inset-x-4 top-[max(1rem,env(safe-area-inset-top))] z-20 flex gap-2 max-sm:right-20" aria-hidden="true">
          {chapters.map((group) => {
            const current = group.cards.includes(index)
            const past = group.cards[group.cards.length - 1] < index
            return (
              <span key={group.chapter} className="flex gap-[3px]" style={{ flex: `${current ? Math.max(4, group.cards.length) : 1} 1 0` }}>
                {(current ? group.cards : group.cards.slice(0, 1)).map((i) => (
                  <span key={i} className="h-[3px] flex-1 overflow-hidden rounded-full bg-white/25">
                    {(past || i < index) && <span className="block size-full bg-white" />}
                    {i === index && (
                      <span key={`${card.id}-${at.run}`} className="block size-full origin-left bg-white"
                        onAnimationEnd={() => { if (!last) go(1) }}
                        style={still && paused ? { transform: "scaleX(1)" } : { animation: `record-fill ${secondsFor(card)}s linear forwards`, animationPlayState: running ? "running" : "paused" }} />
                    )}
                  </span>
                ))}
              </span>
            )
          })}
        </div>

        <div className="absolute inset-0 touch-none select-none" onPointerDown={down} onPointerUp={up} onPointerCancel={cancel} onPointerLeave={cancel}
          onContextMenu={(event) => event.preventDefault()}>
          <AnimatePresence initial={false} custom={at.dir}>
            <m.div key={`${card.id}-${at.run}`} custom={at.dir} className="absolute inset-0"
              aria-roledescription="slide" aria-label={`${index + 1} of ${cards.length}: ${CARD_NAMES[card.kind] ?? card.kind}`}
              variants={{
                enter: (dir: number) => ({ opacity: 0, x: dir * slide, scale: still ? 1 : 0.97 }),
                center: { opacity: 1, x: 0, scale: 1 },
                exit: (dir: number) => ({ opacity: 0, x: -dir * slide, scale: still ? 1 : 0.97 }),
              }}
              initial="enter" animate="center" exit="exit" transition={{ type: "spring", duration: 0.55, bounce: 0 }}>
              <CardBoundary onError={() => setBroken((ids) => [...ids, card.id])}><Drawn card={card} deck={deck} /></CardBoundary>
            </m.div>
          </AnimatePresence>
        </div>

        {last && (
          <m.div className="absolute inset-x-0 bottom-0 z-20 flex gap-2 px-5 pb-[max(1.5rem,env(safe-area-inset-bottom))]"
            initial={{ opacity: 0, y: still ? 0 : 12 }} animate={{ opacity: 1, y: 0 }} transition={{ type: "spring", duration: 0.6, bounce: 0, delay: 1.2 }}>
            <Button size="lg" className="flex-1 bg-white text-black hover:bg-white/85" onClick={onClose}>Done</Button>
            <Button variant="ghost" size="lg" className="bg-white/12 text-white hover:bg-white/20 hover:text-white" onClick={replay}><ArrowCounterClockwiseIcon data-icon="inline-start" aria-hidden="true" />Replay</Button>
          </m.div>
        )}

        {/* Keyboard and screen reader controls; touch uses the card itself. */}
        <div className="sr-only focus-within:not-sr-only focus-within:absolute focus-within:inset-x-4 focus-within:bottom-4 focus-within:z-20 focus-within:flex focus-within:gap-2">
          <Button variant="glass" size="sm" onClick={() => go(-1)} disabled={index === 0}>Previous</Button>
          <Button variant="glass" size="sm" onClick={() => setPaused((p) => !p)}>{paused ? "Play" : "Pause"}</Button>
          <Button variant="glass" size="sm" onClick={() => go(1)} disabled={last}>Next</Button>
        </div>
      </Frame>

      <nav aria-label="Chapters" className="hidden h-[min(46rem,calc(100dvh-5rem))] w-56 flex-col gap-4 pt-1 lg:flex">
        <div className="flex items-center gap-3">
          <Button variant="glass" size="icon" aria-label={paused ? "Play" : "Pause"} onClick={() => setPaused((p) => !p)}>
            {paused ? <PlayIcon weight="fill" aria-hidden="true" /> : <PauseIcon weight="fill" aria-hidden="true" />}
          </Button>
          <span className="text-sm text-white/55 tabular-nums">{index + 1} of {cards.length}</span>
        </div>
        <div ref={list} className="relative grid min-h-0 content-start gap-5 overflow-y-auto pr-2 pb-10 [mask:linear-gradient(to_bottom,black_calc(100%-3rem),transparent)] [scrollbar-width:none]">
          {deck.chapters.map((chapter) => {
            const inChapter = cards.map((c, i) => [c, i] as const).filter(([c]) => c.chapter === chapter)
            if (!inChapter.length) return null
            return (
              <div key={chapter} className="grid gap-0.5">
                <p className="px-2 pb-1 text-[0.8125rem] text-white/45">{CHAPTER_NAMES[chapter] ?? chapter}</p>
                {inChapter.map(([c, i]) => (
                  <button key={c.id} type="button" aria-current={i === index || undefined} onClick={() => jump(i)}
                    className="rounded-lg px-2 py-1 text-left text-sm text-white/65 outline-none transition-colors duration-150 hover:bg-white/8 hover:text-white focus-visible:ring-[3px] focus-visible:ring-ring/50 aria-[current]:bg-white/12 aria-[current]:text-white">
                    {CARD_NAMES[c.kind] ?? c.kind}
                  </button>
                ))}
              </div>
            )
          })}
        </div>
      </nav>
    </div>
  )
}

/** A component, so the boundary around it catches what drawing throws. */
function Drawn({ card, deck }: { card: RecordCard; deck: RecordDeck }) {
  return <>{renderCard(card, deck)}</>
}
