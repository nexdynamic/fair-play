/** Volume and mute for the Volumio output. Behaviour lives in useVolume. */
import { SpeakerHighIcon, SpeakerSlashIcon } from "@phosphor-icons/react"
import { StateTransition } from "@/components/motion/state-transition"
import { Button } from "@/components/ui/button"
import { Slider } from "@/components/ui/slider"
import type { VolumeControl as Volume } from "@/hooks/use-volume"

const first = (value: number | readonly number[]): number => (typeof value === "number" ? value : (value[0] ?? 0))

export function VolumeControl({ volume }: { volume: Volume }) {
  const usable = volume.availability === "ready"
  const shown = volume.muted ? 0 : volume.level
  return (
    <div className="volume-control flex w-full max-w-64 items-center gap-3" title={volume.reason || undefined} data-state={volume.availability}>
      <Button
        variant="ghost"
        size="icon"
        aria-label={volume.muted ? "Unmute" : "Mute"}
        aria-pressed={volume.muted}
        disabled={!usable}
        onClick={volume.toggleMute}
        className="aria-pressed:bg-transparent aria-pressed:text-foreground"
      >
        <StateTransition stateKey={volume.muted ? "muted" : "sound"}>
          {volume.muted ? <SpeakerSlashIcon className="size-4" /> : <SpeakerHighIcon className="size-4" />}
        </StateTransition>
      </Button>
      <Slider
        aria-label="Volume"
        className="flex-1"
        value={[shown]}
        min={0}
        max={100}
        step={1}
        disabled={!usable}
        onPointerDown={() => volume.setDragging(true)}
        onPointerCancel={() => volume.setDragging(false)}
        onPointerUp={() => volume.setDragging(false)}
        onValueChange={(value: number | readonly number[]) => volume.change(first(value))}
        onValueCommitted={(value: number | readonly number[]) => volume.commit(first(value))}
        getAriaValueText={() => (volume.muted ? `Muted, volume ${volume.level} percent` : `${volume.level} percent`)}
      />
      <span className="w-10 text-right text-sm text-muted-foreground tabular-nums" aria-hidden="true">
        {volume.availability === "fixed" ? "Fixed" : usable && !volume.muted ? volume.level : ""}
      </span>
    </div>
  )
}
