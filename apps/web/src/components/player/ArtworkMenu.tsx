import { ContextMenu } from "@base-ui/react/context-menu"
import { CopyIcon, DiscIcon, MicrophoneStageIcon, MusicNoteIcon } from "@phosphor-icons/react"
import type { ReactNode } from "react"
import { toast } from "sonner"
import { DropdownMenuItem, DropdownMenuSeparator, MenuPopup } from "@/components/ui/dropdown-menu"
import { copyText } from "./CopyableText"

type Track = { title: string; artist: string; album: string }

async function copy(label: string, value: string) {
  try {
    await copyText(value)
    toast(`${label} copied`)
  } catch {
    toast(`Couldn’t copy the ${label.toLowerCase()}`)
  }
}

export function ArtworkMenu({ track, children }: { track: Track | null; children: ReactNode }) {
  const { title, artist, album } = track ?? {}
  return (
    <ContextMenu.Root disabled={!title}>
      <ContextMenu.Trigger
        className="stage-cover album-art-shape outline-none focus-visible:ring-2 focus-visible:ring-ring"
        tabIndex={title ? 0 : undefined}
        aria-haspopup={title ? "menu" : undefined}
        aria-label={title ? "Track details" : undefined}
        onKeyDown={event => {
          if (!title || !(event.key === "ContextMenu" || (event.shiftKey && event.key === "F10"))) return
          event.preventDefault()
          const rect = event.currentTarget.getBoundingClientRect()
          event.currentTarget.dispatchEvent(new MouseEvent("contextmenu", {
            bubbles: true, cancelable: true, clientX: rect.left + rect.width / 2, clientY: rect.top + rect.height / 2,
          }))
        }}
      >
        {children}
      </ContextMenu.Trigger>
      {title && (
        <ContextMenu.Portal>
          <ContextMenu.Positioner className="isolate z-50 outline-none">
            <MenuPopup aria-label="Copy track details" className="w-max">
              {artist && (
                <>
                  <DropdownMenuItem onClick={() => void copy("Title and artist", `${title} — ${artist}`)}>
                    <CopyIcon /> Copy title and artist
                  </DropdownMenuItem>
                  <DropdownMenuSeparator />
                </>
              )}
              <DropdownMenuItem onClick={() => void copy("Title", title)}>
                <MusicNoteIcon /> Copy song title
              </DropdownMenuItem>
              {artist && <DropdownMenuItem onClick={() => void copy("Artist", artist)}>
                <MicrophoneStageIcon /> Copy artist name
              </DropdownMenuItem>}
              {album && <DropdownMenuItem onClick={() => void copy("Album", album)}>
                <DiscIcon /> Copy album name
              </DropdownMenuItem>}
            </MenuPopup>
          </ContextMenu.Positioner>
        </ContextMenu.Portal>
      )}
    </ContextMenu.Root>
  )
}
