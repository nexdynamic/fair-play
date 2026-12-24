import { useEffect, useRef } from "react"
import { clock } from "@/lib/format"
import { PlaybackClock } from "@/lib/playback-clock"
import type { PlayerState } from "@/lib/api/types"

/** Kept for non-animated consumers. The visible player uses a monotonic clock. */
export function elapsedSeconds(player: PlayerState, readAt: number, now: number): number {
  const live = player.status === "play" ? Math.max(0, now - readAt) / 1000 : 0
  const value = Math.max(0, player.seek / 1000 + live)
  return player.duration > 0 ? Math.min(value, player.duration) : value
}

export function PlaybackProgress({ player, readAt, pending = false, duration }: { player: PlayerState | null; readAt: number; pending?: boolean; duration?: number }) {
  const playback = useRef(new PlaybackClock())
  const root = useRef<HTMLDivElement>(null)
  const bar = useRef<HTMLDivElement>(null)
  const label = useRef<HTMLSpanElement>(null)
  useEffect(() => {
    if (!player) return
    playback.current.update(player, player.receivedAt ?? performance.now())
    let frame = 0
    let lastText = ""
    let lastPaint = -Infinity
    const reduced = window.matchMedia("(prefers-reduced-motion: reduce)").matches
    const paint = (now: number) => {
      const shown = playback.current.position(now)
      const ratio = player.duration > 0 ? shown / player.duration : 0
      if (!reduced || now - lastPaint >= 250) {
        if (bar.current) bar.current.style.transform = `scaleX(${ratio})`
        lastPaint = now
      }
      const text = clock(shown) || "0:00"
      if (text !== lastText) {
        if (label.current) label.current.textContent = text
        root.current?.setAttribute("aria-valuenow", String(Math.round(ratio * 100)))
        root.current?.setAttribute("aria-valuetext", `${text} of ${clock(player.duration)}`)
        lastText = text
      }
      if (player.status === "play" && !document.hidden) frame = requestAnimationFrame(paint)
    }
    const visible = () => { cancelAnimationFrame(frame); paint(performance.now()) }
    visible()
    document.addEventListener("visibilitychange", visible)
    return () => { cancelAnimationFrame(frame); document.removeEventListener("visibilitychange", visible) }
  }, [player, readAt])

  if (pending) {
    return (
      <div className="playback-progress now-compact-gap mt-8" role="progressbar" aria-label="Waiting for audio">
        <div className="h-1 overflow-hidden rounded-full bg-foreground/15">
          <div className="playback-progress-pending h-full w-1/4 rounded-full bg-primary/65" />
        </div>
        <div className="mt-2 flex justify-between text-xs text-muted-foreground tabular-nums">
          <span>0:00</span><span>{clock(duration ?? 0) || "0:00"}</span>
        </div>
      </div>
    )
  }
  // With no track it is an empty bar, so the player looks and sits the same.
  // The keys keep the painted time from outliving its track.
  if (!player || !player.title || player.duration <= 0) {
    return (
      <div key="empty" className="playback-progress now-compact-gap mt-8" aria-hidden="true">
        <div className="h-1 rounded-full bg-foreground/15" />
        <div className="mt-2 flex justify-between text-xs text-muted-foreground/60 tabular-nums"><span>0:00</span><span>0:00</span></div>
      </div>
    )
  }
  return (
    <div key="track" ref={root} className="playback-progress now-compact-gap mt-8" role="progressbar" aria-label="Track progress" aria-valuemin={0} aria-valuemax={100}>
      <div className="h-1 overflow-hidden rounded-full bg-foreground/15">
        <div ref={bar} className="h-full origin-left rounded-full bg-primary" style={{ transform: "scaleX(0)" }} />
      </div>
      <div className="mt-2 flex justify-between text-xs text-muted-foreground tabular-nums">
        <span ref={label}>0:00</span><span>{clock(player.duration)}</span>
      </div>
    </div>
  )
}
