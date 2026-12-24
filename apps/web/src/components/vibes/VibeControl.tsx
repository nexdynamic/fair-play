/**
 * Pick a vibe on the player: the button that opens the picker, the vibe in
 * play (opening the picker again changes it) and clearing it. Choosing a vibe
 * goes through /api/vibe; the server decides when it starts.
 */
import { XIcon } from "@phosphor-icons/react"
import { useReducedMotion } from "motion/react"
import { useMemo, useRef, useState, type PointerEvent } from "react"
import { toast } from "sonner"
import { useSetVibe, useVibes } from "@/hooks/use-server"
import { usePlayStudioVibe } from "@/hooks/use-vibe-studio"
import type { VibeConfig } from "@/lib/api/vibe-studio"
import type { PlaybackState, PlayerState, QueueResponse } from "@/lib/api/types"
import { isExternal } from "@/lib/stage"
import { useIdentity } from "@/providers/identity"
import { LedMatrix } from "./LedMatrix"
import { PALETTES, lookFor, looksFor, type Look } from "./led"
import { VibePicker, type VibeTiming } from "./VibePicker"
import { VibeStudio } from "./VibeStudio"

interface VibeControlProps {
  playback: PlaybackState
  player: PlayerState | null
  queue: QueueResponse | undefined
}

/** When a vibe chosen now would start. */
export function vibeTiming(playback: PlaybackState, queue: QueueResponse | undefined): VibeTiming {
  if (queue?.queue.length) return "when-clear"
  const radio = playback.mode === "autoplay" && ["playing", "paused"].includes(queue?.autoplay?.status ?? "")
  return playback.enabled && (playback.current || radio) ? "after-track" : "now"
}

/** Why a vibe can't start, if it can't. */
export function vibeBlocked(playback: PlaybackState, player: PlayerState | null): string | null {
  if (!player) return "The player isn’t answering."
  if (!playback.enabled && (isExternal(player) || player.status === "play" || player.status === "pause")) {
    return "Something else is playing on the speakers."
  }
  return null
}

export function VibeControl({ playback, player, queue }: VibeControlProps) {
  const { withName } = useIdentity()
  const [open, setOpen] = useState(false)
  const [studio, setStudio] = useState(false)
  const vibes = useVibes(open)
  const choose = useSetVibe()
  const play = usePlayStudioVibe()
  const active = playback.vibe ?? null

  const pick = (name: string | null) =>
    new Promise<boolean>((resolve) => {
      const ran = withName(() => choose.mutate(name, {
        onSuccess: () => resolve(true),
        onError: (error) => { toast.error(error.message, { id: "playback-action" }); resolve(false) },
      }))
      if (!ran) {
        setOpen(false)
        resolve(false)
      }
    })

  const playStudio = (config: VibeConfig, name: string) =>
    new Promise<boolean>((resolve) => {
      const ran = withName(() => play.mutate({ config, name }, {
        onSuccess: () => resolve(true),
        onError: (error) => { toast.error(error.message, { id: "playback-action" }); resolve(false) },
      }))
      if (!ran) {
        setStudio(false)
        resolve(false)
      }
    })
  const timing = vibeTiming(playback, queue)
  const blocked = vibeBlocked(playback, player)

  return (
    <>
      <VibeButton active={active} clearing={choose.isPending} onOpen={() => setOpen(true)} onClear={() => void pick(null)} />
      <VibePicker open={open} onOpenChange={setOpen} vibes={vibes.data ?? null}
        timing={timing} blocked={blocked} busy={choose.isPending}
        onPick={(vibe) => pick(vibe.name)} onStudio={() => { setOpen(false); setStudio(true) }} />
      <VibeStudio open={studio} onOpenChange={setStudio} timing={timing} blocked={blocked} busy={play.isPending} onPlay={playStudio} />
    </>
  )
}

/** What the idle button wakes to under the pointer: a slow wave in plain white. */
const RESTING: Look = { pattern: "wave", palette: PALETTES.chalk, bpm: 96, seed: 7 }

const segment =
  "relative isolate flex h-full items-center outline-none transition-[background-color] duration-150 ease-out focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:ring-inset"

/**
 * The vibe in play, lit with its card's LED panel, with clearing it as the
 * pill's second half. With no vibe it's a quiet pill that wakes to a neutral
 * LED wave and a shimmer under the pointer.
 */
function VibeButton({ active, clearing, onOpen, onClear }: { active: string | null; clearing: boolean; onOpen: () => void; onClear: () => void }) {
  const still = !!useReducedMotion()
  const [hot, setHot] = useState(false)
  const pointer = useRef<{ x: number; y: number } | null>(null)
  // The same look the vibe's card has in the picker, once the list is in.
  const vibes = useVibes(!!active)
  const look = useMemo(() => {
    if (!active) return RESTING
    const names = vibes.data?.map((vibe) => vibe.name) ?? []
    const i = names.indexOf(active)
    return i < 0 ? lookFor(active) : looksFor(names)[i]
  }, [active, vibes.data])

  const track = {
    onPointerEnter: () => setHot(true),
    onPointerLeave: () => { setHot(false); pointer.current = null },
    onPointerMove: (event: PointerEvent<HTMLElement>) => {
      const box = event.currentTarget.getBoundingClientRect()
      pointer.current = { x: (event.clientX - box.left) / box.width, y: (event.clientY - box.top) / box.height }
    },
  }

  if (!active) {
    return (
      <button type="button" onClick={onOpen} {...track}
        className="group/vibe relative isolate flex h-11 items-center overflow-hidden rounded-full border border-foreground/12 bg-foreground/8 px-5 text-sm font-medium text-foreground outline-none transition-[background-color,color,border-color,scale] duration-200 ease-out hover:border-white/15 hover:text-white focus-visible:ring-[3px] focus-visible:ring-ring/50 active:scale-[0.97]">
        <LedMatrix look={RESTING} cols={26} energy={hot ? 0.8 : 0} pointer={pointer} still={still || !hot}
          className="absolute inset-0 -z-2 size-full opacity-0 transition-opacity duration-300 ease-out group-hover/vibe:opacity-100 group-focus-visible/vibe:opacity-100" />
        <span aria-hidden="true" className="absolute inset-0 -z-1 bg-black/35 opacity-0 transition-opacity duration-300 group-hover/vibe:opacity-100" />
        {/* One sweep of light across the pill as the pointer arrives. */}
        <span aria-hidden="true"
          className="pointer-events-none absolute inset-y-0 left-0 w-1/2 -translate-x-full skew-x-[-20deg] bg-linear-to-r from-transparent via-white/30 to-transparent transition-none group-hover/vibe:translate-x-[300%] group-hover/vibe:transition-transform group-hover/vibe:duration-900 group-hover/vibe:ease-out motion-reduce:hidden" />
        Pick a vibe
      </button>
    )
  }

  return (
    <div role="group" aria-label="Vibe" {...track}
      className="relative isolate flex h-11 items-stretch overflow-hidden rounded-full text-white [text-shadow:0_1px_6px_rgb(0_0_0/0.6)] shadow-[0_10px_30px_-12px_rgb(0_0_0/0.7)] ring-1 ring-white/10 ring-inset">
      <LedMatrix look={look} cols={30} energy={hot ? 1 : 0.7} pointer={pointer} still={still} className="absolute inset-0 -z-2 size-full" />
      {/* The vibe cards' scrim, flat across the pill, so the name reads over any pattern. */}
      <span aria-hidden="true" className="absolute inset-0 -z-1 bg-black/55" />
      <button type="button" onClick={onOpen} aria-label={`Vibe: ${active}. Change vibe`}
        className={`${segment} max-w-56 min-w-0 pr-3.5 pl-5 text-sm font-medium hover:bg-white/10 active:bg-white/15`}>
        <span className="truncate">{active}</span>
      </button>
      <span aria-hidden="true" className="my-2.5 w-px bg-white/25" />
      <button type="button" onClick={onClear} disabled={clearing} aria-label="Clear vibe"
        className={`${segment} w-11 justify-center pr-0.5 text-white/75 hover:bg-white/10 hover:text-white active:bg-white/15 disabled:opacity-50`}>
        <XIcon className="size-4" aria-hidden="true" />
      </button>
    </div>
  )
}
