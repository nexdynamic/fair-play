package jukebox

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"strings"
	"sync"
	"time"

	"github.com/nexdynamic/fair-play/internal/devtrace"
	"github.com/nexdynamic/fair-play/internal/live"
	"github.com/nexdynamic/fair-play/internal/providers/mergeconflict"
	"github.com/nexdynamic/fair-play/internal/providers/nativeradio"
	"github.com/nexdynamic/fair-play/internal/providers/playlists"
	"github.com/nexdynamic/fair-play/internal/providers/providererrors"
	"github.com/nexdynamic/fair-play/internal/settings"
	"github.com/nexdynamic/fair-play/internal/volumio"
	"github.com/pocketbase/pocketbase/core"
)

// Start connects the integrations and starts consuming player events.
// mergeConfig is the deployment's Merge Conflict (MERGE_CONFLICT_ORIGIN): with
// an origin it is the catalogue, whatever the settings say. mergeClient
// replaces the catalogue's guarded HTTP client (the mock's).
func (s *Server) Start(mergeConfig mergeconflict.Config, mergeClient *http.Client) (func(), error) {
	// Native Spotify radio and restarting its daemon are host capabilities
	// (deployment.go): off on a remote or containerised install.
	var spotify SpotifyRadio = noSpotify{}
	var observer *spotifyObserver
	if s.prov.host.SpotifyRadio {
		var err error
		if observer, err = newSpotify(s.Cfg.SpotifyDaemon, s.Cfg.SpotifyConfig); err != nil {
			return nil, err
		}
		spotify = observer
	}
	s.libraryQuiet = 5 * time.Second
	broker := live.New()
	s.Stream = broker
	broker.Delivered = func(r *http.Request, revision int, fields []string, bytes int, elapsed time.Duration) {
		devtrace.Default.Emit(devtrace.Event{Kind: devtrace.KindData, From: "live", To: "browser", Person: devtrace.Default.BrowserName(devtrace.BrowserKey(r)),
			Trace: devtrace.Default.PublishedTrace(revision), Label: "Send " + strings.Join(fields, ", "), Ms: devtrace.Ms(elapsed), Detail: M{"revision": revision, "fields": fields, "bytes": bytes}})
	}
	s.Events.BindLive(broker.Instance(), broker.Publish)
	if mergeConfig.LongSeconds > 0 {
		s.mergeLongSeconds = float64(mergeConfig.LongSeconds)
	}
	var override *mergeconflict.Config
	if mergeConfig.Origin != "" {
		override = &mergeConfig
	}
	catalogue := newCatalogueRuntime(s, override, mergeClient)
	s.prov.mu.Lock()
	s.prov.catalogue = catalogue
	s.prov.mu.Unlock()
	s.Merge = catalogue
	s.Playlist = playlistResolver{}
	s.Spotify = spotify
	if observer != nil && !s.Cfg.ReadOnly && s.prov.host.Journal && s.Cfg.Volumio == "http://127.0.0.1:3000" &&
		s.Cfg.SocketURL == s.Cfg.Volumio && observer.origin == "http://127.0.0.1:9879" {
		s.Engine.spotifyRecovery = &spotifyRecovery{status: observer.sessionStatus, restart: restartSpotify}
	}

	transport := &volumioTransport{
		Client: volumio.New(s.Cfg.SocketURL, volumio.Options{Transports: s.Cfg.Transports}),
		events: make(chan Event),
		done:   make(chan struct{}),
	}
	s.Live = transport
	s.Radio = nativeRadio{transport}
	if err := s.Engine.Load(); err != nil {
		return nil, err
	}
	s.PublishQueue()
	s.publishSettings(s.Settings.Public())
	s.servicesChanged()
	broker.Update(M{"connection": M{"connected": false}})
	if err := s.offerBootstrap(); err != nil {
		return nil, err
	}
	s.bindPersistenceEvents()
	s.publishVotes()
	s.publishLibrary()
	journal := providererrors.NewProviderJournal(transport.Client)
	if s.prov.host.Journal && !s.Cfg.ReadOnly && !journal.Start() {
		s.App.Logger().Warn("provider_error_journal_unavailable")
	}

	// No player yet (a fresh install): nothing to connect to until one is set.
	if s.Cfg.SocketURL != "" {
		transport.Client.Start()
	}
	go transport.forward()
	libraryDone := make(chan struct{})
	enrichmentCtx, cancelEnrichment := context.WithCancel(context.Background())
	// Background work on enrichmentCtx; stop waits for all of it, so none
	// of it outlives the app it queries.
	var background sync.WaitGroup
	run := func(work func(context.Context)) { background.Go(func() { work(enrichmentCtx) }) }
	if !s.Cfg.ReadOnly {
		s.startDiscogs()
		s.startListenBrainz()
		run(s.runEnrichment)
		run(s.runLinking)
		go s.runLibrarySync(libraryDone)
		run(s.watchAccounts)
		s.startTidal()
		run(s.runProfiles)
		s.startFeatures()
		run(s.runFeatures)
		run(s.runSpotifyRefill)
		run(s.watchQueueSession)
		run(s.watchAfterHours)
		run(s.runRetention)
		if err := s.applyLogRetention(); err != nil {
			s.App.Logger().Warn("log retention", "error", err)
		}
		s.Settings.Watch(func(settings.Snapshot) {
			if err := s.applyLogRetention(); err != nil {
				s.App.Logger().Warn("log retention", "error", err)
			}
		})
	}
	run(s.watchPlugins)
	worker := make(chan struct{})
	go func() {
		defer close(worker)
		if s.Cfg.ReadOnly {
			s.observeShadow(transport)
		} else {
			s.Engine.Run()
		}
	}()
	return func() {
		cancelEnrichment()
		background.Wait()
		close(libraryDone)
		s.Engine.Close()
		journal.Close()
		transport.Close()
		spotify.Close()
		<-worker
		spotify.Close()
		s.Plays.Flush()
	}, nil
}

// A shadow follows the live player without running the scheduler or issuing
// playback commands. Its database is a separate copy.
func (s *Server) observeShadow(t *volumioTransport) {
	for {
		select {
		case <-s.Engine.Closed:
			return
		case event := <-t.Events():
			switch event.Kind {
			case "state":
				s.Events.Update(M{"player": s.PlayerPayload(event.Payload.(StateEvent).State), "connection": M{"connected": true}})
			case "connection":
				s.Events.Update(M{"connection": M{"connected": false}})
			}
		}
	}
}

type volumioTransport struct {
	*volumio.Client
	events chan Event
	done   chan struct{}
}

func transportError(err error) error {
	var provider *volumio.ProviderPlaybackError
	var transport *volumio.TransportError
	switch {
	case errors.As(err, &provider):
		return &KindError{Kind: ErrProviderPlayback, Msg: err.Error(), Err: err}
	case errors.As(err, &transport):
		return &KindError{Kind: ErrTransport, Msg: err.Error(), Err: err}
	default:
		return err
	}
}

func (t *volumioTransport) Close() {
	close(t.done)
	t.Client.Close()
}
func (t *volumioTransport) Events() <-chan Event { return t.events }
func (t *volumioTransport) Offer(e Event)        { t.Client.Offer(volumio.Event(e)) }

func (t *volumioTransport) forward() {
	for {
		select {
		case <-t.done:
			return
		case next := <-t.Client.Events():
			e := Event(next)
			switch v := e.Payload.(type) {
			case volumio.StateSample:
				e.Payload = StateEvent(v)
			case volumio.Failure:
				e.Payload = M{"id": v.ID, "uri": v.URI, "service": v.Service, "started": v.Started, "revision": v.Revision, "reason": v.Reason}
			case []any:
				if e.Kind == "native_queue" {
					e.Payload = queueItems(v)
				}
			}
			select {
			case t.events <- e:
			case <-t.done:
				return
			}
		}
	}
}
func (t *volumioTransport) Fresh() (M, error) {
	state, err := t.Client.Fresh()
	return state, transportError(err)
}
func (t *volumioTransport) Snapshot() (M, error) {
	state, err := t.Client.Snapshot()
	return state, transportError(err)
}
func (t *volumioTransport) Command(command string, params M) (M, error) {
	state, err := t.Client.Command(command, params)
	return state, transportError(err)
}
func (t *volumioTransport) Play(item M) error { return transportError(t.Client.Play(item)) }
func (t *volumioTransport) Replace(item M, matches func(M) bool) (M, error) {
	if err := t.Client.Replace(item, matches); err != nil {
		return nil, transportError(err)
	}
	return nil, nil
}
func (t *volumioTransport) SeekTo(position int, matches func(M) bool) (M, error) {
	state, err := t.Client.SeekTo(float64(position), matches)
	return state, transportError(err)
}
func (t *volumioTransport) ConsumedEnd() (*bool, error) {
	proof := t.Client.ConsumedEnd()
	return &proof, nil
}
func queueItems(items []any) []M {
	out := make([]M, 0, len(items))
	for _, item := range items {
		if entry, ok := item.(M); ok {
			out = append(out, entry)
		}
	}
	return out
}
func (t *volumioTransport) NativeQueue() ([]M, error) {
	items, err := t.Client.NativeQueue()
	return queueItems(items), transportError(err)
}
func (t *volumioTransport) YouTubeSettings() (M, error) {
	return t.Client.YoutubeSettings()
}
func (t *volumioTransport) SetYouTubeSettings(settings M) error {
	return t.Client.SetYoutubeSettings(settings)
}
func (t *volumioTransport) SearchPlugin(ctx context.Context, plugin, term string) (M, error) {
	data, err := t.Client.SearchPlugin(ctx, plugin, term)
	return data, transportError(err)
}

type nativeRadio struct{ player *volumioTransport }

func (r nativeRadio) Capabilities() M {
	out := M{}
	for service, cap := range nativeradio.Capabilities {
		out[service] = M{"supported": cap.Supported, "message": cap.Message}
	}
	return out
}
func (r nativeRadio) Prepare(_ Transport, seed M) (M, error) {
	session, err := nativeradio.Prepare(r.player, seed)
	return session, transportError(err)
}
func (r nativeRadio) Enable(_ Transport, session M) error {
	return transportError(nativeradio.Enable(r.player, session))
}
func (r nativeRadio) Restore(_ Transport, session M) error {
	return transportError(nativeradio.Restore(r.player, session))
}
func (r nativeRadio) Matches(state, track M) bool { return nativeradio.Matches(state, track) }

func recordingError(err error) error {
	var source *mergeconflict.SourceError
	if errors.As(err, &source) {
		return &SourceError{Msg: source.Message, Code: source.Code, Status: source.Status}
	}
	return err
}

type playlistResolver struct{}

func (r playlistResolver) Resolve(s *Server, link string) (M, error) {
	var parsed playlists.Parsed
	var err error
	service := s.catalogueService()
	var share []string
	if c := s.catalogue(); c != nil {
		if slug, ok := c.shareSlug(link); ok {
			share = []string{link, slug}
		}
	}
	if share == nil {
		parsed, err = playlists.ParseURL(link)
		if err != nil {
			return nil, playlistError(err)
		}
		provider, _ := playlists.ByKey(parsed.Provider)
		service = provider.Service()
	}
	if !s.ServiceSearchable(service) {
		return nil, &PlaylistError{Msg: fmt.Sprintf("%s is switched off for now.", s.ServiceName(service)), Code: "source_disabled", Status: 400}
	}
	select {
	case s.resolving <- struct{}{}:
		defer func() { <-s.resolving }()
	default:
		return nil, &PlaylistError{Msg: "Another playlist is loading. Try again in a moment.", Code: "busy", Status: 429}
	}
	var result M
	if share != nil {
		record, err := s.Merge.ResolveShare(share[1])
		if err != nil {
			return nil, err
		}
		result = playlists.TrackPreview(service, s.ServiceName(service), record, Str(record, "id"))
	} else {
		result, err = playlists.Resolve(parsed, func(uri string, offset *int) (any, error) {
			return s.BrowseExact(uri, offset)
		}, s.TrackEntry, func(title string) (M, error) {
			return s.SearchSources(context.Background(), title, ServiceKey(service))
		}, playlists.PublicMetadata)
		if err != nil {
			return nil, playlistError(err)
		}
	}
	result["title"] = Clean(result["title"], 300)
	result["art"] = ArtURL(s.ArtSource(result["albumart"]))
	delete(result, "albumart")
	return result, nil
}

func playlistError(err error) error {
	var p *playlists.PlaylistError
	if errors.As(err, &p) {
		return &PlaylistError{Msg: p.Message, Code: p.Code, Status: p.Status}
	}
	return err
}

func (s *Server) bindPersistenceEvents() {
	publishVote := func(e *core.RecordEvent) error {
		err := e.Next()
		s.publishVotes()
		return err
	}
	s.App.OnRecordAfterCreateSuccess("track_likes").BindFunc(publishVote)
	s.App.OnRecordAfterDeleteSuccess("track_likes").BindFunc(publishVote)
	s.App.OnRecordAfterUpdateSuccess("library_tracks").BindFunc(func(e *core.RecordEvent) error {
		err := e.Next()
		if e.Record.GetBool("genreEdited") {
			s.publishLibrary()
		}
		return err
	})
}
