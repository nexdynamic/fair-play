/**
 * Fair Play: the immersive player, the fair queue and discovery.
 *
 * Server state comes from TanStack Query (hooks/use-server); the cover drives
 * the whole theme through useArtwork -> theme controller; this component only
 * composes the layout and the few bits of UI state that span panels (which
 * sheet is open).
 */
import { XIcon } from "@phosphor-icons/react"
import { m } from "motion/react"
import { toast } from "sonner"
import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import { LibraryPanel } from "@/components/library/LibraryPanel"
import { VibeControl } from "@/components/vibes/VibeControl"
import { useInstance, useInstanceSync } from "@/hooks/use-instance"
import { useServicesSync } from "@/hooks/use-providers"
import { LikeButton, LikeSignInPanel } from "@/components/likes/LikeButton"
import { useOfficeLikes } from "@/hooks/use-office-likes"
import { ArtworkMenu } from "@/components/player/ArtworkMenu"
import { AlbumArtwork } from "@/components/player/AlbumArtwork"
import { AmbientBackground } from "@/components/player/AmbientBackground"
import { GLIDE, NowPlaying } from "@/components/player/NowPlaying"
import { PlaybackControls } from "@/components/player/PlaybackControls"
import { PlaybackProgress } from "@/components/player/PlaybackProgress"
import { VolumeControl } from "@/components/player/VolumeControl"
import { QueuePanel } from "@/components/queue/QueuePanel"
import { JoinDialog } from "@/components/shell/JoinDialog"
import { ProfileDialog } from "@/components/shell/ProfileDialog"
import { SettingsDialog } from "@/components/shell/SettingsPanel"
import { AdminDialog } from "@/components/admin/AdminDialog"
import { RecordNews } from "@/components/record/RecordNews"
import { RecordsDialog } from "@/components/record/Records"
import { TabBar, type Tab } from "@/components/shell/TabBar"
import { TopBar } from "@/components/shell/TopBar"
import { Button } from "@/components/ui/button"
import { Sheet, SheetClose, SheetContent, SheetTitle } from "@/components/ui/sheet"
import { preloadArtwork, useArtwork } from "@/hooks/use-artwork"
import { useMediaQuery } from "@/hooks/use-media-query"
import { useLiveConnected, useLiveState, usePlayerConnected } from "@/hooks/use-live-state"
import { useAccountAnnouncements } from "@/hooks/use-account-announcements"
import { useFailedRequestToasts, useNotice } from "@/hooks/use-notice"
import { useSteadyStage } from "@/hooks/use-steady-stage"
import { usePlayerQuery, useQueueQuery, useServerDown, useSkipPreview } from "@/hooks/use-server"
import { useVolume } from "@/hooks/use-volume"
import { isApiError } from "@/lib/api/client"
import { parsePlayback } from "@/lib/api/parse"
import { playbackNotice } from "@/lib/notice"
import { currentRequest, describeStage, previewTrack } from "@/lib/stage"
import { useIdentity } from "@/providers/identity"

const EMPTY_PLAYBACK = parsePlayback(null)

export function App() {
  const { identity, withName, joinOpen, panel, setPanel } = useIdentity()
  useLiveState()
  useInstanceSync()
  useServicesSync()
  const instance = useInstance()
  useAccountAnnouncements()
  const live = useLiveConnected()
  const playerConnected = usePlayerConnected()
  const playerDisconnected = live && playerConnected === false
  const skip = useSkipPreview()
  const playerQuery = usePlayerQuery()
  const queueQuery = useQueueQuery()
  const serverDown = useServerDown()
  const phone = !useMediaQuery("(min-width: 640px)")

  const [queueOpen, setQueueOpen] = useState(false)

  // One network blip keeps the last good state; a real error (or a down server) clears it.
  const playerError = isApiError(playerQuery.error) ? playerQuery.error : null
  const livePlayer = !playerDisconnected && playerQuery.data && !(playerQuery.isError && (playerError?.kind === "http" || serverDown)) ? playerQuery.data : null
  const queue = queueQuery.data
  const playback = queue?.playback ?? EMPTY_PLAYBACK
  useFailedRequestToasts(queue?.failed)
  const queueError = isApiError(queueQuery.error) ? queueQuery.error : null
  const queueFailing = queueQuery.isError && queueError?.kind === "http"

  const accountsOff = !!queue?.accounts.length && queue.accounts.every((account) => !account.enabled)
  const liveStage = useMemo(
    () => describeStage({ player: livePlayer, playerError, playerDisconnected, serverDown, playback, queueLength: queue?.queue.length ?? 0, accountsOff, vibes: instance.vibes, identity }),
    [livePlayer, playerError, playerDisconnected, serverDown, playback, queue?.queue.length, accountsOff, instance.vibes, identity],
  )
  // The gap between two tracks never flashes "Nothing on the speakers".
  const shown = useSteadyStage(liveStage, livePlayer, playback.enabled)
  const { player } = shown
  const ownsStage = playback.enabled && liveStage.kind !== "offline" && liveStage.kind !== "external"
  const awaitingPlayer = playback.mode === "starting" ||
    (playback.mode === "playing" && (livePlayer?.status !== "play" || !currentRequest(playback, livePlayer)))
  const reserved = ownsStage && awaitingPlayer ? playback.current : null
  const skipInProgress = !!skip && ownsStage &&
    (!livePlayer?.uri || livePlayer.uri === skip.previousURI) &&
    (!playback.current || playback.current.track.uri === skip.previousTrack)
  // A skip replaces a track that is still loading, so its preview comes first.
  const preview = (skipInProgress ? skip.next : undefined) ?? reserved
  const waitingForAudio = !!reserved || skipInProgress
  const stage = preview ? previewTrack(shown.stage, preview, identity) : shown.stage
  const pendingTrack = playback.current?.observed === false ? playback.current.track : null
  const activeTrack = stage.kind !== "offline" && stage.kind !== "idle" && player?.title ? player : null
  const coverTrack = preview?.track ?? (stage.kind === "loading" ? pendingTrack : activeTrack)
  const likeKey = !preview && (stage.kind === "play" || stage.kind === "pause") ? player?.likeKey ?? "" : ""
  const likes = useOfficeLikes(likeKey)
  const currentLike = likes.current
  const artwork = useArtwork(stage.art)
  const nextArt = queue?.queue[0]?.track.art
  useEffect(() => {
    if (nextArt && nextArt !== stage.art) preloadArtwork(nextArt)
  }, [nextArt, stage.art])
  const volume = useVolume(livePlayer, withName)

  useEffect(() => { document.title = stage.documentTitle || instance.name }, [stage.documentTitle, instance.name])
  useNotice(playbackNotice({
    // With no track to hold, the stage itself says who isn't answering.
    serverDown: serverDown && !!stage.source, playerDown: liveStage.kind === "offline" && !!stage.source,
    playback, missingSources: queue?.missingSources ?? [], queueFailing, stage: shown.stage,
  }))
  const likesFailed = Boolean(likes.current && likes.voter && likes.mine.isError)
  const reloadLikes = likes.mine.refetch
  useEffect(() => {
    if (!likesFailed) { toast.dismiss("likes-failed"); return }
    toast.error("Couldn’t load your likes", {
      id: "likes-failed", duration: Infinity, closeButton: true, richColors: true,
      action: { label: "Reload", onClick: () => void reloadLikes() },
    })
  }, [likesFailed, reloadLikes])

  // Search lives in the library: it opens with the field ready.
  const searchOpen = panel === "search" || panel === "library"
  const searchOpener = useRef<HTMLElement | null>(null)
  const openSearch = useCallback(() => {
    searchOpener.current = document.activeElement instanceof HTMLElement ? document.activeElement : null
    setQueueOpen(false)
    setPanel("search")
  }, [setPanel])

  // "/" opens search, Cmd/Ctrl+K toggles it (as before).
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      const target = event.target instanceof Element ? event.target : null
      const typing = Boolean(target?.closest("input, textarea, select, [contenteditable='true']"))
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
        event.preventDefault()
        if (searchOpen) setPanel(null)
        else if (!joinOpen && !panel) openSearch()
      } else if (event.key === "/" && !typing && !panel && !joinOpen) {
        event.preventDefault()
        openSearch()
      }
    }
    document.addEventListener("keydown", onKey)
    return () => document.removeEventListener("keydown", onKey)
  }, [searchOpen, joinOpen, panel, setPanel, openSearch])

  const tab: Tab = searchOpen ? "search" : queueOpen ? "queue" : "player"
  const selectTab = (next: Tab) => {
    if (next === "search") openSearch()
    else if (searchOpen) setPanel(null)
    setQueueOpen(next === "queue")
  }

  const queueCount = queue?.queue.length ?? 0
  const queuePanel = (close?: React.ReactNode) => (
    <QueuePanel queue={queue?.queue ?? []} failed={queue?.failed ?? []} accounts={queue?.accounts} people={queue?.people}
      stage={stage} player={player} close={close} onFindTrack={openSearch} />
  )

  return (
    <>
      <AmbientBackground />
      <div className="relative z-1 grid h-dvh grid-rows-[var(--bar-height)_minmax(0,1fr)]">
        <div>
          <TopBar
            queueCount={queueCount}
            queueOpen={queueOpen}
            onSearch={() => openSearch()}
            onQueue={() => setQueueOpen(true)}
          />
        </div>

        <main className="stage min-h-0 overflow-y-auto overscroll-contain px-5 pt-2 pb-[calc(var(--tabbar-height)+2rem)] scrollbar-none sm:px-10 sm:pb-10" data-state={stage.kind}>
          <div className="stage-composition">
            <ArtworkMenu track={coverTrack}>
              <AlbumArtwork artwork={artwork} idle={stage.kind === "idle" || (stage.kind === "stop" && !player?.title)} />
            </ArtworkMenu>
            <m.section {...GLIDE} aria-labelledby="track-title" className="stage-details min-w-0 pb-1">
              {/* The heart is always there; with nothing to like it is disabled. */}
              <NowPlaying stage={stage} waitingForAudio={waitingForAudio} action={
                <LikeButton burst item={{ count: likes.countFor(likeKey, currentLike?.count ?? 0), track: { title: stage.title } }}
                  liked={likes.isLiked(likeKey)}
                  busy={!likeKey || !likes.canVote}
                  onClick={() => { if (likeKey) likes.toggle({ key: likeKey, title: stage.title }) }} />
              } />
              <m.div {...GLIDE}>
                <PlaybackProgress player={stage.kind === "loading" || stage.kind === "idle" || waitingForAudio ? null : player}
                  pending={waitingForAudio} duration={preview?.track.duration} readAt={playerQuery.dataUpdatedAt} />
              </m.div>
              <m.div {...GLIDE} className="player-controls now-compact-gap mt-8">
                <PlaybackControls playback={playback} player={player} />
                <VolumeControl volume={volume} />
                {instance.vibes && <VibeControl playback={playback} player={player} queue={queue} />}
              </m.div>
            </m.section>
          </div>
        </main>

      </div>

      <Sheet open={queueOpen} onOpenChange={setQueueOpen} direction={phone ? "bottom" : "right"}>
        <SheetContent
          side={phone ? "bottom" : "right"}
          showCloseButton={false}
          className="gap-0 border-foreground/8 bg-black/30 text-sidebar-foreground backdrop-blur-[28px] backdrop-saturate-150 data-[side=bottom]:h-[min(88dvh,60rem)] data-[side=bottom]:rounded-t-4xl data-[side=right]:w-[min(26rem,100%)]"
        >
          <SheetTitle className="sr-only">Queue</SheetTitle>
          {queuePanel(
            <SheetClose asChild>
              <Button variant="ghost" size="icon" className="shrink-0 rounded-full" aria-label="Close"><XIcon /></Button>
            </SheetClose>,
          )}
        </SheetContent>
      </Sheet>

      <JoinDialog />
      <ProfileDialog />
      <RecordsDialog />
      <RecordNews hidden={panel !== null || queueOpen || joinOpen} />
      <SettingsDialog />
      <AdminDialog />
      <LibraryPanel likes={likes} searchOpener={searchOpener} />
      <LikeSignInPanel likes={likes} googleEnabled={queue?.googleSignIn ?? false} />
      {phone && <TabBar current={tab} queueCount={queueCount} onSelect={selectTab} />}
    </>
  )
}

export default App
