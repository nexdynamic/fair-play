import { act, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { TopBar } from "@/components/shell/TopBar"
import { ServerLogs } from "@/components/shell/ServerLogs"
import { SettingsDialog } from "@/components/shell/SettingsPanel"
import { useRequestTracks } from "@/hooks/use-request-tracks"
import { useAccountAnnouncements } from "@/hooks/use-account-announcements"
import { paletteFromPixels } from "@/lib/palette/extract"
import { DEFAULT_SETTINGS, SETTINGS_KEY, loadSettings, parseSettings } from "@/lib/settings"
import { themeController } from "@/lib/theme/controller"
import { generateTheme } from "@/lib/theme/generate"
import { COVERS } from "@/test/covers"
import { mockFetch, queueBody, track, person } from "@/test/fetch"
import { renderWith, testClient } from "@/test/render"
import { parseQueue, parseTrack } from "@/lib/api/parse"
import { keys } from "@/hooks/use-server"

const ME = person("me", "Alex")

beforeEach(() => {
  localStorage.clear()
  themeController.reset()
  delete document.documentElement.dataset.motion
})
afterEach(() => vi.unstubAllGlobals())

describe("settings storage", () => {
  it("defaults, and ignores unknown or invalid values", () => {
    expect(parseSettings(null)).toEqual(DEFAULT_SETTINGS)
    expect(parseSettings({ placement: "top", artworkColours: "no", motion: "fast" })).toEqual(DEFAULT_SETTINGS)
    expect(parseSettings({ placement: "start", artworkColours: false, motion: "reduce", musicApp: "napster" })).toEqual({ placement: "start", artworkColours: false, motion: "reduce", musicApp: "", developer: false })
    expect(parseSettings({ musicApp: "apple" }).musicApp).toBe("apple")
    localStorage.setItem(SETTINGS_KEY, "{broken")
    expect(loadSettings()).toEqual(DEFAULT_SETTINGS)
  })
})

describe("artwork colours switch", () => {
  it("keeps the cover's theme ready and shows the resting theme while off", () => {
    const palette = paletteFromPixels(COVERS.warmOrange)
    if (!palette) throw new Error("no palette")
    themeController.show(generateTheme("warm", palette))
    themeController.setArtworkColours(false)
    expect(themeController.theme.key).toBe("rest")
    themeController.setArtworkColours(true)
    expect(themeController.theme.key).toBe("warm")
  })
})

function Bar() {
  return (
    <>
      <TopBar queueCount={3} showQueueToggle={false} queueOpen={false} onSearch={() => undefined} onQueue={() => undefined} />
      <SettingsDialog />
    </>
  )
}

describe("split name and settings button", () => {
  it("keeps name and settings in one group, and saves changes in this browser", async () => {
    renderWith(<Bar />, { identity: ME })
    const group = screen.getByRole("group", { name: "You" })
    expect(within(group).getByRole("button", { name: "You are Alex (guest). Profile" })).toBeInTheDocument()
    await userEvent.click(within(group).getByRole("button", { name: "Settings" }))
    const panel = await screen.findByRole("dialog")
    await userEvent.click(within(panel).getByRole("button", { name: "Next in my line" }))
    await userEvent.click(within(panel).getByRole("switch", { name: "Colours from the cover" }))
    await userEvent.click(within(panel).getByRole("switch", { name: "Reduce motion" }))
    await userEvent.selectOptions(within(panel).getByRole("combobox", { name: "Open music in" }), "Apple Music")
    expect(JSON.parse(localStorage.getItem(SETTINGS_KEY) ?? "null")).toEqual({ placement: "start", artworkColours: false, motion: "system", musicApp: "apple", developer: false })
    // The test harness starts with motion reduced; switching it off follows the system again.
    expect(document.documentElement.dataset.motion).toBeUndefined()
    await userEvent.click(within(panel).getByRole("switch", { name: "Reduce motion" }))
    expect(document.documentElement.dataset.motion).toBe("reduce")
  })
})

function AddOne() {
  const { request } = useRequestTracks()
  const item = parseTrack(track(1))
  return <button onClick={() => { if (item) void request([item]) }}>Add one</button>
}

describe("placement", () => {
  it.each([["end", ""], ["start", ", ahead of your other requests"]] as const)("sends %s and says where it went", async (placement, where) => {
    const { calls } = mockFetch({ "POST /api/requests": () => ({ body: queueBody({ playbackEnabled: true }) }) })
    renderWith(<AddOne />, { identity: ME, settings: { placement } })
    await userEvent.click(screen.getByRole("button", { name: "Add one" }))
    await waitFor(() => expect(calls.some((c) => c.path === "/api/requests")).toBe(true))
    expect(calls.find((c) => c.path === "/api/requests")?.body?.placement).toBe(placement)
    expect(await screen.findByText(`Added “Song 1”${where}.`)).toBeInTheDocument()
    await act(async () => { await Promise.resolve() })
  })
})

describe("music accounts", () => {
  const accounts = [
    { source: "spotify", ownerId: "mark", owner: "Drew", enabled: false, waiting: 3 },
    { source: "tidal", ownerId: "quinn", owner: "Quinn", enabled: true, waiting: 0 },
  ]

  it("lists each account with its owner and switches it on through the server", async () => {
    const { calls } = mockFetch({ "POST /api/accounts": ({ body }) => ({ body: queueBody({ accounts: accounts.map((a) => (a.source === body?.source ? { ...a, enabled: body?.enabled } : a)) }) }) })
    const { client } = renderWith(<Bar />, { identity: ME })
    client.setQueryData(keys.queue, parseQueue(queueBody({ accounts })))
    await userEvent.click(screen.getByRole("button", { name: "Settings" }))
    const panel = await screen.findByRole("dialog")
    await userEvent.click(within(panel).getByRole("tab", { name: "Music accounts" }))
    const spotify = within(panel).getByRole("switch", { name: "Spotify" })
    expect(spotify).toHaveAttribute("aria-checked", "false")
    expect(spotify).toHaveAccessibleDescription("Drew · 3 waiting")
    expect(within(panel).getByRole("switch", { name: "Tidal" })).toHaveAccessibleDescription("Quinn")
    await userEvent.click(spotify)
    await waitFor(() => expect(calls.find((c) => c.path === "/api/accounts")?.body).toMatchObject({ source: "spotify", enabled: true }))
    await waitFor(() => expect(within(panel).getByRole("switch", { name: "Spotify" })).toHaveAttribute("aria-checked", "true"))
  })

  it("claims an account nobody owns and lets your own go", async () => {
    let current = [...accounts, { source: "ytmusic", ownerId: "", owner: "", enabled: false, waiting: 0 }]
    const { calls } = mockFetch({ "POST /api/accounts/owner": ({ body }) => {
      current = current.map((a) => a.source === body?.source
        ? { ...a, ownerId: body?.claim ? "me" : "", owner: body?.claim ? "Alex" : "", enabled: false }
        : a)
      return { body: queueBody({ accounts: current }) }
    } })
    const { client } = renderWith(<Bar />, { identity: ME })
    client.setQueryData(keys.queue, parseQueue(queueBody({ accounts: current })))
    await userEvent.click(screen.getByRole("button", { name: "Settings" }))
    const panel = await screen.findByRole("dialog")
    await userEvent.click(within(panel).getByRole("tab", { name: "Music accounts" }))
    // Owned by someone else: no claiming and no letting go.
    expect(within(panel).getAllByRole("button", { name: "Claim" })).toHaveLength(1)
    expect(within(panel).queryByRole("button", { name: "Let go" })).toBeNull()

    await userEvent.click(within(panel).getByRole("button", { name: "Claim" }))
    await waitFor(() => expect(calls.find((c) => c.path === "/api/accounts/owner")?.body).toMatchObject({ source: "ytmusic", claim: true }))
    expect(await within(panel).findByRole("switch", { name: "YouTube Music" })).toHaveAccessibleDescription("You")

    await userEvent.click(within(panel).getByRole("button", { name: "Let go" }))
    const confirm = await screen.findByRole("alertdialog")
    await userEvent.click(within(confirm).getByRole("button", { name: "Let go" }))
    await waitFor(() => expect(calls.filter((c) => c.path === "/api/accounts/owner").at(-1)?.body).toMatchObject({ source: "ytmusic", claim: false }))
    expect(await within(panel).findByRole("button", { name: "Claim" })).toBeInTheDocument()
  })

  it("lets an owner set when their account switches and what its requests do while off", async () => {
    const mine = [
      { source: "spotify", ownerId: "mark", owner: "Drew", enabled: false, waiting: 0, ownerOnly: true },
      { source: "tidal", ownerId: "me", owner: "Alex", enabled: true, waiting: 0, schedule: "weekdays", offAt: "18:00", whileOff: "fallback" },
    ]
    const { calls } = mockFetch({ "POST /api/accounts/settings": ({ body }) => ({ body: queueBody({ accounts: mine.map((a) => (a.source === body?.source ? { ...a, whileOff: body?.waiting } : a)) }) }) })
    const { client } = renderWith(<Bar />, { identity: ME })
    client.setQueryData(keys.queue, parseQueue(queueBody({ accounts: mine })))
    await userEvent.click(screen.getByRole("button", { name: "Settings" }))
    const panel = await screen.findByRole("dialog")
    await userEvent.click(within(panel).getByRole("tab", { name: "Music accounts" }))
    // Someone else's account, kept to its owner: no settings, and no switch for you.
    expect(within(panel).queryByRole("group", { name: "Spotify settings" })).toBeNull()
    expect(within(panel).getByRole("switch", { name: "Spotify" })).toHaveAttribute("data-disabled")
    const tidal = within(panel).getByRole("group", { name: "Tidal settings" })
    expect(within(tidal).getByRole("combobox", { name: "Switch on" })).toHaveValue("weekdays")
    expect(within(tidal).getByLabelText("Switch off at")).toHaveValue("18:00")
    await userEvent.selectOptions(within(tidal).getByRole("combobox", { name: "While off" }), "hold")
    await waitFor(() => expect(calls.find((c) => c.path === "/api/accounts/settings")?.body)
      .toMatchObject({ source: "tidal", schedule: "weekdays", offAt: "18:00", waiting: "hold", ownerOnly: false }))
    await waitFor(() => expect(within(tidal).getByRole("combobox", { name: "While off" })).toHaveValue("hold"))
  })

  it("announces an account switched by someone else", async () => {
    function Announcer() { useAccountAnnouncements(); return null }
    let current: object[] = accounts
    mockFetch({ "GET /api/queue": () => ({ body: queueBody({ accounts: current }) }) })
    const client = testClient()
    client.setQueryData(keys.queue, parseQueue(queueBody({ accounts })))
    renderWith(<Announcer />, { client, identity: ME })
    await waitFor(() => expect(client.isFetching()).toBe(0))
    current = accounts.map((a) => (a.source === "spotify" ? { ...a, enabled: true, changedBy: "Drew" } : a))
    act(() => { client.setQueryData(keys.queue, parseQueue(queueBody({ accounts: current }))) })
    expect(await screen.findByText("Drew switched Spotify on")).toBeInTheDocument()
  })

  it("keeps the panel to labels", async () => {
    const { client } = renderWith(<Bar />, { identity: ME })
    client.setQueryData(keys.queue, parseQueue(queueBody({ accounts })))
    await userEvent.click(screen.getByRole("button", { name: "Settings" }))
    const panel = await screen.findByRole("dialog")
    for (const copy of [/Saved in this browser/, /Only your own line/, /Shared with everyone/, /While an account is off/]) {
      expect(within(panel).queryByText(copy)).toBeNull()
    }
  })

  it("shows the developer console as a settings tab and filters the logs", async () => {
    mockFetch({
      "GET /api/diagnostics": () => ({ body: {
        tagging: { source: "Discogs → ListenBrainz", total: 18, discogs: 7, tagged: 12, noMatch: 2, ready: 3, waiting: 1, failed: 1, listenBrainzQueued: 4, listenBrainzResolved: 9, artistQueued: 2, artistTagged: 3 },
        taggingActivity: {
          current: { title: "Current track", artist: "Artist", album: "Album", stage: "rate_limit", provider: "Discogs", request: "GET /releases/123", waitUntil: 1796630412 },
          last: { title: "Previous track", stage: "tagged", message: "Deep House" },
          quota: { limit: 60, used: 60, remaining: 0 },
          listenBrainz: {
            stage: "tagged", quota: { limit: 30, remaining: 28, resetAt: 1796630405 },
            batch: { size: 50, matched: 30, reused: 2, rejected: 3, unmatched: 15, tagged: 25, recording: 10, releaseGroup: 9, artist: 6,
              startedAt: 1796630300, finishedAt: 1796630310, rejections: [{ title: "Royals (Kygo Remix)", artist: "Lorde", found: "Lorde – Royals" }] },
            totals: { batches: 2, matched: 40, reused: 2, rejected: 4, unmatched: 20, tagged: 30 },
            error: "ListenBrainz is temporarily unavailable (HTTP 503).", errorAt: 1796630200,
          },
        },
        serverTime: 1796630400, playbackMode: "playing",
        failures: [{ kind: "tagging", status: "pending", reason: "ListenBrainz is temporarily unavailable (HTTP 503).", title: "Delayed track", at: 1796630400, retryAt: 1796630500 }],
        logs: [
          { id: "1", area: "enrichment", level: 4, at: 1796630400 },
          { id: "2", area: "play log", level: 4, at: 1796630400 },
        ],
      } }),
    })
    renderWith(<Bar />, { identity: ME })
    await userEvent.click(screen.getByRole("button", { name: "Settings" }))
    // Hidden until developer mode is on: seven taps on the title.
    expect(screen.queryByRole("tab", { name: "Developer" })).toBeNull()
    const title = within(within(screen.getByRole("dialog")).getByRole("heading", { name: "Settings" })).getByText("Settings")
    for (let i = 0; i < 7; i++) await userEvent.click(title)
    await userEvent.click(await screen.findByRole("tab", { name: "Developer" }))
    // The Developer tab is the console itself.
    const tools = await screen.findByRole("tabpanel", { name: "Developer" })
    const section = (name: RegExp) => userEvent.click(within(tools).getAllByRole("button", { name })[0])
    await section(/^Genre tagging/)
    expect(await screen.findByText("Discogs → ListenBrainz")).toBeInTheDocument()
    expect(screen.getByRole("progressbar", { name: "Genre tagging progress" })).toHaveAttribute("aria-valuenow", "14")
    expect(screen.getByText("7 tagged by Discogs")).toBeInTheDocument()
    expect(screen.getByText("3 tagged by artist styles")).toBeInTheDocument()
    expect(screen.getByText("2 queued for artist styles")).toBeInTheDocument()
    expect(screen.getByText("Waiting for Discogs quota")).toBeInTheDocument()
    expect(screen.getByText("GET /releases/123")).toBeInTheDocument()
    expect(screen.getByText("Resumes in 12s")).toBeInTheDocument()
    expect(screen.getByText(/Previous track.*Deep House/)).toBeInTheDocument()
    expect(screen.getAllByText(/ListenBrainz is temporarily unavailable \(HTTP 503\)\./)).toHaveLength(1)
    const brainz = screen.getByRole("region", { name: "ListenBrainz" })
    expect(within(brainz).getByText(/50 tracks · 30 matched · 2 known · 3 rejected · 15 no match · 25 tagged/)).toBeInTheDocument()
    expect(within(brainz).getByText("Recording 10 · Release group 9 · Artist 6")).toBeInTheDocument()
    expect(within(brainz).getByText(/ListenBrainz quota · 28 of 30 requests remaining · resets in 5s/)).toBeInTheDocument()
    expect(within(within(brainz).getByRole("list", { name: "Rejected matches" })).getByText("Lorde – Royals (Kygo Remix)")).toBeInTheDocument()
    await section(/^Problems/)
    expect(screen.getByText("Delayed track")).toBeInTheDocument()
    expect(screen.getByText(/ListenBrainz is temporarily unavailable \(HTTP 503\)\./)).toBeInTheDocument()
    await section(/^Logs/)
    expect(screen.getByText("Playback history could not be saved")).toBeInTheDocument()
    await userEvent.type(screen.getByRole("searchbox", { name: "Filter recent logs" }), "genre")
    expect(screen.getByText("Genre lookup returned an error")).toBeInTheDocument()
    expect(screen.queryByText("Playback history could not be saved")).toBeNull()
  })

  it("hides the section when no accounts are configured", async () => {
    const { client } = renderWith(<Bar />, { identity: ME })
    client.setQueryData(keys.queue, parseQueue(queueBody({ accounts: [] })))
    await userEvent.click(screen.getByRole("button", { name: "Settings" }))
    expect(within(await screen.findByRole("dialog")).queryByText("Music accounts")).toBeNull()
  })
})

it("only loads the server logs with logs.read and filters across pages", async () => {
  const { calls } = mockFetch({
    "GET /api/admin/logs": () => ({ body: {
      totalPages: 2,
      items: [{ id: "log-1", message: "enrichment", level: 4, created: "2026-12-07 15:21:07.247Z", data: { error: "HTTP 503", retry: { seconds: 60 } } }],
    } }),
  })
  const { unmount } = renderWith(<ServerLogs refresh={0} />, { identity: ME })
  expect(screen.queryByRole("heading", { name: "Server logs" })).toBeNull()
  expect(calls.some(({ path }) => path.startsWith("/api/admin/logs"))).toBe(false)
  unmount()
  renderWith(<ServerLogs refresh={0} />, { identity: { ...ME, role: "admin", permissions: ["logs.read"] } })
  const entry = await screen.findByText("enrichment")
  await userEvent.click(entry)
  expect(within(entry.parentElement ?? entry).getByText("Warning")).toBeInTheDocument()
  expect(screen.getByLabelText("Full log entry")).toHaveTextContent('"seconds": 60')
  await userEvent.selectOptions(screen.getByRole("combobox", { name: "Log severity" }), "warn")
  await userEvent.click(await screen.findByRole("button", { name: "Next" }))
  await waitFor(() => expect(calls.some(({ path }) => {
    const params = new URL(path, "http://localhost").searchParams
    return params.get("page") === "2" && params.get("level") === "warn"
  })).toBe(true))
})
