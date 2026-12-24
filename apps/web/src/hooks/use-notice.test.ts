import { act, renderHook } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import type { FailedRequest } from "@/lib/api/types"
import type { Notice } from "@/lib/notice"
import { track } from "@/test/fetch"
import { NOTICE_HOLD, useFailedRequestToasts, useNotice } from "./use-notice"

const notify = vi.hoisted(() => ({
  error: vi.fn<(title: string, options: { onDismiss?: () => void }) => void>(),
  message: vi.fn<(title: string, options: { onDismiss?: () => void }) => void>(),
  dismiss: vi.fn(),
}))
vi.mock("sonner", () => ({ toast: notify }))

const player: Notice = { id: "player", tone: "error", title: "Volumio isn’t answering", after: 1500 }
const source: Notice = { id: "source", tone: "default", title: "Waiting for Tidal to start", after: 1500 }
const failed: Notice = { id: "playback", tone: "error", title: "Tidal playback failed", after: 0 }
const wait = (ms: number) => act(() => { vi.advanceTimersByTime(ms) })
const show = (first: Notice | null) => renderHook((notice: Notice | null) => useNotice(notice), { initialProps: first })

beforeEach(() => { vi.useFakeTimers(); vi.clearAllMocks() })
afterEach(() => vi.useRealTimers())

describe("useNotice", () => {
  it("never shows a blip", () => {
    const { rerender } = show(player)
    wait(1000)
    rerender(null)
    wait(10_000)
    expect(notify.error).not.toHaveBeenCalled()
  })

  it("stays up long enough to read, then clears", () => {
    const { rerender } = show(failed)
    expect(notify.error).toHaveBeenCalledTimes(1)
    wait(300)
    rerender(null)
    wait(NOTICE_HOLD - 400)
    expect(notify.dismiss).not.toHaveBeenCalled()
    wait(200)
    expect(notify.dismiss).toHaveBeenCalledTimes(1)
  })

  it("doesn't flicker while problems come and go", () => {
    const { rerender } = show(failed)
    for (const next of [null, player, failed, source, failed]) { wait(200); rerender(next) }
    wait(20_000)
    expect(notify.error).toHaveBeenCalledTimes(1)
    expect(notify.message).not.toHaveBeenCalled()
    expect(notify.dismiss).not.toHaveBeenCalled()
  })

  it("moves on to the next cause in the same place", () => {
    const { rerender } = show(player)
    wait(1500)
    rerender(source)
    wait(NOTICE_HOLD)
    expect(notify.message).toHaveBeenCalledTimes(1)
    expect(notify.message.mock.calls[0][1]).toMatchObject({ id: "playback-notice" })
    expect(notify.dismiss).not.toHaveBeenCalled()
  })

  it("stays away once dismissed, until something else is wrong", () => {
    const { rerender } = show(failed)
    act(() => { notify.error.mock.calls[0][1].onDismiss?.() })
    rerender({ ...failed })
    wait(10_000)
    expect(notify.error).toHaveBeenCalledTimes(1)
    rerender(player)
    wait(NOTICE_HOLD)
    expect(notify.error).toHaveBeenCalledTimes(2)
  })
})

it("reports each new failed request once, and not skips", () => {
  const entry = (id: number, error: string): FailedRequest => ({ id, person: "p", name: "Sam", track: track(id), error })
  const { rerender } = renderHook((list: FailedRequest[] | undefined) => useFailedRequestToasts(list), { initialProps: [entry(1, "Old")] as FailedRequest[] | undefined })
  expect(notify.error).not.toHaveBeenCalled()
  const next = [entry(3, "Skipped before it started."), entry(2, "It didn’t start."), entry(1, "Old")]
  rerender(next)
  rerender([...next])
  expect(notify.error).toHaveBeenCalledTimes(1)
  expect(notify.error.mock.calls[0][0]).toBe("Couldn’t play Song 2")
})
