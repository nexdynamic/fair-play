# Wave 2: playback and queue policy (§10)

Branch `generalisation-playback-3c9e6e`. It is not merged to main, pushed or deployed. It merges `main` up to `c594876`.

The office's playback behaviour is now instance settings. The server enforces every one, and each default is the behaviour Fair Play had before, so an instance that sets nothing behaves exactly as it did. There is one engine, and different environments differ only in their settings.

## Settings (`internal/settings/playback.go`)

All of these settings are public. Browsers get them in `/api/instance` and in the live `settings` field, so every change reaches clients over the existing SSE path. The web client mirrors the keys in `apps/web/src/lib/playback-policy.ts`.

| Key | Kind | Default | Enforced in |
|---|---|---|---|
| `queue.reset` | `daily` · `scheduled` · `manual` | `daily` | `Server.QueueSession` (policy.go) |
| `queue.resetTime` | `HH:MM` | `00:00` | same, on the instance clock |
| `queue.resetDays` | `mon,…,sun` | every day | same, `scheduled` only |
| `queue.turnSize` | int 1–5 | 1 | `ScheduleTurns` (queue.go), `recordTurn` (engine.go) |
| `queue.perPerson` | int 0–500, 0 = no limit | 0 | `checkQueueLimits`, inside the insert transaction |
| `queue.batch` | int 0–500, 0 = no limit | 0 | `checkBatch` (`/api/request(s)`) |
| `queue.duplicates` | `allow` · `person` · `queue` | `allow` | `checkQueueLimits` |
| `queue.explicit` | bool | on | `RequestTrack`; queued ones fail at dispatch (`failExplicit`) |
| `access.guestRequests` | bool | on | `Server.Grants` drops `queue.request` for guests |
| `access.guestPlayback` | bool | on | `Server.Grants` drops `playback.control`, `.skip` and `.volume` for guests |
| `playback.skip` | `anyone` · `own` | `anyone` | `Server.Grants` plus `Playback.ActionAs` under the engine gate |
| `playback.maxVolume` | int 1–100 | 100 | `SetVolume`, unmute, `enforceVolume` on every player state, cap changes |
| `playback.autoplay` | bool | on | `armRadio` and the radio-arm offer in `observe` |
| `playback.stopTime` | `HH:MM` or empty | empty (never) | `watchAfterHours`: from this time until ten hours later, music stops once nobody has used Fair Play for 30 minutes |
| `vibes.default` | vibe name, `mix`, or empty | empty | `effectiveVibe` (only while `features.vibes` is on) |

`settings` gained `KindInt` (with `Definition.Min` and `Max`) and `Store.Int`.

## Queue sessions

- `QueueSession()` is the key that requests, turns, the failed list, diagnostics and the vibe belong to. `SessionKey()` stays the calendar day, and music-account switches (owned by the providers session) keep using it. `plays` and `play_events` still store the calendar day, because nothing reads them as a queue session.
- **daily** and **scheduled**: `SessionBoundary` finds the latest reset time at or before now on the instance zone's wall clock, on a reset day. The key is that day's date. The default (daily at 00:00) gives exactly the previous key, the calendar date.
- DST: a reset time skipped by a spring-forward runs at the first instant after the gap, using `time.ZoneBounds`. A reset time repeated by a fall-back runs once, at its first occurrence. Tests cover London, Sydney and New York.
- **manual** (persistence): the queue keeps going until someone with `queue.manage` calls `POST /api/queue/reset`.
  - Switching to manual pins the session running at that moment.
  - A reset in any mode starts a session keyed `r<base36 ms>` (10 characters at most). It lasts until the next scheduled boundary.
  - The latest manual session is stored in `runtime/queuesessions01` through PocketBase's record API, so it survives restarts.
- At a reset, the waiting requests stay in the database under their old session, as a daily reset always did. What is playing finishes. `watchQueueSession` publishes the empty queue within 15 s of a boundary.
- `instance.timezone` still needs a restart (foundations), and the zone in use is the one the server started with.

## Fairness

`Schedule` (FIFO per person, first-timers first, then least recently served) is now `ScheduleTurns` with `Size: 1`. A property test over 2000 random queues checks that the two produce identical orders. Turn size is the only scheduling option, because it keeps every guarantee with "turn" in place of "track":

- each person's requests stay in their own order;
- nobody plays more than one turn while someone else waits;
- a mid-turn person continues their turn.

`turns.streak` is a new additive field (EnsureSchema adds it) that counts the tracks in the latest turn. With size 1 it is written but never read.

Options considered and rejected:
- "Newcomers wait their turn": there is no clean definition of a round with the current turn record.
- Weighting by role: it breaks the equal-share guarantee.

## Permissions

- New permission `playback.skip` ("Skip any track"). Guests, members and admins hold it by default, so nothing changes for anyone.
- `playback.control` now reads "Play, pause and skip your own requests".
- `/api/playback` `next` without `playback.skip` succeeds only on your own request, never on radio or vibe tracks. The engine checks this under its gate, so a track change can't race the check.
- `Server.Grants(role)` combines `access.Defaults` with this policy. Both `Actor()` and `/api/me` use it. `routes.md` is regenerated: it adds `/api/queue/reset` and notes the `next` rule. Its role matrix shows built-in defaults before the policy.

## Volume cap

The cap applies on every path that can change the level:
1. `POST /api/volume set`: clamped to the cap.
2. `unmute`: if the restored level is over the cap, it is turned down afterwards.
3. Any player state louder than the cap: a background turn-down, one at a time, skipped while muted or when the output's volume is fixed. This covers Volumio's own UI, Spotify Connect and physical controls.
4. Lowering the setting: the current level is checked at once.

Turn-downs are logged as `volume` events with action `cap`. A read-only (shadow) instance never sends one.

## Position checkpoint

The 15 s position-only write to `runtime/playbackengine1` is gone.
- Lifecycle changes still write at once.
- Each write records the position moved on to now, plus the wall time (`positionAt`).
- On `Load`, a playing position moves forward by the time since that write, capped at the track's length. A paused position stays where it was.
- After a restart, completion is judged on an estimate at least as good as the old checkpoint, which was up to 15 s stale and could never meet the 8 s near-end tolerance after a stop that happened during downtime.
- Risk: a seek made in Volumio's own UI between lifecycle writes is not captured. The first live state after a restart replaces the estimate anyway.

## Web (`apps/web`)

- `lib/playback-policy.ts`: the `PlaybackPolicy` type and parser, `rightsFor` (mirrors `Server.Grants`) and `requestBlock`. `Instance.playback` carries the policy, so the settings stream updates it live.
- `hooks/use-playback-policy.ts`:
  - `usePlaybackPolicy`, `usePlaybackRights`, `useMyWaiting`, `useRequestBlock`;
  - `useResetQueue` for the admin Playback section, which edits the policy through `hooks/use-admin-settings.ts`.
- Connected UI:
  - **Request buttons** (every list) are disabled, with a short title, when you can't request: guests off, at your limit, over the batch size, or explicit-only with explicit tracks off. Batches drop explicit tracks while those are off.
  - **Transport**: controls are disabled without playback rights, and skip is disabled when you may only skip your own request.
  - **Volume**: the slider stops at the cap and shows as unavailable for guests when guest playback is off.
  - Server errors (`request_limit`, `batch_limit`, `duplicate_request`, `explicit_off`, `skip_own`) arrive as toasts with their own messages.
  - Admin screen: the Playback section (`admin-ui.md`); guest switches sit in Roles.

## Tests

All run against the dev mock Volumio; nothing is sent to a real player.
- `policy_test.go` covers:
  - default fairness (identical to before) and turn-size guarantees;
  - turn streaks recorded by the engine;
  - per-person, batch and duplicate limits, with 24 concurrent requests at the limit;
  - explicit tracks;
  - guest rights in `/api/me`;
  - `SessionBoundary` across London and Sydney DST and three zones;
  - daily resets at a reset time;
  - manual sessions across days, restarts and resets;
  - the default vibe;
  - no position-only writes and restart extrapolation;
  - the volume cap on set, cap change, external change and unmute;
  - skip-own on the live mock;
  - autoplay off.
- Web: `playback-policy.test.ts`, and `use-volume.test.tsx` for the cap and denied volume.
- Commands run:
  - server: `go vet ./...`, `go test ./...`, `go test -race ./internal/jukebox`;
  - web: `tsc -b`, `eslint .`, `vitest run` (211 tests), `vite build`.

## Performance

`policy_bench_test.go`, on an M-series Mac with `-benchtime 2s -count 3`, compared with the same file on `cdac0fa`:

| Benchmark | main | this branch |
|---|---|---|
| `Schedule` (300 requests, 25 people) | 214–236 µs, 153 allocs | 203–206 µs, 153 allocs |
| `AddRequest` (100 waiting) | 79–81 µs, 129 allocs | 81–97 µs, 129 allocs |
| `Waiting` (200 requests from the DB) | 615–621 µs, 6267 allocs | 631–642 µs, 6270 allocs |

There is no regression in the scheduler. The request paths cost about 3% more: computing the session key and reading the `streak` column. With default limits, `checkQueueLimits` returns before querying.

## Decisions

- One key per setting rather than structured JSON values. That fits the existing `Entry`, environment locking and the admin API.
- Limits apply to everyone, administrators included, which keeps them predictable. Holding `queue.manage` gives no exemption.
- A batch over a limit is refused whole, matching "a bad track adds nothing at all". The web disables the button first.
- An explicitly cleared vibe stays off for the rest of the session. Releasing the jukebox clears it, so the default vibe returns on the next start.
- The default vibe falls back to radio or waiting, and stays off for the session, when it has nothing to play.
- Explicit filtering covers requests and queued requests. Radio and vibe picks are not filtered, because Volumio's radio items carry no explicit flag. Turn radio off (`playback.autoplay`) where this matters.
- Turning autoplay off stops new radio from arming. A radio session already playing runs until the next request or track boundary.

## Risks and follow-ups

- Merge points with the identity and providers sessions are listed in the shared notes (`playback-shared-edits.md`):
  - `Server.Grants` in `Actor()` and `/api/me`;
  - `QueueSession` versus `SessionKey`;
  - `KindInt`;
  - `turns.streak`;
  - one line in `integrations.go`.
- The pending Vibe Engine work in `vibes.go` (`applyVibe`) will meet this branch's edits to `dispatchVibe` (the default-vibe fallback) and `SetVibe` (clearing saves an `off` marker; sessions come from `QueueSession`).
- `rightsFor` in the web derives rights from the role, not from `/api/me`. Custom roles (identity) will need it to read the effective permissions instead.
- The volume cap reacts to pushed states, so a louder level can play for the moment before the turn-down lands. Volumio has no hard limit Fair Play can set.
- Not verified in a browser: port 8790 was held by another session's dev server. The UI states are covered by component and hook tests.
