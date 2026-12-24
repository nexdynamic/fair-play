/** A vinyl record: grooves that turn under a light that doesn't, and a label. */
import { cn } from "cn"
import { useState } from "react"
import type { Palette } from "@/components/vibes/led"

export function Disc({ art, palette, spinning, className }: { art?: string; palette: Palette; spinning?: boolean; className?: string }) {
  const [failed, setFailed] = useState(false)
  return (
    <span aria-hidden="true" className={cn("record-disc relative block aspect-square rounded-full", className)}>
      <span className={cn("absolute inset-0 rounded-full", spinning && "record-disc-spin")}
        style={{ background: "repeating-radial-gradient(circle at 50% 50%, #0b0b0d 0 1.5px, #1b1b1f 1.5px 3px)" }}>
        {/* A wobble in the pressing, so turning shows. */}
        <span className="absolute inset-0 rounded-full opacity-50" style={{ background: "conic-gradient(from 20deg, transparent 0 12%, rgb(255 255 255 / 0.05) 18%, transparent 24% 60%, rgb(255 255 255 / 0.04) 68%, transparent 76%)" }} />
        <span className="absolute inset-[31%] grid place-items-center overflow-hidden rounded-full" style={{ background: palette.dim }}>
          {art && !failed && <img src={art} alt="" loading="lazy" decoding="async" onError={() => setFailed(true)} className="absolute inset-0 size-full object-cover" />}
          <span className="relative size-[14%] rounded-full bg-black ring-1 ring-white/20" />
        </span>
      </span>
      <span className="absolute inset-0 rounded-full" style={{ background: "conic-gradient(from 35deg, transparent 0 6%, rgb(255 255 255 / 0.16) 12%, transparent 19% 54%, rgb(255 255 255 / 0.12) 61%, transparent 69%)", mask: "radial-gradient(circle, transparent 32%, #000 32.5%)" }} />
      <span className="absolute inset-0 rounded-full shadow-[inset_0_0_0_1px_rgb(255_255_255/0.08),0_18px_40px_-16px_rgb(0_0_0/0.9)]" />
    </span>
  )
}
