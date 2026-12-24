import { act, renderHook } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { parsePlayer } from "@/lib/api/parse"
import { mockFetch } from "@/test/fetch"
import { Providers, testClient } from "@/test/render"
import { DEFAULT_INSTANCE } from "@/lib/instance"
import { DEFAULT_POLICY } from "@/lib/playback-policy"
import { INSTANCE_KEY } from "./use-instance"
import { useVolume } from "./use-volume"

const player = (volume: number, mute = false) => parsePlayer({ status: "play", title: "T", volume, mute })
const named = (action: () => void) => { action(); return true }

beforeEach(() => vi.useFakeTimers({ shouldAdvanceTime: true }))
afterEach(() => { vi.useRealTimers(); vi.unstubAllGlobals() })

function setup(initial = player(40), policy = DEFAULT_POLICY) {
  const { calls } = mockFetch({ "POST /api/volume": ({ body }) => ({ body: { ...player(Number(body?.volume ?? 40)), requested: body } }) })
  const client = testClient()
  client.setQueryData(INSTANCE_KEY, { ...DEFAULT_INSTANCE, playback: policy })
  const hook = renderHook(({ p }) => useVolume(p, named), { initialProps: { p: initial }, wrapper: ({ children }) => <Providers client={client}>{children}</Providers> })
  return { ...hook, calls }
}

describe("useVolume", () => {
  it("moves at once and sends at most every 250ms while dragging", async () => {
    const { result, calls } = setup()
    act(() => { result.current.setDragging(true); result.current.change(50) })
    act(() => result.current.change(55))
    act(() => result.current.change(60))
    expect(result.current.level).toBe(60)
    await act(async () => { await vi.advanceTimersByTimeAsync(10) })
    expect(calls.filter((c) => c.path === "/api/volume")).toHaveLength(1)
    await act(async () => { await vi.advanceTimersByTimeAsync(300) })
    const sent = calls.filter((c) => c.path === "/api/volume").map((c) => c.body?.volume)
    expect(sent).toEqual([50, 60])
  })

  it("ignores polled values while held, then reconciles with the server", async () => {
    const { result, rerender } = setup()
    act(() => result.current.change(70))
    rerender({ p: player(40) }) // a poll from before the change
    expect(result.current.level).toBe(70)
    await act(async () => { await vi.advanceTimersByTimeAsync(2600) })
    rerender({ p: player(68) }) // what Volumio actually applied
    expect(result.current.level).toBe(68)
  })

  it("stops at the instance's maximum volume", async () => {
    const { result, calls } = setup(player(40), { ...DEFAULT_POLICY, maxVolume: 60 })
    expect(result.current.max).toBe(60)
    act(() => result.current.change(90))
    expect(result.current.level).toBe(60)
    await act(async () => { await vi.advanceTimersByTimeAsync(10) })
    expect(calls.filter((c) => c.path === "/api/volume").map((c) => c.body?.volume)).toEqual([60])
  })

  it("is off for guests when the policy says so", () => {
    const { result } = setup(player(40), { ...DEFAULT_POLICY, guestPlayback: false })
    expect(result.current.availability).toBe("denied")
  })

  it("applies a correction received during the hold even without another poll", async () => {
    const { result, rerender } = setup()
    act(() => result.current.change(70))
    await act(async () => { await vi.advanceTimersByTimeAsync(1300) })
    rerender({ p: player(68) })
    expect(result.current.level).toBe(70)
    await act(async () => { await vi.advanceTimersByTimeAsync(1300) })
    expect(result.current.level).toBe(68)
  })

  it("keeps the latest drag while a slow command fails, then rolls back a rejected mute", async () => {
    const { result, rerender } = setup()
    const { calls } = mockFetch({ "POST /api/volume": async ({ body }) => {
      await new Promise((resolve) => setTimeout(resolve, 500))
      return body?.volume === 65
        ? { body: { ...player(65), requested: body } }
        : { status: 502, body: { error: "Rejected" } }
    } })
    act(() => { result.current.change(50); result.current.change(60); result.current.change(65) })
    expect(result.current.level).toBe(65)
    await act(async () => { await vi.advanceTimersByTimeAsync(600) })
    expect(calls.filter((call) => call.path === "/api/volume").map((call) => call.body?.volume)).toEqual([50, 65])
    expect(result.current.level).toBe(65)
    rerender({ p: player(65) })
    await act(async () => { await vi.advanceTimersByTimeAsync(600) })
    act(() => result.current.toggleMute())
    expect(result.current.muted).toBe(true)
    await act(async () => { await vi.advanceTimersByTimeAsync(600) })
    expect(result.current.muted).toBe(false)
  })

  it("reports fixed and unknown outputs", () => {
    const fixed = setup(parsePlayer({ status: "play", title: "T", volume: 40, disableVolumeControl: true }))
    expect(fixed.result.current).toMatchObject({ availability: "fixed", reason: "Volume is fixed for this output in Volumio" })
    fixed.unmount()
    const unknown = setup(parsePlayer({ status: "play", title: "T" }))
    expect(unknown.result.current.availability).toBe("unknown")
  })

  it("mutes and unmutes through the same endpoint", async () => {
    const { result, calls } = setup()
    act(() => result.current.toggleMute())
    expect(result.current.muted).toBe(true)
    await act(async () => { await vi.advanceTimersByTimeAsync(10) })
    expect(calls.at(-1)?.body).toMatchObject({ action: "mute" })
  })
})
