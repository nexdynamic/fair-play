import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { QueuePanel } from "@/components/queue/QueuePanel"
import { JoinDialog } from "@/components/shell/JoinDialog"
import { ProfileDialog } from "@/components/shell/ProfileDialog"
import { TopBar } from "@/components/shell/TopBar"
import { keys } from "@/hooks/use-server"
import { PERSON_KEY, resetTokenForTests, SESSION_KEY } from "@/lib/api/identity"
import { parseQueue } from "@/lib/api/parse"
import { leaveFor } from "@/lib/navigate"
import { useIdentity } from "@/providers/identity"
import { mockFetch, person, queueBody, track } from "@/test/fetch"
import { renderWith } from "@/test/render"

vi.mock("@/lib/navigate", () => ({ leaveFor: vi.fn() }))

const JENSEN = person("p-jensen", "Jensen’s side piece", {
  guest: false, fullName: "Jensen Holm", email: "jensen@example.com", avatar: "/api/art?src=face",
})

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  resetTokenForTests()
  vi.mocked(leaveFor).mockClear()
})
afterEach(() => vi.unstubAllGlobals())

function Shell() {
  return (
    <>
      <TopBar queueCount={0} showQueueToggle={false} queueOpen={false} onSearch={() => undefined} onQueue={() => undefined} />
      <JoinDialog />
      <ProfileDialog />
    </>
  )
}

function NeedsSomeone() {
  const { withName } = useIdentity()
  return (
    <>
      <button onClick={() => withName(() => undefined)}>Control</button>
      <JoinDialog />
    </>
  )
}

describe("who's choosing", () => {
  it("offers Google sign-in first, and leaves for Google with this browser's token", async () => {
    const { calls, fetchMock } = mockFetch({
      "POST /api/me": () => ({ status: 400, body: { error: "Add your name first." } }),
      "POST /api/sign-in": () => ({ body: { url: "https://accounts.google.com/o/oauth2/v2/auth?state=s" } }),
    })
    const { client } = renderWith(<NeedsSomeone />)
    client.setQueryData(keys.queue, parseQueue(queueBody({ googleSignIn: true })))
    await userEvent.click(screen.getByRole("button", { name: "Control" }))
    const dialog = await screen.findByRole("dialog")
    expect(within(dialog).getByLabelText("Guest name")).toBeInTheDocument()
    await userEvent.click(within(dialog).getByRole("button", { name: "Sign in with Google" }))
    await waitFor(() => expect(leaveFor).toHaveBeenCalledWith("https://accounts.google.com/o/oauth2/v2/auth?state=s"))
    expect(calls.find((c) => c.path === "/api/sign-in")?.body?.token).toBeUndefined()
    expect(fetchMock).toHaveBeenCalled()
  })

  it("exchanges the Google callback once and uses the PocketBase token", async () => {
    const redirectURL = window.location.origin + "/auth/google/callback"
    sessionStorage.setItem("fair-play-google-flow", JSON.stringify({
      url: "https://accounts.google.com/o/oauth2/v2/auth?state=ours",
      state: "ours", codeVerifier: "verifier", redirectURL,
    }))
    window.history.replaceState(null, "", "/auth/google/callback?state=ours&code=google-code")
    const { calls, fetchMock } = mockFetch({
      "POST /api/collections/people/auth-with-oauth2": () => ({ body: { token: "pocketbase-token" } }),
      "POST /api/me": () => ({ body: JENSEN }),
    })
    renderWith(<Shell />, { reactStrictMode: true })
    expect(await screen.findByRole("button", { name: /You are Jensen’s side piece/ })).toBeInTheDocument()
    const exchanges = calls.filter((call) => call.path.endsWith("/auth-with-oauth2"))
    expect(exchanges).toHaveLength(1)
    expect(exchanges[0]?.body).toMatchObject({ provider: "google", code: "google-code", codeVerifier: "verifier", redirectURL })
    const me = fetchMock.mock.calls.find(([path]) => path === "/api/me")
    expect(new Headers(me?.[1]?.headers).get("Authorization")).toBe("pocketbase-token")
    expect(localStorage.getItem(SESSION_KEY)).toBe("pocketbase-token")
    expect(sessionStorage.getItem("fair-play-google-flow")).toBeNull()
    expect(window.location.pathname + window.location.search).toBe("/")
  })

  it("refuses a callback with the wrong state before exchanging its code", async () => {
    sessionStorage.setItem("fair-play-google-flow", JSON.stringify({
      url: "https://accounts.google.com/o/oauth2/v2/auth?state=ours",
      state: "ours", codeVerifier: "verifier", redirectURL: window.location.origin + "/auth/google/callback",
    }))
    window.history.replaceState(null, "", "/auth/google/callback?state=other&code=google-code")
    const { calls } = mockFetch({
      "POST /api/me": () => ({ status: 400, body: { error: "Add your name first." } }),
    })
    renderWith(<NeedsSomeone />)
    expect(await screen.findByText("Couldn’t sign you in. Try again.")).toBeInTheDocument()
    expect(calls.some((call) => call.path.endsWith("/auth-with-oauth2"))).toBe(false)
  })

  it("lets a guest join by name when sign-in isn't set up", async () => {
    mockFetch({ "POST /api/me": () => ({ status: 400, body: { error: "Add your name first." } }) })
    const { client } = renderWith(<NeedsSomeone />)
    client.setQueryData(keys.queue, parseQueue(queueBody()))
    await userEvent.click(screen.getByRole("button", { name: "Control" }))
    const dialog = await screen.findByRole("dialog")
    expect(within(dialog).queryByRole("button", { name: "Sign in with Google" })).toBeNull()
    expect(within(dialog).getByLabelText("Your name")).toHaveFocus()
  })

  it("says why Google sign-in didn't work, then tidies the address", async () => {
    window.history.replaceState(null, "", "/?sign-in=domain")
    mockFetch({ "POST /api/me": () => ({ status: 400, body: { error: "Add your name first." } }) })
    renderWith(<NeedsSomeone />)
    expect(await screen.findByText("That account can’t sign in here.")).toBeInTheDocument()
    expect(window.location.search).toBe("")
  })
})

describe("profile", () => {
  it("confirms who you are on load, from the server", async () => {
    mockFetch({ "POST /api/me": () => ({ body: JENSEN }) })
    renderWith(<Shell />, { identity: person("p-jensen", "Old name") })
    expect(await screen.findByRole("button", { name: "You are Jensen’s side piece (Jensen Holm). Profile" })).toBeInTheDocument()
    expect(JSON.parse(localStorage.getItem(PERSON_KEY) ?? "null")).toMatchObject({ fullName: "Jensen Holm" })
  })

  it("shows who a signed-in person really is, renames them and signs out", async () => {
    const { calls } = mockFetch({
      "POST /api/me": () => ({ body: JENSEN }),
      "POST /api/join": ({ body }) => ({ body: { ...JENSEN, name: String(body?.name) } }),
      "POST /api/sign-out": () => ({ body: { signedOut: true } }),
    })
    renderWith(<Shell />, { identity: JENSEN })
    await userEvent.click(screen.getByRole("button", { name: /^You are Jensen’s side piece/ }))
    const panel = await screen.findByRole("dialog", { name: "Profile" })
    expect(within(panel).getByText("Jensen Holm")).toBeInTheDocument()
    expect(within(panel).getByText("jensen@example.com")).toBeInTheDocument()
    const field = within(panel).getByLabelText("Display name")
    await userEvent.clear(field)
    await userEvent.type(field, "DJ Jensen")
    await userEvent.click(within(panel).getByRole("button", { name: "Save" }))
    await waitFor(() => expect(calls.find((c) => c.path === "/api/join")?.body?.name).toBe("DJ Jensen"))
    expect(await within(panel).findByText("DJ Jensen", { selector: "p" })).toBeInTheDocument()
    await userEvent.click(within(panel).getByRole("button", { name: "Sign out" }))
    await waitFor(() => expect(screen.getByRole("button", { name: "Who’s choosing?" })).toBeInTheDocument())
    expect(localStorage.getItem(PERSON_KEY)).toBeNull()
    expect(localStorage.getItem(SESSION_KEY)).toBeNull()
  })

  it("marks a guest and offers Google sign-in", async () => {
    const guest = person("p-guest", "Visitor")
    mockFetch({ "POST /api/me": () => ({ body: guest }) })
    const { client } = renderWith(<Shell />, { identity: guest })
    client.setQueryData(keys.queue, parseQueue(queueBody({ googleSignIn: true })))
    await userEvent.click(screen.getByRole("button", { name: "You are Visitor (guest). Profile" }))
    const panel = await screen.findByRole("dialog", { name: "Profile" })
    expect(within(panel).getByText("Guest")).toBeInTheDocument()
    expect(within(panel).getByRole("button", { name: "Sign in with Google" })).toBeInTheDocument()
    expect(within(panel).queryByRole("button", { name: "Sign out" })).toBeNull()
  })
})

describe("stats", () => {
  const STATS = {
    period: "month", requests: 12, heard: 2700, finished: 9, skipped: 2, failed: 1, share: 0.18, artists: 4, tracks: 10,
    topArtists: [{ name: "Tame Impala", plays: 5 }, { name: "Khruangbin", plays: 3 }],
    topTracks: [{ name: "Let It Happen", artist: "Tame Impala", plays: 3 }],
    topGenres: [{ name: "psychedelic rock", plays: 8 }],
    hours: Array.from({ length: 24 }, (_, h) => (h === 10 ? 4 : 0)), weekdays: [2, 3, 0, 4, 3, 0, 0],
    days: [{ day: "2026-11-08", plays: 0 }, { day: "2026-12-07", plays: 3 }], activeDays: 5, streak: 3,
    first: { title: "Elephant", artist: "Tame Impala", art: "", at: 1764000000 },
    skipsMade: 4, vibesStarted: 1, vibeHeard: 900, volumeChanges: 6, likesGiven: 7, added: 2,
  }

  it("shows your own stats for the month, then all time", async () => {
    const { calls } = mockFetch({
      "POST /api/me": () => ({ body: JENSEN }),
      "GET /api/me/stats": () => ({ body: STATS }),
    })
    renderWith(<Shell />, { identity: JENSEN })
    await userEvent.click(screen.getByRole("button", { name: /^You are Jensen’s side piece/ }))
    const panel = await screen.findByRole("dialog", { name: "Profile" })
    expect(within(panel).getByRole("heading", { name: "Stats" })).toBeInTheDocument()
    expect(await within(panel).findByText("Requests played")).toBeInTheDocument()
    expect(within(panel).getByText("45M")).toBeInTheDocument()
    expect(within(panel).getByText("18%")).toBeInTheDocument()
    expect(within(panel).getByText("Khruangbin")).toBeInTheDocument()
    expect(within(panel).getByText("Let It Happen")).toBeInTheDocument()
    expect(calls.some((c) => c.path === "/api/me/stats?period=month")).toBe(true)
    await userEvent.click(within(panel).getByRole("button", { name: "All time" }))
    expect(within(panel).getByRole("button", { name: "All time" })).toHaveAttribute("aria-pressed", "true")
    await waitFor(() => expect(calls.some((c) => c.path === "/api/me/stats?period=all")).toBe(true))
  })
})

describe("requesters in the queue", () => {
  it("marks guests and keeps signed-in people identifiable", () => {
    mockFetch({ "POST /api/me": () => ({ status: 400, body: { error: "Add your name first." } }) })
    const data = parseQueue(queueBody({
      queue: [
        { id: 1, person: "p-jensen", name: "Jensen’s side piece", track: track(1) },
        { id: 2, person: "p-guest", name: "Visitor", track: track(2) },
      ],
      people: {
        "p-jensen": { name: "Jensen’s side piece", guest: false, fullName: "Jensen Holm", avatar: "" },
        "p-guest": { name: "Visitor", guest: true, fullName: "", avatar: "" },
      },
    }))
    renderWith(<QueuePanel queue={data.queue} people={data.people} failed={[]} />)
    const rows = within(screen.getByRole("list", { name: "Up next" })).getAllByRole("listitem")
    expect(rows[0]).toHaveTextContent("requested by Jensen’s side piece (Jensen Holm)")
    expect(rows[1]).toHaveTextContent("requested by Visitor (guest)")
    expect(data.people["p-jensen"]).not.toHaveProperty("email")
  })
})
