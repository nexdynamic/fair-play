package jukebox

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
)

const likeHistorySize = 256
const likeHistoryAge = 30 * time.Minute

var (
	likeKeyPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
	tidalLikeURI   = regexp.MustCompile(`^tidal://song/[0-9]+$`)
)

// likeSighting ties a vote to a track the server actually showed on Now Playing.
type likeSighting struct {
	track  M
	genres []string
	seen   time.Time
}

type officeLike struct {
	Key       string   `json:"key"`
	Track     M        `json:"track"`
	Genres    []string `json:"genres"`
	Count     int      `json:"count"`
	Recent    float64  `json:"recent"`
	Available bool     `json:"available"`
}

type officeLikeRow struct {
	Key    string  `db:"trackKey"`
	Track  string  `db:"track"`
	Genres string  `db:"genres"`
	Count  int     `db:"count"`
	Recent float64 `db:"recent"`
}

// Canonical IDs are provider-scoped. A title match alone never identifies a vote.
func likeIdentity(uri, service string) (string, string) {
	if uri == "" || len(uri) > 12000 {
		return "", ""
	}
	service = ServiceKey(service)
	id := uri
	switch {
	case (service == "tidal" || service == "mpd") && tidalLikeURI.MatchString(uri):
		service = "tidal"
	case service == "spotify" && spotifyTrack.MatchString(uri):
	case isCatalogueURI(service, uri):
	case service == "soundcloud" && strings.HasPrefix(uri, "soundcloud/track@"):
		if match := soundcloudID.FindStringSubmatch(uri); match != nil {
			id = match[1]
		}
	case service == "ytmusic" && (strings.HasPrefix(uri, "ytmusic/song@") ||
		strings.HasPrefix(uri, "ytmusic/video@") || strings.HasPrefix(uri, "ytmusic/track@")):
		if match := youtubeID.FindStringSubmatch(pyUnquote(uri)); match != nil {
			id = match[1]
		}
	default:
		return "", ""
	}
	digest := sha256.Sum256([]byte(service + "\x00" + id))
	return hex.EncodeToString(digest[:]), service
}

func trackGenres(values ...any) []string {
	genres := []string{}
	seen := map[string]bool{}
	for _, value := range values {
		var tags []string
		switch value := value.(type) {
		case string:
			tags = []string{value}
		case []string:
			tags = value
		case []any:
			for _, tag := range value {
				if text, ok := tag.(string); ok {
					tags = append(tags, text)
				}
			}
		}
		for _, tag := range tags {
			for _, part := range strings.FieldsFunc(tag, func(r rune) bool {
				return r == ',' || r == ';' || r == '\n'
			}) {
				name := Clean(strings.Join(strings.Fields(part), " "), 40)
				key := strings.ToLower(name)
				if name == "" || seen[key] || strings.IndexFunc(name, unicode.IsControl) >= 0 {
					continue
				}
				genres = append(genres, name)
				seen[key] = true
				if len(genres) == 12 {
					return genres
				}
			}
		}
	}
	return genres
}

func (s *Server) rememberLikeTrack(player, state, current, radio M) string {
	if !in(Str(player, "status"), "play", "pause") || Bool(state, "volatile") ||
		Bool(state, "_spotify_stale") || Bool(state, "_spotify_external") {
		return ""
	}
	uri := Str(player, "uri")
	// A matched version of a library track is liked as the library track.
	if library := s.libraryKeyForURI(uri); library != "" {
		return library
	}
	key, provider := likeIdentity(uri, Str(player, "service"))
	title := Clean(player["title"], 300)
	if key == "" || title == "" {
		return ""
	}
	service := Str(player, "service")
	if service == "mpd" {
		service = provider
	}
	track := M{"uri": uri, "service": service, "source": s.ServiceName(service), "title": title,
		"artist": Clean(player["artist"], 300), "album": Clean(player["album"], 300),
		"duration": max(0, min(86400, Num(player, "duration")))}
	if state["explicit"] == true {
		track["explicit"] = true
	}
	genres := trackGenres(state["genre"], state["genres"])
	artwork := s.ArtSource(state["albumart"])
	for _, alternative := range []M{current, radio} {
		other, _ := likeIdentity(Str(alternative, "uri"), Str(alternative, "service"))
		if other == key {
			if alternative["explicit"] == true {
				track["explicit"] = true
			}
			genres = trackGenres(genres, alternative["genres"])
			if artwork == "" || s.isCatalogue(service) {
				artwork = s.ArtSource(alternative["albumart"])
			}
			if s.isCatalogue(service) {
				track = Clone(alternative)
				delete(track, "streamUri")
			}
		}
	}
	if artwork != "" {
		track["albumart"] = artwork
	}

	s.likeMu.Lock()
	defer s.likeMu.Unlock()
	if _, exists := s.likeHistory[key]; !exists && len(s.likeHistory) >= likeHistorySize {
		oldest := key
		at := s.Cfg.Now()
		for id, sighting := range s.likeHistory {
			if oldest == key || sighting.seen.Before(at) {
				oldest, at = id, sighting.seen
			}
		}
		delete(s.likeHistory, oldest)
	}
	if previous, ok := s.likeHistory[key]; ok {
		genres = trackGenres(genres, previous.genres)
	}
	s.likeHistory[key] = likeSighting{track: track, genres: genres, seen: s.Cfg.Now()}
	return key
}

func (s *Server) likeSighting(key string) (likeSighting, bool) {
	s.likeMu.Lock()
	defer s.likeMu.Unlock()
	sighting, ok := s.likeHistory[key]
	return sighting, ok && s.Cfg.Now().Sub(sighting.seen) <= likeHistoryAge
}

const officeLikeProjection = `SELECT t.trackKey, t.track, t.genres, count(v.id) AS count,
	coalesce(max(v.votedAt), 0) AS recent FROM library_tracks t LEFT JOIN track_likes v ON v.trackKey = t.trackKey`

// officeLike builds one liked track; links are the matched sources of every
// library track (linkSources), or nil to read this track's.
func (s *Server) officeLike(row officeLikeRow, enabled map[string]bool, links map[string]map[string]M) (officeLike, error) {
	item := officeLike{Key: row.Key, Count: row.Count, Recent: row.Recent, Genres: []string{}}
	if err := json.Unmarshal([]byte(row.Track), &item.Track); err != nil {
		return item, err
	}
	if err := json.Unmarshal([]byte(row.Genres), &item.Genres); err != nil {
		return item, err
	}
	item.Track = s.WithArt(item.Track)
	if links == nil {
		var err error
		if links, err = s.linkSources(row.Key); err != nil {
			return item, err
		}
	}
	item.Available = available(item.Track, links[row.Key], enabled)
	// Liked tracks are library tracks: a request may play another matched version.
	item.Track["library"] = true
	return item, nil
}

func (s *Server) likeSources() map[string]bool {
	enabled := map[string]bool{}
	for _, source := range s.EnabledSources(nil) {
		enabled[source] = true
	}
	return enabled
}

func (s *Server) officeLikes(e *core.RequestEvent) (any, error) {
	enabled := s.likeSources()
	if key := e.Request.URL.Query().Get("track"); key != "" {
		row, err := s.likeRow(key)
		if err == nil {
			return s.officeLike(row, enabled, nil)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		sighting, ok := s.likeSighting(key)
		if !ok {
			return nil, playerErr("This track is no longer available to like.", 404, "like_track_missing")
		}
		return s.unsavedLike(key, sighting), nil
	}
	var rows []officeLikeRow
	if err := s.db().NewQuery(officeLikeProjection + ` GROUP BY t.trackKey HAVING count(v.id) > 0 ORDER BY recent DESC, t.trackKey`).All(&rows); err != nil {
		return nil, err
	}
	links, err := s.linkSources()
	if err != nil {
		return nil, err
	}
	items := make([]officeLike, 0, len(rows))
	for _, row := range rows {
		item, err := s.officeLike(row, enabled, links)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return M{"tracks": items}, nil
}

func (s *Server) likeRow(key string) (officeLikeRow, error) {
	var row officeLikeRow
	err := s.db().NewQuery(officeLikeProjection + ` WHERE t.trackKey = {:key} GROUP BY t.trackKey`).
		Bind(dbx.Params{"key": key}).One(&row)
	return row, err
}

func officeMember(e *core.RequestEvent) (*core.Record, error) {
	if e.Auth == nil || e.Auth.Collection().Name != People || e.Auth.GetBool("guest") {
		return nil, playerErr("Sign in to change likes.", 403, "likes_sign_in")
	}
	return e.Auth, nil
}

func (s *Server) myLikes(e *core.RequestEvent) (any, error) {
	person, err := officeMember(e)
	if err != nil {
		return nil, err
	}
	keys := []string{}
	err = s.App.RecordQuery("track_likes").Select("trackKey").Where(dbx.HashExp{"person": person.Id}).Column(&keys)
	return M{"keys": keys}, err
}

func (s *Server) likeEditor(e *core.RequestEvent, body M) (*core.Record, string, error) {
	person, err := officeMember(e)
	if err != nil {
		return nil, "", err
	}
	if s.Cfg.ReadOnly {
		return nil, "", playerErr("Likes are read-only here.", 403, "likes_read_only")
	}
	key := Str(body, "key")
	if !likeKeyPattern.MatchString(key) {
		return nil, "", userErr("Choose a track to update.")
	}
	return person, key, nil
}

func (s *Server) setOfficeLike(e *core.RequestEvent, body M) (any, error) {
	person, key, err := s.likeEditor(e, body)
	if err != nil {
		return nil, err
	}
	liked, ok := body["liked"].(bool)
	if !ok {
		return nil, userErr("Choose to like or unlike this track.")
	}

	sighting, fresh := s.likeSighting(key)
	var voted, libraryChanged bool
	err = s.App.RunInTransaction(func(tx core.App) error {
		track, err := tx.FindFirstRecordByData("library_tracks", "trackKey", key)
		missing := errors.Is(err, sql.ErrNoRows)
		if err != nil && !missing {
			return err
		}
		if missing && !fresh {
			return playerErr("This track is no longer available to like.", 404, "like_track_missing")
		}
		if missing && !liked {
			return nil
		}
		vote, err := tx.FindFirstRecordByFilter("track_likes", "trackKey = {:key} && person = {:person}",
			dbx.Params{"key": key, "person": person.Id})
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if !liked {
			if vote == nil {
				return nil
			}
			if err := tx.Delete(vote); err != nil {
				return err
			}
			voted = true
			// One indexed conditional delete avoids sweeping unrelated library
			// rows on every unlike and keeps both membership tests atomic.
			result, err := tx.DB().NewQuery(`DELETE FROM library_tracks WHERE trackKey = {:key} AND pinned = 0
				AND NOT EXISTS (SELECT 1 FROM library_items WHERE trackKey = {:key})
				AND NOT EXISTS (SELECT 1 FROM track_likes WHERE trackKey = {:key})`).
				Bind(dbx.Params{"key": key}).Execute()
			if err != nil {
				return err
			}
			removed, err := result.RowsAffected()
			if err != nil {
				return err
			}
			libraryChanged = removed > 0 && track.GetFloat("removed") == 0
			return nil
		}
		if missing {
			collection, err := tx.FindCollectionByNameOrId("library_tracks")
			if err != nil {
				return err
			}
			track = core.NewRecord(collection)
			track.Load(M{"trackKey": key, "track": sighting.track, "genres": []string{},
				"tags": []string{}, "enrichment": "pending", "addedBy": person.Id, "addedAt": s.Wall()})
		}
		membershipChanged := missing || track.GetFloat("removed") != 0
		fillGenres := fresh && len(sighting.genres) > 0 && !track.GetBool("genreEdited") && len(jsonList(track.GetString("genres"))) == 0
		libraryChanged = membershipChanged || fillGenres
		if libraryChanged {
			track.Set("removed", 0)
			if fillGenres {
				track.Set("genres", sighting.genres)
			}
			if err := tx.Save(track); err != nil {
				return err
			}
		}
		if vote != nil {
			return nil
		}
		collection, err := tx.FindCollectionByNameOrId("track_likes")
		if err != nil {
			return err
		}
		vote = core.NewRecord(collection)
		vote.Load(M{"trackKey": key, "person": person.Id, "votedAt": s.Wall()})
		voted = true
		return tx.Save(vote)
	})
	if err != nil {
		return nil, err
	}
	if libraryChanged {
		s.wakeEnrichment()
		s.publishLibrarySoon()
	}
	if voted && s.Stream == nil {
		s.publishVotes()
	}
	if voted {
		s.Plays.Liked(key, person.Id, liked)
	}
	row, err := s.likeRow(key)
	if errors.Is(err, sql.ErrNoRows) {
		// A concurrent unlike may already have removed the last vote.
		item := s.unsavedLike(key, sighting)
		if !fresh {
			item.Track = M{}
		}
		return item, nil
	}
	if err != nil {
		return nil, err
	}
	return s.officeLike(row, s.likeSources(), nil)
}

func (s *Server) unsavedLike(key string, sighting likeSighting) officeLike {
	return officeLike{Key: key, Track: s.WithArt(sighting.track), Genres: sighting.genres,
		Available: s.ServiceEnabled(Str(sighting.track, "service"))}
}

type likeTotals struct {
	People []string `json:"people"`
	Recent float64  `json:"recent"`
}

func (s *Server) likeTotals() (map[string]likeTotals, error) {
	var rows []struct {
		Key    string  `db:"trackKey"`
		Person string  `db:"person"`
		At     float64 `db:"votedAt"`
	}
	err := s.App.RecordQuery("track_likes").Select("trackKey", "person", "votedAt").
		OrderBy("votedAt DESC", "person").All(&rows)
	votes := make(map[string]likeTotals)
	for _, row := range rows {
		vote := votes[row.Key]
		vote.People = append(vote.People, row.Person)
		vote.Recent = max(vote.Recent, row.At)
		votes[row.Key] = vote
	}
	return votes, err
}

func (s *Server) voteSnapshot(_ *core.RequestEvent) (any, error) {
	votes, err := s.likeTotals()
	if err != nil {
		return nil, err
	}
	var people []string
	for _, vote := range votes {
		people = append(people, vote.People...)
	}
	names, err := s.Who(people)
	return M{"votes": votes, "people": names}, err
}

func (s *Server) publishVotes() {
	s.voteMu.Lock()
	defer s.voteMu.Unlock()
	s.voteRevision.Add(1)
	data, err := s.voteSnapshot(nil)
	if err != nil {
		s.App.Logger().Warn("vote_snapshot", "error", err)
		s.Events.Update(M{"votesRecovery": s.voteRevision.Load()})
		return
	}
	s.Events.Update(M{"votes": data, "votesRecovery": nil})
}

// Downvotes affect automatic rotation independently of saving a favourite.
func (s *Server) downvote(e *core.RequestEvent, body M) (any, error) {
	person, key, err := s.likeEditor(e, body)
	if err != nil {
		return nil, err
	}
	desired, write := body["down"].(bool)
	if Has(body, "down") && !write {
		return nil, userErr("Choose a valid vote.")
	}
	params := dbx.Params{"key": key, "person": person.Id}
	if write {
		_, fresh := s.likeSighting(key)
		err = s.App.RunInTransaction(func(tx core.App) error {
			v, err := tx.FindFirstRecordByFilter("track_downvotes", "trackKey = {:key} && person = {:person}", params)
			if err == nil {
				if !desired {
					return tx.Delete(v)
				}
				return nil
			}
			if !errors.Is(err, sql.ErrNoRows) || !desired {
				if errors.Is(err, sql.ErrNoRows) {
					return nil
				}
				return err
			}
			if !fresh {
				if _, err := tx.FindFirstRecordByData("library_tracks", "trackKey", key); err != nil {
					if errors.Is(err, sql.ErrNoRows) {
						return userErr("Unknown track.")
					}
					return err
				}
			}
			c, err := tx.FindCollectionByNameOrId("track_downvotes")
			if err != nil {
				return err
			}
			v = core.NewRecord(c)
			v.Load(M{"trackKey": key, "person": person.Id, "votedAt": s.Wall()})
			return tx.Save(v)
		})
		if err != nil {
			return nil, err
		}
	}
	var result struct {
		Count int `db:"n"`
		Mine  int `db:"mine"`
	}
	err = s.db().NewQuery("SELECT count(*) AS n, count(*) FILTER (WHERE person={:person}) AS mine FROM track_downvotes WHERE trackKey={:key}").Bind(params).One(&result)
	return M{"count": result.Count, "down": result.Mine > 0}, err
}
