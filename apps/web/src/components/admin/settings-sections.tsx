/** The admin sections built from instance settings: General, Sign-in and Playback. */
import { useMutation } from "@tanstack/react-query"
import { useMemo, type ReactNode } from "react"
import { toast } from "sonner"
import { Button } from "@/components/ui/button"
import { NativeSelect } from "@/components/ui/native-select"
import { Spinner } from "@/components/ui/spinner"
import { Toggle } from "@/components/ui/toggle"
import { useAdminSettings, useChangeSetting } from "@/hooks/use-admin-settings"
import { useAuthMethods } from "@/hooks/use-auth"
import { useResetQueue } from "@/hooks/use-playback-policy"
import { useVibes } from "@/hooks/use-server"
import { can, DAY_LABELS, DAY_NAMES, DAYS } from "@/lib/admin"
import { dataApi } from "@/lib/api/data"
import { settingValue, type SettingEntry } from "@/lib/api/settings"
import { prompt } from "@/lib/prompt"
import { useIdentity } from "@/providers/identity"
import { fieldId, LiveSetting, SettingGroup, SettingRow } from "./SettingField"

/** The instance's settings by key, and whether you may change them. */
export function useSettingsMap() {
  const { identity } = useIdentity()
  const query = useAdminSettings()
  const change = useChangeSetting()
  const byKey = useMemo(() => new Map((query.data?.settings ?? []).map((entry) => [entry.key, entry])), [query.data])
  const manage = can(identity, "settings.manage")
  const save = (key: string, value: unknown) => change.mutate({ key, value })
  return { query, byKey, manage, save }
}

export function Loading({ query }: { query: { isPending: boolean; isError: boolean; error: Error | null } }) {
  if (query.isError) return <p role="alert" className="text-sm text-destructive">{query.error?.message}</p>
  return <div className="grid place-items-center py-10"><Spinner /></div>
}

/** The settings named, in order, skipping any this server doesn't have. */
function Settings({ keys, map }: { keys: string[]; map: ReturnType<typeof useSettingsMap> }) {
  return <>{keys.map((key) => {
    const entry = map.byKey.get(key)
    return entry ? <LiveSetting key={key} entry={entry} save={map.save} disabled={!map.manage} /> : null
  })}</>
}

function Section({ map, children }: { map: ReturnType<typeof useSettingsMap>; children: ReactNode }) {
  if (!map.query.data) return <Loading query={map.query} />
  return <div className="grid max-w-2xl gap-10">{children}</div>
}

export function GeneralSection() {
  const map = useSettingsMap()
  return (
    <Section map={map}>
      <SettingGroup>
        <Settings map={map} keys={["instance.name", "instance.description", "terms.room", "instance.timezone", "instance.locale"]} />
      </SettingGroup>
      <SettingGroup title="Features">
        <Settings map={map} keys={["features.vibes", "features.record", "access.publicRead"]} />
      </SettingGroup>
    </Section>
  )
}

export function SignInSection() {
  const map = useSettingsMap()
  const methods = useAuthMethods()
  const google = map.byKey.get("auth.google")
  const googleOn = google ? settingValue(google) === true : false
  return (
    <Section map={map}>
      <SettingGroup title="Methods">
        <Settings map={map} keys={["access.guests", "auth.password", "auth.google"]} />
        {googleOn && methods.data && !methods.data.googleConfigured && (
          <p role="status" className="text-sm text-warning">Google isn’t configured on the server.</p>
        )}
        {googleOn && <Settings map={map} keys={["auth.googleWorkspace"]} />}
      </SettingGroup>
      <SettingGroup title="Accounts">
        <Settings map={map} keys={["auth.registration", "auth.defaultRole", "auth.allowedDomains", "auth.emailVerification", "auth.reusableInvitations"]} />
        {methods.data && !methods.data.emailDelivery && (
          <p role="status" className="text-sm text-muted-foreground">Email isn’t set up.</p>
        )}
      </SettingGroup>
      <SettingGroup title="Sessions">
        <Settings map={map} keys={["auth.sessionHours"]} />
      </SettingGroup>
    </Section>
  )
}

export function PlaybackSection() {
  const map = useSettingsMap()
  const { identity } = useIdentity()
  const reset = map.byKey.get("queue.reset")
  const mode = reset ? settingValue(reset) : "daily"
  const days = map.byKey.get("queue.resetDays")
  const vibe = map.byKey.get("vibes.default")
  return (
    <Section map={map}>
      <SettingGroup title="Queue" actions={can(identity, "queue.manage") && <ResetQueue />}>
        <Settings map={map} keys={["queue.reset"]} />
        {mode !== "manual" && <Settings map={map} keys={["queue.resetTime"]} />}
        {mode === "scheduled" && days && <ResetDays entry={days} map={map} />}
        <Settings map={map} keys={["queue.turnSize", "queue.perPerson", "queue.batch", "queue.duplicates", "queue.explicit"]} />
      </SettingGroup>
      <SettingGroup title="Playback">
        <Settings map={map} keys={["playback.skip", "playback.maxVolume", "playback.autoplay", "playback.stopTime"]} />
        {vibe && <DefaultVibe entry={vibe} map={map} />}
      </SettingGroup>
    </Section>
  )
}

function ResetQueue() {
  const reset = useResetQueue()
  const start = () => prompt.confirm({
    title: "Start a new queue?",
    description: "Turns start again from now.",
    confirm: "Start new queue",
    action: () => reset.mutateAsync(),
  })
  return <Button variant="outline" size="sm" disabled={reset.isPending} onClick={() => void start()}>Start new queue</Button>
}

function ResetDays({ entry, map }: { entry: SettingEntry; map: ReturnType<typeof useSettingsMap> }) {
  const value = settingValue(entry)
  const days = new Set(typeof value === "string" ? value.split(",").map((d) => d.trim()) : [])
  const toggle = (day: string, on: boolean) => {
    const next = DAYS.filter((d) => (d === day ? on : days.has(d)))
    if (next.length) map.save(entry.key, next.join(","))
  }
  return (
    <SettingRow entry={entry} control={
      <div role="group" aria-labelledby={`${fieldId(entry.key)}-label`} className="flex gap-1">
        {DAYS.map((day) => (
          <Toggle key={day} size="sm" variant="outline" className="size-8 rounded-full aria-pressed:border-primary aria-pressed:bg-primary aria-pressed:text-primary-foreground" aria-label={DAY_NAMES[day]}
            pressed={days.has(day)} disabled={!map.manage || entry.locked} onPressedChange={(on) => toggle(day, on)}>
            {DAY_LABELS[day]}
          </Toggle>
        ))}
      </div>
    } />
  )
}

function DefaultVibe({ entry, map }: { entry: SettingEntry; map: ReturnType<typeof useSettingsMap> }) {
  const vibes = useVibes(true)
  const stored = settingValue(entry)
  const value = typeof stored === "string" ? stored : ""
  const names = (vibes.data ?? []).filter((v) => !v.mix).map((v) => v.name)
  const mix = (vibes.data ?? []).find((v) => v.mix)
  // A stored vibe that has since gone stays choosable, so the select never lies.
  const options = value && value !== "mix" && !names.includes(value) ? [value, ...names] : names
  return (
    <SettingRow entry={{ ...entry, description: undefined }} control={
      <NativeSelect id={fieldId(entry.key)} className="w-52" value={value} disabled={!map.manage || entry.locked}
        onChange={(event) => map.save(entry.key, event.target.value)}>
        <option value="">None</option>
        <option value="mix">{mix?.name ?? "The mix"}</option>
        {options.map((name) => <option key={name} value={name}>{name}</option>)}
      </NativeSelect>
    } />
  )
}

export function DataSection() {
  const map = useSettingsMap()
  const { identity } = useIdentity()
  return (
    <Section map={map}>
      <SettingGroup title="Retention" actions={can(identity, "data.manage") && <ApplyRetention />}>
        <Settings map={map} keys={["retention.plays", "retention.requests", "retention.likes", "retention.logs"]} />
      </SettingGroup>
    </Section>
  )
}

function ApplyRetention() {
  const apply = useMutation({ mutationFn: () => dataApi.applyRetention() })
  const run = () => prompt.confirm({
    title: "Apply retention now?",
    description: "Anything older than these settings allow is deleted.",
    confirm: "Delete old data",
    destructive: true,
    action: () => apply.mutateAsync().then(
      (result) => {
        const total = result.plays + result.playEvents + result.requests + result.turns + result.likes
        toast(total ? `Deleted ${result.plays} plays, ${result.requests} requests and ${result.likes} likes` : "Nothing to delete")
      },
      (error: Error) => { toast(error.message) },
    ),
  })
  return <Button variant="outline" size="sm" disabled={apply.isPending} onClick={() => void run()}>Apply now</Button>
}
