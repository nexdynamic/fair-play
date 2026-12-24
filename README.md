<div align="center">

<img src="apps/web/public/icon.svg" width="72" height="72" alt="">

# Fair Play

**A jukebox for shared speakers that takes turns.**

Everyone queues music from their phone. Fair Play plays one track from each person in turn,<br>
so nobody waits behind someone else's forty-track playlist.

[![Licence: AGPL v3](https://img.shields.io/badge/licence-AGPL--3.0-e8a15a?style=flat-square)](LICENSE)
[![Go](https://img.shields.io/badge/Go-PocketBase-5fb3a5?style=flat-square&logo=go&logoColor=white)](apps/server)
[![React](https://img.shields.io/badge/React-19-8e9bea?style=flat-square&logo=react&logoColor=white)](apps/web)
[![Docker](https://img.shields.io/badge/Docker-ready-e57b8a?style=flat-square&logo=docker&logoColor=white)](compose.yaml)

[Run it](#run-it) &nbsp;&nbsp; [How turns work](#fair-by-design) &nbsp;&nbsp; [Configure](#configuration) &nbsp;&nbsp; [Develop](#develop)

<br>

<img src="docs/media/now-playing-gull.jpg" alt="Fair Play's now playing screen: a sunset album cover beside the track title, the person who requested it and the playback controls, on a background tinted to match the cover" width="100%">

</div>

<br>

## Fair by design

A shared queue usually ends up belonging to whoever adds the most songs. Fair Play keeps a list for each person and plays one track from each list in turn. Someone who hasn't had a track yet joins the next round, and each person's tracks play in the order they added them.

<p align="center">
  <img src="docs/media/fair-queue.svg" alt="Four people's requests: Noor adds three tracks, Kai two, Ines three and Theo one. They play in rounds: Noor, Kai, Ines and Theo in round one, then Noor, Kai and Ines, then Noor and Ines." width="100%">
</p>

## Colours from the artwork

Every screen takes its colours from the cover that's playing, and changes when the track does.

<table>
  <tr>
    <td width="33%"><img src="docs/media/now-playing-night.jpg" alt="Now playing in deep blue, matching a night-time cover"></td>
    <td width="33%"><img src="docs/media/now-playing-harbour.jpg" alt="Now playing in teal, matching a cover with three yellow lights"></td>
    <td width="33%"><img src="docs/media/now-playing-gull.jpg" alt="Now playing in amber, matching a sunset cover"></td>
  </tr>
</table>

## What a shared room needs

<table>
  <tr>
    <td width="50%" valign="top">
      <h4>One search for every service</h4>
      Search TIDAL, Spotify, YouTube Music and SoundCloud through your Volumio player all at once. Paste a playlist or a share link to queue it in one go.
    </td>
    <td width="50%" valign="top">
      <h4>Live on every screen</h4>
      Phones, laptops and a screen on the wall show the same queue as it changes, with who's up next and roughly when.
    </td>
  </tr>
  <tr>
    <td valign="top">
      <h4>Likes, vibes and a library</h4>
      Like what's playing, pick a vibe to fill the gaps from the room's likes when nobody is queueing, and browse everything by genre, album and person.
    </td>
    <td valign="top">
      <h4>People and permissions</h4>
      Sign in with Google, an email and password, or just a name as a guest. Roles, invitations and permissions decide who can skip, change the volume or run the room.
    </td>
  </tr>
  <tr>
    <td valign="top">
      <h4>An admin area for everything</h4>
      Name, sign-in, music services, playback, people, retention and backups. You can also lock any setting from the environment.
    </td>
    <td valign="top">
      <h4>One file to run</h4>
      A single Go executable with PocketBase built in. It serves the web app and keeps everything in one SQLite database. Run it from source or in a container.
    </td>
  </tr>
</table>

<br>

<img src="docs/media/library.jpg" alt="The library: genre tiles with dot-matrix patterns, recently added albums and the room's favourite tracks" width="100%">

<table>
  <tr>
    <td width="25%"><img src="docs/media/mobile-player.jpg" alt="Now playing on a phone"></td>
    <td width="25%"><img src="docs/media/mobile-queue.jpg" alt="The queue on a phone, with an estimated start time for each track"></td>
    <td width="50%" valign="middle">
      <h4>Made for the phone in your pocket</h4>
      Add a track from your desk, see when it's coming up and like it when it plays. There's nothing to install: it's a web app.
      <br><br>
      <img src="docs/media/queue.jpg" alt="The queue panel on a laptop">
    </td>
  </tr>
</table>

## How it fits together

```mermaid
flowchart LR
  P["Phones, laptops<br>and wall screens"] <-->|"live updates"| F["Fair Play<br>Go, PocketBase, React"]
  F <-->|"HTTP and Socket.IO"| V["Volumio"]
  V --> S(("Speakers"))
  V <--> M["TIDAL, Spotify,<br>YouTube Music, SoundCloud"]
```

Fair Play runs the queue and decides what plays next. [Volumio](https://volumio.com) plays the audio and connects to the music services. If someone plays something on the player directly, Fair Play stops sending commands and waits until it's started again, keeping the queue.

## Run it

### Docker

```sh
docker compose up -d
```

This serves Fair Play on port 8787 and keeps its data in the `fairplay-data` volume. Set `VOLUMIO_URL` in [`compose.yaml`](compose.yaml), or enter the player's address during setup.

### From source

You need the Go version in `go.work` and Node.js 24.

```sh
make setup
make build
JUKEBOX_DATA=./pb_data bin/fairplay
```

Fair Play listens on `127.0.0.1:8787`. To accept connections from other machines, set `JUKEBOX_HOST=0.0.0.0`.

### First run

A new install has no administrator and isn't connected to a player. The server prints a one-time setup code in its log.

1. Open Fair Play in a browser and enter the code.
2. Create the administrator account.
3. Work through setup: name, time and language, sign-in, player and music services.

To check an install, run `fairplay smoke --app <url>`. It confirms that the install answers, reports its setup state and checks that the web app is served. The container's health check runs it.

## Configuration

Most settings live in the admin area. You can also set any of them from the environment as `FAIRPLAY_<KEY>`, for example `FAIRPLAY_INSTANCE_NAME`. A setting set this way shows as locked.

<details>
<summary><b>Settings read only from the environment</b></summary>
<br>

| Variable | Default | Purpose |
| --- | --- | --- |
| `JUKEBOX_HOST` | `127.0.0.1` | Bind address |
| `JUKEBOX_PORT` | `8787` | Port |
| `JUKEBOX_DATA` | `data/pb_data` | PocketBase data directory |
| `JUKEBOX_STATIC` | `apps/web/dist` | The built web app |
| `JUKEBOX_PUBLIC_ORIGIN` | Unset | Comma-separated browser origins to accept behind an HTTPS proxy |
| `JUKEBOX_TRUSTED_PROXIES` | Unset | Proxy addresses whose forwarded headers are trusted |
| `JUKEBOX_READ_ONLY` | Unset | Set to `1` to follow a player without sending it commands |
| `JUKEBOX_DISABLED_SERVICES` | Unset | Music services to turn off completely (`tidal`, `ytmusic`, `soundcloud`, `spotify`) |
| `JUKEBOX_ART_HOSTS` | Unset | Extra HTTPS image hosts the artwork proxy may fetch from |
| `VOLUMIO_URL` | Unset | The player's address; setting it locks the setting |
| `VOLUMIO_SOCKET_URL` | `VOLUMIO_URL` | The player's live-updates address |
| `TZ` | Host time zone | Time zone used when none is set |

Google sign-in needs `GOOGLE_CLIENT_ID` and `GOOGLE_CLIENT_SECRET`. Add `GOOGLE_WORKSPACE_DOMAIN` to allow only one Workspace. ListenBrainz, Discogs, Last.fm and TIDAL supply genres and audio features; set their credentials in the admin area or with the variables it names.

</details>

## Your data

Retention, exports and backups are in the admin area's Data section and in [hardening.md](docs/generalisation/hardening.md). To back up the data directory, use SQLite's backup facility or stop Fair Play before you copy it.

## Develop

```sh
make setup
make dev-server
```

In another terminal, run `make dev-web` and open `http://localhost:5173/`. The development server mocks Volumio, Spotify and Google, and keeps its data under `data/mock/`. Its covers, artists and people are made up, like the ones in these screenshots. To switch the mock player's scenario, run:

```sh
curl 'http://127.0.0.1:8791/__scenario?name=dark'
```

To run the tests and checks:

```sh
make test
make check
```

Tests use temporary databases and mock the player and network requests.

| Path | Contents |
| --- | --- |
| [`apps/server`](apps/server) | Go executable, schema, playback engine and integrations |
| [`apps/web`](apps/web) | React app ([architecture](apps/web/README.md)) |
| [`docs`](docs) | [API notes](docs/api.md), [design notes](docs/generalisation), [Vibe Engine](docs/vibe-engine.md) |

## Contribute

Read [CONTRIBUTING.md](CONTRIBUTING.md) before you open a pull request. It covers descriptions, screenshots and release notes.

## Licence

Fair Play is free software under the [GNU Affero General Public License v3.0](LICENSE). If you run a modified version for other people over a network, you must offer them its source code.
