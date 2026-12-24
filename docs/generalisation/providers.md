# Providers and deployment (wave 2)

Branch `generalisation-providers-a537b3`. Covers §11 music services, §12
Volumio and deployment, §13 the custom catalogue and §14 library and
metadata services, plus typed setup steps and web clients for the wave 3
admin UI.

## What landed

### Provider settings

A second settings registry, `settings.Providers()` (`internal/settings/providers.go`),
on the same `app_settings` collection as the instance settings, opened as
`Server.Providers`. Same layers: `FAIRPLAY_<KEY>` env > stored > default;
secrets are write-only (described as `set`, never returned); restart settings
keep their boot value.

| Keys | Meaning |
| --- | --- |
| `services.<id>.enabled` / `.account` (shared, personal) / `.claim` (anyone, admins) | per stream service: tidal, spotify, ytmusic, soundcloud |
| `catalogue.enabled`, `.name`, `.service`, `.icon`, `.origin`, `.collection`, `.collectionId`, `.fields`, `.refresh`, `.maxRecords`, `.allowPrivate` | the custom catalogue |
| `metadata.discogs.*`, `metadata.listenbrainz.*`, `metadata.lastfm.*` | enabled, token/key (secret), contact; restart |
| `library.autoTag`, `library.matchSources`, `library.syncEvery` (off, 1h, 6h, 24h) | background work policy |
| `player.volumioUrl` (default `http://volumio.local`), `player.volumioSocketUrl`, `host.features` (auto, on, off) | player and host; restart |

Legacy variables still work and lock their setting (`settings.LegacyEnv`):
`DISCOGS_TOKEN`, `DISCOGS_CONTACT`, `LISTENBRAINZ_TOKEN`,
`LISTENBRAINZ_CONTACT`, `LASTFM_API_KEY`, `VOLUMIO_URL`, `VOLUMIO_SOCKET_URL`,
`MERGE_CONFLICT_ORIGIN` (applies the Merge Conflict preset and switches the
catalogue on) and `JUKEBOX_DISABLED_SERVICES`.

### Music services (§11)

`jukebox/providers.go`: a `StreamServices` registry with capabilities, and a
ladder per provider: supported, installed (yes/no/unknown), configured,
authenticated (yes/no/unknown), enabled, available, with the first missing
rung as `reason` (off, not_installed, not_configured, unauthenticated,
account_off, unreachable, no_owner, restart).

- Installed comes from Volumio's REST `browse` without a URI (its music
  sources), matched by `plugin_name` or URI prefix, refreshed every 5 minutes
  and on `POST /api/admin/providers/refresh`. Unknown never hides a service; a
  successful search marks it installed and authenticated.
- `EnabledSources`, `ServiceEnabled`, `/api/queue` `sources` and the new
  public `/api/services` all follow the ladder, so a missing, disabled or
  signed-out plugin disappears from browsers instead of failing on request.
- Accounts are by person id only. `source-owners.json` is no longer read at
  start; migration 3 (below) moves it. Admins assign owners with
  `POST /api/admin/accounts/owner`; deleting a person frees their accounts.
  `source_access` schedule, offAt, waiting and ownerOnly are unchanged.

### Volumio and deployment (§12)

`jukebox/deployment.go`:

- Volumio REST and Socket.IO endpoints from env or provider settings, local or
  remote. `POST /api/admin/providers/test {kind: "volumio", url}` probes
  `getState` only, never follows redirects and reads at most 64 KB. No
  playback or volume command is ever sent by a test.
- Host capabilities, detected once at start: `SpotifyRadio` (go-librespot
  daemon and config on loopback), `Journal` (journalctl), `PluginConfig`
  (local plugin config readable). `host.features=auto` counts the host as
  local only when Volumio is on loopback. Without the host, the Spotify
  observer is a `noSpotify` stub, Spotify recovery isn't wired, the journal
  isn't followed, and `nativeRadio` is dropped from capabilities.
- `JUKEBOX_TRUSTED_PROXIES` (addresses or CIDRs). `X-Forwarded-Proto/Host`
  are believed only from those peers; `JUKEBOX_PUBLIC_ORIGIN` still wins.
  Loopback and private-network restrictions are unchanged.
- `PlaybackEngine` interface (`Kind`, `Endpoints`, `Sources`, `Live`) with
  `volumioEngine` as the only implementation; `Server.Player()`.

### Custom catalogue (§13)

`jukebox/catalogue.go` and `providers/mergeconflict`: Merge Conflict is now a
preset of a generic PocketBase-collection catalogue: name, service id, icon
(note, branch, mic, disc, wave, radio), origin, collection, collection id,
field mappings, refresh, record limit. Track URIs are
`<service>://<collection>/<15-char id>`.

- Requests go through `internal/netguard`: the dialled IP is checked (no DNS
  rebinding), loopback, link-local, multicast and unspecified are always
  refused, private addresses need `catalogue.allowPrivate`, redirects and
  proxies are refused, responses are size-limited.
- A fresh install has no catalogue and contacts nothing. `/api/catalogue`
  replaces `/api/merge-conflict/sessions`.
- No plugin framework: one catalogue, configured, not loaded.

### Library and metadata (§14)

`jukebox/metadata.go`: Discogs, ListenBrainz and Last.fm each have enabled,
credential and contact settings (env first). The admin overview reports
connection state, quota/cooling, last error (redacted: known secrets and
`token=`/`key=`/`authorization:` patterns), worker activity, tagging counts
and matching progress. Policies: auto-tagging pauses enrichment, matching
pauses cross-service linking (and only links stream services), sync schedule
drives synced collections. Manual genre edits and recording matches are
untouched; nothing refetches the whole library.

### Setup steps and web clients

- `GET /api/admin/setup/providers` returns `ProviderSetupStep`s: player,
  services, accounts, catalogue, metadata, each with state, problem code, the
  settings it writes and the test to run. Self-contained, for the identity
  session's step interface.
- Web: `lib/api/providers.ts` (types, parsers, `providersApi`),
  `hooks/use-providers.ts` (`useServices`, `useCatalogue`,
  `useServiceCapability`, admin queries and mutations), live `services` field
  written into the same cache entry. User-facing changes only: the catalogue
  view, sidebar item, search section, icon and long-recording gate use the
  configured catalogue (`lib/services.ts` for code outside React);
  `RecordingCatalogue` replaces `MergeConflictCatalogue`.
- `fairplay instance export/import` now includes provider settings
  (secrets excluded, as before).

## Routes

| Route | Permission |
| --- | --- |
| `GET /api/services` | library.read |
| `GET /api/catalogue` | search.use |
| `GET /api/admin/providers`, `POST /api/admin/providers/refresh` | providers.manage |
| `GET/POST /api/admin/providers/settings` | providers.manage |
| `POST /api/admin/providers/test` | providers.manage |
| `POST /api/admin/accounts/owner` | accounts.manage |
| `GET /api/admin/setup/providers` | providers.manage |

`routes.md` is regenerated from the route table.

## Migration 3: music services and catalogue

`jukebox/provider_migrations.go`. Keeps existing installs behaving exactly as
before; writes nothing on a fresh install.

- Services named in `source-owners.json` (`JUKEBOX_SOURCE_OWNERS` or
  `data/source-owners.json`) or with an owner in `source_access` become
  personal accounts.
- Owners still only named in the file are matched to people once (same
  matching as the old start-up seeding), unless the old server's
  `sourceowners01` runtime marker exists: an account someone let go stays
  free.
- Existing data and no `JUKEBOX_DISABLED_SERVICES`: SoundCloud stays off.
- Merge Conflict tracks or requests, or `MERGE_CONFLICT_ORIGIN`: the Merge
  Conflict preset is stored, with origin and enabled when the env has one.
- An administrator's stored choice is never overwritten.

## Hooks for the Vibe Engine work

The main checkout's Tidal work (`internal/providers/tidal`, `TidalConfig`,
`startTidal`, `runProfiles`) fits without restructuring:

- `TidalConfig` stays in `jukebox/config.go`, read from `TIDAL_*` env in
  `ConfigFromEnv`, beside `Discogs` and `ListenBrainz`.
- Server fields `tidal`, `profileWake`, `vibeDiscovery` go beside
  `Providers` and `prov` in `server.go`.
- `s.startTidal()` and `go s.runProfiles(enrichmentCtx)` go in `Start`
  (`integrations.go`) next to `startDiscogs`/`startListenBrainz`, which are
  where they were.
- To make the Tidal credentials admin-configurable later, follow the metadata
  pattern: keys in `settings/providers.go` (secret, restart), legacy names in
  `LegacyEnv`, applied in `applyMetadataSettings`, status in
  `metadataStatuses`. Any outbound client to an admin-supplied address should
  use `netguard`.

## Decisions

- Separate provider registry instead of growing `settings.Instance()`, to
  avoid conflicts with the identity and instance sessions.
- `Start(mergeConfig, mergeClient)` keeps its signature; the catalogue
  runtime reads settings and uses the injected client only in tests and the
  dev mock.
- Generic catalogues accept any short lowercase kind; the Merge Conflict
  preset still only accepts session and cut.
- The admin Volumio probe may reach loopback and private addresses (that is
  where players live); it's admin-only, read-only and redirect-free.

## Risks and follow-ups

- Real Volumio source naming is unverified for every plugin (only the mock
  is tested). Mitigated by matching on `plugin_name` or URI, never hiding on
  unknown, and marking a service installed after a successful search. Check
  on the office player with read-only calls before relying on it.
- Migration ID 3 may collide with the identity or playback sessions'
  migrations: renumber at merge.
- Restart-only settings (player, host, metadata credentials) show
  `pendingRestart`; wave 3 UI should say so.
- `cmd/fairplay` dev mock still sets `JUKEBOX_SOURCE_OWNERS`; harmless (the
  migration reads it once).
- The developer map still names Merge Conflict; it is an internal view.
- Wave 3: done, the Music services section and setup's music steps (`admin-ui.md`).

## Tests

Go: netguard (address table, loopback by name, redirects), migration from
synthetic legacy data (owners by name to id, marker respected, SoundCloud,
Merge Conflict preset and origin, fresh install writes nothing), catalogue
SSRF attempts through the admin test route (loopback, `localhost`, `::1`,
metadata address, private without allowance; allowance never opens
loopback), provider admin permissions, credential redaction, missing plugins
in the mock hiding their services, remote Volumio without host features,
trusted proxies, a custom catalogue's field mapping. Web: provider parsers,
catalogue discovery with and without a configured catalogue.
