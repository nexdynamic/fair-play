import { readFileSync } from "node:fs"
import { resolve } from "node:path"
import { act, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { App } from "@/App"
import { QueuePanel } from "@/components/queue/QueuePanel"
import { JoinDialog } from "@/components/shell/JoinDialog"
import { keys } from "@/hooks/use-server"
import { parsePlayer, parseQueue } from "@/lib/api/parse"
import { resetTokenForTests } from "@/lib/api/identity"
import { mockFetch, queueBody, track, person } from "@/test/fetch"
import { renderWith } from "@/test/render"
import { useIdentity } from "@/providers/identity"
import { useEffect, useState } from "react"

const ME = person("me", "Alex")
const entry = (id: number, person = "other", name = "Sam") => ({ id, person, name, track: track(id) })

beforeEach(() => {
  localStorage.clear()
  resetTokenForTests()
  vi.stubGlobal("matchMedia", () => ({ matches: false, addEventListener: vi.fn(), removeEventListener: vi.fn() }))
})
afterEach(() => vi.unstubAllGlobals())

describe("QueuePanel", () => {
  it("renders the queue in turn order with removal only on my requests", () => {
    const queue = parseQueue(queueBody({ queue: [entry(1, "me", "Alex"), entry(2)] })).queue
    renderWith(<QueuePanel queue={queue} failed={[]} issue="" />, { identity: ME })
    const rows = within(screen.getByRole("list", { name: "Up next" })).getAllByRole("listitem")
    expect(rows.map((r) => r.textContent)).toEqual([expect.stringContaining("Song 1"), expect.stringContaining("Song 2")])
    expect(within(rows[0]).getByRole("button", { name: "Remove Song 1 from the queue" })).toBeInTheDocument()
    expect(within(rows[1]).queryByRole("button")).toBeNull()
    expect(rows[0]).toHaveTextContent("requested by you")
  })

  it("keeps the same row elements when a poll returns the same queue", () => {
    const first = parseQueue(queueBody({ queue: [entry(1), entry(2)] })).queue
    const { rerender } = renderWith(<QueuePanel queue={first} failed={[]} issue="" />)
    const before = screen.getAllByRole("listitem")
    const again = parseQueue(queueBody({ queue: [entry(1), entry(2)] })).queue
    rerender(<QueuePanel queue={again} failed={[]} issue="" />)
    const after = screen.getAllByRole("listitem")
    expect(after[0]).toBe(before[0])
    expect(after[1]).toBe(before[1])
  })

  it("removes and retries through the API and writes the returned queue", async () => {
    const { calls } = mockFetch({
      "POST /api/remove": () => ({ body: queueBody({ queue: [] }) }),
      "POST /api/retry": () => ({ body: queueBody({ queue: [entry(5, "me")] }) }),
    })
    const queue = parseQueue(queueBody({ queue: [entry(1, "me", "Alex")] })).queue
    const failed = parseQueue(queueBody({ failed: [{ ...entry(5, "me", "Alex"), error: "Couldn’t play it." }] })).failed
    const { client } = renderWith(<QueuePanel queue={queue} failed={failed} issue="Queue not refreshing." />, { identity: ME })
    expect(screen.getByRole("status")).toHaveTextContent("Queue not refreshing.")
    await userEvent.click(screen.getByRole("button", { name: "Remove Song 1 from the queue" }))
    await waitFor(() => expect(calls.some((c) => c.path === "/api/remove" && c.body?.id === 1)).toBe(true))
    await userEvent.click(screen.getByRole("button", { name: "Retry Song 5" }))
    await waitFor(() => expect(client.getQueryData(keys.queue)).toMatchObject({ queue: [{ id: 5 }] }))
  })

  it("mounts only the rows near the viewport of a long queue", () => {
    const queue = parseQueue(queueBody({ queue: Array.from({ length: 300 }, (_, i) => entry(i + 1)) })).queue
    renderWith(<QueuePanel queue={queue} failed={[]} issue="" />)
    const rows = within(screen.getByRole("list", { name: "Up next" })).getAllByRole("listitem")
    expect(rows.length).toBeLessThan(40)
    expect(rows[0]).toHaveTextContent("Song 1")
    expect(screen.getByText(/^300 tracks/)).toBeInTheDocument()
  })

  it("invites a search when nobody is waiting", async () => {
    renderWith(<QueuePanel queue={[]} failed={[]} issue="" />)
    await userEvent.click(screen.getByRole("button", { name: "Find a track" }))
    expect(screen.getByRole("searchbox", { name: "Search music" })).toHaveFocus()
  })
})

function NeedsName() {
  const { withName, identity } = useIdentity()
  const [done, setDone] = useState(false)
  return (
    <>
      <button onClick={() => withName(() => setDone(true))}>Control</button>
      <p>{done ? `done as ${identity?.name ?? ""}` : "waiting"}</p>
      <JoinDialog />
    </>
  )
}

describe("identity", () => {
  it("asks for a name, joins without a device token, then carries on", async () => {
    const { calls } = mockFetch({
      "POST /api/join": ({ body }) => ({ body: { id: "p1", name: String(body?.name) } }),
      "GET /api/queue": () => ({ body: queueBody() }),
    })
    renderWith(<NeedsName />)
    await userEvent.click(screen.getByRole("button", { name: "Control" }))
    const dialog = await screen.findByRole("dialog")
    expect(within(dialog).getByLabelText("Your name")).toHaveFocus()
    await userEvent.type(within(dialog).getByLabelText("Your name"), "Robin")
    await userEvent.click(within(dialog).getByRole("button", { name: "Save" }))
    await screen.findByText("done as Robin")
    const join = calls.find((c) => c.path === "/api/join")
    expect(join?.body?.name).toBe("Robin")
    expect(join?.body?.token).toBeUndefined()
    expect(JSON.parse(localStorage.getItem("fair-play-person") ?? "null")).toEqual(person("p1", "Robin"))
  })

  it("forgets the pending action when the dialog is cancelled", async () => {
    mockFetch({})
    renderWith(<NeedsName />)
    await userEvent.click(screen.getByRole("button", { name: "Control" }))
    await userEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Cancel" }))
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
    expect(screen.getByText("waiting")).toBeInTheDocument()
  })
})

const preview = (overrides: Record<string, unknown> = {}) => ({
  provider: "tidal", providerName: "Tidal", service: "tidal", id: "x", uri: "tidal://playlist/x", title: "Office Fridays", art: "",
  tracks: [
    ...Array.from({ length: 4 }, (_, i) => ({ ...track(i + 1), position: i + 1, available: true })),
    { position: 5, available: false, title: "Gone", reason: "Can’t be played on this player." },
  ],
  loaded: 5, available: 4, total: null, pages: 1, complete: true, partialReason: null,
  capacity: { limit: 50, waiting: 47, remaining: 3 }, ...overrides,
})

describe("PlaylistImporter", () => {
  it("previews, selects all playable tracks, and adds in playlist order", async () => {
    const { calls } = mockFetch({
      "POST /api/playlists/resolve": () => ({ body: preview() }),
      "POST /api/requests": () => ({ body: queueBody({ playbackEnabled: true }) }),
    })
    renderWith(<Search />, { identity: ME })
    await userEvent.type(await screen.findByLabelText("Search"), "https://tidal.com/playlist/x")
    await userEvent.click(screen.getByRole("button", { name: "Preview" }))
    await screen.findByRole("heading", { name: "Office Fridays" })
    expect(screen.getByText(/1 track can’t be played/)).toBeInTheDocument()
    const boxes = screen.getAllByRole("checkbox", { name: /^Select Song/ })
    expect(boxes.map((b) => b.getAttribute("aria-checked"))).toEqual(["true", "true", "true", "true"])
    await userEvent.click(screen.getByRole("button", { name: "Add 4 tracks" }))
    await waitFor(() => expect(calls.some((c) => c.path === "/api/requests")).toBe(true))
    const sent = calls.find((c) => c.path === "/api/requests")?.body?.tracks
    expect(Array.isArray(sent) && sent.map((t: { title: string }) => t.title)).toEqual(["Song 1", "Song 2", "Song 3", "Song 4"])
    expect(Array.isArray(sent) && sent.every((t: Record<string, unknown>) => !("position" in t) && !("art" in t))).toBe(true)
    expect(await screen.findAllByText("Added")).toHaveLength(4)
  })

  it("explains a playlist that didn't open, without offering a pointless retry", async () => {
    mockFetch({ "POST /api/playlists/resolve": () => ({ status: 404, body: { error: "Tidal couldn’t open that playlist.", code: "playlist_not_found" } }) })
    renderWith(<Search />, { identity: ME })
    await userEvent.type(await screen.findByLabelText("Search"), "https://tidal.com/playlist/x{Enter}")
    expect(await screen.findByText("That didn’t open")).toBeInTheDocument()
    expect(screen.queryByRole("button", { name: "Try again" })).toBeNull()
  })

  it("labels a Tidal mix as a mix and imports it like a playlist", async () => {
    const { calls } = mockFetch({
      "POST /api/playlists/resolve": () => ({ body: preview({ kind: "mix", label: "Tidal Mix", title: "", capacity: { limit: 50, waiting: 0, remaining: 50 } }) }),
      "POST /api/requests": () => ({ body: queueBody() }),
    })
    renderWith(<Search />, { identity: ME })
    await userEvent.type(await screen.findByLabelText("Search"), "https://tidal.com/mix/0011463b020140a34d9d9db2576815{Enter}")
    expect(await screen.findByRole("heading", { name: "Tidal Mix" })).toBeInTheDocument()
    expect(screen.queryAllByText(/playlist/i).filter((element) => !element.closest("nav"))).toHaveLength(0)
    expect(screen.getByText("5 tracks")).toBeInTheDocument()
    await userEvent.click(screen.getByRole("button", { name: "Add 4 tracks" }))
    await waitFor(() => expect(calls.some((c) => c.path === "/api/requests")).toBe(true))
    expect(calls.find((c) => c.path === "/api/playlists/resolve")?.body?.url).toBe("https://tidal.com/mix/0011463b020140a34d9d9db2576815")
  })

  it("marks partial playlists as partial", async () => {
    mockFetch({ "POST /api/playlists/resolve": () => ({ body: preview({ complete: false, partialReason: "missing", total: 9, providerName: "YouTube Music" }) }) })
    renderWith(<Search />, { identity: ME })
    await userEvent.type(await screen.findByLabelText("Search"), "https://music.youtube.com/playlist?list=PL1{Enter}")
    expect(await screen.findByText(/YouTube Music lists 9 tracks but returned 5/)).toBeInTheDocument()
    expect(screen.getByText("5 tracks loaded")).toBeInTheDocument()
  })
})

/** The app with search open, as "/" leaves it. */
function Search() {
  const { setPanel } = useIdentity()
  useEffect(() => { setPanel("search") }, [setPanel])
  return <App />
}

const sources = (extra: Record<string, unknown> = {}) => queueBody({ sources: ["tidal", "ytmusic"], ...extra })

describe("search in the library", () => {
  it("searches the sources as you type, filters by source, opens an album and requests a track", async () => {
    const { calls } = mockFetch({
      "GET /api/queue": () => ({ body: sources() }),
      "GET /api/library": () => ({ body: { tracks: [], collections: [], people: {} } }),
      "GET /api/search": () => ({ body: { tracks: [track(1), track(2, { service: "ytmusic", source: "YouTube Music" })], folders: [{ ...track(9), kind: "Album" }] } }),
      "GET /api/browse": () => ({ body: { tracks: [track(3), track(4)], folders: [] } }),
      "POST /api/requests": () => ({ body: queueBody() }),
    })
    const { client } = renderWith(<Search />, { identity: ME })
    client.setQueryData(keys.queue, parseQueue(sources()))
    const field = await screen.findByLabelText("Search")
    await waitFor(() => expect(field).toHaveFocus())
    await userEvent.type(field, "night")
    expect(await screen.findByText("Song 1")).toBeInTheDocument()
    expect(calls.find((c) => c.path.startsWith("/api/search"))?.path).toBe("/api/search?q=night")
    await userEvent.click(screen.getByRole("radio", { name: /YouTube Music/ }))
    await waitFor(() => expect(screen.queryByText("Song 1")).toBeNull())
    expect(screen.getByText("Song 2")).toBeInTheDocument()
    await userEvent.click(screen.getByRole("radio", { name: "All sources" }))
    await userEvent.click(await screen.findByRole("button", { name: "Request Song 1" }))
    await waitFor(() => expect(calls.some((c) => c.path === "/api/requests")).toBe(true))

    await userEvent.click(within(screen.getByRole("list", { name: "Albums" })).getByRole("button", { name: /Song 9/ }))
    expect(await screen.findByRole("heading", { name: "Song 9" })).toBeInTheDocument()
    expect(await screen.findByText("Song 3")).toBeInTheDocument()
    await userEvent.click(screen.getByRole("button", { name: "Back" }))
    expect(await screen.findByText("Song 1")).toBeInTheDocument()
  })

  it("finds tracks already in the library before the sources answer", async () => {
    const key = "a".repeat(64)
    mockFetch({
      "GET /api/library": () => ({ body: { tracks: [{ key, track: track(5, { title: "Night Ferry" }), genres: [], enrichment: "done", pinned: true, addedBy: "", addedAt: 1, count: 0, likedBy: [], recent: 0, available: true, collections: [] }], collections: [], people: {} } }),
    })
    renderWith(<Search />, { identity: ME })
    await userEvent.type(await screen.findByLabelText("Search"), "fe")
    const list = await screen.findByRole("list", { name: "Library tracks" })
    expect(list).toHaveTextContent("Night Ferry")
  })

  it("turns a pasted link into an import", async () => {
    mockFetch({ "POST /api/playlists/resolve": () => ({ body: preview() }) })
    renderWith(<Search />, { identity: ME })
    const field = await screen.findByLabelText("Search")
    await userEvent.click(field)
    await userEvent.paste("https://tidal.com/playlist/x")
    expect(await screen.findByRole("heading", { name: "Office Fridays" })).toBeInTheDocument()
  })

  it("returns focus to what opened it when closed with Escape", async () => {
    mockFetch({})
    renderWith(<App />)
    const opener = screen.getAllByRole("button", { name: /Search music/ })[0]
    await userEvent.click(opener)
    await screen.findByRole("dialog", { name: "Library" })
    await waitFor(() => expect(screen.getByLabelText("Search")).toHaveFocus())
    await userEvent.keyboard("{Escape}")
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Library" })).toBeNull())
    await waitFor(() => expect(opener).toHaveFocus())
  })
})

describe("dialogs over search", () => {
  it("takes typing in the join prompt, and Escape closes only the prompt", async () => {
    mockFetch({
      "GET /api/search": () => ({ body: { tracks: [track(1)], folders: [] } }),
      "POST /api/join": () => ({ body: { id: "p1", name: "Robin" } }),
      "GET /api/queue": () => ({ body: queueBody() }),
      "POST /api/requests": () => ({ body: queueBody() }),
    })
    renderWith(<Search />)
    await userEvent.type(await screen.findByLabelText("Search"), "night")
    await userEvent.click(await screen.findByRole("button", { name: "Request Song 1" }))
    const name = await screen.findByLabelText("Your name")
    await userEvent.type(name, "Robin")
    expect(name).toHaveValue("Robin")
    await userEvent.keyboard("{Escape}")
    await waitFor(() => expect(screen.queryByLabelText("Your name")).toBeNull())
    expect(screen.getByLabelText("Search")).toBeInTheDocument()
  })
})

describe("responsive player controls", () => {
  function delayedReply() {
    let resolve: (response: { body: unknown; status?: number }) => void = () => undefined
    const promise = new Promise<{ body: unknown; status?: number }>((done) => { resolve = done })
    return { promise, resolve }
  }

  it("shows queued metadata before the skip response and waits in the progress bar", async () => {
    const current = { ...entry(1), observed: true }
    const next = entry(2)
    const playing = queueBody({ playbackEnabled: true, queue: [next], playback: { enabled: true, mode: "playing", current } })
    const reply = delayedReply()
    const { calls } = mockFetch({
      "GET /api/player": () => ({ body: { ...track(1), status: "play" } }),
      "GET /api/queue": () => ({ body: playing }),
      "POST /api/playback": () => reply.promise,
    })
    const { client } = renderWith(<App />, { identity: ME })
    await screen.findByRole("heading", { name: "Song 1" })
    const skip = await screen.findByRole("button", { name: "Skip to the next request" })
    await userEvent.click(skip)
    expect(await screen.findByRole("heading", { name: "Song 2" })).toBeInTheDocument()
    expect(screen.getByRole("progressbar", { name: "Waiting for audio" })).toHaveTextContent("3:22")
    expect(screen.queryByText("Skipping…")).not.toBeInTheDocument()
    expect(skip).not.toBeDisabled()
    // A loading track can be skipped too, and the old song never comes back.
    await userEvent.click(skip)
    expect(calls.filter((call) => call.method === "POST" && call.path === "/api/playback")).toHaveLength(2)
    expect(screen.getByRole("heading", { name: "Song 2" })).toBeInTheDocument()
    act(() => {
      client.setQueryData(keys.queue, parseQueue(queueBody({
        playback: { enabled: true, mode: "playing", current: { ...next, observed: true } },
      })))
    })
    expect(screen.getByRole("heading", { name: "Song 2" })).toBeInTheDocument()
    expect(screen.getByRole("progressbar", { name: "Waiting for audio" })).toBeInTheDocument()
    act(() => { client.setQueryData(keys.player, parsePlayer({ ...track(2), status: "play" })) })
    expect(await screen.findByRole("progressbar", { name: "Track progress" })).toBeInTheDocument()
    act(() => reply.resolve({ body: playing }))
  })

  it("shows the selected vibe track before the player confirms audio", async () => {
    const current = { ...entry(1), id: 0, observed: true, vibe: "Deep House" }
    const playing = queueBody({ playbackEnabled: true, playback: { enabled: true, mode: "playing", current } })
    const reply = delayedReply()
    mockFetch({
      "GET /api/player": () => ({ body: { ...track(1), status: "play" } }),
      "GET /api/queue": () => ({ body: playing }),
      "POST /api/playback": () => reply.promise,
    })
    const { client } = renderWith(<App />, { identity: ME })
    await screen.findByRole("heading", { name: "Song 1" })
    await userEvent.click(await screen.findByRole("button", { name: "Skip to the next request" }))
    expect(screen.getByRole("heading", { name: "Song 1" })).toBeInTheDocument()
    expect(await screen.findByRole("progressbar", { name: "Waiting for audio" })).toBeInTheDocument()
    act(() => {
      client.setQueryData(keys.queue, parseQueue(queueBody({ playback: {
        enabled: true, mode: "starting", message: "Loading Song 9…",
        current: { ...current, track: track(9), observed: false },
      } })))
    })
    expect(await screen.findByRole("heading", { name: "Song 9" })).toBeInTheDocument()
    expect(screen.getByRole("progressbar", { name: "Waiting for audio" })).toHaveTextContent("3:29")
    expect(screen.queryByText("Loading")).not.toBeInTheDocument()
    act(() => reply.resolve({ body: playing }))
  })

  it("shows rapid like and unlike clicks before either request finishes", async () => {
    const key = "a".repeat(64)
    const song = track(1)
    const first = delayedReply()
    const second = delayedReply()
    let saved = false
    const { calls } = mockFetch({
      "GET /api/player": () => ({ body: { ...song, likeKey: key, status: "play" } }),
      "GET /api/queue": () => ({ body: queueBody() }),
      "GET /api/likes/mine": () => ({ body: { keys: saved ? [key] : [] } }),
      "GET /api/likes": () => ({ body: { key, track: song, count: 0 } }),
      "POST /api/likes": ({ body }) => body?.liked ? first.promise : second.promise,
    })
    renderWith(<App />, { identity: person("me", "Alex", { guest: false }) })
    const like = await screen.findByRole("button", { name: "Like Song 1" })
    await waitFor(() => expect(like).toBeEnabled())
    await userEvent.click(like)
    const unlike = await screen.findByRole("button", { name: "Unlike Song 1" })
    expect(unlike).toBeEnabled()
    await userEvent.click(unlike)
    expect(await screen.findByRole("button", { name: "Like Song 1" })).toBeEnabled()
    const writes = () => calls.filter((call) => call.method === "POST" && call.path === "/api/likes")
    expect(writes().map((call) => call.body?.liked)).toEqual([true])
    saved = true
    act(() => first.resolve({ body: { key, track: song, count: 1 } }))
    await waitFor(() => expect(writes().map((call) => call.body?.liked)).toEqual([true, false]))
    act(() => second.resolve({ status: 500, body: { error: "Vote could not be saved" } }))
    expect(await screen.findByRole("button", { name: "Unlike Song 1" })).toBeEnabled()
  })
})

describe("reduced motion", () => {
  it("stops the theme tween and the room crossfade", () => {
    const css = readFileSync(resolve(import.meta.dirname, "../index.css"), "utf8")
    const blocks = css.matchAll(/@media \(prefers-reduced-motion: reduce\) \{\n([\s\S]*?)\n\}/g)
    const block = Array.from(blocks).find(([, rules]) => rules.includes("--theme-duration"))?.[1] ?? ""
    expect(block).toContain("--theme-duration: 0ms")
    expect(block).toMatch(/\.room-layer \{ transition-duration: 0ms; \}/)
  })

  it("lets Motion follow the system, or always reduce when the setting says so", () => {
    const provider = readFileSync(resolve(import.meta.dirname, "../providers/settings.tsx"), "utf8")
    expect(provider).toContain('reducedMotion={settings.motion === "reduce" ? "always" : "user"}')
    const css = readFileSync(resolve(import.meta.dirname, "../index.css"), "utf8")
    expect(css).toContain(':root[data-motion="reduce"] { --theme-duration: 0ms; }')
  })
})

describe("polling", () => {
  it("does not re-render queue rows when the queue data is structurally the same", async () => {
    let polls = 0
    mockFetch({ "GET /api/queue": () => { polls += 1; return { body: queueBody({ queue: [entry(1), entry(2)] }) } } })
    const { client } = renderWith(<QueuePanel queue={[]} failed={[]} issue="" />)
    const first = await client.fetchQuery({ queryKey: keys.queue, queryFn: () => import("@/lib/api/endpoints").then((m) => m.api.queue()) })
    await act(async () => { await client.refetchQueries({ queryKey: keys.queue }) })
    expect(polls).toBe(2)
    expect(client.getQueryData(keys.queue)).toBe(first) // structural sharing: same object, nothing downstream changes
  })
})
