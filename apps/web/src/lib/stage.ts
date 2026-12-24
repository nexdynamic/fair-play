/**
 * What the stage says, as a pure function of server state (legacy renderNow
 * and updateMessage). Kept apart from the components so every state can be
 * tested: loading, offline, Volumio down, idle, playing, paused, external.
 */
import type { ApiError } from "@/lib/api/client"
import type { CurrentRequest, Identity, PlaybackState, PlayerState, QueueEntry } from "@/lib/api/types"
import { sourceName } from "./format"

export type StageKind = "loading" | "offline" | "idle" | "external" | "play" | "pause" | "stop"

export interface StageModel {
  kind: StageKind
  /** Live line above the title; empty when the title already says it. */
  state: string
  title: string
  artist: string
  album: string
  service: string
  /** Volumio's address for the track, naming the service's own id. */
  uri: string
  source: string
  requester: string | null
  /** The source marks this track explicit. */
  explicit: boolean
  /** The vibe that chose this track, when nobody requested it. */
  vibe: string | null
  /** Artwork to show: Volumio's, or the request's own while Volumio has none. */
  art: string | null
  /** Who is in control, or what the jukebox is waiting for. Problems are notices (lib/notice.ts). */
  message: string
  documentTitle: string
}

export interface StageInput {
  playerDisconnected?: boolean
  player: PlayerState | null
  playerError: ApiError | null
  serverDown: boolean
  playback: PlaybackState
  queueLength: number
  /** There are music accounts, and every one of them is off. */
  accountsOff?: boolean
  /** Vibes are offered here. */
  vibes?: boolean
  identity: Identity | null
}

export function previewTrack(stage: StageModel, entry: QueueEntry | CurrentRequest, identity: Identity | null): StageModel {
  const track = entry.track
  const vibe = "vibe" in entry ? entry.vibe ?? null : null
  return {
    ...stage,
    state: "",
    title: track.title,
    artist: track.artist,
    album: track.album === track.title ? "" : track.album,
    service: track.service,
    uri: track.uri,
    source: sourceName(track.service),
    explicit: track.explicit === true,
    vibe,
    requester: vibe ? null : entry.person === identity?.id ? "You" : entry.name || null,
    art: track.art || null,
    documentTitle: track.title + (track.artist ? " by " + track.artist : ""),
  }
}

export const isExternal = (player: PlayerState): boolean => player.volatile || player.service.endsWith("connect")

/** The request Volumio is actually playing, if it is ours. */
export function currentRequest(playback: PlaybackState, player: PlayerState | null): CurrentRequest | null {
  const current = playback.current
  if (!current?.observed || !player) return null
  const sameUri = Boolean(current.track.uri && player.uri && current.track.uri === player.uri)
  const sameTitle = current.track.title.toLowerCase() === player.title.toLowerCase()
  return sameUri || sameTitle ? current : null
}

export function describeStage({ player, playerError, playerDisconnected, serverDown, playback, queueLength, accountsOff, vibes, identity }: StageInput): StageModel {
  let kind: StageKind
  let state = ""
  let title: string
  let artist = ""
  let album = ""
  let source = ""
  let art: string | null = null
  let requester: string | null = null
  let explicit = false
  let vibe: string | null = null
  const credit = (entry: CurrentRequest) => {
    if (entry.vibe) vibe = entry.vibe
    else requester = entry.person === identity?.id ? "You" : entry.name
  }

  if (!player) {
    kind = "offline"
    if (serverDown) {
      title = "Fair Play is unreachable"
      artist = "Check your connection. This page reconnects by itself, and nothing you added is lost."
    } else if (!playerDisconnected && playerError && !playerError.isVolumio) {
      title = "Couldn’t read the player"
      artist = playerError.message
    } else if (playerDisconnected || playerError) {
      title = "Volumio isn’t answering"
      artist = "Fair Play is fine and your requests are saved. They play once Volumio is back."
    } else {
      kind = "loading"
      state = "Loading"
      title = "Tuning in"
    }
  } else if (playback.enabled && (playback.mode === "starting" || ((playback.mode === "playing" || playback.mode === "autoplay") && player.status === "stop")) && !isExternal(player)) {
    const pending = playback.current?.observed === false ? playback.current : null
    kind = "loading"
    state = "Loading"
    title = pending?.track.title || (playback.mode === "autoplay" ? "Finding the next radio track" : "Starting the next request")
    artist = pending?.track.artist || ""
    album = pending?.track.album || ""
    source = pending ? sourceName(pending.track.service) : ""
    art = pending?.track.art || (playback.mode === "autoplay" ? player.albumart : null)
    if (pending) credit(pending)
    explicit = pending?.track.explicit === true
  } else {
    const external = isExternal(player)
    // On, stopped and with nothing chosen: whatever played last is over.
    const empty = playback.enabled && playback.mode === "waiting" && !playback.current && player.status === "stop" && !external
    const idle = !player.title || empty
    const request = currentRequest(playback, player)
    source = idle ? "" : sourceName(player.service)
    title = empty ? "Nothing to play" : player.title || "Nothing on the speakers"
    artist = idle
      ? empty && accountsOff && !queueLength ? "Every music account is off."
        : queueLength
        ? `${queueLength} ${queueLength === 1 ? "request is" : "requests are"} waiting.`
        : empty && vibes ? "Add a track or pick a vibe." : "Add a track and it plays next."
      : player.artist
    album = idle || player.album === title ? "" : player.album
    art = empty ? null : player.albumart || request?.track.art || null
    if (request) credit(request)
    explicit = request?.track.explicit === true
    if (external) {
      kind = "external"
      state = "Playing on another device"
    } else if (idle) {
      kind = "idle"
      state = playback.mode === "starting" ? "Starting the next request" : ""
    } else {
      kind = player.status ?? "stop"
      state = player.status === "play" ? playback.mode === "autoplay" ? playback.radioLabel || "Radio" : "Playing" : player.status === "pause" ? "Paused" : "Stopped"
    }
  }

  // The jukebox's own line, or who is really in control.
  const external = player !== null && isExternal(player)
  let message = playback.error ? "" : playback.message
  if (!playback.enabled && /^Start/.test(message)) message = "" // the button already says it
  if (external && !playback.enabled) message = "Fair Play isn’t controlling this track. Starting replaces it with the queue."
  else if (!player) message = ""

  // Loading already has a fixed overline. A second transient message shifts controls.
  if (kind === "loading") message = ""

  return {
    kind, state, title, artist, album, service: kind === "loading" && playback.current ? playback.current.track.service : player?.service ?? "",
    uri: kind === "loading" && playback.current ? playback.current.track.uri : player?.uri ?? "", source, requester, explicit, vibe, art,
    message,
    documentTitle: player?.title && kind !== "idle" ? `${player.title}${player.artist ? " by " + player.artist : ""}` : "",
  }
}
