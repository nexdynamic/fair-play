/** One function per backend endpoint. Paths and bodies are the server's existing contracts. */
import { request } from "./client"
import { saveSessionToken } from "./identity"
import { isRecord, parseRecordingCatalogue, parseIdentity, parseSignIn, parsePlayer, parsePlaylist, parseQueue, parseSearch, parseVolume, parseOfficeLike, parseOfficeLikes, parseVotes, parseMyLikes, parseLibrary, parseGenres, parseGenreEdit, parseLibraryImport, parseCollectionId, parseVibes, parseMyStats, parseDiagnostics, parseRecord } from "./parse"
import type { Placement } from "@/lib/settings"
import { parseInstance } from "@/lib/instance"
import type { AccountSettings, PlaybackAction, StatsPeriod, Track, VolumeBody } from "./types"

export type LibraryImportBody = { genres: string[]; mode?: "synced" | "managed" } & (
  | { url: string }
  | { uri: string; service: string; kind: string; title: string; artist: string }
)

function parseSession(value: unknown): string {
  if (!isRecord(value) || typeof value.token !== "string" || !value.token) {
    throw new Error("Fair Play did not return a session.")
  }
  return value.token
}

function parseProfile(value: unknown) {
  const person = parseIdentity(value)
  if (isRecord(value) && typeof value.token === "string" && value.token) saveSessionToken(value.token)
  return person
}

export const api = {
  officeLikes: (signal?: AbortSignal) => request("/api/likes", parseOfficeLikes, { signal }),
  officeLike: (key: string, signal?: AbortSignal) => request("/api/likes?track=" + encodeURIComponent(key), parseOfficeLike, { signal }),
  myLikes: (signal?: AbortSignal) => request("/api/likes/mine", parseMyLikes, { signal }),
  myStats: (period: StatsPeriod, signal?: AbortSignal) => request("/api/me/stats?period=" + period, parseMyStats, { signal }),
  record: (from: string, to: string, signal?: AbortSignal) =>
    request(`/api/record?from=${encodeURIComponent(from)}&to=${encodeURIComponent(to)}`, parseRecord, { signal }),
  downvote: (key: string, down?: boolean) => request("/api/downvotes", value => {
    if (!isRecord(value) || typeof value.down !== "boolean" || typeof value.count !== "number") throw new Error("Invalid downvote")
    return { down: value.down, count: value.count }
  }, { body: { key, down } }),
  setLike: (key: string, liked: boolean) => request("/api/likes", parseOfficeLike, { body: { key, liked } }),
  votes: (signal?: AbortSignal) => request("/api/likes/votes", parseVotes, { signal }),
  library: (signal?: AbortSignal) => request("/api/library?view=catalogue", parseLibrary, { signal }),
  genres: (signal?: AbortSignal) => request("/api/genres", parseGenres, { signal }),
  importToLibrary: (body: LibraryImportBody) => request("/api/library/import", parseLibraryImport, { body, timeout: 90000 }),
  addToLibrary: (track: Track, collection?: string) =>
    request("/api/library/tracks", () => undefined, { body: { track: requestable(track), ...(collection ? { collection } : {}) } }),
  removeFromLibrary: (keys: string | string[], collection?: string) =>
    request("/api/library/tracks/remove", () => undefined, { body: { ...(typeof keys === "string" ? { key: keys } : { keys }), ...(collection ? { collection } : {}) } }),
  restoreToLibrary: (keys: string[]) => request("/api/library/tracks/restore", () => undefined, { body: { keys } }),
  setTrackGenres: (key: string, genres: string[]) => request("/api/library/tracks/genres", parseGenreEdit, { body: { key, genres } }),
  createCollection: (title: string, genres: string[]) => request("/api/library/collections", parseCollectionId, { body: { title, genres } }),
  updateCollection: (id: string, changes: { title?: string; genres?: string[] }) =>
    request("/api/library/collections/update", parseCollectionId, { body: { id, ...changes } }),
  removeCollection: (id: string) => request("/api/library/collections/remove", () => undefined, { body: { id } }),
  detachCollection: (id: string) => request("/api/library/collections/detach", parseCollectionId, { body: { id } }),
  syncCollection: (id: string) => request("/api/library/collections/sync", parseCollectionId, { body: { id }, timeout: 90000 }),
  instance: (signal?: AbortSignal) => request("/api/instance", parseInstance, { signal }),
  diagnostics: (signal?: AbortSignal) => request("/api/diagnostics", parseDiagnostics, { signal }),
  recordings: (signal?: AbortSignal) => request("/api/catalogue", parseRecordingCatalogue, { signal, timeout: 30000 }),
  player: (signal?: AbortSignal) => request("/api/player", parsePlayer, { timeout: 12000, signal }),
  queue: (signal?: AbortSignal) => request("/api/queue", parseQueue, { signal }),
  setAccount: (source: string, enabled: boolean) =>
    request("/api/accounts", parseQueue, { body: { source, enabled } }),
  accountSettings: (source: string, settings: AccountSettings) =>
    request("/api/accounts/settings", parseQueue, { body: { source, ...settings } }),
  claimAccount: (source: string, claim: boolean) =>
    request("/api/accounts/owner", parseQueue, { body: { source, claim } }),
  search: (term: string, signal?: AbortSignal, source = "all") =>
    request("/api/search?" + new URLSearchParams({ q: term, ...(source === "all" ? {} : { source }) }).toString(), parseSearch, { timeout: 45000, signal }),
  browse: (uri: string, signal?: AbortSignal) =>
    request("/api/browse?uri=" + encodeURIComponent(uri), parseSearch, { timeout: 45000, signal }),
  join: (name: string) => request("/api/join", parseProfile, { body: { name } }),
  me: (signal?: AbortSignal) => request("/api/me", parseProfile, { body: {}, signal }),
  signIn: () => request("/api/sign-in", parseSignIn, { body: {} }),
  exchangeGoogleCode: (code: string, codeVerifier: string, redirectURL: string, invitation = "") =>
    request("/api/collections/people/auth-with-oauth2", parseSession, {
      body: { provider: "google", code, codeVerifier, redirectURL, ...(invitation ? { createData: { invitation } } : {}) }, timeout: 35000,
    }),
  signOut: () => request("/api/sign-out", () => undefined, { body: {} }),
  /** /api/requests with the stored fields only; `art`, `position` etc. are dropped. */
  addTracks: (tracks: Track[], confirmLongRecordings = false, placement: Placement = "end") =>
    request("/api/requests", parseQueue, { body: { tracks: tracks.map(requestable), confirmLongRecordings, placement } }),
  remove: (id: number) => request("/api/remove", parseQueue, { body: { id } }),
  /** Removes all of your waiting and failed requests. */
  clearMine: () => request("/api/clear", parseQueue, { body: {} }),
  reorder: (ids: number[]) => request("/api/reorder", parseQueue, { body: { ids } }),
  retry: (id: number) => request("/api/retry", parseQueue, { body: { id } }),
  playback: (action: PlaybackAction) => request("/api/playback", parseQueue, { body: { action } }),
  vibes: (signal?: AbortSignal) => request("/api/vibes", parseVibes, { signal }),
  /** Choose the vibe that fills the gaps between requests; null clears it. */
  setVibe: (vibe: string | null) => request("/api/vibe", parseQueue, { body: { vibe } }),
  volume: (body: VolumeBody) => request("/api/volume", parseVolume, { body }),
  resolvePlaylist: (url: string) => request("/api/playlists/resolve", parsePlaylist, { body: { url }, timeout: 90000 }),
}

export function requestable(track: Track): Record<string, unknown> {
  const { uri, service, title, artist, album, duration, albumart, genres, explicit } = track
  return { uri, service, title, artist, album, duration, ...(albumart ? { albumart } : {}), ...(genres?.length ? { genres } : {}), ...(explicit ? { explicit } : {}) }
}
