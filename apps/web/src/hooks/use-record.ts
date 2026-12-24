/**
 * Track Record: the story of a range of days, which months and years have one,
 * and which finished ones you haven't seen. A story has a chapter about you,
 * so it is cached per person.
 */
import { useQuery } from "@tanstack/react-query"
import { useCallback, useSyncExternalStore } from "react"
import { useInstance } from "@/hooks/use-instance"
import { can } from "@/lib/admin"
import { api } from "@/lib/api/endpoints"
import type { RecordPeriod } from "@/lib/api/types"
import { useIdentity } from "@/providers/identity"

export function useRecord(range: { from: string; to: string } | null) {
  const { identity } = useIdentity()
  return useQuery({
    queryKey: ["record", identity?.id, range?.from, range?.to],
    queryFn: ({ signal }) => api.record(range?.from ?? "", range?.to ?? "", signal),
    enabled: !!range,
    staleTime: 5 * 60_000,
  })
}

/** Whether you can open Track Record here. */
export function useRecordAllowed() {
  const { identity } = useIdentity()
  const { record } = useInstance()
  return record && can(identity, "record.read")
}

export function useRecordPeriods() {
  const allowed = useRecordAllowed()
  return useQuery({
    queryKey: ["record-periods"],
    queryFn: ({ signal }) => api.recordPeriods(signal),
    enabled: allowed,
    staleTime: 10 * 60_000,
    // A tab left open over the end of the month still hears about the new one.
    refetchInterval: 60 * 60_000,
  })
}

// ── Seen ───────────────────────────────────────────────────────────────────

const listeners = new Set<() => void>()
const seenKey = (person: string) => `fair-play-records-seen:${person}`
// Private windows can refuse storage; what was seen then lasts for the visit.
const visit = new Map<string, string>()

function readSeen(person: string) {
  try {
    return localStorage.getItem(seenKey(person)) ?? visit.get(person) ?? ""
  } catch {
    return visit.get(person) ?? ""
  }
}

function subscribe(listener: () => void) {
  listeners.add(listener)
  window.addEventListener("storage", listener)
  return () => {
    listeners.delete(listener)
    window.removeEventListener("storage", listener)
  }
}

/** Which finished records you have opened or dismissed in this browser. */
export function useSeenRecords() {
  const { identity } = useIdentity()
  const person = identity?.id ?? ""
  const text = useSyncExternalStore(subscribe, () => readSeen(person))
  const seen = text ? text.split(",") : []
  const markSeen = useCallback((...ids: string[]) => {
    const all = [...new Set([...readSeen(person).split(",").filter(Boolean), ...ids])].join(",")
    visit.set(person, all)
    try { localStorage.setItem(seenKey(person), all) } catch { /* kept for the visit */ }
    listeners.forEach((listener) => listener())
  }, [person])
  return { seen, markSeen }
}

/** How long after it ends a record is announced for. */
const NEWS_DAYS = 14

const dayNumber = (day: string) => Date.parse(`${day}T00:00:00Z`) / 86_400_000

/** The finished record to announce: the newest, a year before its December. */
export function freshRecord(periods: RecordPeriod[], today: string, seen: string[]): RecordPeriod | null {
  return periods.find((period) => period.complete && !seen.includes(period.id)
    && dayNumber(today) - dayNumber(period.to) <= NEWS_DAYS) ?? null
}

export function useFreshRecord(): RecordPeriod | null {
  const periods = useRecordPeriods()
  const { seen } = useSeenRecords()
  return periods.data ? freshRecord(periods.data.periods, periods.data.today, seen) : null
}
