/**
 * The story's progress: a bar per chapter. The chapter on show opens into a
 * segment per card and closes again as the next one opens. Every card keeps
 * its segment throughout, so the bar moves between chapters instead of
 * being redrawn.
 */
import { cn } from "cn"
import { useEffect, useLayoutEffect, useRef } from "react"

const SETTLE_MS = 300
/** Pixels between segments, the same within a chapter as between chapters. */
const GAP = 4

interface FillProps {
  state: "past" | "now" | "ahead"
  /** Seconds the card on show takes. */
  seconds: number
  running: boolean
  onDone: () => void
}

/** A segment's fill: runs with its card, and glides to full or empty from wherever it was when the card changes. */
function Fill({ state, seconds, running, onDone }: FillProps) {
  const bar = useRef<HTMLSpanElement>(null)
  const animation = useRef<Animation | null>(null)
  const done = useRef(onDone)
  useEffect(() => { done.current = onDone })

  useLayoutEffect(() => {
    const element = bar.current
    if (!element?.animate) return
    const width = element.getBoundingClientRect().width / (element.offsetWidth || 1)
    const previous = animation.current
    const to = state === "ahead" ? 0 : 1
    const from = state === "now" ? 0 : previous ? width : to
    const next = element.animate([{ transform: `scaleX(${from})` }, { transform: `scaleX(${to})` }], {
      duration: state === "now" ? seconds * 1000 : from === to ? 0 : SETTLE_MS,
      easing: state === "now" ? "linear" : "cubic-bezier(0.2, 0.8, 0.2, 1)",
      fill: "forwards",
    })
    if (state === "now") next.onfinish = () => done.current()
    animation.current = next
    previous?.cancel()
  }, [state, seconds])

  useEffect(() => {
    if (state !== "now") return
    if (running) animation.current?.play()
    else animation.current?.pause()
  }, [state, seconds, running])

  useEffect(() => () => animation.current?.cancel(), [])

  return <span ref={bar} className="block size-full origin-left bg-white" style={{ transform: `scaleX(${state === "past" ? 1 : 0})` }} />
}

const moves = "transition-[flex-grow,flex-basis,margin] duration-500 ease-[cubic-bezier(0.3,0.7,0.1,1)] motion-reduce:transition-none"

export function Progress({ chapters, index, seconds, running, full, onDone }: {
  /** Each chapter's cards, by their place in the story. */
  chapters: { chapter: string; cards: number[] }[]
  index: number
  seconds: (index: number) => number
  running: boolean
  /** Show the card's segment full rather than filling, for a story that isn't moving on by itself. */
  full: boolean
  onDone: () => void
}) {
  return (
    <div className="pointer-events-none absolute inset-x-4 top-[max(1rem,env(safe-area-inset-top))] z-20 flex h-[3px] [contain:layout] max-sm:right-20" style={{ gap: GAP }} aria-hidden="true">
      {chapters.map(({ chapter, cards }) => {
        const open = cards.includes(index)
        return (
          // The gaps inside an open chapter are its basis, so what's left divides into equal segments across the whole bar.
          <span key={chapter} className={cn("flex min-w-0", moves)} style={{ flexGrow: open ? cards.length : 1, flexBasis: open ? (cards.length - 1) * GAP : 0 }}>
            {cards.map((card, i) => (
              // Closed, the first segment is the whole chapter and the rest fold into it.
              <span key={card} className={cn("min-w-0 basis-0 overflow-hidden rounded-full bg-white/25", moves)}
                style={{ flexGrow: open || i === 0 ? 1 : 0, marginLeft: open && i > 0 ? GAP : 0 }}>
                <Fill state={card < index || (card === index && full) ? "past" : card === index ? "now" : "ahead"}
                  seconds={seconds(card)} running={running} onDone={onDone} />
              </span>
            ))}
          </span>
        )
      })}
    </div>
  )
}
