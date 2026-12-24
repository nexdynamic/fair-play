import { describe, expect, it } from "vitest"
import { parsePlayback } from "./api/parse"
import { playbackNotice, type NoticeInput } from "./notice"
import { track } from "@/test/fetch"

const input = (overrides: Partial<NoticeInput> = {}): NoticeInput => ({
  serverDown: false, playerDown: false, playback: parsePlayback({ enabled: true, mode: "playing" }),
  missingSources: [], queueFailing: false, stage: { message: "" }, ...overrides,
})
const issue = { service: "tidal", message: "TIDAL refused the track." }

describe("playbackNotice", () => {
  it("is quiet when all is well", () => {
    expect(playbackNotice(input())).toBeNull()
  })

  it("names only the cause when several things are wrong", () => {
    const playback = parsePlayback({ enabled: true, mode: "waiting", error: "Lost contact with Volumio.", providerIssue: issue })
    const all = { playback, missingSources: ["tidal"], queueFailing: true, stage: { message: "Waiting" } }
    expect(playbackNotice(input({ ...all, serverDown: true, playerDown: true }))?.title).toBe("Can’t reach Fair Play")
    expect(playbackNotice(input({ ...all, playerDown: true }))?.title).toBe("Volumio isn’t answering")
    expect(playbackNotice(input(all))?.title).toBe("Tidal is missing from Volumio")
  })

  it("says which source is still loading", () => {
    const current = { id: 1, person: "p", name: "Sam", track: track(1), observed: false, waitingFor: "tidal" }
    const playback = parsePlayback({ enabled: true, mode: "starting", current })
    expect(playbackNotice(input({ playback }))).toMatchObject({ title: "Waiting for Tidal to start", tone: "default" })
  })

  it("gives retries time to work, but says at once when the jukebox gave up", () => {
    const trying = playbackNotice(input({ playback: parsePlayback({ enabled: true, mode: "starting", providerIssue: issue }) }))
    const stopped = playbackNotice(input({ playback: parsePlayback({ enabled: false, mode: "off", providerIssue: issue }) }))
    expect(trying?.after).toBeGreaterThan(3000)
    expect(stopped).toMatchObject({ title: "Tidal playback failed", detail: issue.message, after: 0 })
  })
})
