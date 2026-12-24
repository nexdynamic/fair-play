/**
 * The one thing worth saying about playback right now, as a pure function of
 * server state. Several things can be wrong at once (the player is gone, so
 * its source is too, so the last track failed): only the cause is said, and
 * use-notice.ts keeps it still while they come and go.
 */
import type { PlaybackState } from "@/lib/api/types"
import { sourceName } from "./format"
import type { StageModel } from "./stage"

export interface Notice {
  /** What it is about. Its wording may change without it being a new notice. */
  id: string
  tone: "error" | "default"
  title: string
  detail?: string
  /** How long it must stay true before it shows, in ms: most blips fix themselves. */
  after: number
}

export interface NoticeInput {
  serverDown: boolean
  /** The player isn't answering, and the page still shows its last track. */
  playerDown: boolean
  playback: PlaybackState
  /** Sources that have gone from Volumio. */
  missingSources: readonly string[]
  /** The queue request fails though Fair Play answers. */
  queueFailing: boolean
  stage: Pick<StageModel, "message">
}

const BLIP = 1500
/** Fair Play retries by itself for about this long before a problem is one. */
const RETRY = 4000

const names = (sources: readonly string[]) => new Intl.ListFormat("en-GB").format(sources.map(sourceName))

export function playbackNotice({ serverDown, playerDown, playback, missingSources, queueFailing, stage }: NoticeInput): Notice | null {
  if (serverDown) return { id: "server", tone: "error", title: "Can’t reach Fair Play", detail: "Reconnecting…", after: BLIP }
  if (playerDown) return { id: "player", tone: "error", title: "Volumio isn’t answering", detail: "Reconnecting…", after: BLIP }
  const waitingFor = playback.current?.waitingFor
  if (waitingFor) return { id: "source", tone: "default", title: `Waiting for ${sourceName(waitingFor)} to start`, after: BLIP }
  if (missingSources.length) {
    return { id: "missing", tone: "error", title: `${names(missingSources)} ${missingSources.length === 1 ? "is" : "are"} missing from Volumio`, after: 0 }
  }
  // While the jukebox is on it is still trying; once it is off, it gave up.
  const after = playback.enabled ? RETRY : 0
  const issue = playback.providerIssue
  if (issue) return { id: "playback", tone: "error", title: `${sourceName(issue.service)} playback failed`, detail: issue.message, after }
  if (playback.error) return { id: "playback", tone: "error", title: playback.error, after }
  if (queueFailing) return { id: "queue", tone: "error", title: "The queue isn’t updating", detail: "Reconnecting…", after: BLIP }
  return stage.message ? { id: "message", tone: "default", title: stage.message, after: BLIP } : null
}
