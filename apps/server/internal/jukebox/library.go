package jukebox

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
)

// The office library: every track the office has collected, the playlists and
// releases they came in, and the likes on top.
//
//   - library_tracks: one row per playable track, keyed like a like
//     (provider plus track ID). A track stays while something holds it: it was
//     added on its own (pinned), it is in a collection, or someone likes it.
//   - library_collections: playlists and releases. A synced playlist mirrors
//     its source link; a managed one is edited here; a release (album, EP,
//     single) is a snapshot taken once.
//   - library_items: which tracks are in which collection, in order.
//
// Genres on tracks come from Last.fm (enrich.go) unless someone edits them;
// collections carry their own genres. Signed-in people change the library;
// guests can browse it and request from it.

const (
	collectionKinds = "playlist album ep single"
	syncEvery       = 6 * time.Hour
	maxImport       = 1000
)

type libraryTrackRow struct {
	Key        string  `db:"trackKey"`
	Track      string  `db:"track"`
	Genres     string  `db:"genres"`
	Enrichment string  `db:"enrichment"`
	DiscogsURL string  `db:"discogsUrl"`
	Pinned     bool    `db:"pinned"`
	AddedBy    string  `db:"addedBy"`
	AddedAt    float64 `db:"addedAt"`
	Count      int     `db:"count"`
	Edited     bool    `db:"genreEdited"`
	Recent     float64 `db:"recent"`
}

type collectionRow struct {
	ID        string  `db:"id"`
	Kind      string  `db:"kind"`
	Mode      string  `db:"mode"`
	Title     string  `db:"title"`
	Subtitle  string  `db:"subtitle"`
	Link      string  `db:"link"`
	SourceURI string  `db:"sourceUri"`
	SourceKey string  `db:"sourceKey"`
	Service   string  `db:"service"`
	Albumart  string  `db:"albumart"`
	Genres    string  `db:"genres"`
	CreatedBy string  `db:"createdBy"`
	CreatedAt float64 `db:"createdAt"`
	SyncedAt  float64 `db:"syncedAt"`
	SyncError string  `db:"syncError"`
}

const libraryTrackProjection = `SELECT t.trackKey, t.track, t.genres, t.enrichment, t.discogsUrl, t.pinned, t.addedBy, t.addedAt, t.genreEdited,
	count(v.id) AS count, coalesce(max(v.votedAt), 0) AS recent
	FROM library_tracks t LEFT JOIN track_likes v ON v.trackKey = t.trackKey WHERE t.removed = 0`

func jsonList(raw string) []string {
	out := []string{}
	_ = json.Unmarshal([]byte(raw), &out)
	if out == nil {
		out = []string{}
	}
	return out
}

func jsonText(value any) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}

// libraryEntry validates a track for the library. Unlike a request, its source
// may be switched off right now: the library keeps it until it can play again.
func libraryEntry(raw any) (M, string) {
	track, ok := raw.(M)
	if !ok {
		return nil, ""
	}
	uri, _ := track["uri"].(string)
	service := Str(track, "service")
	if prefix, known := trackPrefixes[service]; !isCatalogueURI(service, uri) && (!known || !strings.HasPrefix(uri, prefix)) {
		return nil, ""
	}
	key, _ := likeIdentity(uri, service)
	title := Clean(track["title"], 300)
	if key == "" || title == "" {
		return nil, ""
	}
	source := Services[service]
	if source == "" {
		source = Clean(track["source"], 60)
	}
	safe := M{"uri": uri, "service": service, "source": source, "title": title,
		"artist": Clean(track["artist"], 300), "album": Clean(track["album"], 300),
		"duration": math.Max(0, math.Min(86400, math.Trunc(ToFloat(track["duration"]))))}
	if art, _ := track["albumart"].(string); art != "" {
		safe["albumart"] = art
	}
	if track["explicit"] == true {
		safe["explicit"] = true
	}
	return safe, key
}

// addTracks puts tracks in the library (pinned ones were added on their own)
// and returns their keys in order, without duplicates.
func (s *Server) addTracks(tx core.App, tracks []M, person string, pinned bool) ([]string, error) {
	keys, seen := []string{}, map[string]bool{}
	for _, raw := range tracks {
		if art := s.ArtSource(raw["albumart"]); art != "" {
			raw = With(raw, "albumart", art)
		} else {
			raw = With(raw, "albumart", "")
		}
		track, key := libraryEntry(raw)
		if key == "" || seen[key] {
			continue
		}
		if service := Str(track, "service"); Services[service] == "" {
			if !s.isCatalogue(service) {
				continue // only the configured catalogue's recordings
			}
			track["source"] = s.ServiceName(service)
		}
		seen[key] = true
		keys = append(keys, key)
		_, err := tx.DB().NewQuery(`INSERT INTO library_tracks
			(trackKey, track, genres, genreEdited, tags, enrichment, enrichAttempts, enrichAfter, pinned, addedBy, addedAt)
			VALUES ({:key}, {:track}, '[]', 0, '[]', 'pending', 0, 0, {:pinned}, {:person}, {:now})
			ON CONFLICT(trackKey) DO UPDATE SET pinned = max(pinned, excluded.pinned),
				removed = CASE WHEN excluded.pinned THEN 0 ELSE removed END`).
			Bind(dbx.Params{"key": key, "track": jsonText(track), "pinned": pinned, "person": person, "now": s.Wall()}).Execute()
		if err != nil {
			return nil, err
		}
	}
	return keys, nil
}

// pruneLibrary drops tracks nothing holds any more.
func pruneLibrary(tx core.App) error {
	_, err := tx.DB().NewQuery(`DELETE FROM library_tracks WHERE pinned = 0
		AND NOT EXISTS (SELECT 1 FROM library_items i WHERE i.trackKey = library_tracks.trackKey)
		AND NOT EXISTS (SELECT 1 FROM track_likes v WHERE v.trackKey = library_tracks.trackKey)`).Execute()
	return err
}

func setItems(tx core.App, collection string, keys []string) error {
	if _, err := tx.DB().Delete("library_items", dbx.HashExp{"collection": collection}).Execute(); err != nil {
		return err
	}
	for i, key := range keys {
		if _, err := tx.DB().Insert("library_items", dbx.Params{"collection": collection, "trackKey": key, "position": i + 1}).Execute(); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) libraryEditor(e *core.RequestEvent) (*core.Record, error) {
	person, err := officeMember(e)
	if err != nil {
		return nil, playerErr("Sign in to change the library.", 403, "library_sign_in")
	}
	if s.Cfg.ReadOnly {
		return nil, playerErr("The library is read-only here.", 403, "library_read_only")
	}
	return person, nil
}

func (s *Server) changedLibrary() {
	s.wakeEnrichment()
	s.publishLibrary()
}

// Background imports and tagging can commit many related changes in a burst.
func (s *Server) publishLibrarySoon() {
	if s.libraryQuiet <= 0 {
		s.publishLibrary()
		return
	}
	s.libraryMu.Lock()
	if s.libraryPending {
		s.libraryMu.Unlock()
		return
	}
	s.libraryPending = true
	s.libraryMu.Unlock()
	time.AfterFunc(s.libraryQuiet, func() {
		s.libraryMu.Lock()
		s.libraryPending = false
		s.libraryMu.Unlock()
		s.publishLibrary()
	})
}

func (s *Server) publishLibrary() {
	s.libraryMu.Lock()
	defer s.libraryMu.Unlock()
	revision := s.libraryRevision.Add(1)
	s.forgetLibrary()
	if s.Stream == nil {
		return
	}
	data, err := s.library(false)
	if err != nil {
		s.App.Logger().Warn("library_snapshot", "error", err)
		s.Events.Update(M{"libraryRecovery": revision})
		return
	}
	changes := M{"libraryTracks": data["tracks"], "libraryCollections": data["collections"], "libraryPeople": data["people"], "libraryRecovery": 0}
	if cards, err := s.vibes(nil); err == nil {
		changes["vibeCards"] = cards
	}
	s.Events.Update(changes)
}

// library is everything in one answer: a few thousand rows is small, and the
// browser filters and sorts it without round trips.
func (s *Server) library(includeLikes bool) (M, error) {
	enabled := s.likeSources()
	var rows []libraryTrackRow
	query := s.App.RecordQuery("library_tracks").
		Select("trackKey", "track", "genres", "enrichment", "discogsUrl", "pinned", "addedBy", "addedAt").
		Where(dbx.HashExp{"removed": 0}).OrderBy("addedAt DESC", "trackKey")
	if err := query.All(&rows); err != nil {
		return nil, err
	}
	var items []struct {
		Collection string `db:"collection"`
		Key        string `db:"trackKey"`
	}
	if err := s.App.RecordQuery("library_items").Select("collection", "trackKey").OrderBy("collection", "position").All(&items); err != nil {
		return nil, err
	}
	members, inCollections := map[string][]string{}, map[string][]string{}
	for _, item := range items {
		members[item.Collection] = append(members[item.Collection], item.Key)
		inCollections[item.Key] = append(inCollections[item.Key], item.Collection)
	}
	people := []string{}
	var votes map[string]likeTotals
	if includeLikes {
		var err error
		votes, err = s.likeTotals()
		if err != nil {
			return nil, err
		}
		for _, vote := range votes {
			people = append(people, vote.People...)
		}
	}
	links, err := s.linkSources()
	if err != nil {
		return nil, err
	}
	tracks := make([]M, 0, len(rows))
	for _, row := range rows {
		var track M
		if err := json.Unmarshal([]byte(row.Track), &track); err != nil {
			return nil, err
		}
		collections := inCollections[row.Key]
		if collections == nil {
			collections = []string{}
		}
		people = append(people, row.AddedBy)
		// Marked so a request from the library may play from another matched source.
		track["library"] = true
		item := M{"key": row.Key, "track": s.WithArt(track), "genres": jsonList(row.Genres),
			"enrichment": row.Enrichment, "discogsUrl": row.DiscogsURL, "pinned": row.Pinned, "addedBy": row.AddedBy, "addedAt": row.AddedAt,
			"available": available(track, links[row.Key], enabled), "versions": versionSources(links[row.Key]), "collections": collections}
		if includeLikes {
			vote := votes[row.Key]
			item["count"], item["recent"], item["likedBy"] = len(vote.People), vote.Recent, append([]string{}, vote.People...)
		}
		tracks = append(tracks, item)
	}
	var collectionRows []collectionRow
	if err := s.App.RecordQuery("library_collections").OrderBy("createdAt DESC", "id").All(&collectionRows); err != nil {
		return nil, err
	}
	for _, row := range collectionRows {
		people = append(people, row.CreatedBy)
	}
	// Who added and who likes what is public within the office; emails never are.
	who, err := s.Who(people)
	if err != nil {
		return nil, err
	}
	collections := make([]M, 0, len(collectionRows))
	for _, row := range collectionRows {
		keys := members[row.ID]
		if keys == nil {
			keys = []string{}
		}
		collections = append(collections, s.collectionJSON(row, keys))
	}
	return M{"tracks": tracks, "collections": collections, "people": who}, nil
}

func (s *Server) collectionJSON(row collectionRow, keys []string) M {
	return M{"id": row.ID, "kind": row.Kind, "mode": row.Mode, "title": row.Title, "subtitle": row.Subtitle,
		"link": row.Link, "service": row.Service, "art": ArtURL(s.ArtSource(row.Albumart)), "genres": jsonList(row.Genres),
		"tracks": keys, "createdBy": row.CreatedBy,
		"createdAt": row.CreatedAt, "syncedAt": row.SyncedAt, "syncError": row.SyncError}
}

func (s *Server) collection(id string) (collectionRow, error) {
	var row collectionRow
	err := s.App.RecordQuery("library_collections").Where(dbx.HashExp{"id": id}).One(&row)
	if errors.Is(err, sql.ErrNoRows) {
		return row, playerErr("That playlist is no longer in the library.", 404, "collection_missing")
	}
	return row, err
}

// fetched is what a source currently holds: the tracks to keep and how to describe it.
type fetched struct {
	kind, title, subtitle, service, albumart, sourceKey string
	tracks                                              []M
}

func sourceKey(parts ...string) string {
	digest := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(digest[:16])
}

// fetchLink resolves a pasted share link (playlist, album, mix or track).
func (s *Server) fetchLink(link string) (fetched, error) {
	if s.Playlist == nil {
		return fetched{}, userErr("Links can’t be imported here.")
	}
	result, err := s.Playlist.Resolve(s, link)
	if err != nil {
		return fetched{}, err
	}
	out := fetched{kind: Str(result, "kind"), title: Clean(result["title"], 300), service: Str(result, "service"),
		sourceKey: sourceKey(Str(result, "provider"), Str(result, "kind"), Str(result, "id"))}
	if out.kind == "mix" {
		out.kind = "playlist"
	}
	// Tracks from a source that is switched off still join the library.
	for _, track := range trackMaps(result["tracks"]) {
		if Str(track, "uri") != "" {
			if out.albumart == "" {
				out.albumart, _ = track["albumart"].(string)
			}
			out.tracks = append(out.tracks, track)
		}
	}
	if out.kind == "album" && len(out.tracks) > 0 {
		out.subtitle = Clean(out.tracks[0]["artist"], 300)
	}
	return out, nil
}

// fetchFolder browses a Volumio folder from search (an album or playlist).
func (s *Server) fetchFolder(uri, service string) (fetched, error) {
	data, err := s.BrowseExact(uri, nil)
	if err != nil {
		return fetched{}, err
	}
	out := fetched{service: service, sourceKey: sourceKey("folder", service, uri)}
	for _, track := range trackMaps(s.Normalise(data)["tracks"]) {
		if out.albumart == "" {
			out.albumart, _ = track["albumart"].(string)
		}
		out.tracks = append(out.tracks, track)
	}
	return out, nil
}

func (s *Server) fetchCollection(row collectionRow) (fetched, error) {
	if row.Link != "" {
		return s.fetchLink(row.Link)
	}
	return s.fetchFolder(row.SourceURI, row.Service)
}

// importToLibrary adds a link or a folder from search as a collection.
func (s *Server) importToLibrary(e *core.RequestEvent, body M) (any, error) {
	person, err := s.libraryEditor(e)
	if err != nil {
		return nil, err
	}
	link := strings.TrimSpace(AnyStr(body["url"]))
	uri := AnyStr(body["uri"])
	var source fetched
	switch {
	case link != "":
		source, err = s.fetchLink(link)
	case uri != "":
		// The service is the uri's own, not what the caller says it is.
		var service string
		if service, err = s.folderService(uri); err != nil {
			return nil, err
		}
		source, err = s.fetchFolder(uri, ServiceKey(service))
		source.kind = strings.ToLower(AnyStr(body["kind"]))
		source.title = Clean(body["title"], 300)
		source.subtitle = Clean(body["artist"], 300)
	default:
		return nil, userErr("Paste a music link.")
	}
	if err != nil {
		return nil, err
	}
	if source.kind == "track" {
		keys, err := s.addLooseTracks(source.tracks, person.Id)
		if err != nil {
			return nil, err
		}
		return M{"tracks": keys}, nil
	}
	if !strings.Contains(" "+collectionKinds+" ", " "+source.kind+" ") || source.title == "" {
		return nil, userErr("Only playlists, albums, EPs and singles can be added to the library.")
	}
	if len(source.tracks) == 0 {
		return nil, userErr("That %s has no playable tracks.", source.kind)
	}
	if len(source.tracks) > maxImport {
		source.tracks = source.tracks[:maxImport]
	}
	mode := "release"
	if source.kind == "playlist" {
		mode = AnyStr(body["mode"])
		if mode == "" {
			mode = "synced"
		}
		if mode != "synced" && mode != "managed" {
			return nil, userErr("Choose whether the playlist stays in sync.")
		}
	}
	genres, err := s.canonicalGenres(anyList(body["genres"]), person.Id)
	if err != nil {
		return nil, err
	}
	var existing string
	_ = s.db().NewQuery(`SELECT id FROM library_collections WHERE sourceKey = {:key} AND mode <> 'managed' LIMIT 1`).
		Bind(dbx.Params{"key": source.sourceKey}).Row(&existing)
	if existing != "" && mode != "managed" {
		return M{"collection": existing, "existing": true}, nil
	}
	var id string
	err = s.App.RunInTransaction(func(tx core.App) error {
		keys, err := s.addTracks(tx, source.tracks, person.Id, false)
		if err != nil {
			return err
		}
		collections, err := tx.FindCollectionByNameOrId("library_collections")
		if err != nil {
			return err
		}
		record := core.NewRecord(collections)
		record.Load(map[string]any{"kind": source.kind, "mode": mode, "title": source.title, "subtitle": source.subtitle,
			"link": link, "sourceUri": uri, "sourceKey": source.sourceKey, "service": ServiceKey(source.service),
			"albumart": s.ArtSource(source.albumart), "genres": genres, "createdBy": person.Id, "createdAt": s.Wall(),
			"syncedAt": s.Wall(), "syncError": ""})
		if err := tx.SaveNoValidate(record); err != nil {
			return err
		}
		id = record.Id
		return setItems(tx, id, keys)
	})
	if err != nil {
		return nil, err
	}
	s.changedLibrary()
	return M{"collection": id, "existing": false}, nil
}

// trackMaps reads a track list whether it came from JSON ([]any) or from a
// Go provider ([]map[string]any, as the playlist resolver returns).
func trackMaps(value any) []M {
	switch list := value.(type) {
	case []M:
		return list
	case []any:
		out := make([]M, 0, len(list))
		for _, raw := range list {
			if track, ok := raw.(M); ok {
				out = append(out, track)
			}
		}
		return out
	}
	return nil
}

func anyList(value any) []any {
	list, _ := value.([]any)
	return list
}

func (s *Server) addLooseTracks(tracks []M, person string) ([]string, error) {
	var keys []string
	err := s.App.RunInTransaction(func(tx core.App) error {
		var err error
		keys, err = s.addTracks(tx, tracks, person, true)
		return err
	})
	if err != nil {
		return nil, err
	}
	if len(keys) == 0 {
		return nil, userErr("That track can’t be added to the library.")
	}
	s.changedLibrary()
	return keys, nil
}

// addLibraryTrack adds one track from search or Now Playing, optionally to a managed playlist.
func (s *Server) addLibraryTrack(e *core.RequestEvent, body M) (any, error) {
	person, err := s.libraryEditor(e)
	if err != nil {
		return nil, err
	}
	track, ok := body["track"].(M)
	if !ok {
		return nil, userErr("Choose a track to add.")
	}
	collection := AnyStr(body["collection"])
	if collection == "" {
		keys, err := s.addLooseTracks([]M{track}, person.Id)
		if err != nil {
			return nil, err
		}
		return M{"key": keys[0]}, nil
	}
	row, err := s.collection(collection)
	if err != nil {
		return nil, err
	}
	if row.Mode != "managed" {
		return nil, userErr("Only Fair Play playlists can be edited. Detach a synced playlist first.")
	}
	var key string
	err = s.App.RunInTransaction(func(tx core.App) error {
		keys, err := s.addTracks(tx, []M{track}, person.Id, false)
		if err != nil || len(keys) == 0 {
			if err == nil {
				err = userErr("That track can’t be added to the library.")
			}
			return err
		}
		key = keys[0]
		_, err = tx.DB().NewQuery(`INSERT INTO library_items (collection, trackKey, position)
			VALUES ({:id}, {:key}, (SELECT coalesce(max(position), 0) + 1 FROM library_items WHERE collection = {:id}))
			ON CONFLICT(collection, trackKey) DO NOTHING`).Bind(dbx.Params{"id": collection, "key": key}).Execute()
		return err
	})
	if err != nil {
		return nil, err
	}
	s.changedLibrary()
	return M{"key": key}, nil
}

func libraryKey(body M) (string, error) {
	key := AnyStr(body["key"])
	if !likeKeyPattern.MatchString(key) {
		return "", userErr("Choose a track.")
	}
	return key, nil
}

// libraryKeys is the one track ("key") or several ("keys") a request names.
func libraryKeys(body M) ([]string, error) {
	raw := List(body, "keys")
	if raw == nil {
		key, err := libraryKey(body)
		return []string{key}, err
	}
	if len(raw) == 0 || len(raw) > maxImport {
		return nil, userErr("Choose a track.")
	}
	keys := make([]string, 0, len(raw))
	for _, value := range raw {
		key, err := libraryKey(M{"key": value})
		if err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, nil
}

// removeLibraryTrack takes a track out of a managed playlist, or out of the
// library: it is hidden rather than deleted, so its likes and playlists stay,
// a synced playlist doesn't bring it back, and restoring it is exact. Adding
// it again on purpose (or liking it) brings it back.
func (s *Server) removeLibraryTrack(e *core.RequestEvent, body M) (any, error) {
	if _, err := s.libraryEditor(e); err != nil {
		return nil, err
	}
	collection := AnyStr(body["collection"])
	if collection == "" {
		keys, err := libraryKeys(body)
		if err != nil {
			return nil, err
		}
		if err := s.setRemoved(keys, s.Wall()); err != nil {
			return nil, err
		}
		s.changedLibrary()
		return M{"removed": keys}, nil
	}
	key, err := libraryKey(body)
	if err != nil {
		return nil, err
	}
	if collection != "" {
		row, err := s.collection(collection)
		if err != nil {
			return nil, err
		}
		if row.Mode != "managed" {
			return nil, userErr("Only Fair Play playlists can be edited. Detach a synced playlist first.")
		}
	}
	err = s.App.RunInTransaction(func(tx core.App) error {
		if _, err := tx.DB().NewQuery(`DELETE FROM library_items WHERE collection = {:id} AND trackKey = {:key}`).
			Bind(dbx.Params{"id": collection, "key": key}).Execute(); err != nil {
			return err
		}
		return pruneLibrary(tx)
	})
	if err != nil {
		return nil, err
	}
	s.changedLibrary()
	return M{"removed": key}, nil
}

// restoreLibraryTracks undoes removing tracks from the library.
func (s *Server) restoreLibraryTracks(e *core.RequestEvent, body M) (any, error) {
	if _, err := s.libraryEditor(e); err != nil {
		return nil, err
	}
	keys, err := libraryKeys(body)
	if err != nil {
		return nil, err
	}
	if err := s.setRemoved(keys, 0); err != nil {
		return nil, err
	}
	s.changedLibrary()
	return M{"restored": keys}, nil
}

func (s *Server) setRemoved(keys []string, at float64) error {
	return s.App.RunInTransaction(func(tx core.App) error {
		for _, key := range keys {
			if _, err := tx.DB().Update("library_tracks", dbx.Params{"removed": at}, dbx.HashExp{"trackKey": key}).Execute(); err != nil {
				return err
			}
		}
		return nil
	})
}

// setTrackGenres replaces a track's genres; Last.fm won't change them afterwards.
func (s *Server) setTrackGenres(e *core.RequestEvent, body M) (any, error) {
	person, err := s.libraryEditor(e)
	if err != nil {
		return nil, err
	}
	key, err := libraryKey(body)
	if err != nil {
		return nil, err
	}
	genres, err := s.canonicalGenres(anyList(body["genres"]), person.Id)
	if err != nil {
		return nil, err
	}
	err = s.App.RunInTransaction(func(tx core.App) error {
		record, err := tx.FindFirstRecordByData("library_tracks", "trackKey", key)
		if errors.Is(err, sql.ErrNoRows) {
			return playerErr("That track is no longer in the library.", 404, "library_track_missing")
		}
		if err != nil {
			return err
		}
		record.Set("genres", genres)
		record.Set("genreEdited", true)
		record.Set("discogsUrl", "")
		return tx.Save(record)
	})
	if err != nil {
		return nil, err
	}
	// The after-success hook publishes native writes. Test harnesses without
	// a live broker still need to invalidate the HTTP snapshot cache.
	if s.Stream == nil {
		s.publishLibrary()
	}
	return M{"key": key, "genres": genres}, nil
}

// createCollection makes an empty Fair Play playlist.
func (s *Server) createCollection(e *core.RequestEvent, body M) (any, error) {
	person, err := s.libraryEditor(e)
	if err != nil {
		return nil, err
	}
	title := Clean(body["title"], 120)
	if title == "" {
		return nil, userErr("Name the playlist.")
	}
	genres, err := s.canonicalGenres(anyList(body["genres"]), person.Id)
	if err != nil {
		return nil, err
	}
	collections, err := s.App.FindCollectionByNameOrId("library_collections")
	if err != nil {
		return nil, err
	}
	record := core.NewRecord(collections)
	record.Load(map[string]any{"kind": "playlist", "mode": "managed", "title": title, "genres": genres,
		"createdBy": person.Id, "createdAt": s.Wall()})
	if err := s.App.SaveNoValidate(record); err != nil {
		return nil, err
	}
	s.publishLibrary()
	return M{"collection": record.Id}, nil
}

// updateCollection sets genres (anyone signed in) or renames (its owner, Fair Play playlists only).
func (s *Server) updateCollection(e *core.RequestEvent, body M) (any, error) {
	person, err := s.libraryEditor(e)
	if err != nil {
		return nil, err
	}
	row, err := s.collection(AnyStr(body["id"]))
	if err != nil {
		return nil, err
	}
	updates := dbx.Params{}
	if raw, ok := body["genres"]; ok {
		genres, err := s.canonicalGenres(anyList(raw), person.Id)
		if err != nil {
			return nil, err
		}
		updates["genres"] = jsonText(genres)
	}
	if raw, ok := body["title"]; ok {
		title := Clean(raw, 120)
		if row.Mode != "managed" || row.CreatedBy != person.Id {
			return nil, playerErr("Only the person who made this playlist can rename it.", 403, "collection_owner")
		}
		if title == "" {
			return nil, userErr("Name the playlist.")
		}
		updates["title"] = title
	}
	if len(updates) == 0 {
		return nil, userErr("Nothing to change.")
	}
	if _, err := s.db().Update("library_collections", updates, dbx.HashExp{"id": row.ID}).Execute(); err != nil {
		return nil, err
	}
	s.publishLibrary()
	return M{"collection": row.ID}, nil
}

func (s *Server) ownedCollection(e *core.RequestEvent, body M) (collectionRow, error) {
	person, err := s.libraryEditor(e)
	if err != nil {
		return collectionRow{}, err
	}
	row, err := s.collection(AnyStr(body["id"]))
	if err != nil {
		return row, err
	}
	if row.CreatedBy != person.Id {
		return row, playerErr("Only the person who added this can change it.", 403, "collection_owner")
	}
	return row, nil
}

// removeCollection deletes a collection; its tracks stay if anything else
// holds them. The library is the office's, so anyone who can change it can
// remove a playlist or release (syncing and detaching stay with its owner).
func (s *Server) removeCollection(e *core.RequestEvent, body M) (any, error) {
	if _, err := s.libraryEditor(e); err != nil {
		return nil, err
	}
	row, err := s.collection(AnyStr(body["id"]))
	if err != nil {
		return nil, err
	}
	err = s.App.RunInTransaction(func(tx core.App) error {
		for _, query := range []string{`DELETE FROM library_items WHERE collection = {:id}`, `DELETE FROM library_collections WHERE id = {:id}`} {
			if _, err := tx.DB().NewQuery(query).Bind(dbx.Params{"id": row.ID}).Execute(); err != nil {
				return err
			}
		}
		return pruneLibrary(tx)
	})
	if err != nil {
		return nil, err
	}
	s.publishLibrary()
	return M{"removed": row.ID}, nil
}

// detachCollection stops syncing: the playlist becomes Fair Play's to edit.
func (s *Server) detachCollection(e *core.RequestEvent, body M) (any, error) {
	row, err := s.ownedCollection(e, body)
	if err != nil {
		return nil, err
	}
	if row.Mode != "synced" {
		return nil, userErr("Only synced playlists can be detached.")
	}
	if _, err := s.db().Update("library_collections", dbx.Params{"mode": "managed", "syncError": ""}, dbx.HashExp{"id": row.ID}).Execute(); err != nil {
		return nil, err
	}
	s.publishLibrary()
	return M{"collection": row.ID}, nil
}

func (s *Server) syncCollectionNow(e *core.RequestEvent, body M) (any, error) {
	if _, err := s.libraryEditor(e); err != nil {
		return nil, err
	}
	row, err := s.collection(AnyStr(body["id"]))
	if err != nil {
		return nil, err
	}
	if row.Mode != "synced" {
		return nil, userErr("Only synced playlists follow their source.")
	}
	if err := s.syncCollection(row); err != nil {
		return nil, err
	}
	return M{"collection": row.ID}, nil
}

// syncCollection makes a synced playlist match its source. A failure is kept
// on the playlist and its tracks stay as they were.
func (s *Server) syncCollection(row collectionRow) error {
	source, err := s.fetchCollection(row)
	if err == nil && len(source.tracks) == 0 {
		err = userErr("The playlist is empty or no longer available.")
	}
	if err != nil {
		var playlist *PlaylistError
		if errors.As(err, &playlist) && playlist.Code == "busy" {
			return err // Try again on the next pass.
		}
		_, _ = s.db().Update("library_collections", dbx.Params{"syncError": publicMessage(err, "The playlist couldn't be synced."), "syncedAt": s.Wall()}, dbx.HashExp{"id": row.ID}).Execute()
		s.publishLibrarySoon()
		return err
	}
	if len(source.tracks) > maxImport {
		source.tracks = source.tracks[:maxImport]
	}
	err = s.App.RunInTransaction(func(tx core.App) error {
		keys, err := s.addTracks(tx, source.tracks, row.CreatedBy, false)
		if err != nil {
			return err
		}
		if err := setItems(tx, row.ID, keys); err != nil {
			return err
		}
		updates := dbx.Params{"syncedAt": s.Wall(), "syncError": ""}
		if source.title != "" {
			updates["title"] = source.title
		}
		if art := s.ArtSource(source.albumart); art != "" {
			updates["albumart"] = art
		}
		if _, err := tx.DB().Update("library_collections", updates, dbx.HashExp{"id": row.ID}).Execute(); err != nil {
			return err
		}
		return pruneLibrary(tx)
	})
	if err != nil {
		return err
	}
	s.changedLibrary()
	return nil
}

// runLibrarySync keeps synced playlists fresh, one at a time.
func (s *Server) runLibrarySync(done <-chan struct{}) {
	ticker := time.NewTicker(15 * time.Minute)
	defer ticker.Stop()
	for {
		var due []collectionRow
		if every := s.syncInterval(); every > 0 {
			_ = s.db().NewQuery(`SELECT * FROM library_collections WHERE mode = 'synced' AND syncedAt < {:before} ORDER BY syncedAt`).
				Bind(dbx.Params{"before": s.Wall() - every.Seconds()}).All(&due)
		}
		for _, row := range due {
			select {
			case <-done:
				return
			default:
			}
			if err := s.syncCollection(row); err != nil {
				s.App.Logger().Info("library sync", "collection", row.ID, "error", err)
			}
		}
		select {
		case <-done:
			return
		case <-ticker.C:
		}
	}
}
