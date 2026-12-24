import { act, fireEvent, screen, waitFor } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"
import { keys, useQueueQuery, useSkipPreview } from "@/hooks/use-server"
import { parsePlayer, parseQueue } from "@/lib/api/parse"
import { mockFetch, person, queueBody, track } from "@/test/fetch"
import { renderWith, testClient } from "@/test/render"
import { PlaybackControls } from "./PlaybackControls"

const entry = (id: number) => ({ id, person: "me", name: "Me", track: track(id) })
/** Track `now` is loading and `waiting` are next. */
const loading = (now: number, ...waiting: number[]) => queueBody({
  playbackEnabled: true, queue: waiting.map(entry),
  playback: { enabled: true, mode: "starting", message: "", error: "", current: { ...entry(now), observed: false } },
})
const player = parsePlayer({ status: "stop", title: "", uri: "" })

function Stage() {
  const queue = useQueueQuery().data
  const next = useSkipPreview()?.next
  return <>
    <output>{next?.track.title ?? "none"}</output>
    {queue && <PlaybackControls playback={queue.playback} player={player} />}
  </>
}

function setup() {
  const answers: ((result: { status?: number; body: unknown }) => void)[] = []
  const { calls } = mockFetch({
    "GET /api/queue": () => ({ body: loading(1, 2, 3, 4) }),
    "POST /api/playback": () => new Promise((resolve) => { answers.push(resolve) }),
  })
  const client = testClient()
  client.setQueryData(keys.queue, parseQueue(loading(1, 2, 3, 4)))
  renderWith(<Stage />, { client, identity: person("me", "Me") })
  return { answers, sent: () => calls.filter((call) => call.path === "/api/playback").map((call) => call.body?.action) }
}
const skip = () => screen.getByRole("button", { name: "Skip to the next request" })
const shown = () => screen.getByRole("status").textContent

afterEach(() => vi.unstubAllGlobals())

describe("skipping while a track loads", () => {
  it("shows the next track before the server answers, and one further for each press", async () => {
    const { answers, sent } = setup()
    expect(skip()).toBeEnabled()
    fireEvent.click(skip())
    await waitFor(() => expect(shown()).toBe("Song 2"))
    expect(skip()).toHaveAttribute("aria-busy", "true")
    expect(skip()).not.toHaveAttribute("aria-disabled")
    fireEvent.click(skip())
    await waitFor(() => expect(shown()).toBe("Song 3"))
    await waitFor(() => expect(sent()).toEqual(["next", "next"]))

    await act(async () => { answers[0]({ body: loading(2, 3, 4) }); await Promise.resolve() })
    await act(async () => { answers[1]({ body: loading(3, 4) }); await Promise.resolve() })
    await waitFor(() => expect(shown()).toBe("none"))
  })

  it("recovers when a skip fails", async () => {
    const { answers, sent } = setup()
    fireEvent.click(skip())
    await waitFor(() => expect(answers).toHaveLength(1))
    await act(async () => { answers[0]({ status: 502, body: { error: "Volumio isn’t answering." } }); await Promise.resolve() })
    expect(await screen.findAllByText("Volumio isn’t answering.")).not.toHaveLength(0)
    await waitFor(() => expect(shown()).toBe("none"))
    fireEvent.click(skip())
    await waitFor(() => expect(sent()).toEqual(["next", "next"]))
  })

  it("holds other controls until the skip is answered", async () => {
    const { sent } = setup()
    fireEvent.click(skip())
    await waitFor(() => expect(screen.getByRole("button", { name: "Release control" })).toBeDisabled())
    expect(sent()).toEqual(["next"])
  })
})
