/**
 * The office library, which is also where you find music: a sidebar for
 * moving around, a home of LED genre crates, recent additions and office
 * favourites, and one search that filters the library and asks the sources.
 * Opening search ("/", Cmd+K, the Search tab) opens this with the field ready.
 */
import { useTerms } from "@/hooks/use-instance"
import { ArrowLeftIcon, MagnifyingGlassIcon, XIcon } from "@phosphor-icons/react"
import { memo, useCallback, useEffect, useMemo, useRef, useState, type Dispatch, type ReactNode, type RefObject, type SetStateAction } from "react"
import { toast } from "sonner"
import { RecordingCatalogue } from "@/components/discovery/RecordingCatalogue"
import { useCatalogue } from "@/hooks/use-providers"
import { CatalogueResults, FolderView, SourcePills, useSourceCount } from "@/components/library/Catalogue"
import { CollectionDetail, kindLabel, modeLabel } from "@/components/library/CollectionDetail"
import { ImportForm, NewPlaylistForm } from "@/components/library/LibraryForms"
import { LibrarySkeleton } from "@/components/library/LibrarySkeleton"
import { TrackList, usePlayable } from "@/components/library/LibraryTrackRow"
import {
  albumsOf, collectionMatches, genreParents, genresOf, matches, nameOf, peopleOf, plural, trackGenres, trackMatches,
  type LibraryAlbum, type LibraryView,
} from "@/components/library/model"
import { Banner, Covers, Crate, DetailHead, Empty, MoreMenu, Section, TextLink, type CoverItem } from "@/components/library/parts"
import { useHidden, useRemoval } from "@/components/library/removal"
import { PlaylistImporter } from "@/components/playlists/PlaylistImporter"
import { PanelDialog } from "@/components/shell/PanelDialog"
import { Pill, PillNav, SideGroup, SideItem, SideLayout, SideNav } from "@/components/shell/SideNav"
import { SkeletonReveal } from "@/components/ui/skeleton"
import { Button } from "@/components/ui/button"
import { DropdownMenuItem } from "@/components/ui/dropdown-menu"
import { Spinner } from "@/components/ui/spinner"
import { looksFor } from "@/components/vibes/led"
import { useGridColumns, wholeRows } from "@/hooks/use-grid-columns"
import { useGenres, useLibrary, useLibraryEditor, usePrefetchLibrary } from "@/hooks/use-library"
import type { OfficeLikesModel } from "@/hooks/use-office-likes"
import { useRequestTracks } from "@/hooks/use-request-tracks"
import { useSetVibe, useSources, useVibes } from "@/hooks/use-server"
import type { Folder, Library, LibraryCollection, LibraryTrack } from "@/lib/api/types"
import type { SourceFilter } from "@/lib/filter"
import { looksLikeLink } from "@/lib/playlist-links"
import { useIdentity } from "@/providers/identity"
import { useRecordingConfirmationOpen } from "@/providers/recording-confirmation"

export type { LibraryView } from "@/components/library/model"

function useGenreParents() {
  const { data } = useGenres()
  return useMemo(() => genreParents(data ?? []), [data])
}

export function LibraryPanel({ likes, searchOpener }: { likes: OfficeLikesModel; searchOpener?: RefObject<HTMLElement | null> }) {
  const { panel, setPanel, joinOpen } = useIdentity()
  const confirmingRecording = useRecordingConfirmationOpen()
  usePrefetchLibrary()
  const search = useRef<HTMLInputElement>(null)
  const [query, setQuery] = useState("")
  // A link previews once it's pasted or submitted, not on every keystroke.
  const [link, setLink] = useState({ url: "", signal: 0 })
  const preview = (url: string) => setLink((previous) => ({ url, signal: previous.signal + 1 }))
  const [stack, setStack] = useState<LibraryView[]>(HOME)
  const open = panel === "library" || panel === "search"
  const searching = panel === "search"
  // How it was opened, kept through closing so focus goes back to the right place.
  const [openedBy, setOpenedBy] = useState(panel)
  if (open && panel !== openedBy) setOpenedBy(panel)
  return (
    <PanelDialog open={open} title="Library" layout="fill" modal={!joinOpen && !confirmingRecording}
      returnFocus={() => (openedBy === "search" ? searchOpener?.current ?? null : document.getElementById("library-trigger"))}
      initialFocus={searching ? search : undefined}
      onOpenChange={(next) => {
        // Escape in a prompt on top closes only the prompt.
        if (!next && (joinOpen || confirmingRecording)) return
        setPanel(next ? "library" : null)
        if (!next) { setQuery(""); setStack(HOME) }
      }}
      actions={
        <form role="search" className="w-full max-w-sm" onSubmit={(event) => { event.preventDefault(); if (looksLikeLink(query.trim())) preview(query.trim()) }}>
          <label className="relative block">
            <MagnifyingGlassIcon className="pointer-events-none absolute top-1/2 left-3.5 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
            <input ref={search} type="search" value={query} maxLength={2048} autoComplete="off" enterKeyHint="search"
              aria-label="Search" placeholder="Search or paste a link"
              onChange={(event) => {
                setQuery(event.target.value)
                // A source's album opened from search gives way to the new search.
                setStack((previous) => (previous.some((v) => v.name === "folder") ? previous.filter((v) => v.name !== "folder") : previous))
              }}
              onPaste={(event) => {
                const pasted = event.clipboardData.getData("text").trim()
                if (!looksLikeLink(pasted)) return
                event.preventDefault()
                setQuery(pasted)
                preview(pasted)
              }}
              className="h-10 w-full rounded-full bg-foreground/10 pr-10 pl-10 text-base text-foreground outline-none transition-[background-color,box-shadow] duration-150 placeholder:text-muted-foreground hover:bg-foreground/14 focus-visible:ring-[3px] focus-visible:ring-ring/50 sm:text-sm [&::-webkit-search-cancel-button]:hidden" />
            {query && (
              <button type="button" aria-label="Clear search"
                onClick={() => { setQuery(""); setStack((previous) => previous.filter((v) => v.name !== "folder")); search.current?.focus() }}
                className="absolute top-1/2 right-1.5 grid size-7 -translate-y-1/2 place-items-center rounded-full text-muted-foreground outline-none transition-colors duration-150 hover:bg-foreground/10 hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/60">
                <XIcon className="size-3.5" weight="bold" aria-hidden="true" />
              </button>
            )}
          </label>
        </form>
      }>
      <LibraryBody likes={likes} query={query} setQuery={setQuery} link={link} preview={preview} stack={stack} setStack={setStack} />
    </PanelDialog>
  )
}

const HOME: LibraryView[] = [{ name: "home" }]
const NO_LIBRARY: Library = { tracks: [], collections: [], people: {} }
const ROOTS = [["home", "Home"], ["tracks", "Tracks"], ["albums", "Albums"], ["playlists", "Playlists"]] as const

function LibraryBody({ likes, query, setQuery, link, preview, stack, setStack }: {
  likes: OfficeLikesModel
  query: string
  setQuery: (query: string) => void
  link: { url: string; signal: number }
  preview: (url: string) => void
  stack: LibraryView[]
  setStack: Dispatch<SetStateAction<LibraryView[]>>
}) {
  const library = useLibrary()
  const catalogue = useCatalogue()
  const main = useRef<HTMLDivElement>(null)
  const view = stack[stack.length - 1]
  const trimmed = query.trim()
  const linkShown = !!link.url && link.url === trimmed

  useEffect(() => { if (main.current) main.current.scrollTop = 0 }, [view, linkShown])

  const go = (next: LibraryView) => setStack((previous) => [...previous, next])
  const back = () => setStack((previous) => (previous.length > 1 ? previous.slice(0, -1) : previous))
  const root = useCallback((next: LibraryView) => { setQuery(""); setStack([next]) }, [setQuery, setStack])
  const data = library.data

  let content: ReactNode
  if (view.name === "folder") {
    content = <FolderView key={view.folder.uri} folder={view.folder} onFolder={(folder) => go({ name: "folder", folder })} />
  } else if (linkShown) {
    content = <PlaylistImporter link={link.url} previewSignal={link.signal} />
  } else if (looksLikeLink(trimmed)) {
    content = <Button size="lg" className="justify-self-start" onClick={() => preview(trimmed)}>Preview</Button>
  } else if (trimmed) {
    // The sources answer even when the library doesn't.
    content = <SearchView term={trimmed} library={data ?? NO_LIBRARY} likes={likes} go={go} />
  } else if (view.name === "catalogue") {
    content = <Section title={catalogue?.name ?? ""}><RecordingCatalogue /></Section>
  } else if (!data) {
    content = library.isPending
      ? null
      : <Empty action={<Button variant="player" onClick={() => void library.refetch()}>Try again</Button>}>Couldn’t load the library.</Empty>
  } else {
    content = <ViewContent view={view} library={data} likes={likes} go={go} back={back} root={root} />
  }

  return (
    <SideLayout ref={main} nav={<Sidebar library={data} view={trimmed && view.name !== "folder" ? null : view} root={root} />}>
      {!trimmed && stack.length === 1 && (
        <PillNav label="Library sections">
          {ROOTS.map(([name, label]) => (
            <Pill key={name} current={view.name === name} onClick={() => root({ name })}>{label}</Pill>
          ))}
        </PillNav>
      )}
      {stack.length > 1 && (!trimmed || view.name === "folder") && (
        <Button variant="ghost" size="sm" className="-mb-4 -ml-3 justify-self-start text-muted-foreground" onClick={back}>
          <ArrowLeftIcon aria-hidden="true" />Back
        </Button>
      )}
      <div className="min-h-full">
        {!trimmed && view.name === "home" && (data || library.isPending) ? (
          <SkeletonReveal pending={library.isPending} label="Loading library" skeleton={<LibrarySkeleton />}>
            {content}
          </SkeletonReveal>
        ) : content}
      </div>
    </SideLayout>
  )
}

const Sidebar = memo(function Sidebar({ library, view, root }: { library: Library | undefined; view: LibraryView | null; root: (view: LibraryView) => void }) {
  const editor = !!useLibraryEditor()
  const catalogue = useCatalogue()
  const sources = useSources()
  const showCatalogue = !!catalogue && !!sources?.has(catalogue.id)
  const hidden = useHidden()
  const [allGenres, setAllGenres] = useState(false)
  const tracks = useMemo(() => library?.tracks.filter((item) => !hidden.has(item.key)) ?? [], [library, hidden])
  const parents = useGenreParents()
  const genres = useMemo(() => genresOf(tracks, parents), [tracks, parents])
  const looks = useMemo(() => looksFor(genres.map((genre) => genre.name)), [genres])
  const people = library ? peopleOf(library) : []
  const collections = library?.collections.filter((item) => !hidden.has(item.id)) ?? []
  const current = (match: (view: LibraryView) => boolean) => !!view && match(view)
  const counts: Record<string, number> = {
    tracks: tracks.length,
    albums: albumsOf(tracks).length,
    playlists: collections.filter((item) => item.mode !== "release").length,
  }

  return (
    <SideNav label="Library">
      <SideGroup>
        {ROOTS.map(([name, label]) => (
          <SideItem key={name} current={current((v) => v.name === name)} onClick={() => root({ name })} count={library ? counts[name] : undefined}>{label}</SideItem>
        ))}
        {showCatalogue && <SideItem current={current((v) => v.name === "catalogue")} onClick={() => root({ name: "catalogue" })}>{catalogue.name}</SideItem>}
      </SideGroup>
      {genres.length > 0 && (
        <SideGroup title="Genres">
          {genres.slice(0, allGenres ? undefined : 10).map((genre, i) => (
            <SideItem key={genre.name} current={current((v) => v.name === "genre" && v.genre === genre.name)} onClick={() => root({ name: "genre", genre: genre.name })} count={genre.count}>
              <span className="flex min-w-0 items-center gap-2.5">
                <i aria-hidden="true" className="size-2 shrink-0 rounded-[2px]" style={{ background: looks[i].palette.ink }} />
                <span className="truncate">{genre.name}</span>
              </span>
            </SideItem>
          ))}
          {genres.length > 10 && (
            <SideItem onClick={() => setAllGenres((all) => !all)}>{allGenres ? "Fewer" : `All ${genres.length}`}</SideItem>
          )}
        </SideGroup>
      )}
      {people.length > 0 && library && (
        <SideGroup title="Added by">
          {people.map((id) => (
            <SideItem key={id} current={current((v) => v.name === "person" && v.id === id)} onClick={() => root({ name: "person", id })}>
              <span className="truncate">{nameOf(library.people, id)}</span>
            </SideItem>
          ))}
        </SideGroup>
      )}
      {editor && (
        <div className="grid justify-items-start gap-1.5">
          <Button variant="player" size="sm" onClick={() => root({ name: "import" })}>Import a link</Button>
          <Button variant="player" size="sm" onClick={() => root({ name: "new" })}>New playlist</Button>
        </div>
      )}
    </SideNav>
  )
})

interface ViewProps {
  library: Library
  likes: OfficeLikesModel
  go: (view: LibraryView) => void
}

/** Library items still showing: hidden ones are on their way out. */
function useVisible(library: Library) {
  const hidden = useHidden()
  return useMemo(() => {
    const tracks = library.tracks.filter((item) => !hidden.has(item.key))
    const collections = library.collections.filter((item) => !hidden.has(item.id))
    return { tracks, collections, albums: albumsOf(tracks) }
  }, [library, hidden])
}

/** Cover tiles for library collections and albums, each with Request all and Remove. */
function useCovers(library: Library, go: (view: LibraryView) => void) {
  const editor = !!useLibraryEditor()
  const removal = useRemoval()
  const { request } = useRequestTracks()
  const playable = usePlayable()
  const byKey = new Map(library.tracks.map((item) => [item.key, item]))
  const menu = (tracks: () => LibraryTrack[], title: string, remove: () => void) => (
    <>
      <DropdownMenuItem onClick={() => { const ready = tracks().filter(playable).map((item) => item.track); if (ready.length) void request(ready, title) }}>Request all</DropdownMenuItem>
      {editor && <DropdownMenuItem variant="destructive" onClick={remove}>Remove from library</DropdownMenuItem>}
    </>
  )
  const collection = (item: LibraryCollection): CoverItem => ({
    id: item.id,
    title: item.title,
    art: item.art,
    subtitle: <span className="truncate">{item.mode === "release" ? item.subtitle || kindLabel(item) : modeLabel(item)}</span>,
    onOpen: () => go({ name: "collection", id: item.id }),
    menu: menu(() => item.tracks.flatMap((key) => byKey.get(key) ?? []), item.title, () => removal.removeCollection(item)),
  })
  const album = (item: LibraryAlbum): CoverItem => ({
    id: item.key,
    title: item.title,
    art: item.art,
    subtitle: <span className="truncate">{item.artist}</span>,
    onOpen: () => go({ name: "album", key: item.key }),
    menu: menu(() => item.tracks, item.title, () => void removal.removeTracks(item.tracks.map((track) => track.key), item.title)),
  })
  return { collection, album }
}

function ViewContent({ view, back, root, ...props }: ViewProps & { view: LibraryView; back: () => void; root: (view: LibraryView) => void }) {
  const { library, likes, go } = props
  const onAlbum = (key: string) => go({ name: "album", key })
  switch (view.name) {
    case "home": return <Home {...props} />
    case "tracks": return <TracksView {...props} />
    case "albums": return <AlbumsView {...props} />
    case "playlists": return <PlaylistsView {...props} />
    case "genre": return <GenreView key={view.genre} genre={view.genre} {...props} />
    case "person": return <PersonView key={view.id} id={view.id} {...props} />
    case "album": return <AlbumView key={view.key} albumKey={view.key} {...props} />
    case "catalogue": return null
    case "import": return (
      <div className="grid max-w-2xl gap-5">
        <ImportForm onDone={(next) => root(next)} onTracks={() => root({ name: "tracks" })} />
      </div>
    )
    case "new": return <div className="grid max-w-2xl gap-5"><NewPlaylistForm onDone={(id) => root({ name: "collection", id })} /></div>
    case "collection": {
      const collection = library.collections.find((item) => item.id === view.id)
      if (!collection) return <Empty>This is no longer in the library.</Empty>
      return <CollectionDetail key={collection.id} collection={collection} library={library} likes={likes} onRemoved={back} onAlbum={onAlbum} />
    }
    case "folder": return null
  }
}

function Home({ library, likes, go }: ViewProps) {
  const { Room } = useTerms()
  const editor = !!useLibraryEditor()
  const visible = useVisible(library)
  const covers = useCovers(library, go)
  const parents = useGenreParents()
  const genres = useMemo(() => genresOf(visible.tracks, parents).slice(0, 8), [visible.tracks, parents])
  const looks = useMemo(() => looksFor(genres.map((genre) => genre.name)), [genres])
  const [genreGrid, genreColumns] = useGridColumns()
  const favourites = visible.tracks.filter((item) => item.count > 0).sort((a, b) => b.count - a.count || b.recent - a.recent).slice(0, 8)
  const recent = [
    ...visible.collections.map((item) => ({ at: item.createdAt, cover: covers.collection(item) })),
    // Albums that came in through a collection are already shown by it.
    ...visible.albums.filter((album) => album.tracks.some((item) => item.pinned)).map((item) => ({ at: item.addedAt, cover: covers.album(item) })),
  ].sort((a, b) => b.at - a.at).slice(0, 14).map((item) => item.cover)

  if (!visible.tracks.length && !visible.collections.length) {
    return (
      <div className="grid max-w-xl justify-items-start gap-3 py-10">
        <p className="font-heading text-3xl leading-tight">The library is empty</p>
        {editor && <Button variant="player" onClick={() => go({ name: "import" })}>Import a link</Button>}
      </div>
    )
  }
  return (
    <>
      {genres.length > 0 && (
        <Section title="Genres" action={<TextLink onClick={() => go({ name: "tracks" })}>All tracks</TextLink>}>
          {/* Only whole rows, however many columns fit. */}
          <ul ref={genreGrid} aria-label="Genre crates" className="grid grid-cols-[repeat(auto-fill,minmax(13rem,1fr))] gap-3.5">
            {genres.slice(0, wholeRows(genres.length, genreColumns)).map((genre, i) => (
              <li key={genre.name}><Crate name={genre.name} count={genre.count} look={looks[i]} onOpen={() => go({ name: "genre", genre: genre.name })} /></li>
            ))}
          </ul>
        </Section>
      )}
      {recent.length > 0 && (
        <Section title="Recently added" action={<TextLink onClick={() => go({ name: "albums" })}>Albums</TextLink>}>
          <Covers shelf label="Recently added" items={recent} />
        </Section>
      )}
      {favourites.length > 0 && (
        <Section title={`${Room} favourites`} action={<TextLink onClick={() => go({ name: "tracks" })}>All tracks</TextLink>}>
          <TrackList label={`${Room} favourites`} items={favourites} library={library} likes={likes} onAlbum={(key) => go({ name: "album", key })} />
        </Section>
      )}
    </>
  )
}

type Sort = "added" | "liked"

function TracksView({ library, likes, go }: ViewProps) {
  const visible = useVisible(library)
  const [sort, setSort] = useState<Sort>("added")
  const tracks = [...visible.tracks].sort((a, b) => (sort === "liked" ? b.count - a.count : 0) || b.addedAt - a.addedAt || a.key.localeCompare(b.key))
  return (
    <Section title="Tracks" count={tracks.length} action={
      <div role="radiogroup" aria-label="Sort tracks" className="flex gap-1">
        {([["added", "Recently added"], ["liked", "Most liked"]] as const).map(([value, label]) => (
          <button key={value} type="button" role="radio" aria-checked={sort === value} onClick={() => setSort(value)}
            className="h-8 rounded-full px-3 text-sm text-muted-foreground outline-none transition-colors duration-150 hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50 aria-checked:bg-foreground/12 aria-checked:text-foreground">
            {label}
          </button>
        ))}
      </div>
    }>
      {tracks.length
        ? <TrackList key={sort} label="Tracks" items={tracks} library={library} likes={likes} onAlbum={(key) => go({ name: "album", key })} />
        : <Empty>No tracks yet.</Empty>}
    </Section>
  )
}

function AlbumsView({ library, go }: ViewProps) {
  const visible = useVisible(library)
  const covers = useCovers(library, go)
  const releases = visible.collections.filter((item) => item.mode === "release")
  const titles = new Set(releases.map((item) => item.title.toLocaleLowerCase()))
  const albums = visible.albums.filter((album) => !titles.has(album.title.toLocaleLowerCase()))
  const items = [
    ...releases.map((item) => ({ at: item.createdAt, cover: covers.collection(item) })),
    ...albums.map((item) => ({ at: item.addedAt, cover: covers.album(item) })),
  ].sort((a, b) => b.at - a.at).map((item) => item.cover)
  return (
    <Section title="Albums" count={items.length}>
      {items.length ? <Covers label="Albums" items={items} /> : <Empty>No albums yet.</Empty>}
    </Section>
  )
}

function PlaylistsView({ library, go }: ViewProps) {
  const editor = !!useLibraryEditor()
  const visible = useVisible(library)
  const covers = useCovers(library, go)
  const playlists = visible.collections.filter((item) => item.mode !== "release").sort((a, b) => b.createdAt - a.createdAt)
  return (
    <Section title="Playlists" count={playlists.length} action={editor && <TextLink onClick={() => go({ name: "new" })}>New playlist</TextLink>}>
      {playlists.length ? <Covers label="Playlists" items={playlists.map(covers.collection)} /> : <Empty>No playlists yet.</Empty>}
    </Section>
  )
}

function GenreView({ genre, library, likes, go }: ViewProps & { genre: string }) {
  const parents = useGenreParents()
  const visible = useVisible(library)
  const { withName } = useIdentity()
  const vibes = useVibes(true)
  const choose = useSetVibe()
  const look = useMemo(() => {
    const names = genresOf(visible.tracks, parents).slice(0, 8).map((item) => item.name)
    const index = names.indexOf(genre)
    return index >= 0 ? looksFor(names)[index] : looksFor([genre])[0]
  }, [visible.tracks, genre, parents])
  const tracks = visible.tracks.filter((item) => trackGenres(item.genres, parents).has(genre)).sort((a, b) => b.count - a.count || b.addedAt - a.addedAt)
  const vibe = vibes.data?.find((item) => item.name.toLocaleLowerCase() === genre.toLocaleLowerCase())
  const play = () => withName(() => choose.mutate(vibe?.name ?? genre, {
    onSuccess: () => toast(`Vibe set to ${vibe?.name ?? genre}`),
    onError: (error) => toast(error.message),
  }))
  return (
    <>
      <Banner look={look} title={genre} meta={plural(tracks.length, "track")}
        actions={vibe && <Button size="lg" className="bg-white text-black hover:bg-[oklch(0.88_0_0)]" disabled={choose.isPending} onClick={() => play()}>Play as vibe</Button>} />
      {tracks.length
        ? <TrackList label={`${genre} tracks`} items={tracks} library={library} likes={likes} onAlbum={(key) => go({ name: "album", key })} />
        : <Empty>No tracks left in {genre}.</Empty>}
    </>
  )
}

function PersonView({ id, library, likes, go }: ViewProps & { id: string }) {
  const visible = useVisible(library)
  const covers = useCovers(library, go)
  const onAlbum = (key: string) => go({ name: "album", key })
  const added = visible.tracks.filter((item) => item.addedBy === id).sort((a, b) => b.addedAt - a.addedAt)
  const liked = visible.tracks.filter((item) => item.likedBy.includes(id)).sort((a, b) => b.recent - a.recent)
  const collections = visible.collections.filter((item) => item.createdBy === id)
  return (
    <>
      <h3 className="font-heading text-4xl leading-tight">{nameOf(library.people, id)}</h3>
      {collections.length > 0 && <Section title="Brought in" count={collections.length}><Covers shelf label="Brought in" items={collections.map(covers.collection)} /></Section>}
      {added.length > 0 && <Section title="Added" count={added.length}><TrackList label="Added" items={added} library={library} likes={likes} onAlbum={onAlbum} /></Section>}
      {liked.length > 0 && <Section title="Liked" count={liked.length}><TrackList label="Liked" items={liked} library={library} likes={likes} onAlbum={onAlbum} /></Section>}
      {!added.length && !liked.length && !collections.length && <Empty>Nothing here any more.</Empty>}
    </>
  )
}

function AlbumView({ albumKey, library, likes }: ViewProps & { albumKey: string }) {
  const editor = !!useLibraryEditor()
  const visible = useVisible(library)
  const removal = useRemoval()
  const { request, pending } = useRequestTracks()
  const playable = usePlayable()
  const album = visible.albums.find((item) => item.key === albumKey)
  if (!album) return <Empty>This album is no longer in the library.</Empty>
  const ready = album.tracks.filter(playable).map((item) => item.track)
  return (
    <div className="grid min-w-0 gap-8">
      <DetailHead art={album.art} title={album.title} meta={<><span>{album.artist}</span><span className="tabular-nums">{plural(album.tracks.length, "track")} in the library</span></>}>
        <Button size="lg" disabled={!ready.length || pending} onClick={() => void request(ready, album.title)}>Request all{ready.length ? ` ${ready.length}` : ""}</Button>
        {editor && (
          <MoreMenu label={`More for ${album.title}`} className="size-10 bg-foreground/10 opacity-100! text-foreground">
            <DropdownMenuItem variant="destructive" onClick={() => void removal.removeTracks(album.tracks.map((item) => item.key), album.title)}>Remove from library</DropdownMenuItem>
          </MoreMenu>
        )}
      </DetailHead>
      <TrackList label={`Tracks from ${album.title}`} items={album.tracks} library={library} likes={likes} />
    </div>
  )
}

type Scope = "sources" | "library"
const SCOPE_KEY = "fair-play:search-scope"
const savedScope = (): Scope => (localStorage.getItem(SCOPE_KEY) === "library" ? "library" : "sources")

function SearchView({ term, library, likes, go }: ViewProps & { term: string }) {
  const visible = useVisible(library)
  const covers = useCovers(library, go)
  const catalogue = useCatalogue()
  const sources = useSources()
  const showCatalogue = !!catalogue && !!sources?.has(catalogue.id)
  const [source, setSource] = useState<SourceFilter>("all")
  // Sources by default, since a name is usually something to find; the last choice sticks.
  const [scope, setScope] = useState<Scope>(savedScope)
  const [settled, setSettled] = useState(term)
  useEffect(() => {
    const timer = window.setTimeout(() => setSettled(term), 350)
    return () => window.clearTimeout(timer)
  }, [term])
  const sourceTerm = settled.length >= 3 ? settled.slice(0, 120) : ""
  const sourceCount = useSourceCount(sourceTerm, source)
  const tracks = visible.tracks.filter((item) => trackMatches(item, term))
  const collections = visible.collections.filter((item) => collectionMatches(item, term))
  const albums = visible.albums.filter((album) => matches(term, album.title, album.artist))
  const shelf = [...collections.map(covers.collection), ...albums.map(covers.album)]
  const libraryCount = tracks.length + shelf.length
  // Under three characters the sources can't answer, so the library shows on its own.
  const shown: Scope = term.length < 3 ? "library" : scope
  const choose = (next: Scope) => { setScope(next); localStorage.setItem(SCOPE_KEY, next) }

  return (
    <>
      {term.length >= 3 && (
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
          <div role="radiogroup" aria-label="Search in" className="flex gap-1 rounded-full bg-foreground/8 p-1">
            {([["sources", "Sources", sourceCount], ["library", "Library", libraryCount]] as const).map(([value, label, count]) => (
              <button key={value} type="button" role="radio" aria-checked={shown === value} onClick={() => choose(value)}
                className="flex h-9 items-center gap-2 rounded-full px-4 text-sm text-muted-foreground outline-none transition-colors duration-150 hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50 aria-checked:bg-foreground/14 aria-checked:text-foreground">
                {label}
                <span className="min-w-[1ch] text-xs tabular-nums opacity-70">{count ?? (value === "sources" ? <Spinner className="size-3" /> : null)}</span>
              </button>
            ))}
          </div>
          {shown === "sources" && <SourcePills source={source} onSource={setSource} />}
        </div>
      )}
      {shown === "library" ? (
        libraryCount ? (
          <div className="grid min-w-0 gap-9">
            {shelf.length > 0 && <Section title="Albums and playlists" count={shelf.length}><Covers shelf label="Albums and playlists in the library" items={shelf} /></Section>}
            {tracks.length > 0 && (
              <Section title="Tracks" count={tracks.length}>
                <TrackList label="Library tracks" items={tracks} library={library} likes={likes} onAlbum={(key) => go({ name: "album", key })} />
              </Section>
            )}
          </div>
        ) : <Empty>Nothing in the library matches.</Empty>
      ) : (
        <div className="grid min-w-0 gap-9">
          <CatalogueResults term={sourceTerm} source={source} onFolder={(folder: Folder) => go({ name: "folder", folder })} />
          {showCatalogue && source === "all" && <RecordingCatalogue key={settled} term={settled} compact onBrowse={() => go({ name: "catalogue" })} />}
        </div>
      )}
    </>
  )
}
