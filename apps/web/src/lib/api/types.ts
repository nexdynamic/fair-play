/** Response shapes for the Fair Play API. */

/** A track as Fair Play stores and returns it (normalise / request_track). */
export interface Track {
  uri: string
  service: string
  source: string
  title: string
  artist: string
  album: string
  /** Seconds; 0 when unknown. */
  duration: number
  /** The original artwork source (sent back when requesting). */
  albumart?: string
  /** Same-origin artwork URL (/api/art?src=…), or "" when there is none. */
  art: string
  kind?: string
  genres?: string[]
  /** Marked explicit by its source (Tidal says; Spotify and YouTube Music don't). */
  explicit?: boolean
  /** From the library: may play from another source it has been matched on. */
  library?: boolean
  /** From a source that is switched off: it can be browsed and added to the library, not requested. */
  unavailable?: boolean
}

export type FolderKind = "Album" | "Playlist" | "Artist" | "Collection"

export interface Folder {
  uri: string
  service: string
  source: string
  title: string
  artist: string
  album: string
  art: string
  kind: FolderKind
}

export interface SearchResults {
  tracks: Track[]
  folders: Folder[]
}

export interface QueueEntry {
  id: number
  person: string
  name: string
  track: Track
  /** The music account this request waits for, when it can't play now. */
  waitingFor?: string
}

export interface FailedRequest {
  id: number
  person: string
  name: string
  track: Track
  error: string
}

export type PlaybackMode = "off" | "starting" | "playing" | "paused" | "waiting" | "autoplay"

export interface CurrentRequest {
  id: number
  person: string
  name: string
  track: Track
  observed: boolean
  /** The source this track waits for, while the player is still loading it. */
  waitingFor?: string
  /** Set when the track was chosen by a vibe, not requested. */
  vibe?: string
}

export interface PlaybackState {
  radioLabel?: string
  enabled: boolean
  mode: PlaybackMode
  current: CurrentRequest | null
  /** The vibe filling the gaps between requests. */
  vibe?: string | null
  message: string
  error: string
  providerIssue?: { service: string; message: string }
}

/** A vibe card: a genre (or the mix) from the library. */
export interface Vibe {
  name: string
  /** The mix: the whole library, named for the room ("Office Mix"). */
  mix?: boolean
  /** Playable tracks in the library. */
  count: number
  examples: { title: string; artist: string }[]
}


export interface AutoplayState {
  kind?: string
  label?: string
  status: string
  service: string
  message: string
  current: Track | null
  tracks: Track[]
}

/** What an account's owner chooses; see MusicAccount. */
export type AccountSettings = Pick<MusicAccount, "schedule" | "offAt" | "ownerOnly"> & { waiting: MusicAccount["whileOff"] }

export interface MusicAccount {
  /** Source key: tidal, spotify, ytmusic… */
  source: string
  /** Owner's person id; "" when nobody owns it. */
  ownerId: string
  /** Owner's name; "" when nobody owns it. */
  owner: string
  enabled: boolean
  /** Waiting requests for this source today. */
  waiting: number
  /** Who switched it on or off today; "" when its schedule did, or nobody. */
  changedBy: string
  /** "weekdays" switches it on every working day; "" only by hand. */
  schedule: string
  /** "HH:MM" it switches itself off, or "". */
  offAt: string
  /** What its requests do while it's off. */
  whileOff: "fallback" | "hold" | "skip"
  /** Only the owner may switch it on or off. */
  ownerOnly: boolean
}

export interface QueueResponse {
  autoplay?: AutoplayState | null
  longRecordingSeconds: number;
  session: string
  playbackEnabled: boolean
  /** Sources that can play now. */
  /** Sources that have gone from Volumio. */
  missingSources: string[]
  sources: string[]
  /** Sources that can be searched and browsed, including switched-off accounts. */
  catalogue: string[]
  /** Personal music accounts (owned sources); each must be switched on for the day to be used. */
  accounts: MusicAccount[]
  /** Everyone shown in the queue, failed requests and now playing, by person id. */
  people: Record<string, Person>
  /** Google Workspace sign-in is set up on this server. */
  googleSignIn: boolean
  playback: PlaybackState
  failed: FailedRequest[]
  queue: QueueEntry[]
}

export type PlayerStatus = "play" | "pause" | "stop"

/** /api/player: a browser-safe view of Volumio's getState. */
export interface PlayerState {
  sequence?: number
  streamId?: string
  sampleAgeMs?: number
  receivedAt?: number
  status: PlayerStatus | null
  title: string
  artist: string
  album: string
  service: string
  /** Seconds. */
  duration: number
  /** Milliseconds into the track when Volumio was read. */
  seek: number
  volatile: boolean
  trackType: string
  uri: string
  albumart: string | null
  volume: number | null
  mute: boolean
  disableVolumeControl: boolean
  likeKey?: string
}

export interface VolumeResponse extends PlayerState {
  requested: { action: VolumeAction; volume: number | null }
}

export type VolumeAction = "set" | "mute" | "unmute"
export type VolumeBody = { action: "set"; volume: number } | { action: "mute" } | { action: "unmute" }

export type PlaybackAction = "start" | "release" | "next" | "pause" | "resume"

/** How someone appears to everyone: a display name, and who they really are when signed in. */
export interface Person {
  name: string
  /** Known only by one browser: no Google account behind the name. */
  guest: boolean
  /** Their Google name; empty for guests. */
  fullName: string
  /** Same-origin photo URL, or empty. */
  avatar: string
}

/** You: your Person plus the parts only you see. */
export interface Identity extends Person {
  id: string
  email: string
  /** admin, member or guest; absent from servers before roles. */
  role?: Role
  /** What the role allows (apps/server/internal/access): "queue.request", "settings.manage"… */
  permissions?: string[]
}

export type Role = "admin" | "member" | "guest"

export type PartialReason = "limit" | "loop" | "page_failed" | "missing"

export interface PlaylistTrack extends Partial<Track> {
  position: number
  available: boolean
  title: string
  reason?: string
}

/** An available playlist track: a full Track plus its place in the playlist. */
export type AvailablePlaylistTrack = Track & { position: number; available: true }

export type CollectionKind = "playlist" | "mix" | "album" | "track"

export interface PlaylistPreview {
  provider: string
  providerName: string
  /** What was imported: a playlist, or a Tidal mix. */
  kind: CollectionKind
  /** How the collection is named on screen, e.g. "Tidal playlist", "Tidal Mix". */
  label: string
  service: string
  id: string
  uri: string
  title: string
  art: string
  tracks: PlaylistTrack[]
  loaded: number
  available: number
  /** Tracks that can join the library, playable now or not. */
  importable: number
  total: number | null
  pages: number
  complete: boolean
  partialReason: PartialReason | null
}

export interface ErrorBody {
  error: string
  code?: string
}


export interface Recording extends Track {
  id: string
  recordingId: string
  /** The catalogue's own kinds ("Session", "Cut"), or "" when it has none. */
  kind: string
  recordedAt: string
  note: string
  tags: string[]
  format: string
  available: boolean
  reason: string
}
export interface RecordingCatalogue {
  recordings: Recording[]
  stale: boolean
  issue: string
  rejected: number
  longRecordingSeconds: number
}

export interface OfficeLike {
  key: string
  track: Track
  genres: string[]
  count: number
  recent: number
  available: boolean
}

/** A track the office library holds: added on its own, in a collection, or liked. */
export interface LibraryTrack {
  key: string
  track: Track
  genres: string[]
  /** The Discogs catalogue entry used to infer these genres. */
  discogsUrl: string
  /** Genre lookup status, including pending, retag, done, none and failed. */
  enrichment: string
  /** Added on its own, so it stays even outside any collection. */
  pinned: boolean
  addedBy: string
  addedAt: number
  count: number
  /** Person ids, most recent first. */
  likedBy: string[]
  recent: number
  available: boolean
  /** Other sources this track has been matched on. */
  versions: string[]
  /** Collection ids it belongs to. */
  collections: string[]
}

export type LibraryCollectionKind = "playlist" | "album" | "ep" | "single"
/** synced mirrors its source link; managed is Fair Play's own; release is a one-time snapshot. */
export type CollectionMode = "synced" | "managed" | "release"

export interface LibraryCollection {
  id: string
  kind: LibraryCollectionKind
  mode: CollectionMode
  title: string
  subtitle: string
  link: string
  service: string
  art: string
  genres: string[]
  /** Track keys in order. */
  tracks: string[]
  createdBy: string
  createdAt: number
  syncedAt: number
  syncError: string
}

export interface Library {
  tracks: LibraryTrack[]
  collections: LibraryCollection[]
  people: Record<string, Person>
}

export interface Genre {
  name: string
  parent: string
  custom: boolean
  uses: number
}

export type LibraryImport = { collection: string; existing: boolean } | { tracks: string[] }

export type StatsPeriod = "month" | "all"

export interface StatsItem {
  name: string
  plays: number
  artist?: string
  art?: string
}

/** Your own numbers from the play log. Office-wide stats are kept for Track Record. */
export interface MyStats {
  period: StatsPeriod
  /** Requests that played. */
  requests: number
  /** Seconds of your requests heard. */
  heard: number
  finished: number
  skipped: number
  failed: number
  /** Your share of the office's listening, 0..1. */
  share: number
  artists: number
  tracks: number
  topArtists: StatsItem[]
  topTracks: StatsItem[]
  topGenres: StatsItem[]
  /** Requests by hour of the day, 0–23, office time. */
  hours: number[]
  /** Requests by weekday, Monday first. */
  weekdays: number[]
  /** The last 30 days, oldest first. */
  days: { day: string; plays: number }[]
  activeDays: number
  /** Longest run of working days with a request. */
  streak: number
  first: { title: string; artist: string; art: string; at: number } | null
  skipsMade: number
  vibesStarted: number
  /** Seconds heard of vibes you started. */
  vibeHeard: number
  volumeChanges: number
  likesGiven: number
  added: number
}

/** One card of a Track Record story: what it shows and the numbers behind it. */
export interface RecordCard {
  id: string
  kind: string
  chapter: string
  /** How striking the server judged it, 0..1. */
  score: number
  data: Record<string, unknown>
}

/** A month or year with a Track Record of its own. */
export interface RecordPeriod {
  /** "2026-11" or "2026". */
  id: string
  kind: "month" | "year"
  from: string
  to: string
  /** False while the month or year is still running. */
  complete: boolean
  heard: number
  topArtist: string
  art: string[]
}

export interface RecordPeriods {
  /** Today on the instance's clock. */
  today: string
  /** Newest first, each year ahead of its months. */
  periods: RecordPeriod[]
}

/** The office's story over a range of days (inclusive, office time). */
export interface RecordDeck {
  from: string
  to: string
  days: number
  /** Picks the wording, so a range always reads the same way. */
  seed: number
  chapters: string[]
  cards: RecordCard[]
}
