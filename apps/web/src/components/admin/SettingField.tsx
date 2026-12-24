/**
 * One setting as a form control, for any setting the server describes
 * (settings.Entry). SettingInput is controlled, for forms saved as a whole
 * (setup); LiveSetting saves each change itself: switches and choices at once,
 * text when you leave the field or press Enter.
 */
import { ArrowCounterClockwiseIcon } from "@phosphor-icons/react"
import { cn } from "cn"
import { useState, type ReactNode } from "react"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { NativeSelect } from "@/components/ui/native-select"
import { Switch } from "@/components/ui/switch"
import { optionLabel } from "@/lib/admin"
import { settingValue, type SettingEntry } from "@/lib/api/settings"

export const fieldId = (key: string) => "setting-" + key.replace(/[^a-zA-Z0-9-]/g, "-")

/** String settings that hold a time of day (HH:MM). */
const TIME_KEYS = new Set(["queue.resetTime", "playback.stopTime"])

const listText = (value: unknown) => (Array.isArray(value) ? value.join(", ") : "")
const toList = (text: string) => text.split(",").map((item) => item.trim()).filter(Boolean)

interface InputProps {
  entry: SettingEntry
  value: unknown
  onChange: (value: unknown) => void
  disabled?: boolean
  /** Text fields: after leaving the field or pressing Enter. */
  onCommit?: () => void
  className?: string
}

/** The control alone, controlled. */
export function SettingInput({ entry, value, onChange, disabled, onCommit, className }: InputProps) {
  const id = fieldId(entry.key)
  const off = disabled || entry.locked
  const described = entry.description ? `${id}-hint` : undefined
  const commitKeys = (event: React.KeyboardEvent) => { if (event.key === "Enter" && onCommit) { event.preventDefault(); onCommit() } }
  switch (entry.kind) {
    case "bool":
      return <Switch id={id} aria-describedby={described} className={className} checked={value === true} disabled={off} onCheckedChange={(on) => onChange(on)} />
    case "enum":
      return (
        <NativeSelect id={id} aria-describedby={described} className={cn("w-52", className)} value={typeof value === "string" ? value : ""} disabled={off}
          onChange={(event) => onChange(event.target.value)}>
          {(entry.options ?? []).map((option) => <option key={option} value={option}>{optionLabel(entry.key, option)}</option>)}
        </NativeSelect>
      )
    case "int":
      return (
        <Input id={id} aria-describedby={described} type="number" inputMode="numeric" className={cn("w-28", className)} disabled={off}
          min={entry.min} max={entry.max || undefined} value={typeof value === "number" ? value : ""}
          onChange={(event) => onChange(event.target.value === "" ? "" : Number(event.target.value))} onBlur={onCommit} onKeyDown={commitKeys} />
      )
    case "list":
      return (
        <Input id={id} aria-describedby={described} className={className} disabled={off} value={typeof value === "string" ? value : listText(value)}
          onChange={(event) => onChange(event.target.value)} onBlur={onCommit} onKeyDown={commitKeys} spellCheck={false} />
      )
    case "text":
      return (
        <textarea id={id} aria-describedby={described} disabled={off} rows={4} value={typeof value === "string" ? value : ""}
          onChange={(event) => onChange(event.target.value)} onBlur={onCommit} spellCheck={false}
          className={cn("w-full rounded-3xl border border-input bg-input/30 px-3 py-2 font-mono text-sm outline-none focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50 disabled:opacity-50", className)} />
      )
    default:
      return (
        <Input id={id} aria-describedby={described} className={cn(TIME_KEYS.has(entry.key) && "w-32 [color-scheme:dark]", className)} disabled={off} type={entry.secret ? "password" : TIME_KEYS.has(entry.key) ? "time" : "text"}
          autoComplete={entry.secret ? "new-password" : "off"} spellCheck={false} maxLength={entry.max || undefined}
          placeholder={entry.secret ? (entry.set ? "Set" : "Not set") : undefined}
          value={typeof value === "string" ? value : ""} onChange={(event) => onChange(event.target.value)} onBlur={onCommit} onKeyDown={commitKeys} />
      )
  }
}

/** What a form starts with for a setting. Secrets start empty. */
export function draftOf(entry: SettingEntry): unknown {
  if (entry.secret) return ""
  const value = settingValue(entry)
  if (entry.kind === "list") return listText(value)
  return value ?? (entry.kind === "bool" ? false : "")
}

/** A draft as the server takes it, or undefined when it can't be sent. */
export function valueOf(entry: SettingEntry, draft: unknown): unknown {
  if (entry.kind === "list") return typeof draft === "string" ? toList(draft) : draft
  if (entry.kind === "int") return typeof draft === "number" && Number.isFinite(draft) ? Math.round(draft) : undefined
  return draft
}

/** Label, description and control on one row (two for wide controls). */
export function SettingRow({ entry, control, wide, trailing }: { entry: SettingEntry; control: ReactNode; wide?: boolean; trailing?: ReactNode }) {
  const id = fieldId(entry.key)
  return (
    <div className={wide ? "grid gap-2" : "flex items-start justify-between gap-4"}>
      <div className="grid min-w-0 gap-0.5">
        <span className="flex flex-wrap items-center gap-2">
          <label id={`${id}-label`} htmlFor={id} className="text-sm font-medium">{entry.label}</label>
          {entry.locked && <Badge variant="outline">Set by environment</Badge>}
          {entry.pendingRestart && <Badge variant="outline" className="border-warning/50 text-warning">Restart needed</Badge>}
        </span>
        {entry.description && <span id={`${id}-hint`} className="text-xs text-muted-foreground">{entry.description}</span>}
      </div>
      <div className={cn("flex items-center gap-1", wide ? "w-full" : "shrink-0")}>
        {control}
        {/* The reset button's column, kept when there's nothing to reset so controls line up. */}
        {trailing || <span aria-hidden="true" className="size-8 shrink-0" />}
      </div>
    </div>
  )
}

interface LiveProps {
  entry: SettingEntry
  /** Stores a value; undefined goes back to the default. */
  save: (key: string, value: unknown) => void
  disabled?: boolean
}

const WIDE = new Set(["text", "list"])

/** A setting that saves itself. */
export function LiveSetting({ entry, save, disabled }: LiveProps) {
  const [draft, setDraft] = useState<unknown>(() => draftOf(entry))
  // The server's value wins whenever it changes, including its optimistic copy.
  const signature = JSON.stringify([entry.value, entry.source, entry.set, entry.locked])
  const [seen, setSeen] = useState(signature)
  if (seen !== signature) {
    setSeen(signature)
    setDraft(draftOf(entry))
  }
  const immediate = entry.kind === "bool" || entry.kind === "enum"
  const commit = () => {
    const before = draftOf(entry)
    if (draft === before) return
    const value = valueOf(entry, draft)
    if (value === undefined) { setDraft(before); return }
    if (entry.secret && value === "") return
    save(entry.key, value)
  }
  const canReset = entry.source === "stored" && !entry.locked && !disabled && !entry.secret
  const clearSecret = entry.secret && entry.set && entry.source === "stored" && !entry.locked && !disabled
  return (
    <SettingRow
      entry={entry}
      wide={WIDE.has(entry.kind) || (entry.kind === "string" && !entry.secret && (entry.max ?? 0) > 64)}
      control={
        <SettingInput entry={entry} value={draft} disabled={disabled}
          onChange={(value) => { setDraft(value); if (immediate) save(entry.key, value) }}
          onCommit={commit}
          className={(entry.kind === "string" && !TIME_KEYS.has(entry.key)) || entry.kind === "list" ? "w-full sm:w-72" : undefined} />
      }
      trailing={(canReset || clearSecret) && (
        <Button variant="ghost" size="icon-sm" onClick={() => save(entry.key, undefined)}
          aria-label={clearSecret ? `Clear ${entry.label}` : `Reset ${entry.label}`} title={clearSecret ? "Clear" : "Reset"}>
          <ArrowCounterClockwiseIcon aria-hidden="true" />
        </Button>
      )}
    />
  )
}

/** A titled group of settings. */
export function SettingGroup({ title, children, actions }: { title?: string; children: ReactNode; actions?: ReactNode }) {
  return (
    <section className="grid gap-4">
      {(title || actions) && (
        <div className="flex items-center justify-between gap-3">
          {title && <h3 className="font-heading text-lg">{title}</h3>}
          {actions}
        </div>
      )}
      <div className="grid gap-5">{children}</div>
    </section>
  )
}
