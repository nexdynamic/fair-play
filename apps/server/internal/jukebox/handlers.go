package jukebox

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nexdynamic/fair-play/internal/access"
	"github.com/nexdynamic/fair-play/internal/devtrace"
	"github.com/nexdynamic/fair-play/internal/settings"
	"unicode/utf8"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
)

// ContentSecurityPolicy is sent with every page of the web app.
const ContentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; " +
	"font-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'"

var staticTypes = map[string]string{".html": "text/html; charset=utf-8", ".js": "text/javascript; charset=utf-8",
	".css": "text/css; charset=utf-8", ".svg": "image/svg+xml", ".woff2": "font/woff2",
	".woff": "font/woff", ".png": "image/png", ".ico": "image/x-icon",
	".webmanifest": "application/manifest+json", ".txt": "text/plain; charset=utf-8"}

var volumioMessages = map[string]string{
	"/api/search":  "The music sources didn’t answer that search. Try again in a moment.",
	"/api/browse":  "The music source didn’t return this collection. Try again in a moment.",
	"/api/sources": "Volumio didn’t list its music sources.",
}

// Routes registers Fair Play's API and the web app on PocketBase's router.
// PocketBase keeps its own routes (/api/collections/…, /api/realtime, /_/).
func (s *Server) Routes(se *core.ServeEvent) {
	r := se.Router
	r.BindFunc(s.traceRequests)
	need := access.Need
	s.handle(r, http.MethodGet, "/api/dev/stats", need(access.DiagnosticsRead), s.get(s.devStats))
	s.handle(r, http.MethodGet, "/api/dev/events", need(access.DiagnosticsRead), s.devEvents)
	s.handle(r, http.MethodGet, "/api/likes", need(access.LibraryRead), s.get(s.officeLikes))
	s.handle(r, http.MethodGet, "/api/likes/votes", need(access.LibraryRead), s.get(s.voteSnapshot))
	s.handle(r, http.MethodGet, "/api/likes/mine", need(access.LikesVote), s.get(s.myLikes))
	s.handle(r, http.MethodGet, "/api/me/stats", need(access.StatsOwn), s.get(s.myStats))
	s.handle(r, http.MethodGet, "/api/record", need(access.RecordRead).When(settings.FeatureRecord), s.get(s.record))
	s.handle(r, http.MethodGet, "/api/record/periods", need(access.RecordRead).When(settings.FeatureRecord), s.get(s.recordPeriods))
	s.handle(r, http.MethodPost, "/api/likes", need(access.LikesVote), s.post(s.setOfficeLike))
	s.handle(r, http.MethodPost, "/api/likes/genres", need(access.GenresEdit), s.post(s.setTrackGenres))
	s.handle(r, http.MethodGet, "/api/library", need(access.LibraryRead), s.sendLibrary)
	s.handle(r, http.MethodGet, "/api/genres", need(access.LibraryRead), s.get(s.genreList))
	s.handle(r, http.MethodGet, "/api/diagnostics", need(access.DiagnosticsRead), s.get(s.diagnostics))
	s.handle(r, http.MethodGet, "/api/vibes", need(access.LibraryRead).When(settings.FeatureVibes), s.get(s.vibes))
	s.vibeStudioRoutes(r)
	s.handle(r, http.MethodPost, "/api/library/import", need(access.LibraryEdit), s.post(s.importToLibrary))
	s.handle(r, http.MethodPost, "/api/library/tracks", need(access.LibraryEdit), s.post(s.addLibraryTrack))
	s.handle(r, http.MethodPost, "/api/library/tracks/remove", need(access.LibraryEdit), s.post(s.removeLibraryTrack))
	s.handle(r, http.MethodPost, "/api/library/tracks/restore", need(access.LibraryEdit), s.post(s.restoreLibraryTracks))
	s.handle(r, http.MethodPost, "/api/library/tracks/genres", need(access.GenresEdit), s.post(s.setTrackGenres))
	s.handle(r, http.MethodPost, "/api/library/collections", need(access.LibraryEdit), s.post(s.createCollection))
	s.handle(r, http.MethodPost, "/api/library/collections/update", need(access.LibraryEdit), s.post(s.updateCollection))
	s.handle(r, http.MethodPost, "/api/library/collections/remove", need(access.LibraryEdit), s.post(s.removeCollection))
	s.handle(r, http.MethodPost, "/api/library/collections/detach", need(access.LibraryEdit), s.post(s.detachCollection))
	s.handle(r, http.MethodPost, "/api/library/collections/sync", need(access.LibraryEdit), s.post(s.syncCollectionNow))
	s.handle(r, http.MethodGet, "/api/queue", need(access.QueueRead), s.get(func(e *core.RequestEvent) (any, error) { return s.GetQueue() }))
	s.handle(r, http.MethodGet, "/api/player", need(access.QueueRead), s.get(func(e *core.RequestEvent) (any, error) {
		state, err := s.FetchVolumio("getState", nil, 3*time.Second)
		if err != nil {
			return nil, err
		}
		return s.PlayerPayload(state), nil
	}))
	s.handle(r, http.MethodGet, "/api/sources", need(access.SearchUse), s.get(func(e *core.RequestEvent) (any, error) { return s.FetchVolumio("browse", nil, 30*time.Second) }))
	s.handle(r, http.MethodGet, "/api/search", need(access.SearchUse), s.get(func(e *core.RequestEvent) (any, error) {
		term := strings.TrimSpace(e.Request.URL.Query().Get("q"))
		if n := utf8.RuneCountInString(term); n < 3 || n > 120 {
			return nil, userErr("Search with 3–120 characters.")
		}
		source := e.Request.URL.Query().Get("source")
		if !e.Request.URL.Query().Has("source") {
			source = "all"
		}
		data, err := s.SearchSources(e.Request.Context(), term, source)
		if err != nil {
			return nil, err
		}
		return s.Normalise(data), nil
	}))
	s.handle(r, http.MethodGet, "/api/browse", need(access.SearchUse), s.get(func(e *core.RequestEvent) (any, error) {
		uri := e.Request.URL.Query().Get("uri")
		if _, err := s.folderService(uri); err != nil {
			return nil, err
		}
		data, err := s.BrowseExact(uri, nil)
		if err != nil {
			return nil, err
		}
		return s.Normalise(data), nil
	}))
	s.handle(r, http.MethodGet, "/api/art", access.Open("artwork is fetched by <img>, without credentials; only allowlisted hosts"), s.sendArt)
	if s.Stream != nil {
		events := need(access.QueueRead).Explain("signed-in browsers pass a single-use ticket; sends only the fields the viewer may see; ends when access changes")
		s.handle(r, http.MethodPost, "/api/events/ticket", need(access.QueueRead).Explain("a single-use ticket for the live stream, valid for a minute; refuses without a person"), s.post(s.liveTicket))
		s.handle(r, http.MethodGet, "/api/events", events, func(e *core.RequestEvent) error {
			if e.Request.URL.Query().Get("ticket") != "" && s.Actor(e).Person == nil {
				return s.replyError(e, &PlayerError{Msg: "Reconnect to the live stream.", Status: http.StatusUnauthorized, Code: "ticket_invalid"}, "")
			}
			return s.serveLive(e, events)
		})
	}

	s.handle(r, http.MethodPost, "/api/join", access.Open("creates a guest only while access.guests is on; renames the caller"), s.post(func(e *core.RequestEvent, body M) (any, error) {
		profile, err := s.Join(e, body)
		if err != nil {
			return nil, err
		}
		// A rename shows on every request already in the queue.
		s.queueChanged()
		return profile, nil
	}))
	s.handle(r, http.MethodPost, "/api/sign-in", access.Open("starts Google sign-in"), s.post(s.signIn))
	s.handle(r, http.MethodPost, "/api/sign-out", access.Open("forgets a legacy browser token"), s.post(s.signOut))
	s.handle(r, http.MethodPost, "/api/me", access.Open("the caller's own profile; refuses without a person"), s.post(func(e *core.RequestEvent, body M) (any, error) { return s.Me(e, body) }))
	// Claim an account nobody owns, or let your own go.
	s.handle(r, http.MethodPost, "/api/accounts/owner", need(access.AccountsOwn), s.post(func(e *core.RequestEvent, body M) (any, error) {
		person, err := s.Person(e, body)
		if err != nil {
			return nil, err
		}
		s.Engine.gate.Lock()
		err = s.ClaimMusicAccount(ServiceKey(AnyStr(body["source"])), body["claim"], person.Id)
		s.Engine.gate.Unlock()
		if err != nil {
			return nil, err
		}
		s.wakeLinking()
		s.publishLibrarySoon()
		s.PublishQueue()
		s.offer("presence")
		return s.GetQueue()
	}))
	s.handle(r, http.MethodPost, "/api/accounts/settings", need(access.AccountsOwn).Explain("owner only, checked by the handler"), s.post(func(e *core.RequestEvent, body M) (any, error) {
		person, err := s.Person(e, body)
		if err != nil {
			return nil, err
		}
		if err := s.SetAccountSettings(ServiceKey(AnyStr(body["source"])), body, person.Id); err != nil {
			return nil, err
		}
		s.accountsChanged()
		return s.GetQueue()
	}))
	s.handle(r, http.MethodPost, "/api/accounts", need(access.AccountsOwn).Explain("owner-only accounts checked by the handler"), s.post(func(e *core.RequestEvent, body M) (any, error) {
		person, err := s.Person(e, body)
		if err != nil {
			return nil, err
		}
		s.Engine.gate.Lock()
		err = s.SetMusicAccount(ServiceKey(AnyStr(body["source"])), body["enabled"], person.Id, person.GetString("name"))
		s.Engine.gate.Unlock()
		if err != nil {
			return nil, err
		}
		s.accountsChanged()
		return s.GetQueue()
	}))
	s.handle(r, http.MethodPost, "/api/playback", need(access.PlaybackControl).Explain("next needs playback.skip, except for your own request"), s.post(func(e *core.RequestEvent, body M) (any, error) {
		person, err := s.Person(e, body)
		if err != nil {
			return nil, err
		}
		skipAny := ActorOf(e) != nil && ActorOf(e).Grants.Has(access.PlaybackSkip)
		return s.Engine.ActionAs(body["action"], person.Id, skipAny)
	}))
	s.handle(r, http.MethodPost, "/api/vibe", need(access.VibeSet).When(settings.FeatureVibes), s.post(func(e *core.RequestEvent, body M) (any, error) {
		person, err := s.Person(e, body)
		if err != nil {
			return nil, err
		}
		value, present := body["vibe"]
		if present && value == nil {
			return s.Engine.SetVibe("", person.Id)
		}
		name, ok := value.(string)
		if !ok {
			return nil, userErr("Choose a vibe or clear it.")
		}
		return s.Engine.SetVibe(Clean(name, 80), person.Id)
	}))
	s.handle(r, http.MethodPost, "/api/playlists/resolve", need(access.SearchUse), s.post(func(e *core.RequestEvent, body M) (any, error) {
		if _, err := s.Person(e, body); err != nil {
			return nil, err
		}
		result, err := s.Playlist.Resolve(s, AnyStr(body["url"]))
		if IsVolumioError(err) {
			s.App.Logger().Warn("volumio", "error", err, "path", e.Request.URL.Path)
			var p *PlayerError
			errors.As(err, &p)
			return nil, &PlayerError{Msg: "The player didn’t open this link. Try again in a moment.", Status: 502, Code: p.Code}
		}
		return result, err
	}))
	s.handle(r, http.MethodPost, "/api/volume", need(access.PlaybackVolume), s.post(func(e *core.RequestEvent, body M) (any, error) {
		person, err := s.Person(e, body)
		if err != nil {
			return nil, err
		}
		return s.SetVolume(body, person.Id)
	}))
	for _, path := range []string{"/api/request", "/api/requests", "/api/reorder", "/api/remove", "/api/clear", "/api/retry"} {
		s.handle(r, http.MethodPost, path, need(access.QueueRequest).Explain("your own requests only"), s.post(s.changeQueue))
	}

	s.handle(r, http.MethodGet, "/api/instance", access.Open("public settings only"), s.get(s.publicSettings))
	s.handle(r, http.MethodGet, "/api/admin/settings", need(access.SettingsRead), s.get(s.adminSettings))
	s.handle(r, http.MethodPost, "/api/admin/settings", need(access.SettingsManage), s.post(s.changeSetting))
	s.handle(r, http.MethodPost, "/api/admin/claim", access.Open("needs the one-time bootstrap code"), s.post(s.claimAdmin))
	s.identityRoutes(r)
	s.dataRoutes(r)
	s.providerRoutes(r)

	s.playbackRoutes(r)

	s.handle(r, http.MethodGet, "/{path...}", access.Open("the web app; unknown /api/ paths answer 404"), s.sendStatic)
}

// offer wakes the playback engine (queue changed, presence changed).
func (s *Server) offer(kind string) {
	if s.Live != nil {
		s.Live.Offer(Event{Kind: kind, Revision: s.Live.Revision(), Trace: devtrace.Default.Ambient().Trace})
	}
}

func (s *Server) queueChanged() {
	s.PublishQueue()
	s.offer("queue")
}

func (s *Server) changeQueue(e *core.RequestEvent, body M) (any, error) {
	path := e.Request.URL.Path
	person, err := s.Person(e, body)
	if err != nil {
		return nil, err
	}
	switch path {
	case "/api/request", "/api/requests":
		var tracks []any
		if path == "/api/request" {
			track, ok := body["track"]
			if !ok {
				track = M{}
			}
			tracks = []any{track}
		} else {
			tracks, _ = body["tracks"].([]any)
		}
		if len(tracks) == 0 {
			return nil, userErr("Choose at least one track.")
		}
		if err := s.checkBatch(len(tracks)); err != nil {
			return nil, err
		}
		placement := "end"
		if p, ok := body["placement"]; ok {
			placement, _ = p.(string)
		}
		if placement != "end" && placement != "start" {
			return nil, userErr("Choose where new requests go: end or start.")
		}
		// Validate the whole batch first, so a bad track adds nothing at all.
		safe := make([]M, len(tracks))
		for i, track := range tracks {
			if safe[i], err = s.RequestTrack(track); err != nil {
				return nil, err
			}
			if s.isCatalogue(Str(safe[i], "service")) && Num(safe[i], "duration") >= s.mergeLongSeconds &&
				body["confirmLongRecordings"] != true {
				return nil, userErr("Confirm the long %s recording before adding it.", s.ServiceName(Str(safe[i], "service")))
			}
		}
		if err := s.addRequests(person.Id, safe, placement == "start"); err != nil {
			return nil, err
		}
	case "/api/reorder":
		s.mu.Lock()
		err = s.App.RunInTransaction(func(tx core.App) error { return s.ReorderRequests(tx.DB(), person.Id, body["ids"]) })
		s.mu.Unlock()
	case "/api/remove":
		err = s.exec(`DELETE FROM requests WHERE number = {:id} AND person = {:person} AND session = {:session} AND played IN (0, -1)`,
			dbx.Params{"id": requestID(body), "person": person.Id, "session": s.QueueSession()})
	case "/api/clear":
		// Every one of this person's waiting and failed requests; what's playing now keeps playing.
		err = s.exec(`DELETE FROM requests WHERE person = {:person} AND session = {:session} AND played IN (0, -1)`,
			dbx.Params{"person": person.Id, "session": s.QueueSession()})
	case "/api/retry":
		err = s.exec(`UPDATE requests SET played = 0, error = '' WHERE number = {:id} AND person = {:person} AND session = {:session} AND played = -1`,
			dbx.Params{"id": requestID(body), "person": person.Id, "session": s.QueueSession()})
	}
	if err != nil {
		return nil, err
	}
	s.queueChanged()
	return s.GetQueue()
}

func requestID(body M) int64 {
	value, ok := body["id"]
	if !ok {
		return 0
	}
	return int64(ToFloat(value))
}

func (s *Server) exec(query string, params dbx.Params) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db().NewQuery(query).Bind(params).Execute()
	return err
}

func (s *Server) addRequests(person string, tracks []M, first bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	session := s.QueueSession()
	return s.App.RunInTransaction(func(tx core.App) error {
		db := tx.DB()
		if err := s.checkQueueLimits(db, session, person, tracks); err != nil {
			return err
		}
		var next struct {
			Number int64 `db:"number"`
		}
		if err := db.NewQuery(`SELECT MAX(
			COALESCE((SELECT MAX(number) FROM requests), 0),
			COALESCE((SELECT CAST(state AS INTEGER) FROM runtime WHERE id = 'requestcounter1'), 0)
		) + 1 AS number`).One(&next); err != nil {
			return err
		}
		added := []any{}
		for i, track := range tracks {
			raw, _ := json.Marshal(track)
			number := next.Number + int64(i)
			_, err := db.NewQuery(`INSERT INTO requests (number, person, session, track, created, played, error, position)
				VALUES ({:number}, {:person}, {:session}, {:track}, {:created}, 0, '', 0)`).Bind(dbx.Params{
				"number": number, "person": person, "session": session, "track": string(raw), "created": s.Wall()}).Execute()
			if err != nil {
				return err
			}
			added = append(added, float64(number))
		}
		if _, err := db.NewQuery(`INSERT INTO runtime (id, state) VALUES ('requestcounter1', {:last})
			ON CONFLICT(id) DO UPDATE SET state = excluded.state`).
			Bind(dbx.Params{"last": fmt.Sprint(next.Number + int64(len(tracks)) - 1)}).Execute(); err != nil {
			return err
		}
		if !first {
			return nil
		}
		// Ahead of the person's earlier requests, in the batch's order. This only
		// reorders their own line (the same slots), so other people's turns and
		// first-timer priority are exactly as with 'end'.
		var earlier []struct {
			Number float64 `db:"number"`
		}
		err := db.NewQuery(`SELECT number FROM requests WHERE person = {:person} AND session = {:session} AND played = 0
			AND number < {:first} ORDER BY COALESCE(NULLIF(position, 0), number), number`).
			Bind(dbx.Params{"person": person, "session": session, "first": next.Number}).All(&earlier)
		if err != nil {
			return err
		}
		for _, row := range earlier {
			added = append(added, row.Number)
		}
		return s.ReorderRequests(db, person, added)
	})
}

// get wraps a JSON GET handler with Fair Play's error replies.
func (s *Server) get(handle func(e *core.RequestEvent) (any, error)) func(e *core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		data, err := handle(e)
		if err != nil {
			return s.replyError(e, err, "Fair Play hit a problem. It has been logged; try again in a moment.")
		}
		return reply(e, http.StatusOK, data)
	}
}

// post wraps a JSON POST handler: same-origin only, JSON only, bounded size.
func (s *Server) post(handle func(e *core.RequestEvent, body M) (any, error)) func(e *core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		if origin := e.Request.Header.Get("Origin"); origin != "" && origin != s.origin(e) {
			return reply(e, http.StatusForbidden, M{"error": "This request must come from the jukebox page."})
		}
		if kind, _, _ := mime.ParseMediaType(e.Request.Header.Get("Content-Type")); kind != "application/json" {
			return reply(e, http.StatusUnsupportedMediaType, M{"error": "JSON required."})
		}
		body, err := readBody(e.Request)
		if err == nil {
			var data any
			if data, err = handle(e, body); err == nil {
				return reply(e, http.StatusOK, data)
			}
		}
		return s.replyError(e, err, "Fair Play couldn’t save that. It has been logged; try again.")
	}
}

func readBody(r *http.Request) (M, error) {
	if r.ContentLength <= 0 || r.ContentLength > 800000 {
		return nil, userErr("Invalid request size.")
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 800001))
	if err != nil || len(raw) > 800000 {
		return nil, userErr("Invalid request size.")
	}
	var body any
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, userErr("Invalid request.")
	}
	m, ok := body.(map[string]any)
	if !ok {
		return nil, userErr("Invalid request.")
	}
	return M(m), nil
}

// origin is the page origin POSTs must come from.
func (s *Server) origin(e *core.RequestEvent) string {
	return s.requestOrigin(e)
}

// folderService checks a music folder uri a caller sent (to browse it or
// import it) and returns the service it belongs to: a known prefix, a
// bounded length, and the service switched on.
func (s *Server) folderService(uri string) (string, error) {
	supported := false
	for _, prefix := range []string{"tidal://", "soundcloud/", "ytmusic/", "spotify/", "spop/", "spotify:"} {
		supported = supported || strings.HasPrefix(uri, prefix)
	}
	if !supported || utf8.RuneCountInString(uri) > 12000 {
		return "", userErr("Unsupported music folder.")
	}
	service := strings.SplitN(uri, "/", 2)[0]
	if strings.HasPrefix(uri, "tidal://") {
		service = "tidal"
	} else if strings.HasPrefix(uri, "spotify:") {
		service = "spotify"
	}
	if !s.ServiceSearchable(service) {
		return "", &PlayerError{Msg: s.ServiceName(service) + " is switched off for now.", Status: 400, Code: "source_disabled"}
	}
	return service, nil
}

// publicMessage is the message of err that may be shown to anyone: the
// fixed message of Fair Play's own error kinds, or fallback for anything
// else (database, transport), whose text stays in the logs.
func publicMessage(err error, fallback string) string {
	var (
		user     *UserError
		player   *PlayerError
		source   *SourceError
		playlist *PlaylistError
	)
	switch {
	case errors.As(err, &source):
		return source.Msg
	case errors.As(err, &playlist):
		return playlist.Msg
	case errors.As(err, &player):
		return player.Msg
	case errors.As(err, &user):
		return user.Msg
	}
	return fallback
}

func (s *Server) replyError(e *core.RequestEvent, err error, fallback string) error {
	var (
		user     *UserError
		player   *PlayerError
		source   *SourceError
		playlist *PlaylistError
	)
	switch {
	case errors.As(err, &source):
		return reply(e, source.Status, M{"error": source.Msg, "code": source.Code})
	case errors.As(err, &playlist):
		return reply(e, playlist.Status, M{"error": playlist.Msg, "code": playlist.Code})
	case errors.As(err, &player):
		message := player.Msg
		if IsVolumioError(err) {
			s.App.Logger().Warn("volumio", "error", err, "detail", player.Detail, "path", e.Request.URL.Path)
			if e.Request.Method == http.MethodGet {
				if m, ok := volumioMessages[e.Request.URL.Path]; ok {
					message = m
				}
			}
		}
		return reply(e, player.Status, M{"error": message, "code": player.Code})
	case errors.As(err, &user):
		return reply(e, http.StatusBadRequest, M{"error": user.Msg, "code": "bad_request"})
	}
	s.App.Logger().Error("unexpected error", "path", e.Request.URL.Path, "error", err)
	return reply(e, http.StatusInternalServerError, M{"error": fallback, "code": "server_error"})
}

func reply(e *core.RequestEvent, status int, data any) error {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(data); err != nil {
		return err
	}
	h := e.Response.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	return sendBody(e, status, "application/json; charset=utf-8", bytes.TrimRight(buf.Bytes(), "\n"), nil)
}

// replyJSON sends JSON already encoded (and, optionally, already gzipped).
func replyJSON(e *core.RequestEvent, body, zipped []byte) error {
	h := e.Response.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	return sendBody(e, http.StatusOK, "application/json; charset=utf-8", body, zipped)
}

// sendArt serves allowlisted artwork from this origin (no mixed content, canvas-safe).
func (s *Server) sendArt(e *core.RequestEvent) error {
	source := s.ArtSource(e.Request.URL.Query().Get("src"))
	var body []byte
	var kind string
	err := errors.New("unsupported artwork")
	if source != "" && !s.cachedArt(source) {
		// Fetches cost an outbound request each: bounded per address.
		if limitErr := s.limited(e, limitArt); limitErr != nil {
			return s.replyError(e, limitErr, "")
		}
	}
	if source != "" {
		if body, kind, err = s.FetchArt(source); err != nil {
			host := ""
			if u, perr := url.Parse(s.artFetchURL(source)); perr == nil {
				host = u.Host
			}
			// Artwork problems never affect playback; the browser shows its fallback.
			s.App.Logger().Debug("artwork unavailable", "host", host, "error", err)
		}
	}
	if err != nil {
		return reply(e, http.StatusNotFound, M{"error": "Artwork unavailable.", "code": "art_unavailable"})
	}
	h := e.Response.Header()
	h.Set("Cache-Control", "public, max-age=86400")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	return e.Blob(http.StatusOK, kind, body)
}

// staticFile is the file inside StaticRoot for a request path, or "".
func (s *Server) staticFile(path string) (string, string) {
	if strings.ContainsAny(path, "\\\x00") {
		return "", ""
	}
	relative, err := url.PathUnescape(path)
	if err != nil {
		return "", ""
	}
	relative = strings.TrimLeft(relative, "/")
	if relative == "" {
		relative = "index.html"
	}
	for _, part := range strings.Split(relative, "/") {
		if part == "" || part == "." || part == ".." || strings.HasPrefix(part, ".") {
			return "", ""
		}
	}
	root, err := filepath.EvalSymlinks(mustAbs(s.Cfg.StaticRoot))
	if err != nil {
		return "", ""
	}
	file := filepath.Join(root, filepath.FromSlash(relative))
	file, err = filepath.EvalSymlinks(file)
	if err != nil || !strings.HasPrefix(file, root+string(filepath.Separator)) {
		return "", ""
	}
	if info, err := os.Stat(file); err != nil || !info.Mode().IsRegular() {
		return "", ""
	}
	kind := staticTypes[strings.ToLower(filepath.Ext(file))]
	if kind == "" {
		return "", ""
	}
	return file, kind
}

// sendStatic serves the compiled React app.
//
// Hashed files under /assets/ never change, so browsers keep them for a year;
// everything else is revalidated on every load so a deploy shows up at once.
// Paths without an extension fall back to index.html (the SPA's own routes,
// such as /auth/google/callback). Nothing outside StaticRoot is ever served.
func (s *Server) sendStatic(e *core.RequestEvent) error {
	path := e.Request.URL.Path
	if strings.HasPrefix(path, "/api/") {
		return reply(e, http.StatusNotFound, M{"error": "Not found"})
	}
	file, kind := s.staticFile(path)
	last := path[strings.LastIndex(path, "/")+1:]
	if file == "" && !strings.HasPrefix(path, "/assets/") && !strings.Contains(last, ".") {
		file, kind = s.staticFile("/index.html")
	}
	if file == "" {
		if _, err := os.Stat(filepath.Join(s.Cfg.StaticRoot, "index.html")); err != nil {
			return reply(e, http.StatusServiceUnavailable, M{"error": "The web app hasn’t been built. Run make build from the checkout.", "code": "frontend_missing"})
		}
		return reply(e, http.StatusNotFound, M{"error": "Not found"})
	}
	body, zipped, err := readStatic(file, kind)
	if err != nil {
		return fmt.Errorf("static %s: %w", path, err)
	}
	h := e.Response.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", ContentSecurityPolicy)
	if root, err := filepath.EvalSymlinks(mustAbs(s.Cfg.StaticRoot)); err == nil && filepath.Dir(file) == filepath.Join(root, "assets") {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-cache")
	}
	if zipped == nil {
		return e.Blob(http.StatusOK, kind, body)
	}
	return sendBody(e, http.StatusOK, kind, body, zipped)
}

func mustAbs(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	return abs
}
