/**
 * Shows the playback notice as one toast that holds still. It waits out blips,
 * stays long enough to read, changes in place, and once dismissed stays away
 * until something else is wrong.
 */
import { useEffect, useRef } from "react"
import { toast } from "sonner"
import type { FailedRequest } from "@/lib/api/types"
import type { Notice } from "@/lib/notice"

const NOTICE_TOAST = "playback-notice"
/** The least time a notice stays up. */
export const NOTICE_HOLD = 4000

const text = (notice: Notice) => `${notice.id}\n${notice.title}\n${notice.detail ?? ""}`

export function useNotice(notice: Notice | null) {
  const wanted = notice ? text(notice) : ""
  const latest = useRef(notice)
  const pending = useRef<{ id: string; since: number } | null>(null)
  const shown = useRef<{ id: string; text: string; at: number } | null>(null)
  const dismissed = useRef("")

  useEffect(() => {
    latest.current = notice
  })

  useEffect(() => {
    const next = latest.current
    const now = Date.now()
    if (!next) dismissed.current = ""
    pending.current = !next ? null : pending.current?.id === next.id ? pending.current : { id: next.id, since: now }
    if (next && dismissed.current === wanted) return
    if ((shown.current?.text ?? "") === wanted) return

    const apply = () => {
      if (!next) {
        shown.current = null
        toast.dismiss(NOTICE_TOAST)
        return
      }
      dismissed.current = ""
      const same = shown.current?.id === next.id
      shown.current = { id: next.id, text: wanted, at: same && shown.current ? shown.current.at : Date.now() }
      const options = {
        id: NOTICE_TOAST,
        // Undefined would keep the previous notice's detail.
        description: next.detail ?? "",
        duration: Infinity,
        closeButton: true,
        onDismiss: () => {
          if (shown.current?.text !== wanted) return
          dismissed.current = wanted
          shown.current = null
        },
      }
      if (next.tone === "error") toast.error(next.title, { ...options, richColors: true })
      else toast.message(next.title, options)
    }

    const held = shown.current && shown.current.id !== next?.id ? shown.current.at + NOTICE_HOLD : 0
    const due = next && pending.current && shown.current?.id !== next.id ? pending.current.since + next.after : 0
    const wait = Math.max(held, due) - now
    if (wait <= 0) { apply(); return }
    const timer = window.setTimeout(apply, wait)
    return () => window.clearTimeout(timer)
  }, [wanted])
}

/** Says once which request couldn't play. The queue keeps the list, with Retry. */
export function useFailedRequestToasts(failed: readonly FailedRequest[] | undefined) {
  const seen = useRef<Set<number> | null>(null)
  useEffect(() => {
    if (!failed) return
    const known = seen.current
    seen.current = new Set([...(known ?? []), ...failed.map((entry) => entry.id)])
    if (!known) return
    for (const entry of failed) {
      if (known.has(entry.id) || entry.error.startsWith("Skipped")) continue
      toast.error(`Couldn’t play ${entry.track.title}`, { id: `failed-${entry.id}`, description: entry.error, duration: 8000, richColors: true })
    }
  }, [failed])
}
