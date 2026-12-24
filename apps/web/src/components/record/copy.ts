/**
 * Track Record's words. The server sends each card's numbers with the
 * baselines that give them meaning; this turns them into lines. Wording
 * follows the size of the thing (a busiest day twice the usual earns a
 * remark, a slightly busy one doesn't), and where there are several ways to
 * say it, the deck's seed chooses, so a range always reads the same and the
 * next one reads differently.
 */
import { clockOptions } from "@/lib/instance"

/** Typed reads from a card's loose data. */
export interface Reader {
  num: (key: string) => number
  str: (key: string) => string
  bool: (key: string) => boolean
  obj: (key: string) => Reader
  list: (key: string) => Reader[]
  strings: (key: string) => string[]
  numbers: (key: string) => number[]
  has: (key: string) => boolean
}

const isObject = (value: unknown): value is Record<string, unknown> => typeof value === "object" && value !== null && !Array.isArray(value)

export function read(data: unknown): Reader {
  const d = isObject(data) ? data : {}
  return {
    num: (key) => (typeof d[key] === "number" && Number.isFinite(d[key]) ? (d[key]) : 0),
    str: (key) => (typeof d[key] === "string" ? (d[key]) : ""),
    bool: (key) => d[key] === true,
    obj: (key) => read(d[key]),
    list: (key) => (Array.isArray(d[key]) ? (d[key] as unknown[]).map(read) : []),
    strings: (key) => (Array.isArray(d[key]) ? (d[key] as unknown[]).filter((v): v is string => typeof v === "string") : []),
    numbers: (key) => (Array.isArray(d[key]) ? (d[key] as unknown[]).map((v) => (typeof v === "number" ? v : 0)) : []),
    has: (key) => d[key] !== undefined && d[key] !== null,
  }
}

/** Picks one of several wordings, the same one every time for this deck and card. */
export function chooser(seed: number, kind: string) {
  let h = seed >>> 0
  for (let i = 0; i < kind.length; i++) h = Math.imul(h ^ kind.charCodeAt(i), 16777619) >>> 0
  return <T,>(...options: T[]): T => options[h % options.length]
}

// ── Numbers and times ──────────────────────────────────────────────────────

const plural = (n: number, one: string, many = `${one}s`) => `${n.toLocaleString()} ${n === 1 ? one : many}`
export const count = plural

/** 0.31 → "31%"; tiny shares keep a decimal. */
export function percent(share: number) {
  const value = share * 100
  if (value > 0 && value < 1) return `${value.toFixed(1)}%`
  return `${Math.round(value)}%`
}

/** A share as words where it reads better: a half, two in three, one in four. */
export function fraction(share: number) {
  const known: [number, string][] = [
    [0.25, "One in four"], [0.33, "One in three"], [0.5, "Half"], [0.67, "Two in three"], [0.75, "Three in four"], [0.9, "Nine in ten"],
  ]
  for (const [value, words] of known) if (Math.abs(share - value) < 0.03) return words
  return percent(share)
}

/** Seconds as hours, or minutes under an hour: "79 hours", "45 minutes". */
export function duration(seconds: number) {
  const hours = seconds / 3600
  if (hours >= 1) return plural(Math.round(hours), "hour")
  return plural(Math.max(1, Math.round(seconds / 60)), "minute")
}

/** Seconds spelt out for a long stretch: "6 hours 42 minutes". */
export function longDuration(seconds: number) {
  const hours = Math.floor(seconds / 3600)
  const minutes = Math.round((seconds % 3600) / 60)
  if (!hours) return plural(minutes, "minute")
  return minutes ? `${plural(hours, "hour")} ${plural(minutes, "minute")}` : plural(hours, "hour")
}

/** A long total as days and hours: "three days and seven hours". */
export function daysAndHours(seconds: number) {
  const days = Math.floor(seconds / 86400)
  const hours = Math.round((seconds % 86400) / 3600)
  if (!days) return plural(hours, "hour")
  return hours ? `${plural(days, "day")} and ${plural(hours, "hour")}` : plural(days, "day")
}

/** "3:12" from seconds. */
export function minutesSeconds(seconds: number) {
  const s = Math.round(seconds)
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`
}

/** An hour of the day: 9 → "9am", 12 → "midday", 15 → "3pm". */
export function clock(hour: number) {
  if (hour === 12) return "midday"
  if (hour === 0) return "midnight"
  return hour < 12 ? `${hour}am` : `${hour - 12}pm`
}

/** A day key ("2026-12-04") as "Friday 4 December". */
export function longDay(day: string) {
  const [y, m, d] = day.split("-").map(Number)
  if (!y) return day
  return new Date(Date.UTC(y, m - 1, d, 12)).toLocaleDateString(clockOptions().locale, { weekday: "long", day: "numeric", month: "long", timeZone: "UTC" })
}

/** "4 Dec" from a day key. */
export function shortDay(day: string) {
  const [y, m, d] = day.split("-").map(Number)
  if (!y) return day
  return new Date(Date.UTC(y, m - 1, d, 12)).toLocaleDateString(clockOptions().locale, { day: "numeric", month: "short", timeZone: "UTC" })
}

/** A Unix time as a day key on the instance's clock. */
export function dayOf(unix: number) {
  return new Date(unix * 1000).toLocaleDateString("en-CA", { timeZone: clockOptions().timeZone })
}

/** A Unix time as "4:47pm" on the instance's clock. */
export function timeOf(unix: number) {
  return new Date(unix * 1000).toLocaleTimeString("en-GB", { hour: "numeric", minute: "2-digit", hour12: true, timeZone: clockOptions().timeZone }).replace(" ", "").toLowerCase()
}

/** A Unix time as "08:52" on the instance's clock, for the LED panel. */
export function ledTime(unix: number) {
  return new Date(unix * 1000).toLocaleTimeString("en-GB", { hour: "2-digit", minute: "2-digit", hour12: false, timeZone: clockOptions().timeZone })
}

export const WEEKDAYS = ["Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"]

/** A list read aloud: "Quinn, Casey and Ed". */
export function and(items: string[]) {
  if (items.length < 2) return items[0] ?? ""
  return `${items.slice(0, -1).join(", ")} and ${items[items.length - 1]}`
}

// ── The range ──────────────────────────────────────────────────────────────

/** Today's date on the instance's clock. */
function today() {
  return new Intl.DateTimeFormat("en-CA", { timeZone: clockOptions().timeZone, year: "numeric", month: "2-digit", day: "2-digit" }).format(new Date())
}

/** The month or year a range covers, or has covered up to today. */
function calendarPeriod(from: string, to: string): { kind: "month" | "year"; whole: boolean } | null {
  if (!from.endsWith("-01") || from.slice(0, 4) !== to.slice(0, 4)) return null
  const [y, m] = from.split("-").map(Number)
  const now = to === today()
  if (from.slice(0, 7) === to.slice(0, 7)) {
    const whole = Number(to.slice(8, 10)) === new Date(Date.UTC(y, m, 0)).getUTCDate()
    return whole || now ? { kind: "month", whole } : null
  }
  const whole = to.endsWith("-12-31")
  return m === 1 && (whole || now) ? { kind: "year", whole } : null
}

/** How the story names its range: a day, a week, a month, or from and to. */
export function rangeTitle(from: string, to: string) {
  if (!from || !to) return ""
  if (from === to) return longDay(from)
  const period = calendarPeriod(from, to)
  if (!period) return `${shortDay(from)} – ${shortDay(to)}`
  return `${period.kind === "year" ? from.slice(0, 4) : monthName(from)}${period.whole ? "" : " so far"}`
}

/** "2026-11" as "November 2026". */
export function monthName(id: string) {
  return new Date(`${id.slice(0, 7)}-01T12:00:00Z`).toLocaleDateString(clockOptions().locale, { month: "long", year: "numeric", timeZone: "UTC" })
}

/** What to call the range when talking to you: "your day", "your month". */
export function periodWord(days: number) {
  if (days <= 1) return "day"
  if (days <= 7) return "week"
  if (days <= 31) return "month"
  if (days <= 92) return "few months"
  return "year"
}

/** What came before the range, to compare with: "November", "this point in 2025", "the week before". */
export function previousName(from: string, to: string, days: number) {
  const [y, m] = from.split("-").map(Number)
  const period = calendarPeriod(from, to)
  if (!period) return days === 1 ? "the day before" : days === 7 ? "the week before" : `the ${days} days before`
  const name = period.kind === "year" ? String(y - 1)
    : new Date(Date.UTC(y, m - 2, 1)).toLocaleDateString(clockOptions().locale, { month: "long", timeZone: "UTC" })
  return period.whole ? name : `this point in ${name}`
}

/** How much more or less one number is than another: "12% more than November". */
export function versus(now: number, before: number, name: string) {
  if (before <= 0) return ""
  const change = now / before - 1
  if (Math.abs(change) < 0.03) return `Level with ${name}`
  if (change >= 1) return `${(now / before).toFixed(1).replace(/\.0$/, "")} times ${name}`
  return `${Math.round(Math.abs(change) * 100)}% ${change > 0 ? "more" : "less"} than ${name}`
}

/** A first name an LED panel can spell, or "" when it can't. */
export function ledName(name: string) {
  const first = name.trim().split(/\s+/)[0]?.normalize("NFD").replace(/\p{M}/gu, "").toUpperCase() ?? ""
  return /^[A-Z0-9]{1,9}$/.test(first) ? first : ""
}

/** The range on an LED panel: "DEC 4", "NOV\n2026", "NOV 11\nDEC 7". */
export function rangeLed(from: string, to: string) {
  const month = (day: string) => new Date(`${day}T12:00:00Z`).toLocaleDateString("en-GB", { month: "short", timeZone: "UTC" }).toUpperCase().slice(0, 3)
  const date = (day: string) => String(Number(day.slice(8, 10)))
  if (from === to) return `${month(from)} ${date(from)}`
  const period = calendarPeriod(from, to)
  if (period) return period.kind === "year" ? from.slice(0, 4) : `${month(from)}\n${from.slice(0, 4)}`
  return `${month(from)} ${date(from)}\n${month(to)} ${date(to)}`
}
