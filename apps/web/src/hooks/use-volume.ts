/**
 * Volumio owns the real level. The slider moves at once (optimistic), sends at
 * most every SEND_INTERVAL while dragging, and ignores polled values until
 * HOLD after the last local change, so a poll never snaps the thumb back
 * mid-drag. After the last send it re-reads the player to reconcile with what
 * Volumio actually applied.
 */
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { useCallback, useEffect, useRef, useState } from "react"
import { toast } from "sonner"
import { api } from "@/lib/api/endpoints"
import type { PlayerState, VolumeBody } from "@/lib/api/types"
import { usePlaybackPolicy, usePlaybackRights } from "./use-playback-policy"
import { keys } from "./use-server"

export const SEND_INTERVAL = 250
export const HOLD = 2500
export const RECONCILE_AFTER = 1200

/** "denied": the playback policy doesn't let you change it. */
export type VolumeAvailability = "unknown" | "fixed" | "denied" | "ready"

export interface VolumeControl {
  level: number
  muted: boolean
  availability: VolumeAvailability
  /** The loudest it may be set (playback.maxVolume). */
  max: number
  /** Why the control is disabled, for its tooltip; "" when usable. */
  reason: string
  change: (level: number) => void
  commit: (level: number) => void
  toggleMute: () => void
  setDragging: (dragging: boolean) => void
}

interface LiveVolume {
  inflight: boolean
  queued: VolumeBody | null
  timer: number
  latest: number | null
  reconcile: number
}

export function useVolume(player: PlayerState | null, withName: (action: () => void) => boolean): VolumeControl {
  const client = useQueryClient()
  const mutation = useMutation({ mutationFn: (body: VolumeBody) => api.volume(body) })
  const { mutateAsync } = mutation
  const [level, setLevel] = useState(player?.volume ?? 0)
  const [muted, setMuted] = useState(Boolean(player?.mute))
  const [dragging, setDragging] = useState(false)
  const [holdUntil, setHoldUntil] = useState(0)
  const live = useRef<LiveVolume>({ inflight: false, queued: null, timer: 0, latest: null, reconcile: 0 })

  const { maxVolume: max } = usePlaybackPolicy()
  const { volume: allowed } = usePlaybackRights()
  const known = player !== null && typeof player.volume === "number"
  const fixed = Boolean(player?.disableVolumeControl)
  const availability: VolumeAvailability = !player ? "unknown" : fixed ? "fixed" : !known ? "unknown" : allowed ? "ready" : "denied"
  const reason = !player ? "Volume is unavailable while the player is offline" : fixed ? "Volume is fixed for this output in Volumio"
    : !known ? "This output does not report a volume" : !allowed ? "Volume is off for guests" : ""

  // Follow polled state unless the person is (or just was) adjusting it.
  const polledVolume = player?.volume ?? null
  const polledMute = Boolean(player?.mute)
  useEffect(() => {
    if (polledVolume === null || dragging || mutation.isPending) return
    const reconcile = () => {
      setLevel(polledVolume)
      setMuted(polledMute)
    }
    // The player may report its final value only once, during the hold.
    const remaining = holdUntil - Date.now()
    if (remaining <= 0) return reconcile()
    const timer = window.setTimeout(reconcile, remaining)
    return () => window.clearTimeout(timer)
  }, [polledVolume, polledMute, dragging, holdUntil, mutation.isPending])

  const refetchPlayer = useCallback(() => client.invalidateQueries({ queryKey: keys.player }), [client])

  const send = useCallback(async function send(body: VolumeBody): Promise<void> {
    const state = live.current
    if (state.inflight) {
      state.queued = body
      return
    }
    state.inflight = true
    try {
      await mutateAsync(body)
    } catch (error) {
      toast.error(error instanceof Error ? error.message : "The volume didn’t change.", { id: "volume" })
      const trailingChange = state.timer && body.action === "set" && state.latest !== body.volume
      if (!state.queued && !trailingChange) setHoldUntil(0)
      void refetchPlayer()
    } finally {
      state.inflight = false
      const next = state.queued
      state.queued = null
      if (next) void send(next)
      else {
        window.clearTimeout(state.reconcile)
        state.reconcile = window.setTimeout(() => void refetchPlayer(), RECONCILE_AFTER)
      }
    }
  }, [mutateAsync, refetchPlayer])

  const queueLevel = useCallback(function queueLevel(next: number): void {
    const state = live.current
    state.latest = next
    setHoldUntil(Date.now() + HOLD)
    if (state.timer) return
    void send({ action: "set", volume: next })
    state.timer = window.setTimeout(() => {
      state.timer = 0
      if (state.latest !== null && state.latest !== next) queueLevel(state.latest)
    }, SEND_INTERVAL)
  }, [send])

  useEffect(() => () => {
    window.clearTimeout(live.current.timer)
    window.clearTimeout(live.current.reconcile)
  }, [])

  const askName = useCallback(() => {
    const hasName = withName(() => undefined)
    if (!hasName) toast("Add your name to change the volume.")
    return hasName
  }, [withName])

  const change = useCallback((wanted: number) => {
    const next = Math.min(wanted, max)
    if (!askName()) return
    setMuted(false)
    setLevel(next)
    queueLevel(next)
  }, [askName, queueLevel, max])

  const commit = useCallback((wanted: number) => {
    const next = Math.min(wanted, max)
    const state = live.current
    setDragging(false)
    if (!askName()) return
    setHoldUntil(Date.now() + HOLD)
    if (state.latest !== next || !state.timer) {
      window.clearTimeout(state.timer)
      state.timer = 0
      queueLevel(next)
    }
  }, [askName, queueLevel, max])

  const toggleMute = useCallback(() => {
    if (!askName()) return
    const next = !muted
    setMuted(next)
    setHoldUntil(Date.now() + HOLD)
    void send({ action: next ? "mute" : "unmute" })
  }, [askName, muted, send])

  return { level, muted, availability, max, reason, change, commit, toggleMute, setDragging }
}
