import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import userEvent from "@testing-library/user-event"
import { screen, within } from "@testing-library/react"
import { App } from "@/App"
import { mockFetch, person, queueBody, track } from "@/test/fetch"
import { renderWith } from "@/test/render"

const keyA = "a".repeat(64)
const keyB = "b".repeat(64)
const first = { key: keyA, track: track(1, { title: "Night Ferry" }), count: 3, recent: 10, genres: ["House"], available: true }
const second = { key: keyB, track: track(2, { title: "Gull Choir" }), count: 1, recent: 20, genres: ["Jazz"], available: true }
const voter = person("priya", "Priya", { guest: false })

beforeEach(() => {
  vi.stubGlobal("matchMedia", () => ({ matches: false, addEventListener: vi.fn(), removeEventListener: vi.fn() }))
})

afterEach(() => {
  sessionStorage.clear()
  vi.unstubAllGlobals()
})

describe("Office Likes", () => {
  it("uses the displayed track key when voting", async () => {
    const user = userEvent.setup()
    let liked = false
    const item = () => ({ ...first, count: liked ? 4 : 3 })
    const { calls } = mockFetch({
      "GET /api/player": () => ({ body: { ...first.track, likeKey: keyA, status: "play" } }),
      "GET /api/queue": () => ({ body: queueBody({ googleSignIn: true }) }),
      "GET /api/likes": () => ({ body: item() }),
      "GET /api/likes/mine": () => ({ body: { keys: liked ? [keyA] : [] } }),
      "POST /api/me": () => ({ body: voter }),
      "POST /api/likes": ({ body }) => {
        liked = body?.liked === true
        return { body: item() }
      },
    })
    renderWith(<App />, { identity: voter })
    await user.click(await screen.findByRole("button", { name: "Like Night Ferry" }))
    expect(await screen.findByRole("button", { name: "Unlike Night Ferry" })).toBeInTheDocument()
    expect(calls.find((call) => call.method === "POST" && call.path === "/api/likes")?.body)
      .toMatchObject({ key: keyA, liked: true })
  })

  it("asks for confirmation after sign-in before voting for the previous track", async () => {
    const user = userEvent.setup()
    sessionStorage.setItem("fair-play-pending-like", JSON.stringify({ key: keyA, title: "Night Ferry", expires: Date.now() + 60000 }))
    const { calls } = mockFetch({
      "GET /api/player": () => ({ body: { ...second.track, likeKey: keyB, status: "play" } }),
      "GET /api/queue": () => ({ body: queueBody({ googleSignIn: true }) }),
      "GET /api/likes": () => ({ body: second }),
      "GET /api/likes/mine": () => ({ body: { keys: [] } }),
      "POST /api/me": () => ({ body: voter }),
      "POST /api/likes": () => ({ body: { ...first, count: 4 } }),
    })
    renderWith(<App />)
    const panel = await screen.findByRole("dialog", { name: "Confirm like" })
    expect(panel).toHaveTextContent("Night Ferry")
    expect(calls.some((call) => call.method === "POST" && call.path === "/api/likes")).toBe(false)
    await user.click(within(panel).getByRole("button", { name: "Like this track" }))
    expect(calls.find((call) => call.method === "POST" && call.path === "/api/likes")?.body)
      .toMatchObject({ key: keyA, liked: true })
  })
})

it("shows delayed downvotes immediately, serializes undo and recovers from failure", async () => {
  const user = userEvent.setup()
  let release!: () => void
  const delay = new Promise<void>(resolve => { release = resolve })
  const writes: boolean[] = []
  mockFetch({
    "GET /api/player": () => ({ body: { ...first.track, likeKey: keyA, status: "play" } }),
    "GET /api/queue": () => ({ body: queueBody() }),
    "GET /api/likes": () => ({ body: first }),
    "GET /api/likes/mine": () => ({ body: { keys: [] } }),
    "POST /api/me": () => ({ body: voter }),
    "POST /api/downvotes": async ({ body }) => {
      if (typeof body?.down === "boolean") {
        writes.push(body.down)
        await delay
        if (writes.length === 3) return { status: 500, body: { error: "Failed" } }
      }
      return { body: { down: !!body?.down, count: body?.down ? 1 : 0 } }
    },
  })
  renderWith(<App />, { identity: voter })
  const button = await screen.findByRole("button", { name: /Downvote Night Ferry/ })
  await vi.waitFor(() => expect(button).toBeEnabled())
  await user.click(button)
  expect(button).toHaveAttribute("aria-pressed", "true")
  await user.click(button)
  expect(button).toHaveAttribute("aria-pressed", "false")
  expect(writes).toEqual([true])
  release()
  await vi.waitFor(() => expect(writes).toEqual([true, false]))
  await user.click(button)
  await vi.waitFor(() => expect(button).toHaveAttribute("aria-pressed", "false"))
  await user.click(button)
  await vi.waitFor(() => expect(writes).toEqual([true, false, true, true]))
  expect(button).toHaveAttribute("aria-pressed", "true")
})
