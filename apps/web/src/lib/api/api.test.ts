import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { mockFetch, queueBody, track, person } from "@/test/fetch"
import { ApiError, request } from "./client"
import { api, requestable } from "./endpoints"
import { LEGACY_PERSON_KEY, LEGACY_TOKEN_KEY, loadIdentity, PERSON_KEY, resetTokenForTests, saveIdentity } from "./identity"
import { parsePlayer, parsePlaylist, parseQueue, parseSearch, ResponseShapeError } from "./parse"
import { reachability } from "./reachability"

beforeEach(() => {
  localStorage.clear()
  resetTokenForTests()
  reachability.reset()
})
afterEach(() => vi.unstubAllGlobals())

describe("response parsing", () => {
  it("parses the queue and drops malformed entries", () => {
    const queue = parseQueue(queueBody({
      queue: [{ id: 1, person: "p", name: "Priya", track: track(1) }, { id: "x" }, { id: 3, track: { title: 1 } }],
      playback: { enabled: true, mode: "playing", current: { id: 1, person: "p", name: "Priya", track: track(1), observed: true }, message: "", error: "" },
    }))
    expect(queue.queue.map((e) => e.id)).toEqual([1])
    expect(queue.playback.current?.observed).toBe(true)
    expect(queue.sources).toEqual(["tidal", "ytmusic"])
  })

  it("keeps a source's explicit flag through parsing and back into a request", () => {
    const queue = parseQueue(queueBody({ queue: [
      { id: 1, person: "p", name: "Priya", track: { ...track(1), explicit: true } },
      { id: 2, person: "p", name: "Priya", track: { ...track(2), explicit: "yes" } },
    ] }))
    expect(queue.queue.map((e) => e.track.explicit)).toEqual([true, undefined])
    expect(requestable(queue.queue[0].track)).toMatchObject({ explicit: true })
    expect(requestable(queue.queue[1].track)).not.toHaveProperty("explicit")
  })

  it("rejects a queue without a list", () => {
    expect(() => parseQueue({ session: "x" })).toThrow(ResponseShapeError)
    expect(() => parseQueue("nope")).toThrow(ResponseShapeError)
  })

  it("parses player state with safe defaults", () => {
    const player = parsePlayer({ status: "play", title: "T", volume: 140, seek: "12000", duration: 200, albumart: "" })
    expect(player.volume).toBe(100)
    expect(player.seek).toBe(12000)
    expect(player.albumart).toBeNull()
    expect(parsePlayer({ status: "weird", volume: true }).status).toBeNull()
    expect(parsePlayer({ volume: null }).volume).toBeNull()
  })

  it("parses search results and folder kinds", () => {
    const results = parseSearch({ tracks: [track(1)], folders: [{ ...track(2), kind: "Album" }, { ...track(3), kind: "Odd" }] })
    expect(results.folders.map((f) => f.kind)).toEqual(["Album", "Collection"])
  })

  it("parses a playlist preview, keeping unavailable tracks in place", () => {
    const preview = parsePlaylist({
      provider: "tidal", providerName: "Tidal", title: "Fresh", total: null, complete: true, partialReason: null,
      tracks: [{ ...track(1), position: 1, available: true }, { position: 2, available: false, title: "Gone", reason: "No" }],
    })
    expect(preview.tracks.map((t) => [t.position, t.available])).toEqual([[1, true], [2, false]])
  })
})

describe("request()", () => {
  it("makes no device token, and exchanges an old one once at /api/me", async () => {
    const { calls } = mockFetch({
      "POST /api/remove": () => ({ body: queueBody() }),
      "POST /api/me": () => ({ body: { ...person("a", "Alex"), token: "session" } }),
    })
    await api.remove(7)
    expect(calls[0].body).toEqual({ id: 7 })
    expect(localStorage.getItem(LEGACY_TOKEN_KEY)).toBeNull()
    localStorage.setItem(LEGACY_TOKEN_KEY, "a".repeat(48))
    await api.remove(7)
    expect(calls[1].body).toEqual({ id: 7 })
    await api.me()
    expect(calls[2].body).toEqual({ token: "a".repeat(48) })
    expect(localStorage.getItem(LEGACY_TOKEN_KEY)).toBeNull()
  })

  it("classifies server errors with the server's message and code", async () => {
    mockFetch({ "GET /api/player": () => ({ status: 502, body: { error: "Volumio isn’t answering.", code: "volumio_unreachable" } }) })
    const error = await api.player().catch((e: unknown) => e)
    expect(error).toBeInstanceOf(ApiError)
    expect(error).toMatchObject({ kind: "http", status: 502, code: "volumio_unreachable", message: "Volumio isn’t answering." })
    expect(error instanceof ApiError && error.isVolumio).toBe(true)
  })

  it("falls back to sensible codes when the body isn't JSON", async () => {
    vi.stubGlobal("fetch", vi.fn(() => Promise.resolve(new Response("<html>", { status: 500 }))))
    await expect(request("/api/queue", parseQueue)).rejects.toMatchObject({ code: "server_error", kind: "http" })
  })

  it("turns a malformed body into an ApiError", async () => {
    mockFetch({ "GET /api/queue": () => ({ body: { nope: true } }) })
    await expect(api.queue()).rejects.toMatchObject({ code: "bad_response" })
  })

  it("only calls Fair Play down after two network failures in a row", async () => {
    vi.stubGlobal("fetch", vi.fn(() => Promise.reject(new TypeError("offline"))))
    await expect(api.queue()).rejects.toMatchObject({ kind: "network" })
    expect(reachability.isDown()).toBe(false)
    await expect(api.queue()).rejects.toMatchObject({ kind: "network" })
    expect(reachability.isDown()).toBe(true)
    mockFetch({ "GET /api/queue": () => ({ body: queueBody() }) })
    await api.queue()
    expect(reachability.isDown()).toBe(false)
  })

  it("times out slow calls", async () => {
    vi.useFakeTimers()
    vi.stubGlobal("fetch", vi.fn((_: unknown, init?: RequestInit) => new Promise((_resolve, reject) => {
      init?.signal?.addEventListener("abort", () => reject(new DOMException("Aborted", "AbortError")))
    })))
    const pending = request("/api/queue", parseQueue, { timeout: 50 })
    vi.advanceTimersByTime(60)
    await expect(pending).rejects.toMatchObject({ kind: "timeout" })
    vi.useRealTimers()
  })

  it("keeps deadlines and cancellation independent during overlapping body reads", async () => {
    vi.useFakeTimers()
    try {
      vi.stubGlobal("fetch", (_: unknown, { signal }: RequestInit) => Promise.resolve({
        ok: true,
        json: () => new Promise((resolve, reject) => {
          const timer = setTimeout(() => resolve(queueBody()), 500)
          signal?.addEventListener("abort", () => {
            clearTimeout(timer)
            reject(new DOMException("Aborted", "AbortError"))
          })
        }),
      }))
      const caller = new AbortController()
      const cancelled = request("/api/queue", parseQueue, { signal: caller.signal })
      const slow = request("/api/queue", parseQueue, { timeout: 100 })
      await vi.advanceTimersByTimeAsync(10)
      caller.abort()
      const results = Promise.allSettled([cancelled, slow])
      await vi.advanceTimersByTimeAsync(500)
      expect(await results).toMatchObject([
        { status: "rejected", reason: { name: "AbortError" } },
        { status: "rejected", reason: { kind: "timeout" } },
      ])
      expect(reachability.isDown()).toBe(false)
      mockFetch({ "GET /api/queue": () => ({ body: queueBody() }) })
      await expect(api.queue()).resolves.toHaveProperty("queue")
    } finally {
      vi.useRealTimers()
    }
  })

  it("strips display-only fields before requesting", () => {
    expect(requestable({ ...track(1), art: "/api/art?x", albumart: "https://x" })).toEqual({
      uri: "tidal://song/1", service: "tidal", title: "Song 1", artist: "Artist", album: "Album", duration: 201, albumart: "https://x",
    })
  })
})

describe("identity storage", () => {
  it("round-trips the joined person and ignores junk", () => {
    expect(loadIdentity()).toBeNull()
    saveIdentity(person("a", "Alex"))
    expect(loadIdentity()).toEqual(person("a", "Alex"))
    localStorage.setItem(PERSON_KEY, "{bad json")
    expect(loadIdentity()).toBeNull()
    localStorage.clear()
    localStorage.setItem(LEGACY_PERSON_KEY, JSON.stringify(person("b", "Bo")))
    expect(loadIdentity()).toEqual(person("b", "Bo"))
  })
})

describe("mix previews", () => {
  it("carries the server's kind and label, with a fallback for older servers", () => {
    const mix = parsePlaylist({ provider: "tidal", providerName: "Tidal", kind: "mix", label: "Tidal Mix", tracks: [] })
    expect([mix.kind, mix.label]).toEqual(["mix", "Tidal Mix"])
    const old = parsePlaylist({ provider: "tidal", providerName: "Tidal", tracks: [] })
    expect([old.kind, old.label]).toEqual(["playlist", "Tidal playlist"])
  })
})
