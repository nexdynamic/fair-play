import { fireEvent, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { parsePlayback, parsePlayer } from "@/lib/api/parse"
import { describeStage } from "@/lib/stage"
import { renderWith } from "@/test/render"
import { ArtworkMenu } from "./ArtworkMenu"
import { NowPlaying } from "./NowPlaying"

const stageFor = (player: Record<string, unknown> | null) => describeStage({
  player: player ? parsePlayer(player) : null, playerError: null, serverDown: false,
  playback: parsePlayback(null), queueLength: 0, identity: null,
})

const writeText = vi.fn<(text: string) => Promise<void>>()

beforeEach(() => {
  writeText.mockReset().mockResolvedValue(undefined)
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } })
  Object.defineProperty(window, "isSecureContext", { configurable: true, value: true })
})
afterEach(() => vi.restoreAllMocks())

describe("copying now-playing text", () => {
  it.each([
    ["title", "Night Ferry (feat. Someone) [Extended]", "Title copied"],
    ["artist", "The Halyards", "Artist copied"],
    ["album", "Blue Hour Crossings", "Album copied"],
  ])("copies the %s and confirms with a toast", async (_label, text, message) => {
    renderWith(<NowPlaying stage={stageFor({ status: "play", title: "Night Ferry (feat. Someone) [Extended]", artist: "The Halyards", album: "Blue Hour Crossings", service: "tidal", duration: 200 })} />)
    await userEvent.click(screen.getByRole("button", { name: text }))
    expect(writeText).toHaveBeenCalledWith(text)
    expect(await screen.findByText(message)).toBeInTheDocument()
  })

  it("falls back to the copy command when clipboard permission is denied", async () => {
    writeText.mockRejectedValue(new Error("denied"))
    const execCommand = vi.fn(() => true)
    Object.defineProperty(document, "execCommand", { configurable: true, value: execCommand })
    renderWith(<NowPlaying stage={stageFor({ status: "play", title: "Night Ferry", artist: "A", album: "B", service: "tidal" })} />)
    await userEvent.click(screen.getByRole("button", { name: "Night Ferry" }))
    expect(execCommand).toHaveBeenCalledWith("copy")
    expect((await screen.findAllByText("Title copied")).length).toBeGreaterThan(0)
  })

  it("says so when copying fails", async () => {
    writeText.mockRejectedValue(new Error("denied"))
    Object.defineProperty(document, "execCommand", { configurable: true, value: vi.fn(() => false) })
    renderWith(<NowPlaying stage={stageFor({ status: "play", title: "Night Ferry", artist: "A", album: "B", service: "tidal" })} />)
    await userEvent.click(screen.getByRole("button", { name: "Night Ferry" }))
    await waitFor(() => expect(screen.getByText("Couldn’t copy the title")).toBeInTheDocument())
  })

  it("offers no copy buttons when nothing is playing", () => {
    renderWith(<NowPlaying stage={stageFor({ status: "stop", title: "" })} />)
    expect(screen.getByRole("heading", { name: "Nothing on the speakers" })).toBeInTheDocument()
    expect(screen.queryByRole("button")).toBeNull()
  })

  it("keeps the heading named by the title, and copies from the keyboard", async () => {
    renderWith(<NowPlaying stage={stageFor({ status: "play", title: "Night Ferry", artist: "The Halyards", album: "Blue Hour", service: "tidal" })} />)
    expect(screen.getByRole("heading", { name: "Night Ferry" })).toBeInTheDocument()
    const title = screen.getByRole("button", { name: "Night Ferry" })
    expect(title).toHaveAccessibleDescription("Copy title")
    title.focus()
    await userEvent.keyboard("{Enter}")
    expect(writeText).toHaveBeenCalledWith("Night Ferry")
    // Sonner keeps one toast store for the whole run, so earlier tests' toasts may still be listed.
    expect((await screen.findAllByText("Title copied")).length).toBeGreaterThan(0)
  })
})

describe("opening now-playing text in your music app", () => {
  it("links the title to the track on your service, and searches for the rest", () => {
    renderWith(<NowPlaying stage={stageFor({ status: "play", title: "Night Ferry", artist: "The Halyards", album: "Blue Hour", service: "tidal", uri: "tidal://song/77246844" })} />, { settings: { musicApp: "tidal" } })
    const title = screen.getByRole("link", { name: "Night Ferry" })
    expect(title).toHaveAttribute("href", "https://tidal.com/browse/track/77246844")
    expect(title).toHaveAttribute("target", "_blank")
    expect(title).toHaveAccessibleDescription("Open title in Tidal")
    expect(screen.getByRole("link", { name: "The Halyards" })).toHaveAttribute("href", "https://tidal.com/search?q=The%20Halyards")
    expect(screen.queryByRole("button", { name: "Night Ferry" })).toBeNull()
  })
})

describe("cover context menu", () => {
  it.each([
    ["title and artist", "Night Ferry — The Halyards"],
    ["song title", "Night Ferry"],
    ["artist name", "The Halyards"],
    ["album name", "Blue Hour"],
  ])("copies the %s on right click", async (label, value) => {
    renderWith(<ArtworkMenu track={{ title: "Night Ferry", artist: "The Halyards", album: "Blue Hour" }}>Cover</ArtworkMenu>)
    fireEvent.contextMenu(screen.getByText("Cover"), { clientX: 100, clientY: 80 })
    await userEvent.click(await screen.findByRole("menuitem", { name: `Copy ${label}` }))
    expect(writeText).toHaveBeenCalledWith(value)
  })

  it("opens from the keyboard and skips missing fields", async () => {
    renderWith(<ArtworkMenu track={{ title: "Night Ferry", artist: "", album: "" }}>Cover</ArtworkMenu>)
    screen.getByText("Cover").focus()
    await userEvent.keyboard("{Shift>}{F10}{/Shift}")
    expect(await screen.findAllByRole("menuitem")).toHaveLength(1)
    await userEvent.keyboard("{Escape}")
    await waitFor(() => expect(screen.queryByRole("menu")).toBeNull())
  })
})
