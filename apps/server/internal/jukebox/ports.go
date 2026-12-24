package jukebox

import (
	"context"
	"errors"
)

// Event is one item on the live transport's queue for the playback engine:
// "state" (Payload StateEvent), "provider_error" (M), "spotify" (M),
// "native_queue" ([]M), "radio_arm" (M track), "connection", "presence", "queue".
type Event struct {
	Kind     string
	Revision int
	Payload  any
	Trace    string // what caused it, for the developer console
}

// StateEvent is a pushed Volumio state and when it arrived (monotonic seconds).
type StateEvent struct {
	State    M
	Received float64
}

// Transport is the live Volumio connection (Socket.IO) as the engine uses it.
type Transport interface {
	Fresh() (M, error)
	Snapshot() (M, error)
	Command(command string, params M) (M, error)
	// Play sends a track without waiting for it to start; Replace waits.
	Play(item M) error
	Replace(item M, matches func(M) bool) (M, error)
	SeekTo(position int, matches func(M) bool) (M, error)
	// ConsumedEnd is MPD's end-of-file proof: true, false, or nil when unknown.
	ConsumedEnd() (*bool, error)
	NativeQueue() ([]M, error)
	SearchPlugin(ctx context.Context, plugin, term string) (M, error)
	Revision() int
	Received() float64
	Offer(Event)
	Events() <-chan Event
	Emit(event string, data any) error
}

// RadioService prepares and restores Volumio's own autoplay for a seed track.
type RadioService interface {
	Capabilities() M
	Prepare(t Transport, seed M) (M, error)
	Enable(t Transport, session M) error
	Restore(t Transport, session M) error
	Matches(state, track M) bool
}

// SpotifyRadio is native Spotify autoplay through the go-librespot daemon.
type SpotifyRadio interface {
	Prepare(seed M, publish func(M)) (M, error)
	Confirms(uri string) bool
	AtBoundary(uri string) bool
	PlaybackState(state M, owned string) (M, error)
	NextTrack(t Transport) error
	Start(publish func(M)) error
	Close()
	Connected() bool
	Epoch() any
	StatusRevision() int
}

// Recordings is the Merge Conflict catalogue.
type Recordings interface {
	Catalogue() (M, error)
	Resolve(uri string) (M, error)
	ResolveShare(slug string) (M, error)
	Prepare(uri string) (M, error)
}

// Error kinds the adapters translate the provider packages' errors into.
var (
	// ErrTransport: the Volumio connection failed or timed out (Python TransportError).
	ErrTransport = errors.New("transport")
	// ErrProviderPlayback: Volumio reported the provider could not play the track.
	ErrProviderPlayback = errors.New("provider playback")
	// ErrSpotifyUnavailable: the native Spotify daemon is unavailable.
	ErrSpotifyUnavailable = errors.New("spotify unavailable")
)

// KindError wraps an error with one of the kinds above, keeping its message.
type KindError struct {
	Kind error
	Msg  string
	Err  error
}

func (e *KindError) Error() string { return e.Msg }
func (e *KindError) Unwrap() []error {
	if e.Err != nil {
		return []error{e.Kind, e.Err}
	}
	return []error{e.Kind}
}

// SourceError is a Merge Conflict problem that reaches the browser with a code and status.
type SourceError struct {
	Msg    string
	Code   string
	Status int
}

func (e *SourceError) Error() string { return e.Msg }

// PlaylistError is a playlist-link problem with a code and status.
type PlaylistError struct {
	Msg    string
	Code   string
	Status int
}

func (e *PlaylistError) Error() string { return e.Msg }

// MergeConflictLongSeconds is the default long-recording threshold for the
// catalogue (MERGE_CONFLICT_LONG_SECONDS overrides it).
var MergeConflictLongSeconds = 900.0
