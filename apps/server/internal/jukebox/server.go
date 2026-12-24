// Package jukebox is Fair Play's server: the fair queue, people, music
// accounts, search and artwork, the HTTP API and the playback engine that
// drives Volumio. It runs inside PocketBase, which owns the database, auth
// (guests and Google sign-in) and the HTTP server.
package jukebox

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"reflect"
	"sync"
	"time"

	"github.com/nexdynamic/fair-play/internal/access"
	"github.com/nexdynamic/fair-play/internal/devtrace"
	"github.com/nexdynamic/fair-play/internal/providers/discogs"
	"github.com/nexdynamic/fair-play/internal/providers/listenbrainz"
	"github.com/nexdynamic/fair-play/internal/providers/reccobeats"
	"github.com/nexdynamic/fair-play/internal/providers/tidal"
	"github.com/nexdynamic/fair-play/internal/settings"
	"github.com/nexdynamic/fair-play/internal/volumio"
	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
	"sort"
	"strings"
	"sync/atomic"
)

// UserError is a problem with the request itself (Python ValueError): HTTP 400, code bad_request.
type UserError struct{ Msg string }

func (e *UserError) Error() string { return e.Msg }

func userErr(format string, args ...any) error { return &UserError{Msg: fmt.Sprintf(format, args...)} }

// PlayerError is a player problem with a specific status and code.
type PlayerError struct {
	Msg    string
	Status int
	Code   string
	Detail string
}

func (e *PlayerError) Error() string { return e.Msg }

func playerErr(msg string, status int, code string) error {
	if status == 0 {
		status = http.StatusBadGateway
	}
	if code == "" {
		code = "player_error"
	}
	return &PlayerError{Msg: msg, Status: status, Code: code}
}

// volumioErr is Volumio unreachable or answering with an error (kept apart from Fair Play's own failures).
func volumioErr(msg, code, detail string) error {
	if code == "" {
		code = "volumio_unreachable"
	}
	return &PlayerError{Msg: msg, Status: http.StatusBadGateway, Code: code, Detail: detail}
}

// IsVolumioError reports a PlayerError whose code says Volumio is the problem.
func IsVolumioError(err error) bool {
	var p *PlayerError
	return errors.As(err, &p) && (p.Code == "volumio_unreachable" || p.Code == "volumio_error" || p.Code == "volumio_rejected")
}

// Server is one running Fair Play.
type Server struct {
	Cfg      Config
	App      core.App
	Live     Transport // nil in the in-process HTTP test harness (REST only)
	Radio    RadioService
	Spotify  SpotifyRadio
	Merge    Recordings
	Events   *LiveState
	Engine   *Playback
	Plays    *playLog
	records  recordCache // recent Track Record ledgers (record_periods.go)
	recordMu sync.Mutex  // guards records
	Playlist PlaylistResolver
	Stream   http.Handler // the live state's SSE stream (/api/events)
	// Settings are the admin-managed application settings.
	Settings *settings.Store
	// Providers are the provider settings: services, the catalogue,
	// metadata services, library policies and the player (providers.go).
	Providers *settings.Store
	prov      *providerState

	routes      []RouteInfo
	bootstrap   *access.Bootstrap // while no administrator exists
	ident       *identityState    // sign-in policy, rate limits, setup steps (identity_*.go)
	policy      policyState       // queue sessions and the volume cap (policy.go)
	liveTickets liveTickets       // live stream tickets (live_access.go)

	mergeLongSeconds float64
	identityMu       sync.Mutex
	likeMu           sync.Mutex
	likeHistory      map[string]likeSighting
	libraryRevision  atomic.Uint64
	libraryMu        sync.Mutex
	queuePublishMu   sync.Mutex
	voteMu           sync.Mutex
	voteRevision     atomic.Uint64
	libraryPending   bool          // a background library change is waiting to publish
	libraryQuiet     time.Duration // how long background changes gather before publishing; 0 publishes at once
	libraryCache     libraryCache
	catalogueCache   libraryCache
	genres           genreIndex
	discogs          *discogs.Client
	brainz           *listenbrainz.Client
	artistCache      map[string][]string // artist-style genres, used by the enrichment worker only
	enrichWake       chan struct{}
	tidal            *tidal.Client
	profileWake      chan struct{}
	features         *reccobeats.Client
	featureWake      chan struct{}
	vibeDiscovery    discoveryCache
	spotifyVibes     spotifyDiscovery
	linkWake         chan struct{} // an account changed: look for matches now
	linkMu           sync.Mutex
	linkCancel       context.CancelFunc // stops the matcher's searches, freeing their slots
	linkHeld         atomic.Int32       // search slots the matcher holds
	tagging          taggingMonitor

	// mu is the Python LOCK: database writes that must not interleave, and caches.
	mu         sync.RWMutex
	cache      map[string]cached
	volumioOff time.Time
	art        *artCache
	searching  chan struct{}
	resolving  chan struct{}
	client     *http.Client
}

type cached struct {
	at   time.Time
	data M
}

// New wires a server around an app that Prepare has readied.
func New(cfg Config, app core.App) (*Server, error) {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	store, err := settings.Open(app, settings.Instance(), settings.Options{Now: cfg.Now, Getenv: googleWorkspaceEnv(cfg.Google, cfg.Getenv)})
	if err != nil {
		return nil, err
	}
	providers, err := openProviders(cfg, app)
	if err != nil {
		return nil, err
	}
	cfg = deploymentConfig(cfg, providers)
	s := &Server{
		Cfg: cfg, App: app, Settings: store, Providers: providers, prov: newProviderState(), likeHistory: map[string]likeSighting{}, mergeLongSeconds: MergeConflictLongSeconds, cache: map[string]cached{}, art: newArtCache(),
		spotifyVibes: spotifyDiscovery{slot: make(chan struct{}, 1)},
		searching:    make(chan struct{}, searchSlots), resolving: make(chan struct{}, 2),
		client: &http.Client{Timeout: 25 * time.Second}, enrichWake: make(chan struct{}, 1), linkWake: make(chan struct{}, 1), profileWake: make(chan struct{}, 1), featureWake: make(chan struct{}, 1),
	}
	if err := s.loadGenres(); err != nil {
		app.Logger().Warn("genres", "error", err)
	}
	s.Events = NewLiveState()
	s.Engine = newPlayback(s)
	s.Plays = newPlayLog(s)
	store.Watch(s.settingsChanged)
	if err := s.bindIdentity(); err != nil {
		return nil, err
	}
	s.prov.catalogue = newCatalogueRuntime(s, nil, nil)
	s.prov.host = s.detectHost()
	providers.Watch(s.providerSettingsChanged)
	s.bindProviderHooks()
	return s, nil
}

// Mono is monotonic seconds (Python time.monotonic()).
func (s *Server) Mono() float64 { return volumio.Monotonic() }

// Wall is Unix seconds (Python time.time()).
func (s *Server) Wall() float64 { return float64(s.Cfg.Now().UnixNano()) / 1e9 }

// SessionKey is today's date on the instance's clock: music account switches
// last the day. The queue has its own sessions (QueueSession).
func (s *Server) SessionKey() string { return s.Clock().Format("2006-01-02") }

func (s *Server) db() dbx.Builder { return s.App.DB() }

// LiveState is the realtime document the browser follows over SSE. The live
// package's broker satisfies it; this is the slice the server uses.
type LiveState struct {
	mu       sync.Mutex
	Instance string
	update   func(M) (int, []string)

	// The player as last sent, to hold back updates that only move the
	// position to where browsers already show it.
	sentPlayer   M
	sentPlayerAt time.Time
	now          func() time.Time
}

const (
	// seekSlack is how far the position may be from where browsers show it
	// before an update with nothing else new is sent.
	seekSlack = 1500.0 // ms
	// playerRefresh sends the player at least this often regardless.
	playerRefresh = 2 * time.Minute
)

// movedOnly reports whether next differs from the player last sent only by
// its position, sample age and sequence, with the position where browsers
// already put it: the last sent position plus the time since, when playing.
func movedOnly(sent, next M, since time.Duration) bool {
	if sent == nil || since > playerRefresh {
		return false
	}
	for k, v := range next {
		switch k {
		case "seek", "sampleAgeMs", "sequence":
			continue
		}
		if !reflect.DeepEqual(Normalise(sent[k]), Normalise(v)) {
			return false
		}
	}
	for k := range sent {
		if _, ok := next[k]; !ok {
			return false
		}
	}
	// Sampled at (sent time - its age); playing moves on from there in real time.
	expected := ToFloat(sent["seek"])
	if Str(sent, "status") == "play" {
		expected += float64(since.Milliseconds()) + ToFloat(sent["sampleAgeMs"]) - ToFloat(next["sampleAgeMs"])
	}
	return math.Abs(ToFloat(next["seek"])-expected) <= seekSlack
}

// NewLiveState makes a state that drops updates until Bind connects a broker.
func NewLiveState() *LiveState {
	return &LiveState{Instance: fmt.Sprintf("%x", time.Now().UnixNano())}
}

// Bind connects a plain update function (tests); every field counts as changed.
func (l *LiveState) Bind(instance string, update func(M)) {
	l.BindLive(instance, func(changes M) (int, []string) {
		update(changes)
		keys := make([]string, 0, len(changes))
		for k := range changes {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		return 0, keys
	})
}

// BindLive connects the broker that streams updates to browsers; it reports
// the revision it published and the fields that really changed.
func (l *LiveState) BindLive(instance string, update func(M) (int, []string)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if instance != "" {
		l.Instance = instance
	}
	l.update = update
}

// Update publishes changed fields (queue, player, connection).
func (l *LiveState) Update(changes M) {
	l.mu.Lock()
	update := l.update
	now := time.Now
	if l.now != nil {
		now = l.now
	}
	if player, ok := changes["player"].(M); ok {
		if movedOnly(l.sentPlayer, player, now().Sub(l.sentPlayerAt)) {
			changes = Clone(changes)
			delete(changes, "player")
		} else {
			l.sentPlayer, l.sentPlayerAt = Clone(player), now()
		}
	}
	l.mu.Unlock()
	if len(changes) == 0 {
		return
	}
	if update != nil {
		revision, keys := update(changes)
		if len(keys) == 0 {
			return // the same as before: nothing is sent
		}
		cause := devtrace.Default.Ambient().Trace
		devtrace.Default.Published(revision, cause)
		state := M{}
		for _, k := range keys {
			state[k] = devtrace.Summary(changes[k])
		}
		devtrace.Default.Emit(devtrace.Event{Kind: devtrace.KindData, From: "engine", To: "live", Label: "Publish " + strings.Join(keys, ", "),
			Detail: M{"state": state, "revision": revision}})
	}
}

// PlaylistResolver turns a pasted playlist/album/mix link into a preview.
type PlaylistResolver interface {
	// Resolve returns a preview for a link (tracks already passed through trackEntry).
	Resolve(s *Server, link string) (M, error)
}
