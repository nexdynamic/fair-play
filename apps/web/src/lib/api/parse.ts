/**
 * Runtime validation for Fair Play server responses.
 * these parsers turn `unknown` JSON into the typed shapes, tolerating missing
 * optional fields (as the legacy page did) but rejecting a response whose
 * structure is wrong, so a bad payload surfaces as an error instead of a crash.
 */
import type {
  CurrentRequest, ErrorBody, FailedRequest, Folder, FolderKind, Identity, MusicAccount, PartialReason, Person, PlaybackMode, PlaybackState,
  RecordingCatalogue, Recording, Vibe, MyStats, StatsItem, RecordDeck, RecordPeriods, OfficeLike, Genre, Library, LibraryCollection, LibraryCollectionKind, LibraryImport, LibraryTrack, CollectionMode, PlayerState, PlaylistPreview, PlaylistTrack, QueueEntry, QueueResponse, SearchResults, Track, VolumeResponse,
} from "./types"

export class ResponseShapeError extends Error {
  constructor(what: string) {
    super(`Fair Play sent an unexpected ${what}.`)
    this.name = "ResponseShapeError"
  }
}

export const isRecord = (value: unknown): value is Record<string, unknown> =>
  typeof value === "object" && value !== null && !Array.isArray(value)

const str = (value: unknown, fallback = ""): string => (typeof value === "string" ? value : fallback)
const num = (value: unknown, fallback = 0): number => (typeof value === "number" && Number.isFinite(value) ? value : fallback)
const bool = (value: unknown): boolean => value === true
const list = (value: unknown): unknown[] => (Array.isArray(value) ? value : [])

function record(value: unknown, what: string): Record<string, unknown> {
  if (!isRecord(value)) throw new ResponseShapeError(what)
  return value
}

export function parseTrack(value: unknown): Track | null {
  if (!isRecord(value) || typeof value.uri !== "string" || typeof value.title !== "string") return null
  const track: Track = {
    uri: value.uri,
    service: str(value.service),
    source: str(value.source),
    title: value.title,
    artist: str(value.artist),
    album: str(value.album),
    duration: Math.max(0, num(value.duration)),
    art: str(value.art),
  }
  if (typeof value.albumart === "string") track.albumart = value.albumart
  if (typeof value.kind === "string") track.kind = value.kind
  if (Array.isArray(value.genres)) track.genres = value.genres.filter((tag): tag is string => typeof tag === "string")
  if (value.explicit === true) track.explicit = true
  if (value.library === true) track.library = true
  if (value.unavailable === true) track.unavailable = true
  return track
}

const FOLDER_KINDS: readonly FolderKind[] = ["Album", "Playlist", "Artist", "Collection"]
const isFolderKind = (value: unknown): value is FolderKind => FOLDER_KINDS.some((kind) => kind === value)

export function parseFolder(value: unknown): Folder | null {
  const track = parseTrack(value)
  if (!track || !isRecord(value)) return null
  return {
    uri: track.uri, service: track.service, source: track.source, title: track.title, artist: track.artist,
    album: track.album, art: track.art, kind: isFolderKind(value.kind) ? value.kind : "Collection",
  }
}

const compact = <T,>(items: (T | null)[]): T[] => items.filter((item): item is T => item !== null)

export function parseSearch(value: unknown): SearchResults {
  const data = record(value, "search result")
  return { tracks: compact(list(data.tracks).map(parseTrack)), folders: compact(list(data.folders).map(parseFolder)) }
}

function parseEntry(value: unknown): QueueEntry | null {
  if (!isRecord(value) || typeof value.id !== "number") return null
  const track = parseTrack(value.track)
  if (!track) return null
  const entry: QueueEntry = { id: value.id, person: str(value.person), name: str(value.name), track }
  if (str(value.waitingFor)) entry.waitingFor = str(value.waitingFor)
  return entry
}

function parseFailed(value: unknown): FailedRequest | null {
  const entry = parseEntry(value)
  return entry && isRecord(value) ? { ...entry, error: str(value.error) } : null
}

const MODES: readonly PlaybackMode[] = ["off", "starting", "playing", "paused", "waiting", "autoplay"]
const isMode = (value: unknown): value is PlaybackMode => MODES.some((mode) => mode === value)

function parseCurrent(value: unknown): CurrentRequest | null {
  const entry = parseEntry(value)
  if (!entry || !isRecord(value)) return null
  return { ...entry, observed: bool(value.observed),
    ...(typeof value.waitingFor === "string" && value.waitingFor ? { waitingFor: value.waitingFor } : {}),
    ...(typeof value.vibe === "string" && value.vibe ? { vibe: value.vibe } : {}) }
}

export function parseVibes(value: unknown): Vibe[] {
  const data = record(value, "vibes")
  return list(data.vibes).filter(isRecord).map((vibe) => ({
    name: str(vibe.name),
    ...(vibe.mix === true ? { mix: true } : {}),
    count: Math.max(0, num(vibe.count)),
    examples: list(vibe.examples).filter(isRecord).map((track) => ({ title: str(track.title), artist: str(track.artist) })),
  })).filter((vibe) => vibe.name)
}

export function parsePlayback(value: unknown): PlaybackState {
  const data = isRecord(value) ? value : {}
  const issue = isRecord(data.providerIssue) ? data.providerIssue : null
  return {
    ...(typeof data.radioLabel === "string" ? { radioLabel: data.radioLabel } : {}),
    enabled: bool(data.enabled),
    mode: isMode(data.mode) ? data.mode : "off",
    current: parseCurrent(data.current),
    vibe: isRecord(data.vibe) && typeof data.vibe.name === "string" && data.vibe.name ? data.vibe.name : null,
    message: str(data.message),
    error: str(data.error),
    ...(issue && typeof issue.service === "string" && typeof issue.message === "string" && issue.message
      ? { providerIssue: { service: issue.service, message: issue.message } } : {}),
  }
}

export function parseQueue(value: unknown): QueueResponse {
  const data = record(value, "queue")
  if (!Array.isArray(data.queue)) throw new ResponseShapeError("queue")
  return {
    autoplay: isRecord(data.autoplay) ? {
      kind: str(data.autoplay.kind), label: str(data.autoplay.label),
      status: str(data.autoplay.status), service: str(data.autoplay.service), message: str(data.autoplay.message),
      current: parseTrack(data.autoplay.current), tracks: compact(list(data.autoplay.tracks).map(parseTrack)),
    } : null,
    longRecordingSeconds: num(data.longRecordingSeconds, 900),
    session: str(data.session),
    playbackEnabled: bool(data.playbackEnabled),
    accounts: list(data.accounts).filter(isRecord).map((account) => ({
      source: str(account.source),
      ownerId: str(account.ownerId),
      owner: str(account.owner),
      enabled: bool(account.enabled),
      waiting: Math.max(0, num(account.waiting)),
      changedBy: str(account.changedBy),
      schedule: str(account.schedule) === "weekdays" ? "weekdays" : "",
      offAt: /^\d\d:\d\d$/.test(str(account.offAt)) ? str(account.offAt) : "",
      whileOff: account.whileOff === "hold" || account.whileOff === "skip" ? account.whileOff : "fallback",
      ownerOnly: bool(account.ownerOnly),
    } satisfies MusicAccount)).filter((account) => account.source),
    people: parsePeople(data.people),
    googleSignIn: bool(data.googleSignIn),
    missingSources: list(data.missingSources).filter((s): s is string => typeof s === "string"),
    sources: list(data.sources).filter((s): s is string => typeof s === "string"),
    catalogue: list(data.catalogue ?? data.sources).filter((s): s is string => typeof s === "string"),
    playback: parsePlayback(data.playback),
    failed: compact(list(data.failed).map(parseFailed)),
    queue: compact(data.queue.map(parseEntry)),
  }
}

export function parsePlayer(value: unknown): PlayerState {
  const data = record(value, "player state")
  const status = data.status === "play" || data.status === "pause" || data.status === "stop" ? data.status : null
  const volume = typeof data.volume === "number" && Number.isFinite(data.volume) ? Math.max(0, Math.min(100, Math.round(data.volume))) : null
  return {
    status,
    sequence: typeof data.sequence === "number" ? data.sequence : undefined,
    streamId: typeof data.streamId === "string" ? data.streamId : undefined,
    sampleAgeMs: Math.max(0, num(data.sampleAgeMs)),
    receivedAt: performance.now(),
    title: str(data.title),
    artist: str(data.artist),
    album: str(data.album),
    service: str(data.service),
    duration: Math.max(0, num(Number(data.duration))),
    seek: Math.max(0, num(Number(data.seek))),
    volatile: bool(data.volatile),
    trackType: str(data.trackType),
    uri: str(data.uri),
    ...(typeof data.likeKey === "string" ? { likeKey: data.likeKey } : {}),
    albumart: typeof data.albumart === "string" && data.albumart ? data.albumart : null,
    volume,
    mute: bool(data.mute),
    disableVolumeControl: bool(data.disableVolumeControl),
  }
}

export function parseVolume(value: unknown): VolumeResponse {
  const player = parsePlayer(value)
  const requested = isRecord(value) && isRecord(value.requested) ? value.requested : {}
  const action = requested.action === "mute" || requested.action === "unmute" ? requested.action : "set"
  return { ...player, requested: { action, volume: typeof requested.volume === "number" ? requested.volume : null } }
}

function parsePerson(data: Record<string, unknown>): Person {
  // A server from before sign-in sends only a name: everyone is then a guest.
  return { name: str(data.name), guest: data.guest !== false, fullName: str(data.fullName), avatar: str(data.avatar) }
}

export function parsePeople(value: unknown): Record<string, Person> {
  const people: Record<string, Person> = {}
  if (!isRecord(value)) return people
  for (const [id, person] of Object.entries(value)) {
    if (isRecord(person) && typeof person.name === "string") people[id] = parsePerson(person)
  }
  return people
}

export function parseIdentity(value: unknown): Identity {
  const data = record(value, "identity")
  if (typeof data.id !== "string" || typeof data.name !== "string") throw new ResponseShapeError("identity")
  const identity: Identity = { ...parsePerson(data), id: data.id, email: str(data.email) }
  if (data.role === "admin" || data.role === "member" || data.role === "guest") identity.role = data.role
  if (Array.isArray(data.permissions)) identity.permissions = data.permissions.filter((p): p is string => typeof p === "string")
  return identity
}

export type SignIn = { url: string; state?: undefined } | { url: string; state: string; codeVerifier: string; redirectURL: string }

export function parseSignIn(value: unknown): SignIn {
  const data = record(value, "sign-in")
  if (typeof data.url !== "string" || !/^https?:\/\//.test(data.url)) throw new ResponseShapeError("sign-in")
  if (typeof data.state === "string" && typeof data.codeVerifier === "string" && typeof data.redirectURL === "string") {
    return { url: data.url, state: data.state, codeVerifier: data.codeVerifier, redirectURL: data.redirectURL }
  }
  return { url: data.url }
}

const REASONS: readonly PartialReason[] = ["limit", "loop", "page_failed", "missing"]
const isReason = (value: unknown): value is PartialReason => REASONS.some((reason) => reason === value)

function parsePlaylistTrack(value: unknown): PlaylistTrack | null {
  if (!isRecord(value) || typeof value.position !== "number") return null
  if (value.available === true) {
    const track = parseTrack(value)
    return track ? { ...track, position: value.position, available: true } : null
  }
  return { position: value.position, available: false, title: str(value.title), reason: str(value.reason) }
}

export function parsePlaylist(value: unknown): PlaylistPreview {
  const data = record(value, "playlist preview")
  const tracks = compact(list(data.tracks).map(parsePlaylistTrack))
  const kind = data.kind === "mix" || data.kind === "album" || data.kind === "track" ? data.kind : "playlist"
  const providerName = str(data.providerName)
  return {
    provider: str(data.provider),
    providerName,
    kind,
    label: str(data.label) || (kind === "mix" ? `${providerName} Mix` : `${providerName} playlist`),
    service: str(data.service),
    id: str(data.id),
    uri: str(data.uri),
    title: str(data.title),
    art: str(data.art),
    tracks,
    loaded: num(data.loaded, tracks.length),
    available: num(data.available, tracks.filter((t) => t.available).length),
    importable: num(data.importable, tracks.filter((t) => t.available).length),
    total: typeof data.total === "number" ? data.total : null,
    pages: num(data.pages, 1),
    complete: bool(data.complete),
    partialReason: isReason(data.partialReason) ? data.partialReason : null,
  }
}

export function parseErrorBody(value: unknown): ErrorBody | null {
  if (!isRecord(value)) return null
  // Fair Play answers {error, code}; PocketBase's own routes {message, code?}.
  const error = typeof value.error === "string" ? value.error : typeof value.message === "string" ? value.message : null
  if (error === null) return null
  return typeof value.code === "string" ? { error, code: value.code } : { error }
}


export function parseRecordingCatalogue(value: unknown): RecordingCatalogue {
  const data = record(value, "catalogue")
  if (!Array.isArray(data.recordings)) throw new ResponseShapeError("catalogue")
  const recordings: Recording[] = data.recordings.map((raw: unknown) => {
    const item = record(raw, "recording")
    const track = parseTrack(item)
    if (!track || typeof item.id !== "string" || !/^[a-z0-9]{15}$/.test(item.id)
      || typeof item.kind !== "string" || typeof item.recordedAt !== "string"
      || typeof item.available !== "boolean") throw new ResponseShapeError("recording")
    return { ...track, id: item.id, recordingId: item.id, kind: item.kind, recordedAt: item.recordedAt,
      note: str(item.note), tags: list(item.tags).filter((t): t is string => typeof t === "string"),
      format: str(item.format), available: item.available, reason: str(item.reason) }
  })
  return { recordings, stale: bool(data.stale), issue: str(data.issue), rejected: num(data.rejected), longRecordingSeconds: num(data.longRecordingSeconds, 900) }
}

export function parseOfficeLike(value: unknown): OfficeLike {
  const data = record(value, "liked track")
  const track = parseTrack(data.track)
  if (!track || typeof data.key !== "string") throw new ResponseShapeError("liked track")
  return {
    key: data.key, track, count: Math.max(0, num(data.count)), recent: num(data.recent),
    genres: list(data.genres).filter((tag): tag is string => typeof tag === "string"),
    available: bool(data.available),
  }
}

export function parseOfficeLikes(value: unknown): OfficeLike[] {
  const data = record(value, "Office Likes library")
  if (!Array.isArray(data.tracks)) throw new ResponseShapeError("Office Likes library")
  return data.tracks.map(parseOfficeLike)
}

export function parseMyLikes(value: unknown): string[] {
  const data = record(value, "personal likes")
  if (!Array.isArray(data.keys)) throw new ResponseShapeError("personal likes")
  return data.keys.filter((key): key is string => typeof key === "string")
}

const strings = (value: unknown): string[] => list(value).filter((item): item is string => typeof item === "string")

export function parseLibraryTrack(value: unknown): LibraryTrack {
  const data = record(value, "library track")
  const track = parseTrack(data.track)
  if (!track || typeof data.key !== "string") throw new ResponseShapeError("library track")
  const source = str(data.discogsUrl)
  const discogsUrl = /^https:\/\/www\.discogs\.com\/(release|master)\/[1-9][0-9]*$/.test(source) ? source : ""
  return {
    key: data.key, track, discogsUrl, genres: strings(data.genres), enrichment: str(data.enrichment), pinned: bool(data.pinned),
    addedBy: str(data.addedBy), addedAt: num(data.addedAt), count: Math.max(0, num(data.count)),
    likedBy: strings(data.likedBy), recent: num(data.recent), available: bool(data.available), versions: strings(data.versions), collections: strings(data.collections),
  }
}

const KINDS: readonly LibraryCollectionKind[] = ["playlist", "album", "ep", "single"]
const COLLECTION_MODES: readonly CollectionMode[] = ["synced", "managed", "release"]

export function parseLibraryCollection(value: unknown): LibraryCollection {
  const data = record(value, "library collection")
  if (typeof data.id !== "string" || typeof data.title !== "string") throw new ResponseShapeError("library collection")
  return {
    id: data.id, title: data.title,
    kind: KINDS.find((kind) => kind === data.kind) ?? "playlist",
    mode: COLLECTION_MODES.find((mode) => mode === data.mode) ?? "managed",
    subtitle: str(data.subtitle), link: str(data.link), service: str(data.service), art: str(data.art),
    genres: strings(data.genres), tracks: strings(data.tracks), createdBy: str(data.createdBy),
    createdAt: num(data.createdAt), syncedAt: num(data.syncedAt), syncError: str(data.syncError),
  }
}

export function parseLibrary(value: unknown): Library {
  const data = record(value, "office library")
  if (!Array.isArray(data.tracks) || !Array.isArray(data.collections)) throw new ResponseShapeError("office library")
  return { tracks: data.tracks.map(parseLibraryTrack), collections: data.collections.map(parseLibraryCollection), people: parsePeople(data.people) }
}

export function parseVotes(value: unknown) {
  const data = record(value, "office votes")
  const votes = record(data.votes, "office vote totals")
  return {
    votes: Object.fromEntries(Object.entries(votes).map(([key, raw]) => {
      const item = record(raw, "track votes")
      return [key, { people: strings(item.people), recent: num(item.recent) }]
    })),
    people: parsePeople(data.people),
  }
}

export function parseGenres(value: unknown): Genre[] {
  const data = record(value, "genre list")
  if (!Array.isArray(data.genres)) throw new ResponseShapeError("genre list")
  return compact(data.genres.map((raw: unknown) => isRecord(raw) && typeof raw.name === "string"
    ? { name: raw.name, parent: str(raw.parent), custom: bool(raw.custom), uses: num(raw.uses) } : null))
}

export function parseGenreEdit(value: unknown): { key: string; genres: string[] } {
  const data = record(value, "genres")
  if (typeof data.key !== "string") throw new ResponseShapeError("genres")
  return { key: data.key, genres: strings(data.genres) }
}

export function parseLibraryImport(value: unknown): LibraryImport {
  const data = record(value, "import")
  if (typeof data.collection === "string") return { collection: data.collection, existing: bool(data.existing) }
  if (Array.isArray(data.tracks)) return { tracks: strings(data.tracks) }
  throw new ResponseShapeError("import")
}

export function parseCollectionId(value: unknown): string {
  const data = record(value, "collection")
  if (typeof data.collection !== "string") throw new ResponseShapeError("collection")
  return data.collection
}

const statsItems = (value: unknown): StatsItem[] =>
  list(value).filter(isRecord).map((item) => ({
    name: str(item.name), plays: num(item.plays),
    ...(typeof item.artist === "string" ? { artist: item.artist } : {}),
    ...(typeof item.art === "string" && item.art ? { art: item.art } : {}),
  })).filter((item) => item.name)

const counts = (value: unknown, length: number): number[] => Array.from({ length }, (_, i) => Math.max(0, num(list(value)[i])))

export function parseMyStats(value: unknown): MyStats {
  const data = record(value, "stats")
  const first = isRecord(data.first) ? data.first : null
  return {
    period: data.period === "all" ? "all" : "month",
    requests: num(data.requests), heard: num(data.heard), finished: num(data.finished), skipped: num(data.skipped),
    failed: num(data.failed), share: Math.min(1, Math.max(0, num(data.share))), artists: num(data.artists), tracks: num(data.tracks),
    topArtists: statsItems(data.topArtists), topTracks: statsItems(data.topTracks), topGenres: statsItems(data.topGenres),
    hours: counts(data.hours, 24), weekdays: counts(data.weekdays, 7),
    days: list(data.days).filter(isRecord).map((day) => ({ day: str(day.day), plays: num(day.plays) })),
    activeDays: num(data.activeDays), streak: num(data.streak),
    first: first ? { title: str(first.title), artist: str(first.artist), art: str(first.art), at: num(first.at) } : null,
    skipsMade: num(data.skipsMade), vibesStarted: num(data.vibesStarted), vibeHeard: num(data.vibeHeard),
    volumeChanges: num(data.volumeChanges), likesGiven: num(data.likesGiven), added: num(data.added),
  }
}

function parseTaggingStep(value: unknown) {
  if (!isRecord(value)) return null
  return {
    title: str(value.title), artist: str(value.artist), album: str(value.album),
    stage: str(value.stage), provider: str(value.provider), request: str(value.request),
    message: str(value.message), status: num(value.status), updatedAt: num(value.updatedAt),
    waitUntil: num(value.waitUntil), batch: num(value.batch),
  }
}

function parseBrainzCounts(value: unknown) {
  const data = isRecord(value) ? value : {}
  return {
    batches: num(data.batches), size: num(data.size), matched: num(data.matched), reused: num(data.reused), searched: num(data.searched),
    rejected: num(data.rejected), unmatched: num(data.unmatched), tagged: num(data.tagged),
    recording: num(data.recording), releaseGroup: num(data.releaseGroup), artist: num(data.artist),
  }
}

function parseListenBrainz(value: unknown) {
  if (!isRecord(value)) return null
  const quota = isRecord(value.quota) ? value.quota : null
  const batch = isRecord(value.batch) ? value.batch : null
  return {
    stage: str(value.stage), request: str(value.request), status: num(value.status), waitUntil: num(value.waitUntil),
    quota: quota ? { limit: num(quota.limit), remaining: num(quota.remaining), resetAt: num(quota.resetAt) } : null,
    batch: batch ? {
      ...parseBrainzCounts(batch), startedAt: num(batch.startedAt), finishedAt: num(batch.finishedAt),
      rejections: list(batch.rejections).filter(isRecord).map((row) => ({ title: str(row.title), artist: str(row.artist), found: str(row.found) })),
    } : null,
    totals: parseBrainzCounts(value.totals),
    error: str(value.error), errorAt: num(value.errorAt),
  }
}

export function parseDiagnostics(value: unknown) {
  const data = record(value, "diagnostics response")
  const tags = record(data.tagging, "tagging status")
  const activity = isRecord(data.taggingActivity) ? data.taggingActivity : {}
  const quota = isRecord(activity.quota) ? activity.quota : null
  return {
    tagging: {
      total: num(tags.total, num(tags.tagged) + num(tags.noMatch) + num(tags.ready) + num(tags.waiting)),
      discogs: num(tags.discogs), source: str(tags.source), tagged: num(tags.tagged), noMatch: num(tags.noMatch),
      ready: num(tags.ready), waiting: num(tags.waiting), failed: num(tags.failed), nextRetry: num(tags.nextRetry),
      listenBrainzQueued: num(tags.listenBrainzQueued), listenBrainzResolved: num(tags.listenBrainzResolved),
      artistQueued: num(tags.artistQueued), artistTagged: num(tags.artistTagged),
    },
    taggingActivity: {
      current: parseTaggingStep(activity.current),
      last: parseTaggingStep(activity.last),
      quota: quota ? { limit: num(quota.limit), used: num(quota.used), remaining: num(quota.remaining) } : null,
      listenBrainz: parseListenBrainz(activity.listenBrainz),
    },
    playbackMode: str(data.playbackMode),
    serverTime: num(data.serverTime),
    failures: list(data.failures).filter(isRecord).map((row) => ({
      id: str(row.id), kind: str(row.kind), title: str(row.title), artist: str(row.artist),
      reason: str(row.reason), status: str(row.status), at: num(row.at), retryAt: num(row.retryAt),
    })),
    logs: list(data.logs).filter(isRecord).map((row) => ({
      id: str(row.id), area: str(row.area), at: num(row.at), level: num(row.level),
    })),
  }
}

export function parseRecordPeriods(value: unknown): RecordPeriods {
  const data = record(value, "record periods")
  return {
    today: str(data.today),
    periods: list(data.periods).filter(isRecord).flatMap((period) => {
      const from = str(period.from)
      const to = str(period.to)
      if (!from || !to) return []
      return [{
        id: str(period.id), kind: period.kind === "year" ? "year" as const : "month" as const, from, to,
        complete: period.complete === true, heard: num(period.heard), topArtist: str(period.topArtist),
        art: list(period.art).filter((art): art is string => typeof art === "string"),
      }]
    }),
  }
}

export function parseRecord(value: unknown): RecordDeck {
  const data = record(value, "record")
  return {
    from: str(data.from), to: str(data.to), days: num(data.days), seed: num(data.seed),
    chapters: list(data.chapters).filter((chapter): chapter is string => typeof chapter === "string"),
    cards: list(data.cards).filter(isRecord).map((card) => ({
      id: str(card.id), kind: str(card.kind), chapter: str(card.chapter), score: num(card.score),
      data: isRecord(card.data) ? card.data : {},
    })).filter((card) => card.kind),
  }
}
