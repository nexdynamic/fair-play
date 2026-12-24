import { render, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { DEFAULT_INSTANCE, setCurrentInstance } from "@/lib/instance"
import { parseRecord, parseRecordPeriods } from "@/lib/api/parse"
import type { RecordDeck, RecordPeriod } from "@/lib/api/types"
import { freshRecord } from "@/hooks/use-record"
import { mockFetch } from "@/test/fetch"
import { renderWith } from "@/test/render"
import { CHAPTER_NAMES, knownKind, renderCard } from "./cards"
import { chooser, clock, fraction, ledName, monthName, percent, previousName, rangeLed, rangeTitle, versus } from "./copy"
import fixture from "./deck.fixture.json"
import { RecordLauncher, presets } from "./RecordLauncher"
import { RecordNews } from "./RecordNews"
import { RecordsRow } from "./Records"

// An instance set up the way the fixture's was: British dates on London's clock.
beforeEach(() => setCurrentInstance({ ...DEFAULT_INSTANCE, room: "office", locale: "en-GB", timezone: "Europe/London" }))
afterEach(() => { vi.unstubAllGlobals(); setCurrentInstance(DEFAULT_INSTANCE) })

const deck: RecordDeck = parseRecord(fixture)

describe("copy", () => {
  it("follows the instance's language", () => {
    setCurrentInstance({ ...DEFAULT_INSTANCE, locale: "en-US" })
    expect(rangeTitle("2026-12-04", "2026-12-04")).toBe("Friday, December 4")
  })

  it("names a range the way people say it", () => {
    expect(rangeTitle("2026-12-04", "2026-12-04")).toBe("Friday 4 December")
    expect(rangeTitle("2026-11-01", "2026-11-30")).toBe("November 2026")
    expect(rangeTitle("2026-01-01", "2026-12-31")).toBe("2026")
    expect(rangeTitle("2026-11-11", "2026-12-07")).toBe("11 Nov – 7 Dec")
    expect(rangeLed("2026-11-01", "2026-11-30")).toBe("NOV\n2026")
    expect(rangeLed("2026-12-04", "2026-12-04")).toBe("DEC 4")
  })

  it("calls the month or year still running so far", () => {
    vi.useFakeTimers({ now: new Date("2026-12-24T10:00:00Z"), toFake: ["Date"] })
    try {
      expect(rangeTitle("2026-12-01", "2026-12-24")).toBe("December 2026 so far")
      expect(rangeTitle("2026-01-01", "2026-12-24")).toBe("2026 so far")
      expect(rangeTitle("2026-12-01", "2026-12-20")).toBe("1 Dec – 20 Dec")
      expect(rangeLed("2026-12-01", "2026-12-24")).toBe("DEC\n2026")
      expect(previousName("2026-12-01", "2026-12-24", 24)).toBe("this point in November")
      expect(rangeLed("2026-01-01", "2026-12-24")).toBe("2026")
    } finally { vi.useRealTimers() }
  })

  it("rounds shares into words and hours into clock times", () => {
    expect(percent(0.314)).toBe("31%")
    expect(percent(0.004)).toBe("0.4%")
    expect(fraction(0.66)).toBe("Two in three")
    expect(fraction(0.42)).toBe("42%")
    expect(clock(9)).toBe("9am")
    expect(clock(12)).toBe("midday")
    expect(clock(15)).toBe("3pm")
  })

  it("picks the same wording for the same deck and card, and varies between cards", () => {
    const a = chooser(42, "top-artist")
    expect(a("x", "y", "z")).toBe(chooser(42, "top-artist")("x", "y", "z"))
    const picks = new Set(["cover", "airtime", "opener", "genres", "twins", "badges"].map((kind) => chooser(42, kind)("x", "y", "z")))
    expect(picks.size).toBeGreaterThan(1)
  })

  it("compares with what came before", () => {
    expect(previousName("2026-12-01", "2026-12-31", 31)).toBe("November")
    expect(previousName("2026-01-01", "2026-12-31", 365)).toBe("2025")
    expect(previousName("2026-11-09", "2026-11-15", 7)).toBe("the week before")
    expect(versus(112, 100, "November")).toBe("12% more than November")
    expect(versus(101, 100, "November")).toBe("Level with November")
    expect(versus(250, 100, "November")).toBe("2.5 times November")
    expect(versus(5, 0, "November")).toBe("")
  })

  it("spells a first name on an LED panel only when it can", () => {
    expect(ledName("Zoë Quinn")).toBe("ZOE")
    expect(ledName("李雷")).toBe("")
    expect(ledName("Bartholomew-James")).toBe("")
    expect(monthName("2026-11")).toBe("November 2026")
  })

  it("counts presets in office days", () => {
    const ranges = Object.fromEntries(presets("2026-12-07"))
    expect(ranges["This week"]).toEqual({ from: "2026-12-07", to: "2026-12-07" })
    expect(ranges["Last month"]).toEqual({ from: "2026-11-01", to: "2026-11-30" })
    expect(ranges.Yesterday).toEqual({ from: "2026-12-06", to: "2026-12-06" })
  })
})

describe("cards", () => {
  it("draws every kind the server sends", () => {
    expect(deck.cards.length).toBeGreaterThan(30)
    for (const card of deck.cards) {
      expect(knownKind(card.kind), card.kind).toBe(true)
      const { unmount, container } = render(<>{renderCard(card, deck)}</>)
      expect(container.textContent?.length, card.kind).toBeGreaterThan(0)
      unmount()
    }
    expect(Object.keys(CHAPTER_NAMES)).toEqual(deck.chapters)
  })

  it("says why the busiest day stood out", () => {
    const card = deck.cards.find((c) => c.kind === "busiest-day")
    if (!card) throw new Error("no busiest-day card")
    render(<>{renderCard(card, deck)}</>)
    expect(screen.getByText("Friday 4 December")).toBeInTheDocument()
    expect(screen.getByText(/A normal day is about 75\./)).toBeInTheDocument()
  })

  it("skips a kind it doesn't know", () => {
    expect(renderCard({ id: "x", kind: "from-the-future", chapter: "office", score: 1, data: {} }, deck)).toBeNull()
  })
})

describe("story", () => {
  it("opens today's story from developer tools and moves through it", async () => {
    const { calls } = mockFetch({ "GET /api/record": () => ({ body: fixture }) })
    renderWith(<RecordLauncher />)
    await userEvent.click(screen.getByRole("button", { name: "Today" }))
    const story = await screen.findByRole("dialog", { name: /^Track Record, / })
    await waitFor(() => expect(within(story).getByText("Fair Play presents")).toBeInTheDocument())
    expect(calls.find((c) => c.path.startsWith("/api/record?"))?.path).toMatch(/^\/api\/record\?from=\d{4}-\d{2}-\d{2}&to=\d{4}-\d{2}-\d{2}$/)
    await userEvent.keyboard("{ArrowRight}")
    expect(await within(story).findByText("Total airtime")).toBeInTheDocument()
    await userEvent.click(within(story).getByRole("button", { name: "Top artist" }))
    expect(await within(story).findByText("Tame Impala")).toBeInTheDocument()
    await userEvent.click(within(story).getByRole("button", { name: "Close" }))
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
  })

  it("opens a custom range", async () => {
    const { calls } = mockFetch({ "GET /api/record": () => ({ body: fixture }) })
    renderWith(<RecordLauncher />)
    const from = screen.getByLabelText("From")
    await userEvent.clear(from)
    await userEvent.type(from, "2026-11-11")
    const to = screen.getByLabelText("To")
    await userEvent.clear(to)
    await userEvent.type(to, "2026-12-01")
    await userEvent.click(screen.getByRole("button", { name: "Open story" }))
    await screen.findByRole("dialog", { name: /^Track Record, / })
    expect(calls.some((c) => c.path === "/api/record?from=2026-11-11&to=2026-12-01")).toBe(true)
  })
})

const month = (id: string, to: string, complete = true): RecordPeriod =>
  ({ id, kind: id.length === 4 ? "year" : "month", from: `${id}-01`, to, complete, heard: 90000, topArtist: "M83", art: [] })

describe("periods", () => {
  it("announces a finished month for a while, once", () => {
    const periods = [month("2026-12", "2026-12-04", false), month("2026-11", "2026-11-30"), month("2026-10", "2026-10-31")]
    expect(freshRecord(periods, "2026-12-04", [])?.id).toBe("2026-11")
    expect(freshRecord(periods, "2026-12-04", ["2026-11"])).toBeNull()
    expect(freshRecord(periods, "2026-12-20", [])).toBeNull()
  })

  it("drops periods it can't read", () => {
    const read = parseRecordPeriods({ today: "2026-12-04", periods: [{ id: "2026-11", from: "2026-11-01", to: "2026-11-30" }, { id: "2026-10" }, null] })
    expect(read.periods.map((p) => p.id)).toEqual(["2026-11"])
  })

  it("plays a finished month from the announcement, which then stays away", async () => {
    localStorage.clear()
    const { calls } = mockFetch({
      "GET /api/record/periods": () => ({ body: { today: "2026-12-04", periods: [month("2026-12", "2026-12-04", false), month("2026-11", "2026-11-30")] } }),
      "GET /api/record": () => ({ body: fixture }),
    })
    renderWith(<><RecordNews /><RecordsRow /></>, { identity: { id: "me", name: "Alex", fullName: "Alex Doe", email: "", guest: false, avatar: "", role: "member", permissions: ["record.read"] } })
    const news = await screen.findByRole("complementary", { name: "New Track Record" })
    expect(await screen.findByRole("button", { name: "November 2026, new" })).toBeInTheDocument()
    expect(screen.getByRole("button", { name: "December 2026 so far" })).toBeInTheDocument()
    await userEvent.click(within(news).getByRole("button", { name: /November 2026/ }))
    const story = await screen.findByRole("dialog", { name: /^Track Record, / })
    expect(await within(story).findByText("Fair Play presents")).toBeInTheDocument()
    expect(calls.some((c) => c.path === "/api/record?from=2026-11-01&to=2026-11-30")).toBe(true)
    await userEvent.click(within(story).getByRole("button", { name: "Close" }))
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
    await waitFor(() => expect(screen.queryByRole("complementary", { name: "New Track Record" })).toBeNull())
  })
})

describe("a story with trouble in it", () => {
  const open = async (body: unknown) => {
    mockFetch({ "GET /api/record": () => ({ body }) })
    renderWith(<RecordLauncher />)
    await userEvent.click(screen.getByRole("button", { name: "Today" }))
    return screen.findByRole("dialog", { name: /^Track Record, / })
  }

  it("skips a card that can't be drawn", async () => {
    const quiet = vi.spyOn(console, "error").mockImplementation(() => undefined)
    const cards = fixture.cards.map((c) => (c.kind === "airtime" ? { ...c, kind: "you-songs", data: {} } : c))
    const story = await open({ ...fixture, cards })
    await within(story).findByText("Fair Play presents")
    await userEvent.keyboard("{ArrowRight}")
    await waitFor(() => expect(within(story).queryByText("Your songs", { selector: "p" })).toBeNull())
    expect(await within(story).findByLabelText(/: First up$/)).toBeInTheDocument()
    expect(within(story).queryByText("Couldn’t tell this story")).toBeNull()
    quiet.mockRestore()
  })

  it("says so when there is nothing to draw", async () => {
    const story = await open({ ...fixture, cards: [] })
    expect(await within(story).findByText("Couldn’t tell this story")).toBeInTheDocument()
  })
})
