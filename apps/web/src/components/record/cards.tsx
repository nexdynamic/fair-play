/**
 * Track Record's cards: one renderer per kind the server sends. Each reads
 * its card's numbers, decides what's worth remarking on and draws it on LED
 * panels. Unknown kinds are skipped, so the server can add a story before
 * the app learns to tell it.
 */
import { cn } from "cn"
import type { ReactNode } from "react"
import { Art } from "@/components/library/parts"
import { DotBars, DotDays, DotField, DotHeart, DotMeter, DotRing, DotText, DotVenn, Waffle, grow } from "@/components/stats/dots"
import { lookFor, looksFor, type Look, type Palette, type Pattern } from "@/components/vibes/led"
import { sourceName } from "@/lib/format"
import type { RecordCard, RecordDeck } from "@/lib/api/types"
import { currentTerms } from "@/lib/instance"
import {
  WEEKDAYS, and, chooser, clock, count, dayOf, daysAndHours, duration, fraction, ledTime, ledName, longDay, longDuration,
  minutesSeconds, percent, periodWord, previousName, rangeLed, rangeTitle, read, shortDay, timeOf, versus, type Reader,
} from "./copy"
import { Axis, Body, Card, Cover, Label, Legend, Note, Ranked, Rise, Stat, Tally, Tile, Title } from "./parts"
import { STORY, storyLook, useTint, type Tint } from "./palette"

const P = STORY
/** The instance's word for the room ("office"). */
const room = () => currentTerms().room
const look = (pattern: Pattern, palette: Palette, seed = 7, bpm = 120): Look => ({ pattern, palette, seed, bpm })

/** Saturated colours for charts split into parts, where LED pastels blur together. */
const VIVID = ["#FF3B5C", "#FF9F1A", "#FFE03D", "#2EE57A", "#25B8FF", "#A35BFF", "#FF4FD8", "#9AA0A6"]

export const CHAPTER_NAMES: Record<string, string> = {
  get office() { return `The ${room()}` }, music: "The music", clock: "The clock", speakers: "Behind the speakers",
  people: "The people", you: "You", wrap: "Wrap",
}

interface Context {
  deck: RecordDeck
  d: Reader
  /** Picks among wordings, fixed for this deck and card. */
  say: <T>(...options: T[]) => T
  /** A cover's own colours, or the palette given until there are any. */
  tint: Tint
}

type Renderer = (c: Context) => ReactNode

/** Every image a card's data names. */
export function artIn(value: unknown, found: string[] = []): string[] {
  if (typeof value === "string") { if (value.startsWith("/api/art")) found.push(value) }
  else if (Array.isArray(value)) value.forEach((item) => artIn(item, found))
  else if (value && typeof value === "object") Object.values(value).forEach((item) => artIn(item, found))
  return found
}

function Drawn({ card, deck, render }: { card: RecordCard; deck: RecordDeck; render: Renderer }) {
  const tint = useTint(artIn(card.data).slice(0, 12))
  return render({ deck, d: read(card.data), say: chooser(deck.seed, card.kind), tint })
}

/** Draws a card, or null for a kind this app doesn't know. */
export function renderCard(card: RecordCard, deck: RecordDeck): ReactNode {
  const render = RENDERERS[card.kind]
  return render ? <Drawn card={card} deck={deck} render={render} /> : null
}

export const knownKind = (kind: string) => kind in RENDERERS

/** A short name for a card in the chapter list. */
export const CARD_NAMES: Record<string, string> = {
  cover: "Cover", airtime: "Airtime", opener: "First up", quiet: "Quiet", "top-artist": "Top artist", "top-track": "Top track",
  "top-albums": "Top albums", genres: "Genres", "one-and-done": "One and done", get discoveries() { return `New to the ${room()}` },
  "peak-hour": "Peak hour", "genre-clock": "Mood by hour", weekdays: "The week", "busiest-day": "Busiest day",
  loudest: "Loudest moment", "longest-run": "Longest run", "empty-room": "Empty room", finished: "Played to the end", "most-skipped": "Skips",
  vibes: "Vibes", origins: "Who chose", takeovers: "Takeovers", "on-repeat": "On repeat", comeback: "The comeback",
  "most-liked": "Most liked", sources: "Sources", library: "The library", listeners: "Listeners",
  "crowd-pleaser": "Crowd pleaser", trendsetter: "Trendsetter", twins: "Taste twins", coincidences: "Coincidences",
  badges: "Badges", you: "Your share", "you-quiet": "Listening in", "you-artist": "Your artist", "you-songs": "Your songs",
  "you-sound": "Your sound", "you-clock": "Your hours", "you-days": "Your days", "you-finds": "Your finds", "you-hearts": "Hearts",
  "you-skips": "Staying power", "you-twin": "Your taste twin", "you-change": "Then and now", "you-persona": "Who you are", wrap: "Wrap",
}

const track = (d: Reader) => ({ title: d.str("title") || "Untitled", artist: d.str("artist"), art: d.str("art") })

/** A number on an LED panel; big ones lose their thousands to fit. */
const ledNumber = (n: number) => (n >= 10000 ? `${Math.round(n / 1000)}K` : String(Math.round(n)))

/** The quieter LED width for a number: a two-digit number shouldn't fill the card. */
const ledWidth = (text: string) => `${Math.min(100, 20 + text.length * 14)}%`

/** Two tastes as circles sized to touch as much as they really share. */
function Venn({ d }: { d: Reader }) {
  const smaller = Math.min(d.num("onlyA"), d.num("onlyB")) + d.num("shared")
  const overlap = Math.min(0.75, 0.18 + (d.num("shared") / Math.max(1, smaller)) * 0.8)
  return (
    <>
      <div className="mt-6"><DotVenn a={P.rose.ink} b={P.cyan.ink} overlap={overlap} dim={P.cyan.dim} /></div>
      <div className="mt-2 flex justify-between gap-4 text-sm">
        <span className="truncate" style={{ color: P.rose.ink }}>{d.str("a")}</span>
        <span className="truncate text-right" style={{ color: P.cyan.ink }}>{d.str("b")}</span>
      </div>
    </>
  )
}

/** What two people have in common, in a sentence or two. */
function common(d: Reader) {
  const song = track(d.obj("song"))
  const songs = d.num("songs")
  const parts = [`${count(d.num("shared"), "artist")} in common${d.str("genre") ? `, ${d.str("genre")} most of all` : ""}.`]
  if (songs > 1) parts.push(`${songs} of the very same songs, ${song.title} among them.`)
  else if (songs === 1) parts.push(`Both picked ${song.title}.`)
  return parts.join(" ")
}

/** The artists that make the match, by their covers. */
function Shared({ d }: { d: Reader }) {
  const artists = d.list("artists")
  if (!artists.length) return null
  return (
    <ul className="mt-5 grid grid-cols-4 gap-3 border-t border-white/12 pt-5">
      {artists.map((artist, i) => (
        <li key={artist.str("name")} className="min-w-0 text-center">
          <Rise delay={1 + i * 0.08}>
            <Art src={artist.str("art") || undefined} title={artist.str("name")} className="mx-auto aspect-square w-full rounded-full text-xl" />
            <p className="mt-2 truncate text-xs text-white/75">{artist.str("name")}</p>
          </Rise>
        </li>
      ))}
    </ul>
  )
}

const PERSONAS: Record<string, { name: string; look: Look; why: (d: Reader) => string; also: (d: Reader) => string }> = {
  explorer: { name: "The Explorer", look: look("orbit", P.teal, 4, 100),
    why: (d) => `${d.num("artists")} artists in ${d.num("requests")} requests. You rarely go back the way you came.`, also: (d) => `${d.num("artists")} different artists` },
  loyalist: { name: "The Loyalist", look: look("swirl", P.violet, 8, 100),
    why: (d) => `${d.str("artist")}, ${d.num("plays")} times. You know what you like.`, also: (d) => `Always back to ${d.str("artist")}` },
  looper: { name: "The Repeater", look: look("ripple", P.coral, 5, 118),
    why: (d) => `${d.str("title")}, ${d.num("plays")} times. When it’s right, it’s right.`, also: (d) => `${d.str("title")} on repeat` },
  specialist: { name: "The Specialist", look: look("scan", P.lime, 12, 110),
    why: (d) => `${percent(d.num("share"))} ${d.str("genre")}. Others dabble.`, also: (d) => `${d.str("genre")} runs deep` },
  tastemaker: { name: "The Tastemaker", look: look("rain", P.gold, 9, 110),
    why: (d) => `${d.num("artists")} artists you played first were picked up by other people.`, also: (d) => `${count(d.num("artists"), "find")} caught on` },
  "crowd-pleaser": { name: "The Crowd Pleaser", look: look("pulse", P.rose, 6, 124),
    why: (d) => `${d.num("hearts")} hearts for your picks. The ${room()} is with you.`, also: (d) => `${count(d.num("hearts"), "heart")} from the ${room()}` },
  "early-bird": { name: "The Early Bird", look: look("wave", P.peach, 3, 90),
    why: (d) => `Your day’s music is half chosen by ${clock(Math.round(d.num("hour")))}.`, also: () => "Up and playing early" },
  closer: { name: "The Closer", look: look("bars", P.magenta, 15, 118),
    why: (d) => `Most of yours come after ${clock(Math.floor(d.num("hour")))}. You see the day out.`, also: () => "Sees the day out" },
  curator: { name: "The Curator", look: look("silk", P.cyan, 7, 100),
    why: (d) => `${duration(d.num("seconds"))} on vibes you put on. You set the scene and let it run.`, also: (d) => `${duration(d.num("seconds"))} of vibes` },
  "all-rounder": { name: "The All-Rounder", look: look("mosaic", P.chalk, 5, 110),
    why: () => "A bit of everything, at any hour. Impossible to pin down.", also: () => "" },
}

const RENDERERS: Record<string, Renderer> = {
  // ── The office ───────────────────────────────────────────────────────────
  cover: ({ deck, say }) => (
    <Card palette={P.gold} panel={look("rain", P.gold, deck.seed % 97, 124)} energy={0.7}>
      <Rise><Label className="text-white/80">Fair Play presents</Label></Rise>
      <div className="mt-auto mb-7"><DotText text={"TRACK\nRECORD"} ink={P.gold.ink} dim={P.gold.dim} pad={0} /></div>
      <Rise delay={0.9}>
        <Title className="text-[clamp(1.75rem,4cqh,2.25rem)]">{rangeTitle(deck.from, deck.to)}</Title>
        <Body>{say(
          `Everything the ${room()} played, counted.`,
          "What the speakers heard, and who to thank.",
          `The ${room()}, told in its music.`,
        )}</Body>
      </Rise>
    </Card>
  ),

  quiet: ({ deck, d }) => (
    <Card palette={P.chalk} panel={look("crystal", P.chalk, 3, 60)} energy={0.2}>
      <Label>{rangeTitle(deck.from, deck.to)}</Label>
      <div className="mt-auto mb-7 w-[70%]"><DotText text={"SHH"} ink={P.chalk.ink} dim={P.chalk.dim} /></div>
      <Rise delay={0.6}>
        <Title>Nothing played</Title>
        <Body>{d.num("failed") > 0 ? `${count(d.num("failed"), "track")} tried and couldn’t start.` : "The speakers had the day off."}</Body>
      </Rise>
    </Card>
  ),

  airtime: ({ d, deck, say }) => {
    const heard = d.num("heard")
    const hours = heard >= 3600
    const big = hours ? Math.round(heard / 3600) : Math.round(heard / 60)
    const played = d.num("played")
    let body: string
    if (heard >= 86400) {
      body = `${daysAndHours(heard).replace(/^./, (c) => c.toUpperCase())}, back to back.`
      if (played > heard * 1.1) body += ` Before skips it was ${duration(played)}.`
    } else {
      body = say(
        `${count(d.num("tracks"), "track")} from ${count(d.num("artists"), "artist")}.`,
        `That’s ${count(d.num("tracks"), "track")} and ${count(d.num("artists"), "different artist")}.`,
      )
    }
    const against = versus(heard, d.num("before"), previousName(deck.from, deck.to, deck.days))
    if (against) body += ` ${against}.`
    return (
      <Card palette={P.ice}>
        <Label>Total airtime</Label>
        <div className="mt-8" style={{ width: ledWidth(String(big)) }}><DotText text={String(big)} ink={P.ice.ink} dim={P.ice.dim} pad={0} /></div>
        <Rise delay={0.6}>
          <Title className="mt-5">{hours ? (big === 1 ? "hour" : "hours") : (big === 1 ? "minute" : "minutes")} of music</Title>
          <Body>{body}</Body>
        </Rise>
        <Rise delay={0.9} className="mt-auto grid grid-cols-3 gap-3 border-t border-white/12 pt-5">
          <Stat value={d.num("tracks").toLocaleString()} label="tracks" />
          <Stat value={d.num("artists").toLocaleString()} label="artists" />
          <Stat value={d.num("people").toLocaleString()} label={d.num("people") === 1 ? "person" : "people"} />
        </Rise>
      </Card>
    )
  },

  opener: ({ d, say }) => {
    const t = track(d.obj("track"))
    const at = d.num("at")
    const hour = Number(ledTime(at).slice(0, 2))
    const first = d.bool("everFirst")
    const lines = [`${t.artist}, ${longDay(dayOf(at))}.`]
    if (first) lines.push(`The first track the ${room()} ever played.`)
    if (d.str("person")) lines.push(`Requested by ${d.str("person")}.`)
    if (hour < 9) lines.push(say("Early start.", "Before the kettle’s boiled."))
    return (
      <Card palette={P.teal} panel={look("ripple", P.teal, 11, 70)}>
        <Label>{first ? "Where it all began" : "First up"}</Label>
        <div className="mt-auto mb-6 w-[70%]"><DotText text={ledTime(at)} ink={P.teal.ink} dim={P.teal.dim} pad={0} /></div>
        <Rise delay={0.7}>
          <Title>{first ? `It started with ${t.title}` : say(`${t.title} opened`, `${t.title} got things going`)}</Title>
          <Body>{lines.join(" ")}</Body>
        </Rise>
      </Card>
    )
  },

  // ── The music ────────────────────────────────────────────────────────────
  "top-artist": ({ d, say, tint }) => {
    const p = tint(d.str("art"), P.violet)
    const runners = d.list("runnersUp")
    const share = d.num("share")
    const plays = d.num("plays")
    const lead = runners[0] ? plays - runners[0].num("plays") : plays
    let body = `Roughly one in every ${Math.max(2, Math.round(1 / Math.max(share, 0.001)))} tracks.`
    if (share >= 0.15) body += say(` The ${room()} has a type.`, " Nobody’s surprised.")
    else if (runners[0] && lead <= plays * 0.1) body += ` ${runners[0].str("name")} was right behind.`
    const art = d.str("art")
    return (
      <Card palette={p} image={art || undefined}>
        <Label className="text-white/80">Top artist</Label>
        <Rise delay={0.15} className="mt-auto">
          <Title className="text-[clamp(2rem,5cqh,2.75rem)]">{d.str("name")}</Title>
          <div className="mt-4"><Tally value={plays} word={plays === 1 ? "play" : "plays"} palette={p} /></div>
          <Body className="mt-3">{body}</Body>
        </Rise>
        {runners.length > 0 && (
          <div className="mt-6">
            <Ranked palette={p} items={runners.map((r) => ({ name: r.str("name"), value: r.num("plays") }))} />
          </div>
        )}
      </Card>
    )
  },

  "top-track": ({ d, say, tint }) => {
    const p = tint(track(d.obj("track")).art, P.chalk)
    const t = track(d.obj("track"))
    const plays = d.num("plays")
    const requested = d.num("requested")
    let body = `${t.artist}. ${requested >= plays ? `Requested ${plays} times.` : `Played ${plays} times.`}`
    if (plays >= 5) body += say(" Someone really means it.", " It earned its place.", " Fair play.")
    return (
      <Card palette={p}>
        <Label>{say("Track of the moment", "The one on repeat")}</Label>
        <Rise delay={0.1} className="mt-5"><Cover src={t.art} title={t.title} className="w-[min(62%,40cqh)] -rotate-3" /></Rise>
        <Rise delay={0.3} className="mt-6">
          <Title className="line-clamp-3">{t.title}</Title>
          <Body className="mt-1.5">{body}</Body>
        </Rise>
        <div className="mt-auto pt-4">
          <Ranked palette={p} items={d.list("runnersUp").map((r) => {
            const rt = track(r.obj("track"))
            return { name: rt.title, sub: rt.artist, value: r.num("plays"), art: rt.art }
          })} />
        </div>
      </Card>
    )
  },

  "top-albums": ({ d, say, tint }) => {
    const p = tint(d.list("albums")[0]?.str("art"), P.peach)
    const albums = d.list("albums")
    return (
      <Card palette={p}>
        <Label>Top albums</Label>
        <Title className="mt-2">{say(`Start to finish, mostly ${albums[0].str("title")}`, `${albums[0].str("title")}, front to back`)}</Title>
        <ul className="mt-auto grid grid-cols-2 gap-x-4 gap-y-4 pt-4">
          {albums.map((a, i) => (
            <li key={`${a.str("title")}-${i}`} className="min-w-0">
              <Rise delay={0.08 * i}>
                <Art src={a.str("art") || undefined} title={a.str("title")} className="aspect-square w-full rounded-xl text-4xl shadow-[0_16px_32px_-14px_rgb(0_0_0/0.9)]" />
                <p className="mt-2 truncate font-medium">{a.str("title")}</p>
                <p className="truncate text-sm text-white/75">{a.str("artist")}, {count(a.num("plays"), "play")}</p>
              </Rise>
            </li>
          ))}
        </ul>
      </Card>
    )
  },

  genres: ({ d, say }) => {
    const parts = d.list("parts").map((p, i) => ({ label: p.str("name"), value: p.num("share"), color: VIVID[i % VIVID.length] }))
    if (d.num("rest") > 0.005) parts.push({ label: "Everything else", value: d.num("rest"), color: P.chalk.dim })
    const [top, second] = parts
    let title: string
    if (top.value < 0.12) title = say(`No single sound. ${parts.length} genres in the mix`, "A bit of everything")
    else if (top.value >= 0.3 || !second) title = `Mostly ${top.label}`
    else title = say(`Mostly ${top.label}, secretly ${second.label}`, `${top.label} first, ${second.label} close behind`)
    return (
      <Card palette={P.chalk}>
        <Label>Genre mix</Label>
        <Title className="mt-2">{title}</Title>
        <div className="mx-auto my-auto w-[min(72%,38cqh)] py-4"><Waffle parts={parts.map((p) => ({ value: p.value, color: p.color }))} dim={P.chalk.dim} /></div>
        <Rise delay={1}><Legend items={parts.map((p) => ({ label: p.label, value: percent(p.value), color: p.color }))} /></Rise>
      </Card>
    )
  },

  "one-and-done": ({ d, say }) => {
    const artists = d.num("artists")
    const once = d.num("once")
    const share = once / Math.max(1, artists)
    const side = Math.ceil(Math.sqrt(artists))
    const back = artists - once
    return (
      <Card palette={P.gold}>
        <Label>One and done</Label>
        <div className="mx-auto mt-6 w-[min(86%,46cqh)]">
          <DotField cols={side} rows={side} ink={P.gold.ink} dim={P.gold.dim}
            at={(col, row, t) => {
              const i = row * side + col
              if (i >= artists || i / artists > grow(t, 0.2, 1.6)) return 0
              return i < back ? 2 : 1
            }} />
        </div>
        <Rise delay={1.2} className="mt-auto">
          <Title><span className="tabular-nums">{once.toLocaleString()}</span> of {artists.toLocaleString()} artists got one play</Title>
          <Body>{fraction(share)} never came back. {say("The bright ones did.", "The lit ones got another go.")}</Body>
        </Rise>
      </Card>
    )
  },

  discoveries: ({ d, say, tint }) => {
    const p = tint(d.strings("art")[0], P.cyan)
    const finders = d.list("finders")
    const n = d.num("count")
    const finderLine = finders.map((f, i) => i === 0 ? `${f.str("name")} found ${f.num("count")} of them.` : `${f.str("name")} found ${f.num("count")}.`).join(" ")
    return (
      <Card palette={p}>
        <Label>New to the {room()}</Label>
        <div className="mt-6 grid grid-cols-3 gap-2">
          {d.strings("art").slice(0, 9).map((src, i) => (
            <Rise key={src} delay={0.05 * i}><Art src={src} title="" className="aspect-square w-full rounded-lg" /></Rise>
          ))}
        </div>
        <div className="mt-auto pt-4" style={{ width: ledWidth(String(n)) }}><DotText text={String(n)} ink={p.ink} dim={p.dim} pad={0} delay={0.5} /></div>
        <Rise delay={1}>
          <Title className="mt-4">{n === 1 ? "artist" : "artists"} played here for the first time</Title>
          <Body>{finderLine || say("Fresh ears.", "New blood.")}</Body>
        </Rise>
      </Card>
    )
  },

  // ── The clock ────────────────────────────────────────────────────────────
  "peak-hour": ({ d, say }) => {
    const hours = d.numbers("hours")
    const from = d.num("from")
    const peak = d.num("peak")
    const labels = hours.map((_, i) => {
      const h = from + i
      return String(h > 12 ? h - 12 : h)
    })
    let body: string
    if (d.has("quiet") && d.num("quietPlays") < d.num("peakPlays") * 0.45) {
      const quiet = d.num("quiet")
      body = `${quiet === 12 || quiet === 13 ? say("Then lunch hits.", "Then everyone goes for lunch.") : `Then ${clock(quiet)} goes quiet.`} ${clock(quiet).replace(/^./, (c) => c.toUpperCase())} is the quietest hour, ${count(d.num("quietPlays"), "track")}.`
    } else {
      body = say("The rest of the day keeps pace.", "Steady either side of it.")
    }
    const slot = d.obj("quietSlot")
    return (
      <Card palette={P.sky}>
        <Label>The {room()} clock</Label>
        <Title className="mt-2">{clock(peak).replace(/^./, (c) => c.toUpperCase())} is peak hour</Title>
        <Body>{body}</Body>
        <div className="mt-auto pt-4">
          <DotBars values={hours} rows={26} bar={3} ink={P.sky.ink} dim={P.sky.dim} accent="#ffffff" highlight={[peak - from]} />
          <Axis labels={labels} highlight={[peak - from]} />
        </div>
        {d.has("quietSlot") && (
          <Rise delay={1} className="mt-5"><Note>{slot.num("plays")
            ? `Quietest slot of the week: ${WEEKDAYS[slot.num("weekday") - 1]}s at ${clock(slot.num("hour"))}, ${count(slot.num("plays"), "track")}.`
            : `${WEEKDAYS[slot.num("weekday") - 1]}s at ${clock(slot.num("hour"))} stayed silent every week.`}</Note></Rise>
        )}
      </Card>
    )
  },

  "genre-clock": ({ d }) => {
    const hours = d.list("hours")
    const morning = hours.filter((h) => h.num("hour") < 12).sort((a, b) => b.num("plays") - a.num("plays"))[0]
    const afternoon = hours.filter((h) => h.num("hour") >= 13).sort((a, b) => b.num("plays") - a.num("plays"))[0]
    let title: string
    if (morning && afternoon && morning.str("genre") !== afternoon.str("genre")) {
      title = `Mornings are ${morning.str("genre")}. ${clock(afternoon.num("hour")).replace(/^./, (c) => c.toUpperCase())} is ${afternoon.str("genre")}.`
    } else {
      const top = morning ?? afternoon ?? hours[0]
      title = `${top.str("genre")} sets the tone at ${clock(top.num("hour"))}`
    }
    const colours = hours.map((h) => lookFor(h.str("genre")).palette.ink)
    const legend = [...new Map(hours.map((h) => [h.str("genre"), h])).values()].slice(0, 6)
    return (
      <Card palette={P.chalk}>
        <Label>Mood by hour</Label>
        <Title className="mt-2">{title}</Title>
        <div className="mt-auto pt-4">
          <DotBars values={hours.map((h) => h.num("plays"))} rows={24} bar={3} ink={P.chalk.ink} dim={P.chalk.dim} colors={colours} />
          <Axis labels={hours.map((h) => { const n = h.num("hour"); return String(n > 12 ? n - 12 : n) })} />
        </div>
        <Rise delay={0.9} className="mt-5">
          <Legend items={legend.map((h) => ({ label: h.str("genre"), value: clock(h.num("hour")), color: lookFor(h.str("genre")).palette.ink }))} />
        </Rise>
      </Card>
    )
  },

  weekdays: ({ d, say }) => {
    const counts = d.numbers("counts")
    const top = d.num("top")
    const bottom = d.num("bottom")
    const lift = Math.round(d.num("lift") * 100)
    const days = d.bool("weekend") ? 7 : 5
    const label = top === 4 ? "Friday energy" : top === 0 ? say("Monday, full steam", "Monday energy") : `${WEEKDAYS[top]} energy`
    return (
      <Card palette={P.coral}>
        <Label className="text-white/80">{label}</Label>
        <div className="mt-6 w-[min(64%,40cqh)]"><DotText text={`+${lift}%`} ink={P.coral.ink} dim={P.coral.dim} pad={0} /></div>
        <Rise delay={0.6}>
          <Body>{WEEKDAYS[top]}s play {lift}% more than {WEEKDAYS[bottom]}s. {say(`${WEEKDAYS[bottom]} is the quiet one.`, `Go easy on ${WEEKDAYS[bottom]}.`)}</Body>
        </Rise>
        <div className="mt-auto pt-4">
          <DotBars values={counts.slice(0, days)} rows={24} bar={5} gap={2} ink={P.coral.ink} dim={P.coral.dim} accent="#ffffff" highlight={[top]} />
          <Axis labels={WEEKDAYS.slice(0, days).map((w) => w.slice(0, 3))} highlight={[top]} />
        </div>
      </Card>
    )
  },

  "busiest-day": ({ d, say }) => {
    const ratio = d.num("ratio")
    let remark = ""
    if (ratio >= 1.8) remark = say(" Did anyone do any work?", " Productivity: questionable.")
    else if (ratio >= 1.4) remark = say(" A busy one.", " The speakers earned their keep.")
    return (
      <Card palette={P.gold} panel={look("pulse", P.gold, 2, 126)} energy={0.4}>
        <Label className="text-white/80">Busiest day</Label>
        <div className="mt-auto mb-7"><DotText text={ledNumber(d.num("plays"))} ink={P.gold.ink} dim={P.gold.dim} /></div>
        <Rise delay={0.8}>
          <Title>{longDay(d.str("day"))}</Title>
          <Body>{count(d.num("plays"), "track")}. A normal day is about {d.num("typical")}.{remark}</Body>
        </Rise>
      </Card>
    )
  },

  loudest: ({ d, tint }) => {
    const p = tint(track(d.obj("track")).art, P.rose)
    const t = track(d.obj("track"))
    const volume = Math.round(d.num("volume"))
    const at = d.num("at")
    const by = d.str("by")
    const requester = d.str("requestedBy")
    let who = ""
    if (by && by === requester) who = ` ${by} requested it and turned it up.`
    else if (by && requester) who = ` ${requester} requested it. ${by} turned it up.`
    else if (by) who = ` ${by} turned it up.`
    const level = volume / 100 * 30
    return (
      <Card palette={p} image={t.art || undefined}>
        <Label className="text-white/80">Loudest moment</Label>
        {!t.art && <div className="my-auto" style={{ width: ledWidth(`${volume}%`) }}><DotText text={`${volume}%`} ink={p.ink} dim={p.dim} pad={0} /></div>}
        <div className={t.art ? "mt-auto" : undefined}>
          <DotField cols={30} rows={3} ink="#fff" dim={p.dim}
            at={(col, row, time) => {
              const lit = level * grow(time, 0.3, 1.2) + Math.sin(time * 9 + row) * 0.6
              if (col >= lit) return 0
              return col < 18 ? "#9EE0A8" : col < 24 ? "#F2C46B" : "#FF6B5A"
            }} />
          <div className="mt-2 flex justify-between text-xs text-white/50"><span>0</span><span>{volume}%</span><span>100</span></div>
        </div>
        <Rise delay={0.8} className="mt-6">
          <Title className="line-clamp-3">{t.title}, at {volume}%</Title>
          <Body>{t.artist}, {timeOf(at)} on {longDay(dayOf(at))}.{who}</Body>
        </Rise>
      </Card>
    )
  },

  "longest-run": ({ d, say }) => {
    const timeline = d.list("timeline")
    return (
      <Card palette={P.lime}>
        <Label>Longest run without silence</Label>
        <Title className="mt-2">{longDuration(d.num("seconds"))}</Title>
        <Body>{longDay(dayOf(d.num("start")))}, {timeOf(d.num("start"))} to {timeOf(d.num("end"))}. {count(d.num("tracks"), "track")}, {say("not one gap.", "no breathers.")}</Body>
        <div className="mt-auto pt-4">
          <div className="grid grid-cols-[3rem_minmax(0,1fr)] items-center gap-x-2 gap-y-2.5">
            {timeline.map((row, i) => {
              const slots = row.str("slots")
              const run = row.bool("run")
              return (
                <div key={row.str("day")} className="contents">
                  <span className={cn("truncate text-xs", run ? "text-white" : "text-white/65")}>{shortDay(row.str("day"))}</span>
                  <DotField cols={30} rows={2} ink={P.lime.ink} dim={P.lime.dim} glow={run}
                    at={(col, _row, t) => {
                      if (col / 30 > grow(t, 0.2 + i * 0.12, 1.2)) return 0
                      if (slots[col * 2] !== "1" && slots[col * 2 + 1] !== "1") return 0
                      return run ? "#ffffff" : 1
                    }} />
                </div>
              )
            })}
          </div>
          <div className="mt-2 ml-[3.5rem] flex justify-between text-xs text-white/65"><span>8am</span><span>1pm</span><span>6pm</span></div>
        </div>
      </Card>
    )
  },

  "empty-room": ({ d, say }) => {
    const hours = Math.max(1, Math.round(d.num("seconds") / 3600))
    const start = d.num("start")
    const what = d.str("vibe") ? `, ${d.str("vibe")} still going` : d.str("artist") ? `, mostly to ${d.str("artist")}` : ""
    return (
      <Card palette={P.sky} panel={look("crystal", P.sky, 41, 40)} energy={0.12}>
        <Label className="text-white/80">{say("After everyone left", "Nobody home")}</Label>
        <div className="mt-auto mb-7" style={{ width: ledWidth(`${hours}H`) }}><DotText text={`${hours}H`} ink={P.sky.ink} dim={P.sky.dim} pad={0} /></div>
        <Rise delay={0.7}>
          <Title>played to an empty {room()}</Title>
          <Body>{longDuration(d.num("longest"))} of it on {longDay(dayOf(start))}, from {timeOf(start)}{what}.</Body>
        </Rise>
        <Rise delay={1} className="mt-6"><Note>Left out of every other number here.</Note></Rise>
      </Card>
    )
  },

  // ── Behind the speakers ──────────────────────────────────────────────────
  finished: ({ d, say }) => {
    const share = d.num("share")
    let title: string
    if (share >= 0.9) title = say("Almost everything played to the end", "Nearly nothing got cut short")
    else if (share >= 0.5) title = `${fraction(share)} tracks made it all the way`
    else title = say("Most tracks never made it to the end", `A restless ${room()}`)
    return (
      <Card palette={P.teal}>
        <Label>Played to the end</Label>
        <div className="relative mx-auto mt-8 w-[min(80%,42cqh)]">
          <DotRing share={share} ink={P.teal.ink} dim={P.teal.dim} />
          <div className="absolute inset-0 grid place-items-center"><span className="font-heading text-[clamp(2.5rem,8cqh,3.75rem)] tabular-nums">{percent(share)}</span></div>
        </div>
        <Rise delay={1} className="mt-auto">
          <Title>{title}</Title>
          <Body>Average listen: {minutesSeconds(d.num("averageListen"))}.</Body>
        </Rise>
      </Card>
    )
  },

  "most-skipped": ({ d, say, tint }) => {
    const p = tint(track(d.obj("track").obj("track")).art, P.magenta)
    const top = d.obj("track")
    const skipper = d.obj("skipper")
    const t = track(top.obj("track"))
    const hasTrack = d.has("track")
    return (
      <Card palette={p}>
        <Label>Most skipped</Label>
        {hasTrack ? (
          <>
            <Rise delay={0.1} className="relative mt-6 h-[30cqh]">
              <Cover src={t.art} title={t.title} className="absolute top-0 left-[6%] w-[min(58%,28cqh)] -rotate-6 opacity-40 grayscale" />
              <Cover src={t.art} title={t.title} className="absolute top-3 right-[6%] w-[min(58%,28cqh)] rotate-3" />
            </Rise>
            <Rise delay={0.35}>
              <Title className="line-clamp-2">{t.title}</Title>
              <Body>
                Skipped {top.num("skips")} times, on average {minutesSeconds(top.num("after"))} in.
                {top.num("requested") > top.num("skips") ? ` Requested ${top.num("requested")} times. ${say("Someone keeps trying.", "Persistence noted.")}` : ""}
              </Body>
            </Rise>
          </>
        ) : (
          <>
            <div className="my-auto"><DotText text={String(d.num("skips"))} ink={p.ink} dim={p.dim} /></div>
            <Rise delay={0.35} className="mb-6">
              <Title>{d.num("share") < 0.02 ? say("Hardly anything got skipped", `A patient ${room()}`) : `${count(d.num("skips"), "skip")}, spread around`}</Title>
            </Rise>
          </>
        )}
        <Rise delay={0.6} className="mt-auto grid grid-cols-2 gap-3 border-t border-white/12 pt-5">
          <Stat value={percent(d.num("share"))} label="of tracks skipped" />
          {d.has("skipper") ? <Stat value={skipper.str("name")} label={`most skips, ${skipper.num("skips")}`} /> : <Stat value={d.num("skips")} label="skips" />}
        </Rise>
      </Card>
    )
  },

  vibes: ({ d }) => {
    const vibes = d.list("vibes")
    const curator = d.obj("curator")
    return (
      <Card palette={P.chalk}>
        <Label>Vibes</Label>
        <Title className="mt-2">{duration(d.num("seconds"))} on vibes</Title>
        <Body className="mt-1.5">
          {vibes[0] && `${vibes[0].str("name")} kept the ${room()} going for ${duration(vibes[0].num("seconds"))} of them.`}
          {d.has("curator") && ` ${curator.str("name")} picked the most.`}
        </Body>
        <div className="mt-6 grid flex-1 grid-cols-2 gap-3" style={{ gridAutoRows: "minmax(0, 1fr)" }}>
          {vibes.map((v, i) => (
            <Rise key={v.str("name")} delay={0.2 + i * 0.08} className={cn("min-h-0", vibes.length % 2 === 1 && i === 0 && "col-span-2")}>
              <Tile look={lookFor(v.str("name") === currentTerms().mix ? "mix" : v.str("name"))}>
                <p className="line-clamp-2 font-heading text-xl leading-tight">{v.str("name")}</p>
                <p className="text-sm text-white/70">{duration(v.num("seconds"))}</p>
              </Tile>
            </Rise>
          ))}
        </div>
      </Card>
    )
  },

  origins: ({ d, say }) => {
    const names: Record<string, string> = { request: "Requests", vibe: "Vibes", autoplay: "Radio", outside: "From outside" }
    const colours: Record<string, string> = { request: "#ffffff", vibe: VIVID[4], autoplay: VIVID[1], outside: VIVID[6] }
    const parts = d.list("parts").map((p) => ({ origin: p.str("origin"), share: p.num("share") }))
    const unpicked = parts.filter((p) => p.origin === "autoplay" || p.origin === "outside").reduce((sum, p) => sum + p.share, 0)
    const requests = parts.find((p) => p.origin === "request")?.share ?? 0
    const title = unpicked >= 0.05 ? `Nobody picked ${percent(unpicked)} of it` : say(`${percent(requests)} of it was asked for`, `Requests ran ${percent(requests)} of the show`)
    return (
      <Card palette={P.sky}>
        <Label>Who chose the music</Label>
        <Title className="mt-2">{title}</Title>
        {d.has("autoplayHour") && <Body>Radio filled the gaps when the queue ran dry. Mostly after {clock(d.num("autoplayHour"))}.</Body>}
        <div className="mt-auto pt-4"><Waffle parts={parts.map((p) => ({ value: p.share, color: colours[p.origin] ?? "#fff" }))} cols={20} rows={10} dim={P.sky.dim} /></div>
        <Rise delay={1} className="mt-5"><Legend items={parts.map((p) => ({ label: names[p.origin] ?? p.origin, value: percent(p.share), color: colours[p.origin] ?? "#fff" }))} /></Rise>
      </Card>
    )
  },

  takeovers: ({ d, say }) => {
    const n = d.num("count")
    return (
      <Card palette={P.magenta} panel={look("checker", P.magenta, 9, 118)} energy={0.55}>
        <Label className="text-white/80">Speaker takeovers</Label>
        <div className="mt-auto mb-7" style={{ width: ledWidth(String(n)) }}><DotText text={String(n)} ink={P.magenta.ink} dim={P.magenta.dim} pad={0} /></div>
        <Rise delay={0.7}>
          <Title>{n === 1 ? "time" : "times"} someone played from outside Fair Play</Title>
          <Body>
            {d.num("seconds") > 0 ? `${duration(d.num("seconds"))} of music.` : say("Fair Play got it back.", "Order was restored.")}
            {d.has("weekday") && ` ${WEEKDAYS[d.num("weekday")]}s, mostly.`}
          </Body>
        </Rise>
      </Card>
    )
  },

  "on-repeat": ({ d, say, tint }) => {
    const p = tint(track(d.obj("track")).art, P.coral)
    const t = track(d.obj("track"))
    return (
      <Card palette={p}>
        <Label>On repeat</Label>
        <Rise delay={0.1} className="mt-4 flex items-end gap-4">
          <Art src={t.art || undefined} title={t.title} className="size-28 rounded-xl shadow-[0_20px_40px_-16px_rgb(0_0_0/0.9)]" />
          <div className="grid min-w-0 gap-1 pb-1">
            <p className="line-clamp-2 font-heading text-2xl leading-tight">{t.title}</p>
            <p className="truncate text-sm text-white/75">{t.artist}</p>
          </div>
        </Rise>
        <div className="my-auto" style={{ width: ledWidth(`${d.num("days")}X`) }}><DotText text={`${d.num("days")}X`} ink={p.ink} dim={p.dim} pad={0} delay={0.4} /></div>
        <Rise delay={0.6}>
          <Title>{d.num("days")} days running</Title>
          <Body>{shortDay(d.str("from"))} to {shortDay(d.str("to"))}. {say("Nobody complained.", "No objections were raised.", "It grew on people.")}</Body>
        </Rise>
      </Card>
    )
  },

  comeback: ({ d, say, tint }) => {
    const p = tint(track(d.obj("track")).art, P.coral)
    const t = track(d.obj("track"))
    const days = d.num("days")
    const by = d.str("by")
    const when = shortDay(dayOf(d.num("at")))
    const body = d.bool("everFirst")
      ? `The ${room()}’s first ever track, ${by ? `requested again by ${by}` : "back again"} on ${when}.`
      : `${t.artist}. ${by ? `${by} brought it back` : "Back"} on ${when}. ${say("Welcome home.", "Missed it?")}`
    return (
      <Card palette={p} image={t.art || undefined}>
        <Label className="text-white/80">The comeback</Label>
        <div className="mt-auto" style={{ width: ledWidth(`${days}D`) }}><DotText text={`${days}D`} ink={p.ink} dim={p.dim} pad={0} /></div>
        <Rise delay={0.6} className="mt-4">
          <Title>{t.title} came back after {count(days, "day")}</Title>
          <Body>{body}</Body>
        </Rise>
      </Card>
    )
  },

  "most-liked": ({ d, tint }) => {
    const p = tint(track(d.obj("track")).art, P.rose)
    const t = track(d.obj("track"))
    return (
      <Card palette={p}>
        <Label>Most liked</Label>
        <Rise delay={0.1} className="mt-5"><Cover src={t.art} title={t.title} className="w-[min(54%,32cqh)]" /></Rise>
        <Rise delay={0.25} className="mt-5">
          <Title className="line-clamp-3">{t.title}, {count(d.num("likes"), "heart")}</Title>
          <Body className="mt-1">{t.artist}</Body>
        </Rise>
        <div className="mt-5">
          <Ranked palette={p} items={d.list("runnersUp").map((r) => {
            const rt = track(r.obj("track"))
            return { name: rt.title, sub: rt.artist, value: r.num("likes"), art: rt.art }
          })} />
        </div>
        {d.num("unliked") > 0 && (
          <Rise delay={0.7} className="mt-auto pt-4"><Note>{count(d.num("unliked"), "like was", "likes were")} taken back.</Note></Rise>
        )}
      </Card>
    )
  },

  sources: ({ d, say }) => {
    const parts = d.list("parts").map((p, i) => ({ service: p.str("service"), share: p.num("share"), color: VIVID[[4, 1, 3, 6][i] ?? 7] }))
    const close = parts.length > 1 && parts[0].share - parts[1].share < 0.1
    const name = parts[0] ? sourceName(parts[0].service) : ""
    const failedMost = d.obj("failedMost")
    return (
      <Card palette={P.chalk}>
        <Label>Where it came from</Label>
        <Title className="mt-2">{close ? `${name}, by a nose` : say(`Mostly ${name}`, `${name} did the heavy lifting`)}</Title>
        <div className="mx-auto my-auto w-[min(70%,36cqh)] py-4"><Waffle parts={parts.map((p) => ({ value: p.share, color: p.color }))} dim={P.chalk.dim} /></div>
        <Rise delay={1}>
          <Legend items={parts.map((p) => ({ label: sourceName(p.service), value: percent(p.share), color: p.color, icon: p.service }))} />
          {d.num("failed") > 0 && (
            <Note className="mt-4">
              {count(d.num("failed"), "track")} refused to play.
              {failedMost.num("count") > 1 && failedMost.str("service") !== "unknown" && ` ${failedMost.num("count")} of them were ${sourceName(failedMost.str("service"))}’s.`}
            </Note>
          )}
        </Rise>
      </Card>
    )
  },

  library: ({ d, say }) => {
    const series = d.numbers("series")
    const adder = d.obj("topAdder")
    const growth = d.num("before") > 0 ? d.num("added") / d.num("before") : 0
    return (
      <Card palette={P.moss}>
        <Label>The library</Label>
        <Title className="mt-2">Grew by {count(d.num("added"), "track")}</Title>
        <Body>
          {d.has("topAdder") && `${adder.str("name")} added ${adder.num("count") === d.num("added") ? "every one" : `${adder.num("count")} of them`}.`}
          {growth >= 9 ? ` It started with ${count(d.num("before"), "track")}.`
            : growth >= 2 ? ` ${Math.round(growth + 1)} times the size it was.`
            : growth >= 1 ? ` ${say("It more than doubled.", "Twice the size it was, and then some.")}`
            : ` ${d.num("size").toLocaleString()} tracks now.`}
        </Body>
        <div className="my-auto" style={{ width: ledWidth(`+${d.num("added")}`) }}>
          <DotText text={`+${d.num("added")}`} ink={P.moss.ink} dim={P.moss.dim} pad={0} />
        </div>
        <div className="pt-4">
          <DotBars values={series} rows={16} bar={series.length > 20 ? 1 : 2} gap={1} ink={P.moss.ink} dim={P.moss.dim} accent="#ffffff" highlight={[series.length - 1]} />
        </div>
      </Card>
    )
  },

  // ── The people ───────────────────────────────────────────────────────────
  listeners: ({ d }) => {
    const people = d.list("listeners")
    const kinds: Record<string, { what: string; detail: (p: Reader) => string; look: Look }> = {
      explorer: { what: "The explorer", look: look("orbit", P.teal, 4),
        detail: (p) => `${p.num("artists")} artists in ${p.num("requests")} requests. Nobody digs deeper.` },
      devotee: { what: "The devotee", look: look("swirl", P.violet, 8, 112),
        detail: (p) => p.num("officePlays") === p.num("plays")
          ? `Every one of the ${room()}’s ${p.num("plays")} ${p.str("artist")} plays.`
          : `${p.num("plays")} of the ${room()}’s ${p.num("officePlays")} ${p.str("artist")} plays.` },
      specialist: { what: `Head of ${people.find((p) => p.str("kind") === "specialist")?.str("artist") ?? ""}`, look: look("wave", P.magenta, 13),
        detail: (p) => `${count(p.num("plays"), "play")}. Nobody else asked for one.` },
    }
    return (
      <Card palette={P.chalk}>
        <Label>{people.length === 3 ? "Three" : "Two"} kinds of listener</Label>
        <div className="mt-6 grid flex-1 gap-3" style={{ gridTemplateRows: `repeat(${people.length}, minmax(0, 1fr))` }}>
          {people.map((person, i) => {
            const kind = kinds[person.str("kind")]
            if (!kind) return null
            return (
              <Rise key={person.str("kind")} delay={0.1 + i * 0.12} className="min-h-0">
                <Tile look={kind.look} cols={30} className="p-4">
                  <p className="truncate text-sm text-white/70">{kind.what}</p>
                  <p className="truncate font-heading text-[1.75rem] leading-tight">{person.str("name")}</p>
                  <p className="mt-1 line-clamp-2 text-sm text-white/80">{kind.detail(person)}</p>
                </Tile>
              </Rise>
            )
          })}
        </div>
      </Card>
    )
  },

  "crowd-pleaser": ({ d, say, tint }) => {
    const p = tint(d.strings("art")[0], P.peach)
    const t = d.has("track") ? track(d.obj("track")) : null
    return (
      <Card palette={p}>
        <Label>Crowd pleaser</Label>
        <div className="mt-5 grid grid-cols-2 gap-2">
          {d.strings("art").slice(0, 4).map((src, i) => (
            <Rise key={src} delay={0.06 * i}><Art src={src} title="" className="aspect-square w-full rounded-xl" /></Rise>
          ))}
        </div>
        <Rise delay={0.4} className="mt-auto pt-4">
          <Title className="text-[clamp(2.25rem,6cqh,3rem)]">{d.str("name")}</Title>
          <Body>
            {count(d.num("likes"), "heart")} from {count(d.num("requests"), "request")}, the best hit rate in the {room()}.
            {t && ` ${t.title} ${say("did the heavy lifting.", "carried it.")}`}
          </Body>
        </Rise>
      </Card>
    )
  },

  trendsetter: ({ d, say }) => {
    const followers = d.list("followers")
    const start = d.num("at")
    const end = Math.max(start + 86400, ...followers.map((f) => f.num("at")))
    const span = Math.ceil((end - start) / 86400)
    const rows = [{ name: d.str("name"), at: start, leader: true }, ...followers.map((f) => ({ name: f.str("name"), at: f.num("at"), leader: false }))]
    return (
      <Card palette={P.violet}>
        <Label>Trendsetter</Label>
        <Title className="mt-2">{d.str("name")} played {d.str("artist")} first</Title>
        <Body>{shortDay(dayOf(start))}. Within {span <= 7 ? say("a week", `${span} days`) : `${span} days`}, {followers.length} other people were asking for them too.</Body>
        <div className="mt-auto pt-4">
          <div className="grid grid-cols-[4.5rem_minmax(0,1fr)] items-center gap-x-3 gap-y-3">
            {rows.map((row, i) => {
              const col = Math.round(((row.at - start) / (end - start)) * 20)
              return (
                <div key={`${row.name}-${i}`} className="contents">
                  <span className={cn("truncate text-sm", row.leader ? "text-white" : "text-white/70")}>{row.name}</span>
                  <DotField cols={21} rows={1} ink={P.violet.ink} dim={P.violet.dim}
                    at={(c, _r, t) => {
                      if (c < col || c / 21 > grow(t, 0.3 + i * 0.15, 1.2)) return 0
                      if (c === col) return row.leader ? "#ffffff" : 2
                      return 1
                    }} />
                </div>
              )
            })}
          </div>
          <div className="mt-2 ml-[5.25rem] flex justify-between text-xs text-white/65"><span>{shortDay(dayOf(start))}</span><span>{shortDay(dayOf(end))}</span></div>
        </div>
      </Card>
    )
  },

  twins: ({ d, say, tint }) => {
    const p = tint(d.list("artists")[0]?.str("art"), P.cyan)
    const apart = d.obj("apart")
    return (
      <Card palette={p}>
        <Label>Taste twins</Label>
        <Venn d={d} />
        <Rise delay={0.9} className="mt-auto pt-4">
          <Title>{and([d.str("a"), d.str("b")])}</Title>
          <Body>
            {common(d)} {say(`The closest match in the ${room()}.`, "Separated at birth, possibly.")}
            {d.has("apart") && ` Meanwhile ${apart.str("a")} and ${apart.str("b")} share nothing at all.`}
          </Body>
        </Rise>
        <Shared d={d} />
      </Card>
    )
  },

  coincidences: ({ d, say, tint }) => {
    const p = tint(track(d.list("items")[0]?.obj("track") ?? d).art, P.ice)
    const items = d.list("items")
    const lines = items.map((item) => {
      const t = track(item.obj("track"))
      switch (item.str("kind")) {
        case "jinx": {
          const minutes = item.num("minutes")
          return { name: "Jinx", line: `${item.str("a")} and ${item.str("b")} both asked for ${t.title}, ${minutes < 1 ? "within the same minute" : `${count(minutes, "minute")} apart`}.`, art: t.art }
        }
        case "relay":
          return { name: "Relay", line: `${and(item.strings("people"))} played ${item.str("artist")} back to back${item.strings("people").length > 2 ? " to back" : ""}. Nobody planned it.`, art: item.str("art") }
        case "echo":
          return { name: "Echo", line: `${t.title} came round again exactly a week later, to the hour.`, art: t.art }
        default:
          return null
      }
    }).filter((line) => line !== null)
    return (
      <Card palette={p} panel={look("scan", p, 17, 100)} led="band" energy={0.35}>
        <Label>{say("Coincidence? Probably.", "Great minds")}</Label>
        <div className="mt-auto grid gap-4">
          {lines.map((item, i) => (
            <Rise key={item.name} delay={0.3 + i * 0.15} className="grid grid-cols-[3.5rem_minmax(0,1fr)] items-start gap-4">
              <Art src={item.art || undefined} title={item.name} className="size-14 rounded-xl" />
              <div className="min-w-0">
                <p className="font-heading text-xl leading-tight">{item.name}</p>
                <p className="mt-1 text-sm text-pretty text-white/75">{item.line}</p>
              </div>
            </Rise>
          ))}
        </div>
      </Card>
    )
  },

  badges: ({ d, deck }) => {
    const names: Record<string, [string, (b: Reader) => string]> = {
      "early-bird": ["Early Bird", (b) => `First request ${count(b.num("count"), "time")}`],
      "closing-time": ["Closing Time", (b) => `Last request ${count(b.num("count"), "time")}`],
      "skip-happy": ["Skip Happy", (b) => count(b.num("count"), "skip")],
      "vibe-curator": ["Vibe Curator", (b) => `${duration(b.num("seconds"))} of vibes`],
      "volume-dj": ["Hand on the Dial", (b) => count(b.num("count"), "volume change")],
      "big-heart": ["Big Heart", (b) => count(b.num("count"), "like") + " given"],
    }
    const badges = d.list("badges").filter((b) => names[b.str("badge")])
    const looks = looksFor(badges.map((b) => b.str("badge")))
    return (
      <Card palette={P.chalk}>
        <Label>This {periodWord(deck.days)}’s badges</Label>
        <div className="mt-5 grid flex-1 grid-cols-2 gap-2.5" style={{ gridAutoRows: "minmax(0, 1fr)" }}>
          {badges.map((badge, i) => {
            const [name, why] = names[badge.str("badge")]
            return (
              <Rise key={badge.str("badge")} delay={0.05 * i} className="min-h-0">
                <Tile look={looks[i]} cols={16} className="p-3">
                  <p className="font-heading text-[1.0625rem] leading-tight">{name}</p>
                  <p className="truncate text-xs text-white/80">{badge.str("name")}</p>
                  <p className="truncate text-xs text-white/70">{why(badge)}</p>
                </Tile>
              </Rise>
            )
          })}
        </div>
      </Card>
    )
  },

  // ── You ──────────────────────────────────────────────────────────────────
  you: ({ d, deck, say }) => {
    const rank = d.num("rank")
    let standing: string
    if (rank === 1) standing = say("Nobody played more.", `Top of the ${room()}.`)
    else if (rank === 2) standing = `Second only to ${d.str("ahead")}.`
    else standing = `Number ${rank} of ${d.num("of")}${d.num("behind") > 0 && d.num("behind") < 3600 ? `, ${duration(d.num("behind"))} behind ${d.str("ahead")}` : ""}.`
    const name = ledName(d.str("name"))
    return (
      <Card palette={P.violet} panel={look("swirl", P.violet, 31, 100)} energy={0.35}>
        <Label className="text-white/80">Your {periodWord(deck.days)}</Label>
        <div className="mt-auto mb-7">
          {name ? <DotText text={name} ink={P.violet.ink} dim={P.violet.dim} pad={0} />
            : <Title className="text-[clamp(3rem,9cqh,4.5rem)]">{d.str("name")}</Title>}
        </div>
        <Rise delay={0.8}>
          <Title>{percent(d.num("share"))} of everything the {room()} heard</Title>
          <Body>{count(d.num("requests"), "request")}, {duration(d.num("heard"))} of music. {standing}</Body>
        </Rise>
      </Card>
    )
  },

  "you-quiet": ({ d, deck, say }) => {
    const stats: [string, string][] = []
    if (d.num("likes")) stats.push([d.num("likes").toLocaleString(), d.num("likes") === 1 ? "heart given" : "hearts given"])
    if (d.num("vibeSeconds")) stats.push([duration(d.num("vibeSeconds")), "of vibes you put on"])
    if (d.num("skips")) stats.push([d.num("skips").toLocaleString(), d.num("skips") === 1 ? "skip" : "skips"])
    if (d.num("volume")) stats.push([d.num("volume").toLocaleString(), "turns of the dial"])
    return (
      <Card palette={P.violet} panel={look("silk", P.violet, 22, 70)} energy={0.25}>
        <Label className="text-white/80">{d.str("name")}, your {periodWord(deck.days)}</Label>
        <Rise className="mt-auto mb-7">
          <Title className="text-[clamp(2.25rem,6cqh,3.25rem)]">{say("You let everyone else choose", "A listener’s listener")}</Title>
        </Rise>
        <Rise delay={0.4} className="grid grid-cols-2 gap-x-4 gap-y-5 border-t border-white/12 pt-5">
          {stats.map(([value, label]) => <Stat key={label} value={value} label={label} />)}
        </Rise>
      </Card>
    )
  },

  "you-artist": ({ d, say, tint }) => {
    const p = tint(d.str("art"), P.rose)
    const plays = d.num("plays")
    const all = d.num("roomPlays")
    const share = plays / Math.max(1, all)
    const body = share >= 1 ? `Every one of the ${room()}’s plays was yours.`
      : share >= 0.5 ? `${percent(share)} of the ${room()}’s ${all} plays were yours.`
      : say(`The ${room()} played them ${all} times. You’re not alone.`, `${all - plays} more came from everyone else.`)
    const art = d.str("art")
    return (
      <Card palette={p} image={art || undefined}>
        <Label className="text-white/80">Your artist</Label>
        <Rise delay={0.15} className="mt-auto">
          <Title className="text-[clamp(2rem,5cqh,2.75rem)]">{d.str("name")}</Title>
          <div className="mt-4"><Tally value={plays} word={plays === 1 ? "play" : "plays"} palette={p} /></div>
          <Body className="mt-3">{body}</Body>
        </Rise>
        <div className="mt-6"><Ranked palette={p} items={d.list("runnersUp").map((r) => ({ name: r.str("name"), value: r.num("plays") }))} /></div>
      </Card>
    )
  },

  "you-songs": ({ d, tint }) => {
    const p = tint(track(d.list("songs")[0].obj("track")).art, P.peach)
    const songs = d.list("songs").map((s) => ({ ...track(s.obj("track")), plays: s.num("plays") }))
    // The top three fanned, the first in front.
    const fan = [{ i: 1, style: "left-[4%] -rotate-8" }, { i: 2, style: "right-[4%] rotate-8" }, { i: 0, style: "left-1/2 -translate-x-1/2" }]
    return (
      <Card palette={p}>
        <Label>Your songs</Label>
        <div className="relative mt-7 h-[27cqh]">
          {fan.map(({ i, style }) => songs[i] && (
            <span key={i} className={cn("absolute top-0 h-full", i !== 0 && "top-[7%] h-[82%] opacity-60", style)}>
              <Rise delay={i === 0 ? 0.25 : 0.05 * i} className="h-full"><Cover src={songs[i].art} title={songs[i].title} className="h-full" /></Rise>
            </span>
          ))}
        </div>
        <Rise delay={0.35} className="mt-6">
          <Title className="line-clamp-2">{songs[0].title}</Title>
          <Body className="mt-1">{songs[0].artist}, {count(songs[0].plays, "time")}. One of {d.num("different")} you put on.</Body>
        </Rise>
        <div className="mt-auto pt-4">
          <Ranked palette={p} items={songs.slice(1).map((s) => ({ name: s.title, sub: s.artist, value: s.plays, art: s.art }))} />
        </div>
      </Card>
    )
  },

  "you-sound": ({ d, say }) => {
    const parts = d.list("parts").map((p) => ({ name: p.str("name"), share: p.num("share") }))
    const signature = d.obj("signature")
    const own = d.has("signature")
    const named = own ? signature.str("name") : parts[0].name
    const picture = storyLook(lookFor(named))
    const max = Math.max(...parts.map((p) => p.share))
    return (
      <Card palette={picture.palette} panel={picture} led="band" energy={0.6}>
        <Label className="text-white/80">Your sound</Label>
        <Rise delay={0.2} className="mt-[24cqh]">
          <Title className="text-[clamp(2rem,5.4cqh,2.9rem)]">{named}</Title>
          <Body>{own
            ? signature.bool("only") ? "Nobody else played any." : `${signature.num("times") >= 10 ? Math.round(signature.num("times")) : signature.num("times")} times more yours than anyone else’s.`
            : say(`The biggest part of ${d.num("genres")} genres.`, `With ${d.num("genres") - 1} other genres around it.`)}</Body>
        </Rise>
        <ul className="mt-auto grid gap-3.5 pt-4">
          {parts.map((part, i) => (
            <li key={part.name}>
              <Rise delay={0.4 + i * 0.07}>
                <div className="mb-1.5 flex justify-between gap-3 text-sm"><span className="truncate">{part.name}</span><span className="text-white/75 tabular-nums">{percent(part.share)}</span></div>
                <DotMeter value={part.share / max * 100} max={100} cols={40} ink={picture.palette.ink} dim={picture.palette.dim} delay={0.5 + i * 0.08} />
              </Rise>
            </li>
          ))}
        </ul>
      </Card>
    )
  },

  "you-clock": ({ d, say }) => {
    const hours = d.numbers("hours")
    const everyone = d.numbers("room")
    const from = d.num("from")
    const peak = d.num("peak")
    const theirs = d.num("roomPeak")
    const middle = d.num("middle")
    const title = middle < 11.5 ? say("Mornings are yours", "First at the controls")
      : middle >= 14.5 ? say("You come alive after lunch", "The afternoon is yours") : say("Spread right across the day", "Any hour will do")
    const labels = hours.map((_, i) => String((from + i) > 12 ? from + i - 12 : from + i))
    return (
      <Card palette={P.sky}>
        <Label>Your hours</Label>
        <Title className="mt-2">{title}</Title>
        <Body>{peak === theirs ? `You and the ${room()} both peak at ${clock(peak)}.` : `You peak at ${clock(peak)}. The ${room()} peaks at ${clock(theirs)}.`}</Body>
        <div className="mt-auto grid gap-5 pt-4">
          <div>
            <p className="mb-2 text-sm text-white/75">You</p>
            <DotBars values={hours} rows={14} bar={3} ink={P.sky.ink} dim={P.sky.dim} accent="#ffffff" highlight={[peak - from]} />
          </div>
          <div>
            <p className="mb-2 text-sm text-white/75">The {room()}</p>
            <DotBars values={everyone} rows={8} bar={3} ink={P.chalk.ink} dim={P.chalk.dim} delay={0.6} />
            <Axis labels={labels} highlight={[peak - from]} />
          </div>
        </div>
      </Card>
    )
  },

  "you-days": ({ d, deck, tint }) => {
    const p = tint(track(d.obj("first")).art, P.moss)
    const all = d.numbers("counts")
    // A year's bars start where you did.
    const counts = d.bool("weekly") ? all.slice(Math.max(0, all.findIndex((n) => n > 0))) : all
    const first = track(d.obj("first"))
    const active = d.num("active")
    const streak = d.num("streak")
    return (
      <Card palette={p}>
        <Label>Your days</Label>
        <Title className="mt-2">You chose the music on {count(active, "day")}</Title>
        <Body>{longDay(d.str("best"))} was the big one, with {count(d.num("bestPlays"), "request")}.{streak >= 3 ? ` ${streak} working days in a row at your best.` : ""}</Body>
        <div className="mx-auto my-auto w-full py-4">
          {d.bool("weekly")
            ? <DotBars values={counts} rows={counts.length > 30 ? 16 : 20} bar={counts.length > 30 ? 1 : 2} gap={counts.length > 40 ? 0 : 1} ink={p.ink} dim={p.dim} />
            : (
              <div className="mx-auto w-[min(88%,44cqh)]">
                <div aria-hidden="true" className="mb-2 grid grid-cols-7 text-center text-xs text-white/65">{WEEKDAYS.map((w) => <span key={w}>{w[0]}</span>)}</div>
                <DotDays counts={counts} offset={d.num("offset")} ink={p.ink} dim={p.dim} best="#ffffff" />
              </div>
            )}
        </div>
        <Rise delay={0.9} className="flex min-w-0 items-center gap-3.5 border-t border-white/12 pt-5">
          <Art src={first.art || undefined} title={first.title} className="size-12 rounded-lg" />
          <span className="grid min-w-0">
            <span className="truncate font-medium">{first.title}</span>
            <span className="truncate text-sm text-white/75">Your first of the {periodWord(deck.days)}, {shortDay(dayOf(d.num("firstAt")))}</span>
          </span>
        </Rise>
      </Card>
    )
  },

  "you-finds": ({ d, say, tint }) => {
    const p = tint(d.strings("art")[0], P.cyan)
    const n = d.num("count")
    const names = d.strings("names")
    const best = d.obj("best")
    const caught = d.num("caughtOn")
    return (
      <Card palette={p}>
        <Label>Your finds</Label>
        <div className="mt-6 grid grid-cols-3 gap-2">
          {d.strings("art").slice(0, 6).map((src, i) => (
            <Rise key={src} delay={0.05 * i}><Art src={src} title="" className="aspect-square w-full rounded-lg" /></Rise>
          ))}
        </div>
        <div className="mt-auto pt-4" style={{ width: ledWidth(String(n)) }}><DotText text={String(n)} ink={p.ink} dim={p.dim} pad={0} delay={0.4} /></div>
        <Rise delay={0.8}>
          <Title className="mt-4">artists the {room()} first heard from you</Title>
          <Body>{caught > 0
            ? `${count(caught, "one", "of them")} caught on. ${best.num("people") === 1 ? "Someone else" : `${best.num("people")} other people`} asked for ${best.str("name")} too.`
            : say(`${and(names)}, to begin with.`, `Starting with ${and(names)}.`)}</Body>
        </Rise>
      </Card>
    )
  },

  "you-hearts": ({ d, tint }) => {
    const p = tint(track(d.list("tracks")[0]?.obj("track") ?? d).art, P.rose)
    const n = d.num("hearts")
    const fan = d.obj("fan")
    return (
      <Card palette={p}>
        <Label>Hearts</Label>
        <div className="mx-auto mt-3 w-[min(66%,34cqh)]"><DotHeart ink="#E8435E" shine="#FF8FA0" dim={p.dim} /></div>
        <Rise delay={0.4} className="mt-4">
          <Title><span className="tabular-nums">{n}</span> {n === 1 ? "heart" : "hearts"} for your picks</Title>
          <Body>{fan.num("hearts") === n ? `${n === 1 ? "It came" : "All of them"} from ${fan.str("name")}.` : `${fan.str("name")} is your biggest fan, with ${fan.num("hearts")}.`}
            {d.num("given") > 0 && ` You gave ${d.num("given")}.`}</Body>
        </Rise>
        <div className="mt-auto pt-4">
          <Ranked palette={p} start={1} items={d.list("tracks").map((r) => {
            const t = track(r.obj("track"))
            return { name: t.title, sub: t.artist, value: r.num("hearts"), art: t.art }
          })} />
        </div>
      </Card>
    )
  },

  "you-skips": ({ d, say }) => {
    const share = d.num("finished")
    const others = d.num("others")
    const critic = d.obj("critic")
    const gap = share - others
    const against = !d.has("others") ? "" : Math.abs(gap) < 0.02 ? "Same as everyone else." : gap > 0 ? `Everyone else managed ${percent(others)}.` : `Everyone else got to ${percent(others)}.`
    return (
      <Card palette={P.teal}>
        <Label>Staying power</Label>
        <div className="relative mx-auto mt-8 w-[min(76%,38cqh)]">
          <DotRing share={share} ink={P.teal.ink} dim={P.teal.dim} />
          <div className="absolute inset-0 grid place-items-center"><span className="font-heading text-[clamp(2.5rem,8cqh,3.75rem)] tabular-nums">{percent(share)}</span></div>
        </div>
        <Rise delay={0.8} className="mt-auto pt-4">
          <Title>of your picks played to the end</Title>
          <Body>{against}{d.has("critic") && ` ${critic.str("name")} skipped you ${critic.num("skips")} times. ${say("No hard feelings.", "Words may be needed.")}`}</Body>
        </Rise>
        <Rise delay={1} className="mt-5 grid grid-cols-2 gap-3 border-t border-white/12 pt-5">
          <Stat value={d.num("made").toLocaleString()} label="skips you made" />
          <Stat value={d.num("bySelf").toLocaleString()} label="on your own picks" />
        </Rise>
      </Card>
    )
  },

  "you-twin": ({ d, tint }) => {
    const p = tint(d.list("artists")[0]?.str("art"), P.cyan)
    return (
      <Card palette={p}>
        <Label>Your taste twin</Label>
        <Venn d={d} />
        <Rise delay={0.9} className="mt-auto pt-4">
          <Title className="text-[clamp(2.25rem,6cqh,3rem)]">{d.str("b")}</Title>
          <Body>{common(d)}{d.bool("closest") && ` No two people in the ${room()} are closer.`}{d.str("opposite") && ` Your opposite is ${d.str("opposite")}.`}</Body>
        </Rise>
        <Shared d={d} />
      </Card>
    )
  },

  "you-change": ({ d, deck }) => {
    const before = previousName(deck.from, deck.to, deck.days)
    const Before = before.replace(/^./, (c) => c.toUpperCase())
    const now = d.num("requests")
    const was = d.num("requestsBefore")
    const rows: [string, number, number, (n: number) => string][] = [
      ["Requests", was, now, (n) => n.toLocaleString()],
      ["Music", d.num("heardBefore"), d.num("heard"), duration],
      ["Artists", d.num("artistsBefore"), d.num("artists"), (n) => n.toLocaleString()],
    ]
    const climbed = d.num("rankBefore") - d.num("rank")
    const same = d.str("topWas") === d.str("topNow")
    return (
      <Card palette={P.lime}>
        <Label>Then and now</Label>
        <Title className="mt-2">{versus(now, was, before)}</Title>
        <Body>{same ? `Still ${d.str("topNow")} on top.` : `Then it was ${d.str("topWas")}. Now it’s ${d.str("topNow")}.`}
          {climbed > 0 && ` Up ${count(climbed, "place")} to number ${d.num("rank")}.`}</Body>
        <p className="mt-auto flex flex-wrap gap-x-5 gap-y-1 pt-4 text-sm text-white/75">
          {([[Before, P.lime.dim], [rangeTitle(deck.from, deck.to), P.lime.ink]] as const).map(([name, ink]) => (
            <span key={name} className="flex items-center gap-2"><span aria-hidden="true" className="size-2.5 rounded-full" style={{ background: ink }} />{name}</span>
          ))}
        </p>
        <ul className="mt-5 grid gap-6">
          {rows.map(([label, then, current, show], i) => (
            <li key={label}>
              <Rise delay={0.2 + i * 0.1} className="grid gap-2">
                <p className="text-sm text-white/75">{label}</p>
                {([[then, P.lime.dim], [current, P.lime.ink]] as const).map(([value, ink]) => (
                  <div key={ink} className="grid grid-cols-[minmax(0,1fr)_5.5rem] items-center gap-3">
                    <DotMeter value={value} max={Math.max(then, current)} cols={30} ink={ink} dim={ink} delay={0.4 + i * 0.1} />
                    <span className="truncate text-right text-sm tabular-nums">{show(value)}</span>
                  </div>
                ))}
              </Rise>
            </li>
          ))}
        </ul>
      </Card>
    )
  },

  "you-persona": ({ d }) => {
    const persona = PERSONAS[d.str("persona")] ?? PERSONAS["all-rounder"]
    const palette = persona.look.palette
    const also = d.list("also").flatMap((a) => {
      const text = PERSONAS[a.str("kind")]?.also(a.obj("data"))
      return text ? [text] : []
    })
    return (
      <Card palette={palette} panel={persona.look} energy={0.75}>
        <Rise delay={0.3} className="mt-auto">
          <p className="text-[1.0625rem]" style={{ color: palette.ink }}>{d.str("name")} is</p>
          <Title className="mt-1 text-[clamp(2.75rem,7.6cqh,4rem)]">{persona.name}</Title>
          <Body>{persona.why(d.obj("why"))}</Body>
        </Rise>
        {also.length > 0 && (
          <ul className="mt-6 grid gap-2.5 border-t border-white/15 pt-5 text-[0.9375rem] text-white/80">
            {also.map((text, i) => <li key={text}><Rise delay={0.6 + i * 0.12}>{text}</Rise></li>)}
          </ul>
        )}
      </Card>
    )
  },

  // ── Wrap ─────────────────────────────────────────────────────────────────
  wrap: ({ d, deck, tint }) => {
    const p = tint(d.strings("art").length >= 9 ? d.strings("art")[0] : undefined, P.gold)
    const stats: [string, string][] = [
      [duration(d.num("heard")).replace(/ hours?$/, "h").replace(/ minutes?$/, "m"), "of music"],
      [d.num("tracks").toLocaleString(), "tracks"],
    ]
    if (d.str("topArtist")) stats.push([d.str("topArtist"), "top artist"])
    if (d.str("busiestDay")) stats.push([shortDay(d.str("busiestDay")), "busiest day"])
    if (d.str("topVibe")) stats.push([d.str("topVibe"), "top vibe"])
    if (d.has("finished")) stats.push([percent(d.num("finished")), "played to the end"])
    const art = d.strings("art")
    return (
      <Card palette={p}>
        {art.length >= 9 && (
          <div aria-hidden="true" className="absolute inset-x-0 top-0 -z-1 grid grid-cols-3 [mask:linear-gradient(to_bottom,black_14%,transparent_46%)]">
            {art.slice(0, 9).map((src, i) => <Rise key={src} delay={0.04 * i}><Art src={src} title="" className="aspect-square w-full" /></Rise>)}
          </div>
        )}
        <div className="mt-auto w-[62%]"><DotText text={rangeLed(deck.from, deck.to)} ink={p.ink} dim={p.dim} pad={0} /></div>
        <Rise delay={0.6} className="mt-7 grid grid-cols-2 gap-x-4 gap-y-5 pb-20">
          {stats.slice(0, 6).map(([value, label]) => <Stat key={label} value={value} label={label} />)}
        </Rise>
      </Card>
    )
  },
}
