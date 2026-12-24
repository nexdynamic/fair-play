/**
 * You: your display name, who you are behind it and your Google account, with
 * your own stats below.
 */
import { DownloadSimpleIcon, GoogleLogoIcon, SignOutIcon, UserCircleDashedIcon } from "@phosphor-icons/react"
import { toast } from "sonner"
import { useState, type FormEvent } from "react"
import { PersonAvatar } from "@/components/people/PersonAvatar"
import { RecordsRow } from "@/components/record/Records"
import { MyStatsView, PERIODS } from "@/components/stats/MyStats"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Separator } from "@/components/ui/separator"
import { useLatched } from "@/hooks/use-latched"
import { usePrefetchMyStats } from "@/hooks/use-my-stats"
import { useQueueQuery } from "@/hooks/use-server"
import { dataApi, saveJSON } from "@/lib/api/data"
import type { Identity, StatsPeriod } from "@/lib/api/types"
import { useIdentity } from "@/providers/identity"
import { PanelDialog } from "./PanelDialog"

export function ProfileDialog() {
  const { identity, panel, setPanel } = useIdentity()
  const open = panel === "profile" && identity !== null
  // Signing out clears identity as the dialog closes; keep the profile through the fade.
  const shown = useLatched(identity)
  const [period, setPeriod] = useState<StatsPeriod>("month")
  usePrefetchMyStats(identity?.id, open)

  return (
    <PanelDialog open={open} onOpenChange={(next) => setPanel(next ? "profile" : null)} title="Profile" layout="fill">
      {shown && (
        <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain [scrollbar-gutter:stable]">
          <div className="mx-auto grid w-full max-w-[84rem] grid-cols-[minmax(0,1fr)] gap-12 px-5 pt-4 pb-[max(5rem,env(safe-area-inset-bottom))] sm:px-10">
            <Profile key={shown.id} me={shown} />
            <RecordsRow />
            <section aria-labelledby="my-stats" className="grid grid-cols-[minmax(0,1fr)] gap-5">
              <div className="flex flex-wrap items-center justify-between gap-3">
                <h2 id="my-stats" className="font-heading text-[1.375rem] leading-tight">Stats</h2>
                <PeriodSwitch period={period} setPeriod={setPeriod} />
              </div>
              <MyStatsView person={shown.id} period={period} />
            </section>
          </div>
        </div>
      )}
    </PanelDialog>
  )
}

function PeriodSwitch({ period, setPeriod }: { period: StatsPeriod; setPeriod: (period: StatsPeriod) => void }) {
  return (
    <div role="group" aria-label="Period" className="flex gap-1 rounded-full bg-foreground/8 p-1">
      {PERIODS.map(([value, label]) => (
        <button key={value} type="button" aria-pressed={period === value} onClick={() => setPeriod(value)}
          className="h-8 rounded-full px-3.5 text-sm text-muted-foreground outline-none transition-colors duration-150 hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50 aria-pressed:bg-foreground/14 aria-pressed:text-foreground">
          {label}
        </button>
      ))}
    </div>
  )
}

function Profile({ me }: { me: Identity }) {
  const { join, joining, signIn, signingIn, signOut } = useIdentity()
  const googleSignIn = useQueueQuery().data?.googleSignIn ?? false
  const [name, setName] = useState(me.name)
  const [error, setError] = useState("")
  const changed = name.trim() !== me.name && name.trim() !== ""

  const save = async (event: FormEvent) => {
    event.preventDefault()
    setError("")
    try {
      await join(name.trim())
    } catch (failure) {
      setError(failure instanceof Error ? failure.message : "That didn’t save. Try again.")
    }
  }

  return (
    <div className="grid max-w-2xl gap-7">
      <div className="flex items-center gap-5">
        <PersonAvatar person={me} className={me.guest ? "size-20 text-muted-foreground/70" : "size-20 text-3xl"} />
        <div className="grid min-w-0 gap-1">
          <p className="truncate font-heading text-2xl leading-tight">{me.name}</p>
          {me.guest ? (
            <p className="flex items-center gap-1.5 text-sm text-muted-foreground">
              <UserCircleDashedIcon className="size-4" aria-hidden="true" />Guest
            </p>
          ) : (
            <div className="grid min-w-0 text-sm text-muted-foreground">
              <span className="truncate">{me.fullName}</span>
              <span className="truncate">{me.email}</span>
            </div>
          )}
        </div>
      </div>

      <form onSubmit={(event) => void save(event)} className="grid gap-2">
        <label htmlFor="profile-name" className="text-sm font-medium">Display name</label>
        <div className="flex gap-2">
          <Input
            id="profile-name"
            value={name}
            onChange={(event) => setName(event.target.value)}
            maxLength={40}
            autoComplete="nickname"
            required
            aria-invalid={error ? true : undefined}
            aria-describedby="profile-name-error"
            className="h-11"
          />
          <Button type="submit" size="lg" className="h-11" disabled={!changed || joining}>Save</Button>
        </div>
        <p id="profile-name-error" role="alert" className="min-h-5 text-sm text-destructive">{error}</p>
      </form>

      <Separator />
      {me.guest ? (
        <div className="flex flex-wrap items-center gap-2">
          {googleSignIn && (
            <Button type="button" size="xl" variant="outline" disabled={signingIn} onClick={() => void signIn()}>
              <GoogleLogoIcon weight="bold" data-icon="inline-start" />Sign in with Google
            </Button>
          )}
          <DownloadMyData />
        </div>
      ) : (
        <div className="flex flex-wrap gap-2">
          <Button type="button" variant="ghost" className="text-muted-foreground" onClick={() => void signOut()}>
            <SignOutIcon data-icon="inline-start" />Sign out
          </Button>
          <DownloadMyData />
        </div>
      )}
    </div>
  )
}

/** Everything Fair Play holds about you, as a file. */
function DownloadMyData() {
  const [busy, setBusy] = useState(false)
  const download = () => {
    setBusy(true)
    dataApi.myExport().then(
      (data) => { saveJSON(data, "fair-play-my-data.json") },
      (error: Error) => { toast(error.message) },
    ).finally(() => setBusy(false))
  }
  return (
    <Button type="button" variant="ghost" className="text-muted-foreground" disabled={busy} onClick={download}>
      <DownloadSimpleIcon data-icon="inline-start" />{busy ? "Preparing…" : "Download my data"}
    </Button>
  )
}
