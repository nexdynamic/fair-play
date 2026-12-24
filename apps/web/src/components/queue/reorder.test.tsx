import { useQuery } from "@tanstack/react-query"
import { act, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it } from "vitest"
import { QueuePanel } from "./QueuePanel"
import { keys } from "@/hooks/use-server"
import { parseQueue } from "@/lib/api/parse"
import type { QueueResponse } from "@/lib/api/types"
import { mockFetch, queueBody, track, person } from "@/test/fetch"
import { renderWith, testClient } from "@/test/render"

const entry = (id: number, person: string) => ({ id, person, name: person, track: track(id) })
const initial = queueBody({ queue: [entry(1, "me"), entry(2, "bob"), entry(3, "me"), entry(4, "bob"), entry(5, "me")] })
const changed = queueBody({ queue: [entry(3, "me"), entry(2, "bob"), entry(1, "me"), entry(4, "bob"), entry(5, "me")] })
function Queue() {
  const { data } = useQuery<QueueResponse>({ queryKey: keys.queue, queryFn: async () => { await Promise.resolve(); return parseQueue(initial) }, enabled: false })
  return <QueuePanel queue={data?.queue ?? []} failed={[]} />
}
function setup() {
  const client = testClient()
  client.setQueryData(keys.queue, parseQueue(initial))
  renderWith(<Queue />, { client, identity: person("me", "Me") })
  return client
}
const ids = () => within(screen.getByRole("list", { name: "Up next" })).getAllByRole("listitem").map((item) => Number(item.dataset.requestId))

describe("saving my queue order", () => {
  it("offers handles only on my tracks and saves the complete owned order", async () => {
    const { calls } = mockFetch({ "POST /api/reorder": () => ({ body: changed }) })
    setup()
    expect(screen.getAllByRole("button", { name: /^Reorder/ })).toHaveLength(3)
    const handle = screen.getByRole("button", { name: "Reorder Song 3" })
    handle.focus()
    await userEvent.keyboard("{ArrowUp}")
    await waitFor(() => expect(ids()).toEqual([3, 2, 1, 4, 5]))
    expect(calls.find((call) => call.path === "/api/reorder")?.body?.ids).toEqual([3, 1, 5])
    expect(handle).toHaveFocus()
    expect(await screen.findByText("Your track order was saved.")).toBeInTheDocument()
  })

  it("updates optimistically, prevents overlapping edits, and rolls back a failed save", async () => {
    let finish!: (result: { status: number; body: unknown }) => void
    mockFetch({ "POST /api/reorder": () => new Promise((resolve) => { finish = resolve }) })
    setup()
    screen.getByRole("button", { name: "Reorder Song 3" }).focus()
    await userEvent.keyboard("{ArrowUp}")
    await waitFor(() => expect(ids()).toEqual([3, 2, 1, 4, 5]))
    expect(screen.getByRole("button", { name: "Reorder Song 3" })).toBeDisabled()
    await act(async () => { finish({ status: 400, body: { error: "Your requests changed. Try again." } }); await Promise.resolve() })
    await waitFor(() => expect(ids()).toEqual([1, 2, 3, 4, 5]))
    expect(await screen.findAllByText("Your requests changed. Try again.")).not.toHaveLength(0)
  })

  it("does not send an unchanged order at the boundary", async () => {
    const { calls } = mockFetch({})
    setup()
    screen.getByRole("button", { name: "Reorder Song 1" }).focus()
    await userEvent.keyboard("{ArrowUp}")
    expect(calls.filter((call) => call.path === "/api/reorder")).toHaveLength(0)
    expect(ids()).toEqual([1, 2, 3, 4, 5])
  })
})

describe("clearing my tracks", () => {
  it("asks first, then removes all of mine", async () => {
    const cleared = queueBody({ queue: [entry(2, "bob"), entry(4, "bob")] })
    const { calls } = mockFetch({ "POST /api/clear": () => ({ body: cleared }) })
    setup()
    await userEvent.click(screen.getByRole("button", { name: "Clear mine" }))
    const dialog = await screen.findByRole("alertdialog")
    expect(within(dialog).getByText("Clear your 3 tracks?")).toBeInTheDocument()
    await userEvent.click(within(dialog).getByRole("button", { name: "Cancel" }))
    expect(calls.some((c) => c.path === "/api/clear")).toBe(false)

    await userEvent.click(screen.getByRole("button", { name: "Clear mine" }))
    await userEvent.click(await screen.findByRole("button", { name: "Clear 3 tracks" }))
    await waitFor(() => expect(ids()).toEqual([2, 4]))
    expect(calls.filter((c) => c.path === "/api/clear")).toHaveLength(1)
    expect(screen.queryByRole("button", { name: "Clear mine" })).toBeNull()
  })
})

describe("explicit tracks", () => {
  it("marks an explicit request in the queue", () => {
    const client = testClient()
    client.setQueryData(keys.queue, parseQueue(queueBody({ queue: [{ ...entry(1, "me"), track: { ...track(1), explicit: true } }, entry(2, "bob")] })))
    renderWith(<Queue />, { client, identity: person("me", "Me") })
    expect(screen.getAllByRole("img", { name: "Explicit" })).toHaveLength(1)
  })
})

describe("row slots", () => {
  it("grow with the root font, which grows with the screen", () => {
    document.documentElement.style.fontSize = "20px"
    try {
      mockFetch({})
      setup()
      const rows = within(screen.getByRole("list", { name: "Up next" })).getAllByRole("listitem")
      // 3.75rem rows at 20px are 75px, plus the 2px gap.
      expect(rows.map((row) => row.style.getPropertyValue("--y"))).toEqual(["0px", "77px", "154px", "231px", "308px"])
      expect(screen.getByRole("list", { name: "Up next" }).style.height).toBe(`${5 * 77 - 2}px`)
    } finally {
      document.documentElement.style.fontSize = ""
    }
  })
})

describe("requests waiting for an account", () => {
  it("sit in their own group with a way to switch the account on, and keep their place when you reorder", async () => {
    const accounts = [{ source: "tidal", ownerId: "quinn", owner: "Quinn", enabled: false, waiting: 1 }]
    const waiting = { ...entry(9, "me"), track: { ...track(9), service: "tidal" }, waitingFor: "tidal" }
    const body = queueBody({ accounts, queue: [entry(1, "me"), entry(2, "bob"), waiting, entry(3, "me")] })
    const { calls } = mockFetch({
      "POST /api/accounts": () => ({ body }),
      "POST /api/reorder": () => ({ body }),
    })
    const client = testClient()
    client.setQueryData(keys.queue, parseQueue(body))
    function Waiting() {
      const { data } = useQuery<QueueResponse>({ queryKey: keys.queue, queryFn: () => parseQueue(body), enabled: false })
      return <QueuePanel queue={data?.queue ?? []} failed={[]} accounts={data?.accounts} />
    }
    renderWith(<Waiting />, { client, identity: person("me", "Me") })
    expect(ids()).toEqual([1, 2, 3])
    const group = screen.getByRole("region", { name: "Waiting for Tidal" })
    expect(within(group).getByText("Quinn’s account")).toBeInTheDocument()
    expect(within(group).getByText("Song 9")).toBeInTheDocument()
    await userEvent.click(within(group).getByRole("button", { name: "Switch on" }))
    await waitFor(() => expect(calls.find((call) => call.path === "/api/accounts")?.body).toMatchObject({ source: "tidal", enabled: true }))
    screen.getByRole("button", { name: "Reorder Song 3" }).focus()
    await userEvent.keyboard("{ArrowUp}")
    await waitFor(() => expect(calls.find((call) => call.path === "/api/reorder")?.body?.ids).toEqual([3, 1, 9]))
  })
})
