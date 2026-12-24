/** Start, pause/resume, skip and release. All go through /api/playback; a name is needed first. */
import { PauseIcon, PlayIcon, SkipForwardIcon } from "@phosphor-icons/react"
import { useRef } from "react"
import { toast } from "sonner"
import { StateTransition } from "@/components/motion/state-transition"
import { Button } from "@/components/ui/button"
import { usePlaybackRights } from "@/hooks/use-playback-policy"
import { usePlaybackAction } from "@/hooks/use-server"
import type { PlaybackAction, PlaybackState, PlayerState } from "@/lib/api/types"
import { useIdentity } from "@/providers/identity"

export function PlaybackControls({ playback, player }: { playback: PlaybackState; player: PlayerState | null }) {
  const { withName, identity } = useIdentity()
  const rights = usePlaybackRights()
  const mutation = usePlaybackAction()
  const busy = mutation.isPending
  const skipping = busy && mutation.variables === "next"
  const inFlight = useRef<{ action: PlaybackAction; count: number } | null>(null)

  const run = (action: PlaybackAction) => {
    // Skip can be pressed again while a skip is on its way; nothing else overlaps.
    const pending = inFlight.current
    if (pending && !(pending.action === "next" && action === "next")) return
    const ran = withName(() => {
      inFlight.current = { action, count: (pending?.count ?? 0) + 1 }
      void mutation.mutateAsync(action)
        .catch((error: Error) => toast.error(error.message, { id: "playback-action" })) // Repeats replace each other.
        .finally(() => {
          const left = (inFlight.current?.count ?? 1) - 1
          inFlight.current = left > 0 ? { action, count: left } : null
        })
    })
    if (!ran) toast("Add your name, then choose the control again.")
  }

  const radio = playback.mode === "autoplay"
  const paused = playback.mode === "paused" || (radio && player?.status === "pause")
  const mine = !radio && Boolean(playback.current?.id) && playback.current?.person === identity?.id
  const canSkip = rights.control && (rights.skipAny || mine)
  return (
    // Start and the transport swap in place; so do pause and play. An inert
    // copy of the wider transport sizes the slot, so the swap never reflows.
    <div className="transport-stack grid *:[grid-area:1/1]">
    <div inert aria-hidden="true" className="invisible flex items-center gap-3">
      <Button size="icon-2xl" tabIndex={-1}><PauseIcon className="size-6" /></Button>
      <Button variant="player" size="icon-xl" tabIndex={-1}><SkipForwardIcon className="size-4" /></Button>
      <Button variant="ghost" size="lg" tabIndex={-1}>Release control</Button>
    </div>
    <StateTransition stateKey={playback.enabled ? "transport" : "start"} className="flex items-center gap-3">
      {!playback.enabled ? (
        <Button size="xl" disabled={busy || !player || !rights.control} onClick={() => run("start")}>
          <PlayIcon weight="fill" data-icon="inline-start" />
          Start the jukebox
        </Button>
      ) : (
        <>
          <Button
            size="icon-2xl"
            aria-label={paused ? "Resume" : "Pause"}
            disabled={busy || !rights.control || (!radio && !playback.current?.observed)}
            onClick={() => run(paused ? "resume" : "pause")}
          >
            <StateTransition stateKey={paused ? "play" : "pause"}>
              {paused ? <PlayIcon weight="fill" className="size-6" /> : <PauseIcon weight="fill" className="size-6" />}
            </StateTransition>
          </Button>
          <Button variant="player" size="icon-xl" aria-label={radio ? "Skip radio" : "Skip to the next request"} disabled={!canSkip || (!busy && !radio && !playback.current)} aria-disabled={(busy && !skipping) || undefined}
            aria-busy={skipping || undefined} onClick={() => run("next")}>
            <SkipForwardIcon weight="fill" className="size-4" />
          </Button>
          <Button variant="ghost" size="lg" className="text-muted-foreground hover:text-foreground" disabled={busy || !rights.control} onClick={() => run("release")}>
            Release control
          </Button>
        </>
      )}
    </StateTransition>
    </div>
  )
}
