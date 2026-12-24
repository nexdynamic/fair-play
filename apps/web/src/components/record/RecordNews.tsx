/** A finished month or year announced on the player, until you play or dismiss it. */
import { XIcon } from "@phosphor-icons/react"
import { AnimatePresence, m, useReducedMotion } from "motion/react"
import { Button } from "@/components/ui/button"
import { useFreshRecord, useSeenRecords } from "@/hooks/use-record"
import { Disc } from "./Disc"
import { periodLook, periodName, useStory } from "./Records"

export function RecordNews({ hidden }: { hidden?: boolean }) {
  const still = !!useReducedMotion()
  const fresh = useFreshRecord()
  const { markSeen } = useSeenRecords()
  const { play, story } = useStory()
  return (
    <>
      <AnimatePresence>
        {fresh && !hidden && (
          <m.aside key={fresh.id} aria-label="New Track Record"
            initial={{ opacity: 0, y: still ? 0 : 24 }} animate={{ opacity: 1, y: 0 }} exit={{ opacity: 0, y: still ? 0 : 12, transition: { duration: 0.2 } }}
            transition={{ type: "spring", duration: 0.7, bounce: 0.15, delay: 0.8 }}
            className="fixed top-[calc(var(--bar-height)+0.25rem)] right-4 left-4 z-30 mx-auto flex max-w-sm items-center gap-3 overflow-hidden rounded-3xl border border-white/10 py-2.5 pr-2 pl-2.5 text-white shadow-[0_24px_60px_-20px_rgb(0_0_0/0.9)] sm:top-auto sm:right-6 sm:bottom-6 sm:left-auto sm:mx-0 sm:w-[23rem]"
            style={{ background: `linear-gradient(100deg, ${periodLook(fresh).palette.ground}, #0e0e10)` }}>
            <button type="button" onClick={() => play(fresh)} className="flex min-w-0 flex-1 items-center gap-3.5 rounded-2xl text-left outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50">
              <Disc art={fresh.art[0]} palette={periodLook(fresh).palette} spinning={!still} className="size-14 shrink-0" />
              <span className="grid min-w-0">
                <span className="truncate font-heading text-lg leading-tight">{periodName(fresh)}</span>
                <span className="truncate text-sm text-white/65">Your Track Record is out</span>
              </span>
            </button>
            <Button variant="ghost" size="icon" aria-label="Dismiss" onClick={() => markSeen(fresh.id)}
              className="shrink-0 rounded-full text-white/60 hover:bg-white/10 hover:text-white"><XIcon /></Button>
          </m.aside>
        )}
      </AnimatePresence>
      {story}
    </>
  )
}
