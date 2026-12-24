/**
 * The queue panel: search, what's playing, then everyone's requests in turn
 * order with when each should start.
 *
 * Rows have one fixed height, so the list is windowed: only rows near the
 * viewport mount, each placed with a transform. A reorder is then a CSS
 * transform transition, cheap at any queue size. Dragging one of your tracks
 * follows the pointer frame by frame (written straight to the row's style)
 * while your other tracks trade places among your own turns; everyone else
 * keeps theirs.
 */
import { TrashSimpleIcon } from "@phosphor-icons/react"
import { m } from "motion/react"
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type PointerEvent } from "react"
import { toast } from "sonner"
import { Button } from "@/components/ui/button"
import { useClearMyRequests, useRemoveRequest, useReorderRequests } from "@/hooks/use-server"
import type { FailedRequest, MusicAccount, Person, PlayerState, QueueEntry } from "@/lib/api/types"
import { prompt } from "@/lib/prompt"
import { duration, queueLength, startTimes } from "@/lib/queue-times"
import { moveMine, myOrder, placeMine, sameOrder } from "@/lib/reorder"
import type { StageModel } from "@/lib/stage"
import { useIdentity } from "@/providers/identity"
import { FailedRequests } from "./FailedRequests"
import { IdleMatrix } from "@/components/motion/idle-matrix"
import { WaitingGroups } from "./WaitingGroups"
import { QueueItem } from "./QueueItem"
import { QueueNow, useRemaining } from "./QueueNow"
import { QueueSearchField, QueueSearchResults } from "./QueueSearch"

interface QueuePanelProps {
  /** Music accounts; requests for a switched-off one are shown as waiting. */
  accounts?: MusicAccount[]
  /** Who's who, by person id: guest marks and real names beside display names. */
  people?: Record<string, Person>
  queue: QueueEntry[]
  failed: FailedRequest[]
  /** Shown above the list when the queue couldn't refresh. */
  issue: string
  /** What's playing, shown at the top; the queue's start times count from it. */
  stage?: StageModel
  player?: PlayerState | null
  /** Beside the search field when the panel is a sheet. */
  close?: React.ReactNode
  /** Opens the app-wide music search when the empty state invites a request. */
  onFindTrack?: () => void
}

// Rows are 3.75rem tall with a 2px gap. The root font grows with the screen
// (index.css), so the slot size in px is read from it rather than fixed.
const ROW_REM = 3.75
const GAP = 2

function rootFontSize() {
  return typeof document === "undefined" ? 16 : parseFloat(getComputedStyle(document.documentElement).fontSize) || 16
}

function useRowSize() {
  const [rem, setRem] = useState(rootFontSize)
  useEffect(() => {
    const update = () => setRem(rootFontSize())
    window.addEventListener("resize", update)
    return () => window.removeEventListener("resize", update)
  }, [])
  const ROW = ROW_REM * rem
  return { ROW, STRIDE: ROW + GAP }
}
const OVERSCAN = 6
const LANDED_FOR = 650
const EDGE = 56

interface Drag {
  id: number
  base: QueueEntry[]
  /** Base-order indexes of your rows: the turns a track can move between. */
  slots: number[]
  home: number
  startY: number
  startScroll: number
  pointerY: number
  last: number
  lastAt: number
  tilt: number
  frame: number
}

const slotsOf = (queue: QueueEntry[], person: string) => queue.flatMap((entry, index) => entry.person === person ? [index] : [])

export function QueuePanel({ queue: everyone, failed, issue, accounts = [], people = {}, stage, player = null, close, onFindTrack }: QueuePanelProps) {
  // Requests waiting for an account that's off sit in their own groups below
  // the turns; only the rest are in the list you reorder.
  const queue = useMemo(() => everyone.filter((entry) => !entry.waitingFor), [everyone])
  const waitingEntries = useMemo(() => everyone.filter((entry) => entry.waitingFor), [everyone])
  const { ROW, STRIDE } = useRowSize()
  const { identity } = useIdentity()
  const remove = useRemoveRequest()
  const reorder = useReorderRequests()
  const clear = useClearMyRequests()
  const held = (entry: QueueEntry) => !!entry.waitingFor
  const scroller = useRef<HTMLDivElement>(null)
  const list = useRef<HTMLOListElement>(null)
  const field = useRef<HTMLInputElement>(null)
  const rows = useRef(new Map<number, HTMLLIElement>())
  const drag = useRef<Drag | null>(null)
  const unlisten = useRef<() => void>(() => undefined)
  const [dragging, setDragging] = useState<{ id: number; base: QueueEntry[] } | null>(null)
  const [preview, setPreview] = useState<QueueEntry[] | null>(null)
  const previewRef = useRef<QueueEntry[] | null>(null)
  const [landed, setLanded] = useState<number | null>(null)
  const [focused, setFocused] = useState<number | null>(null)
  const [view, setView] = useState({ top: 0, height: 900 })
  const [announcement, setAnnouncement] = useState("")
  const [term, setTerm] = useState("")
  const [settledTerm, setSettledTerm] = useState("")
  const [eager, setEager] = useState(false)
  const remaining = useRemaining(player)
  const person = identity?.id ?? ""
  const owned = myOrder(queue, person)
  const busy = reorder.isPending || remove.isPending || clear.isPending
  // Removing or clearing changes the turns under a drag; reordering doesn't.
  const clearing = remove.isPending || clear.isPending
  const mineCount = owned.length + failed.filter((item) => item.person === person).length
  const shown = preview ?? queue
  const times = startTimes(shown, held, remaining)
  const total = queueLength(queue, held)
  const searching = term.trim().length > 0
  const hasList = !searching && queue.length > 0

  const showPreview = useCallback((next: QueueEntry[] | null) => { previewRef.current = next; setPreview(next) }, [])

  // Search once typing pauses.
  useEffect(() => {
    const timer = window.setTimeout(() => setSettledTerm(term.trim()), 300)
    return () => window.clearTimeout(timer)
  }, [term])

  // Which slice of the list is on screen.
  useLayoutEffect(() => {
    const node = scroller.current
    if (!node || !hasList) return
    let frame = 0
    const read = () => {
      frame = 0
      setView({ top: node.scrollTop - (list.current?.offsetTop ?? 0), height: node.clientHeight })
    }
    const onScroll = () => { if (!frame) frame = requestAnimationFrame(read) }
    onScroll()
    node.addEventListener("scroll", onScroll, { passive: true })
    const resize = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(onScroll)
    resize?.observe(node)
    return () => { cancelAnimationFrame(frame); node.removeEventListener("scroll", onScroll); resize?.disconnect() }
  }, [hasList])

  const landedTimer = useRef(0)
  useEffect(() => () => { window.clearTimeout(landedTimer.current); cancelAnimationFrame(drag.current?.frame ?? 0) }, [])
  const settleFrame = useRef(0)
  useEffect(() => () => cancelAnimationFrame(settleFrame.current), [])
  // Pulse the very frame a moved row reaches its turn, not when its easing's
  // long tail finishes: watch where it actually is until it's within a pixel.
  const land = useCallback((id: number) => {
    window.clearTimeout(landedTimer.current)
    cancelAnimationFrame(settleFrame.current)
    const started = performance.now()
    const pulse = () => {
      setLanded(id)
      landedTimer.current = window.setTimeout(() => setLanded(null), LANDED_FOR)
    }
    const watch = () => {
      const row = rows.current.get(id)
      if (!row) return
      if (typeof DOMMatrixReadOnly === "undefined") return pulse()
      const target = parseFloat(row.style.getPropertyValue("--y"))
      const now = new DOMMatrixReadOnly(getComputedStyle(row).transform).m42
      if (Math.abs(now - target) < 1.5 || performance.now() - started > 700) pulse()
      else settleFrame.current = requestAnimationFrame(watch)
    }
    settleFrame.current = requestAnimationFrame(watch)
  }, [])

  async function clearMine() {
    const tracks = `${mineCount} ${mineCount === 1 ? "track" : "tracks"}`
    const cleared = await prompt.confirm({
      title: `Clear your ${tracks}?`,
      description: "Everyone else keeps their turn.",
      confirm: `Clear ${tracks}`,
      destructive: true,
      action: () => clear.mutateAsync(),
    })
    if (cleared) setAnnouncement(`Cleared your ${tracks}.`)
  }

  const save = useCallback((next: QueueEntry[]): boolean => {
    // A save still in flight doesn't block the next: the order sent is the
    // optimistic queue, so they apply in turn.
    if (!person || clearing || sameOrder(queue, next)) return false
    reorder.mutate({ person, ids: [...myOrder(next, person), ...myOrder(waitingEntries, person)] }, {
      onSuccess: () => setAnnouncement("Your track order was saved."),
      onError: (error) => { setAnnouncement(error.message); toast(error.message) },
      // A dropped row holds its new place until the saved order is the queue.
      onSettled: () => showPreview(null),
    })
    return true
  }, [person, clearing, queue, waitingEntries, reorder, showPreview])

  // One frame of a drag: follow the pointer, scroll at the edges, lean with
  // the speed, stretch past your first and last turns, and reshuffle.
  const paint = useCallback(function paint(now: number) {
    const d = drag.current
    const row = d && rows.current.get(d.id)
    const node = scroller.current
    if (!d || !row || !node) return
    const box = node.getBoundingClientRect()
    if (d.pointerY < box.top + EDGE) node.scrollTop -= Math.ceil((box.top + EDGE - d.pointerY) / 6)
    else if (d.pointerY > box.bottom - EDGE) node.scrollTop += Math.ceil((d.pointerY - box.bottom + EDGE) / 6)
    const first = d.slots[0] * STRIDE
    const last = d.slots[d.slots.length - 1] * STRIDE
    let y = d.home * STRIDE + d.pointerY - d.startY + node.scrollTop - d.startScroll
    if (y < first) y = first - 28 * (1 - Math.exp(-(first - y) / 60))
    if (y > last) y = last + 28 * (1 - Math.exp(-(y - last) / 60))
    const speed = (y - d.last) / Math.max(1, now - d.lastAt)
    d.tilt += (Math.max(-3, Math.min(3, speed * 2.5)) - d.tilt) * 0.2
    d.last = y
    d.lastAt = now
    row.style.setProperty("--drag-y", `${y}px`)
    row.style.setProperty("--tilt", `${d.tilt.toFixed(2)}deg`)
    // The nearest of your turns to the row's middle is where it goes.
    const middle = y + ROW / 2
    let turn = 0
    d.slots.forEach((slot, index) => {
      if (Math.abs(slot * STRIDE + ROW / 2 - middle) < Math.abs(d.slots[turn] * STRIDE + ROW / 2 - middle)) turn = index
    })
    const order = myOrder(d.base, person).filter((id) => id !== d.id)
    order.splice(turn, 0, d.id)
    const next = placeMine(d.base, person, order)
    if (!previewRef.current || !sameOrder(previewRef.current, next)) {
      if (navigator.userActivation?.hasBeenActive) navigator.vibrate?.(6)
      showPreview(next)
    }
    d.frame = requestAnimationFrame(paint)
  }, [person, showPreview, ROW, STRIDE])

  function startDrag(id: number, event: PointerEvent<HTMLButtonElement>) {
    const node = scroller.current
    if (event.button !== 0 || clearing || !node) return
    if (drag.current) endDrag(true)
    event.preventDefault()
    try { event.currentTarget.setPointerCapture(event.pointerId) } catch { /* A pointer that is already gone: the drag still ends on pointerup. */ }
    event.currentTarget.focus({ preventScroll: true })
    const home = queue.findIndex((entry) => entry.id === id)
    rows.current.get(id)?.style.setProperty("--drag-y", `${home * STRIDE}px`)
    drag.current = {
      id, base: queue, slots: slotsOf(queue, person), home, startY: event.clientY, startScroll: node.scrollTop,
      pointerY: event.clientY, last: home * STRIDE, lastAt: performance.now(), tilt: 0, frame: requestAnimationFrame(paint),
    }
    setDragging({ id, base: queue })
    showPreview(queue)
    // The window hears the rest of the drag, so it always ends, even if the
    // grip loses pointer capture or the pointer leaves the page.
    const pointer = event.pointerId
    const move = (e: globalThis.PointerEvent) => { if (e.pointerId === pointer && drag.current) drag.current.pointerY = e.clientY }
    const up = (e: globalThis.PointerEvent) => { if (e.pointerId === pointer) endDragRef.current(e.type === "pointercancel") }
    const lost = () => endDragRef.current(true)
    window.addEventListener("pointermove", move)
    window.addEventListener("pointerup", up)
    window.addEventListener("pointercancel", up)
    window.addEventListener("blur", lost)
    unlisten.current = () => {
      window.removeEventListener("pointermove", move)
      window.removeEventListener("pointerup", up)
      window.removeEventListener("pointercancel", up)
      window.removeEventListener("blur", lost)
    }
  }

  const endDrag = useCallback((cancelled: boolean) => {
    const d = drag.current
    if (!d) return
    unlisten.current()
    cancelAnimationFrame(d.frame)
    drag.current = null
    const row = rows.current.get(d.id)
    row?.style.setProperty("--tilt", "0deg")
    const next = previewRef.current
    setDragging(null)
    if (cancelled || !next) { showPreview(null); return }
    if (!sameOrder(d.base, queue)) {
      showPreview(null)
      toast("The queue changed while you were moving a track. Try again.")
      return
    }
    if (save(next)) { land(d.id); return }
    showPreview(null)
  }, [queue, save, land, showPreview])
  const endDragRef = useRef(endDrag)
  useEffect(() => { endDragRef.current = endDrag }, [endDrag])

  useEffect(() => {
    if (dragging === null) return
    const onKey = (event: KeyboardEvent) => { if (event.key === "Escape") { event.stopPropagation(); endDrag(true) } }
    window.addEventListener("keydown", onKey, true)
    return () => window.removeEventListener("keydown", onKey, true)
  }, [dragging, endDrag])

  function moveByKey(id: number, step: -1 | 1) {
    const next = moveMine(queue, person, id, step)
    if (!save(next)) return
    land(id)
    // Keep the moved row in view.
    const slot = next.findIndex((entry) => entry.id === id)
    const node = scroller.current
    const top = (list.current?.offsetTop ?? 0) + slot * STRIDE
    if (node && (top < node.scrollTop || top + ROW > node.scrollTop + node.clientHeight)) {
      node.scrollTo?.({ top: top - node.clientHeight / 2, behavior: "smooth" })
    }
  }

  // Corners: settled rows join their neighbours. While a row is lifted the
  // others keep their corners from before the drag, minus the lifted row.
  const joinOrder = dragging ? dragging.base.filter((entry) => entry.id !== dragging.id) : shown
  const joined = new Map<number, [boolean, boolean]>()
  joinOrder.forEach((entry, index) => {
    if (entry.person !== person) return
    joined.set(entry.id, [joinOrder[index - 1]?.person === person, joinOrder[index + 1]?.person === person])
  })

  const first = Math.max(0, Math.floor(view.top / STRIDE) - OVERSCAN)
  const last = Math.min(shown.length, Math.ceil((view.top + view.height) / STRIDE) + OVERSCAN)
  const visible = shown.flatMap((entry, index) =>
    (index >= first && index < last) || entry.id === dragging?.id || entry.id === focused ? [{ entry, index }] : [])

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex items-center gap-2 px-3.5 pt-3.5 pb-2">
        <QueueSearchField ref={field} value={term} onChange={setTerm} />
        {close}
      </div>
      {stage && !searching && <QueueNow stage={stage} player={player} />}
      {issue && <p role="status" className="mx-4 mt-2 rounded-lg bg-warning/10 px-3 py-2 text-sm text-warning">{issue}</p>}
      <p id="queue-reorder-help" className="sr-only">Drag to another one of your turns, or use the up and down arrow keys. Everyone else keeps their turn. Press Escape to cancel a drag.</p>
      <p aria-live="polite" className="sr-only">{announcement}</p>
      <div ref={scroller} data-queue-scroll className="relative flex min-h-0 flex-1 flex-col overflow-y-auto overscroll-contain px-2 pb-8">
        {searching ? <QueueSearchResults term={settledTerm} /> : everyone.length === 0 ? (
          <m.div initial={{ opacity: 0 }} animate={{ opacity: 1 }} className="flex flex-1 flex-col items-center justify-center px-6 py-10 text-center">
            <IdleMatrix eager={eager} className="mb-4 h-30 w-60" />
            <p className="text-[1.0625rem] font-semibold">Nobody’s waiting</p>
            <p className="mt-1 text-sm text-muted-foreground">Your request plays next.</p>
            <Button variant="player" className="mt-5" onClick={() => onFindTrack ? onFindTrack() : field.current?.focus()}
              onPointerEnter={() => setEager(true)} onPointerLeave={() => setEager(false)}
              onFocus={() => setEager(true)} onBlur={() => setEager(false)}>
              Find a track
            </Button>
          </m.div>
        ) : (
          <>
            {queue.length > 0 && <>
            <div className="flex items-center gap-2 pt-6 pr-1.5 pb-1 pl-3">
              <h2 className="text-[0.9375rem] font-semibold">Up next</h2>
              <span className="text-sm text-muted-foreground tabular-nums">
                {queue.length} {queue.length === 1 ? "track" : "tracks"}, {total.approx ? "~" : ""}{duration(total.seconds)}
              </span>
              {mineCount > 1 && (
                <Button variant="ghost" size="sm" className="ml-auto text-muted-foreground hover:text-foreground" disabled={busy} onClick={() => void clearMine()}>
                  <TrashSimpleIcon data-icon="inline-start" aria-hidden="true" />
                  Clear mine
                </Button>
              )}
            </div>
            <ol
              ref={list}
              className="group/list relative shrink-0"
              style={{ height: shown.length * STRIDE - (STRIDE - ROW) }}
              aria-label="Up next"
              data-sorting={dragging !== null || undefined}
              onFocus={(event) => {
                const id = Number((event.target as HTMLElement).closest<HTMLElement>("[data-request-id]")?.dataset.requestId)
                setFocused(Number.isNaN(id) ? null : id)
              }}
              onBlur={(event) => { if (!event.currentTarget.contains(event.relatedTarget)) setFocused(null) }}
            >
              {visible.map(({ entry, index }) => {
                const mine = entry.person === person
                const [joinTop, joinBottom] = joined.get(entry.id) ?? [false, false]
                return (
                  <QueueItem
                    key={entry.id}
                    ref={(node) => { if (node) rows.current.set(entry.id, node); else rows.current.delete(entry.id) }}
                    entry={entry}
                    who={people[entry.person]}
                    position={index + 1}
                    y={index * STRIDE}
                    mine={mine}
                    held={held(entry)}
                    startsAt={times[index]}
                    joinTop={joinTop}
                    joinBottom={joinBottom}
                    dragging={dragging?.id === entry.id}
                    landed={landed === entry.id}
                    removing={busy}
                    reorderable={mine && owned.length > 1}
                    reorderDisabled={busy}
                    grip={{
                      onPointerDown: (event) => startDrag(entry.id, event),
                    }}
                    onMove={(step) => moveByKey(entry.id, step)}
                    onRemove={(item) => remove.mutate(item.id, { onError: (error) => toast(error.message) })}
                  />
                )
              })}
            </ol>
            </>}
            <WaitingGroups entries={waitingEntries} accounts={accounts} people={people} />
          </>
        )}
        {!searching && <FailedRequests failed={failed} />}
      </div>
    </div>
  )
}
