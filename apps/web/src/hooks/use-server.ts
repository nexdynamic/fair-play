/** TanStack Query owns authoritative server data. SSE writes player/queue
 * snapshots; interval requests provide recovery while the stream is unavailable.
 * Discovery stays request/response and keeps its existing cache keys. */
import { useIsMutating, useMutation, useMutationState, useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query"
import { useCallback, useMemo, useSyncExternalStore } from "react"
import { LIVE_KEY, useLiveConnected, usePlayerConnected } from "./use-live-state"
import { api } from "@/lib/api/endpoints"
import type { Placement } from "@/lib/settings"
import { placeMine } from "@/lib/reorder"
import { reachability } from "@/lib/api/reachability"
import type { PlaybackAction, PlayerState, QueueEntry, QueueResponse, Track, AccountSettings } from "@/lib/api/types"

export const PLAYER_INTERVAL = 3000
export const QUEUE_INTERVAL = 4000

export const keys = {
  recordings: ["catalogue"] as const,
  player: ["player"] as const,
  queue: ["queue"] as const,
  vibes: ["vibes"] as const,
  search: (term: string, source: string, available: string[]) => ["search", term, source, available] as const,
  browse: (uri: string) => ["browse", uri] as const,
}

export function usePlayerQuery() {
  const live = useLiveConnected()
  const playerConnected = usePlayerConnected()
  const streamingPlayer = live && playerConnected !== false
  return useQuery({
    queryKey: keys.player,
    queryFn: ({ signal }) => api.player(signal),
    // The live stream keeps it current; refocusing the tab needn't fetch it again.
    staleTime: streamingPlayer ? Infinity : 0,
    refetchInterval: streamingPlayer ? false : PLAYER_INTERVAL,
    refetchIntervalInBackground: false,
    retry: false,
  })
}

export function useQueueQuery() {
  const live = useLiveConnected()
  const reordering = useIsMutating({ mutationKey: ["reorder"] }) > 0
  return useQuery({
    queryKey: keys.queue,
    queryFn: ({ signal }) => api.queue(signal),
    staleTime: live ? Infinity : 0,
    refetchInterval: reordering || live ? false : QUEUE_INTERVAL,
    refetchIntervalInBackground: true,
    retry: false,
  })
}

/** Sources the server allows (e.g. SoundCloud switched off). Undefined until the first queue poll. */
export function useSources(): Set<string> | undefined {
  const { data } = useQuery({ queryKey: keys.queue, queryFn: ({ signal }) => api.queue(signal), select: (q) => q.sources.join(","), enabled: false })
  return useMemo(() => (data === undefined ? undefined : new Set(data ? data.split(",") : [])), [data])
}

/** Sources that can be searched and browsed: every playable source plus switched-off accounts. */
export function useCatalogueSources(): Set<string> | undefined {
  const { data } = useQuery({ queryKey: keys.queue, queryFn: ({ signal }) => api.queue(signal), select: (q) => q.catalogue.join(","), enabled: false })
  return useMemo(() => (data === undefined ? undefined : new Set(data ? data.split(",") : [])), [data])
}

/** Search results change with the sources searched and with which of them can play. */
export function useSearchQuery(term: string, source: string, enabled = true) {
  const playable = useSources()
  const catalogue = useCatalogueSources()
  const scope = [...(catalogue ?? [])].map((key) => (playable?.has(key) ? key : `${key}:off`)).sort()
  return useQuery({
    queryKey: keys.search(term, source, scope),
    queryFn: ({ signal }) => api.search(term, signal, source),
    enabled: enabled && term.length >= 3,
    staleTime: 5 * 60_000,
    retry: false,
  })
}

const browseQuery = (uri: string) => ({
  queryKey: keys.browse(uri),
  queryFn: ({ signal }: { signal?: AbortSignal }) => api.browse(uri, signal),
  staleTime: 5 * 60_000,
  retry: false,
})

/** Starts loading an album or playlist from a source as soon as someone points at it. */
export function usePrefetchBrowse() {
  const client = useQueryClient()
  return useCallback((uri: string) => { void client.prefetchQuery(browseQuery(uri)) }, [client])
}

export function useBrowseQuery(uri: string, enabled: boolean) {
  return useQuery({ ...browseQuery(uri), enabled })
}

export const useServerDown = (): boolean => useSyncExternalStore(reachability.subscribe, reachability.isDown, reachability.isDown)

export const writeQueue = (client: QueryClient) => (queue: QueueResponse) => {
  if (!client.getQueryData(LIVE_KEY)) client.setQueryData(keys.queue, queue)
}

export const recoverQueue = (client: QueryClient) => {
  if (!client.getQueryData(LIVE_KEY)) return client.invalidateQueries({ queryKey: keys.queue })
}

export function useSetAccount() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ source, enabled }: { source: string; enabled: boolean }) => api.setAccount(source, enabled),
    onSuccess: writeQueue(client),
  })
}

export function useAccountSettings() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ source, settings }: { source: string; settings: AccountSettings }) => api.accountSettings(source, settings),
    onSuccess: writeQueue(client),
  })
}

export function useClaimAccount() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ source, claim }: { source: string; claim: boolean }) => api.claimAccount(source, claim),
    onSuccess: writeQueue(client),
  })
}

export function useAddTracks() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ tracks, confirmed, placement = "end" }: { tracks: Track[]; confirmed: boolean; placement?: Placement }) => api.addTracks(tracks, confirmed, placement),
    onSuccess: writeQueue(client),
  })
}

export function useRemoveRequest() {
  const client = useQueryClient()
  return useMutation({ mutationFn: (id: number) => api.remove(id), onSuccess: writeQueue(client) })
}

export function useClearMyRequests() {
  const client = useQueryClient()
  return useMutation({ mutationFn: () => api.clearMine(), onSuccess: writeQueue(client) })
}

export function useRetryRequest() {
  const client = useQueryClient()
  return useMutation({ mutationFn: (id: number) => api.retry(id), onSuccess: writeQueue(client) })
}

const playbackActionKey = ["playback-action"] as const

type SkipPreview = { previousURI: string; previousTrack?: string; next?: QueueEntry }

/** What the latest skip still waiting for the server left, and what it expects next. */
export function useSkipPreview() {
  const previews = useMutationState({
    filters: { mutationKey: playbackActionKey, status: "pending", predicate: (mutation) => mutation.state.variables === "next" },
    select: (mutation) => mutation.state.context as SkipPreview | undefined,
  })
  return previews.at(-1)
}

export function usePlaybackAction() {
  const client = useQueryClient()
  return useMutation({
    mutationKey: playbackActionKey,
    mutationFn: (action: PlaybackAction) => api.playback(action),
    onMutate: (action): SkipPreview | undefined => {
      if (action !== "next") return undefined
      const queue = client.getQueryData<QueueResponse>(keys.queue)
      const previousTrack = queue?.playback.current?.track.uri
      // Skips the server hasn't applied yet have already claimed the entries before this one.
      const unapplied = client.getMutationCache().findAll({ mutationKey: playbackActionKey, status: "pending" })
        .filter((mutation) => {
          const context = mutation.state.context as SkipPreview | undefined
          return mutation.state.variables === "next" && context && context.previousTrack === previousTrack
        }).length
      const waiting = queue?.queue.filter((entry) => !entry.waitingFor) ?? []
      return {
        previousURI: client.getQueryData<PlayerState>(keys.player)?.uri ?? "",
        previousTrack,
        next: waiting[unapplied] ?? waiting.at(-1),
      }
    },
    onSuccess: writeQueue(client),
    // Refresh both either way: the legacy page re-read queue and player after every control.
    onSettled: () => {
      if (!client.getQueryData(LIVE_KEY)) return Promise.all([recoverQueue(client), client.invalidateQueries({ queryKey: keys.player })])
    },
  })
}

export function useVibes(enabled: boolean) {
  return useQuery({ queryKey: keys.vibes, queryFn: ({ signal }) => api.vibes(signal), enabled, staleTime: 30_000 })
}

export function useSetVibe() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (vibe: string | null) => api.setVibe(vibe),
    onSuccess: writeQueue(client),
    onSettled: () => {
      if (!client.getQueryData(LIVE_KEY)) return Promise.all([recoverQueue(client), client.invalidateQueries({ queryKey: keys.player })])
    },
  })
}

export function useResolvePlaylist() {
  return useMutation({ mutationFn: (url: string) => api.resolvePlaylist(url) })
}

/** Cancel in-flight polls before the optimistic edit, then reconcile with the server. */
export function useReorderRequests() {
  const client = useQueryClient()
  return useMutation({
    mutationKey: ["reorder"],
    mutationFn: ({ ids }: { ids: number[]; person: string }) => api.reorder(ids),
    onMutate: async ({ ids, person }) => {
      await client.cancelQueries({ queryKey: keys.queue })
      const previous = client.getQueryData<QueueResponse>(keys.queue)
      const optimistic = previous && client.setQueryData(keys.queue, { ...previous, queue: placeMine(previous.queue, person, ids) })
      return { previous, optimistic }
    },
    onSuccess: writeQueue(client),
    onError: (_error, _variables, context) => {
      if (context?.previous && client.getQueryData(keys.queue) === context.optimistic) client.setQueryData(keys.queue, context.previous)
    },
    onSettled: () => recoverQueue(client),
  })
}


export function useRecordingsQuery(enabled: boolean) {
  return useQuery({ queryKey: keys.recordings, queryFn: ({ signal }) => api.recordings(signal), enabled, staleTime: 5 * 60_000, retry: false })
}
