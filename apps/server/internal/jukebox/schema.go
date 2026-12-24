package jukebox

import (
	"fmt"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/types"
)

// Collections. Everything lives in PocketBase's one SQLite database.
//
//   - people (auth): a person. `name` is their display name, theirs to change;
//     `guest` people are known only by the browser holding their auth token;
//     signed-in people are linked to their Google account through PocketBase's
//     OAuth2 (its _externalAuths table), with `fullName` and `picture` kept so
//     they stay identifiable whatever their display name.
//   - requests: the fair queue. `number` is the arrival order the browser sees
//     as a request's id; `position` (0 = where it arrived) reorders a person's own line.
//   - turns: when each person was last served, per session (day).
//   - runtime: the playback engine's persisted state (one record).
//   - source_access: personal music accounts, who owns each, whether it is
//     switched on for the day, and its owner's settings.
//   - track_links: a library track's matched versions on other sources.
//   - legacy_devices: browser tokens from the Python server, exchanged once for
//     a PocketBase auth token so nobody has to join again.
//   - plays and play_events: the play log (see playlog.go).
const (
	People        = "people"
	Requests      = "requests"
	Turns         = "turns"
	Runtime       = "runtime"
	SourceAccess  = "source_access"
	LegacyDevices = "legacy_devices"
	runtimeID     = "playbackengine1"
)

// EnsureSchema creates or updates the collections. Idempotent; runs at every start.
func EnsureSchema(app core.App, google GoogleConfig) error {
	people, err := app.FindCollectionByNameOrId(People)
	if err != nil {
		people = core.NewAuthCollection(People)
		people.Fields.Add(
			&core.TextField{Name: "name", Required: true, Max: 40},
			&core.TextField{Name: "fullName", Max: 80},
			&core.TextField{Name: "picture", Max: 2000},
			&core.BoolField{Name: "guest"},
		)
		if email, ok := people.Fields.GetByName("email").(*core.EmailField); ok {
			email.Required = false
		}
		// Password sign-in and the session length follow the instance settings
		// from here on (applyPeopleAuth).
		people.PasswordAuth.Enabled = false
		people.AuthToken.Duration = 60 * 60 * 24 * 365
	}
	// People imported from the Python server keep their 24-hex-digit ids.
	if id, ok := people.Fields.GetByName("id").(*core.TextField); ok {
		id.Max = 24
	}
	// Records are read and written only through Fair Play's own routes; PocketBase
	// may create a person only while completing a Google sign-in (password
	// accounts are made by /api/auth/register, which applies the instance's policy).
	people.ListRule, people.ViewRule, people.UpdateRule, people.DeleteRule = nil, nil, nil, nil
	people.CreateRule = types.Pointer(`@request.context = "oauth2"`)
	people.AuthAlert.Enabled = false
	people.OAuth2.Enabled = google.Enabled()
	people.OAuth2.MappedFields.Name = "fullName"
	people.OAuth2.MappedFields.AvatarURL = "picture"
	people.OAuth2.Providers = nil
	if google.Enabled() {
		people.OAuth2.Providers = []core.OAuth2ProviderConfig{{
			Name: "google", ClientId: google.ClientID, ClientSecret: google.ClientSecret,
			AuthURL: google.AuthURL, TokenURL: google.TokenURL, UserInfoURL: google.UserInfoURL,
		}}
	}
	if err := app.Save(people); err != nil {
		return fmt.Errorf("people collection: %w", err)
	}

	base := []struct {
		name    string
		fields  []core.Field
		indexes [][3]string // name, columns, unique ("1")
	}{
		{Requests, []core.Field{
			&core.NumberField{Name: "number", OnlyInt: true},
			&core.TextField{Name: "person"},
			&core.TextField{Name: "session"},
			&core.JSONField{Name: "track", MaxSize: 64 << 10},
			&core.NumberField{Name: "created"},
			&core.NumberField{Name: "played", OnlyInt: true},
			&core.TextField{Name: "error"},
			&core.NumberField{Name: "position"},
		}, [][3]string{{"idx_requests_number", "number", "1"}, {"idx_requests_session", "session, played", ""}}},
		{Turns, []core.Field{
			&core.TextField{Name: "person"},
			&core.TextField{Name: "session"},
			&core.NumberField{Name: "sequence", OnlyInt: true},
			&core.NumberField{Name: "streak", OnlyInt: true}, // tracks of the latest turn so far (queue.turnSize)
		}, [][3]string{{"idx_turns_person_session", "person, session", "1"}}},
		{Runtime, []core.Field{&core.JSONField{Name: "state", MaxSize: 1 << 20}}, nil},
		{SourceAccess, []core.Field{
			&core.TextField{Name: "source"},
			&core.TextField{Name: "session"},
			&core.BoolField{Name: "enabled"},
			&core.TextField{Name: "changedBy"},
			&core.NumberField{Name: "changedAt"},
			&core.TextField{Name: "owner", Max: 24},
			// The owner's settings (see accounts.go).
			&core.TextField{Name: "schedule", Max: 16},
			&core.TextField{Name: "offAt", Max: 5},
			&core.TextField{Name: "waiting", Max: 16},
			&core.BoolField{Name: "ownerOnly"},
		}, [][3]string{{"idx_source_access_source", "source", "1"}}},
		{TrackLinks, []core.Field{
			&core.TextField{Name: "trackKey", Required: true, Max: 64},
			&core.TextField{Name: "service", Required: true, Max: 32},
			&core.TextField{Name: "uri", Max: 12000},
			&core.JSONField{Name: "track", MaxSize: 64 << 10},
			&core.BoolField{Name: "matched"},
			&core.NumberField{Name: "checkedAt"},
		}, [][3]string{{"idx_track_links_key", "trackKey, service", "1"}, {"idx_track_links_uri", "uri", ""}}},
		{"liked_tracks", []core.Field{
			&core.TextField{Name: "trackKey", Required: true, Max: 64},
			&core.JSONField{Name: "track", Required: true, MaxSize: 64 << 10},
			&core.JSONField{Name: "genres", MaxSize: 4 << 10},
			&core.BoolField{Name: "genreEdited"},
		}, [][3]string{{"idx_liked_tracks_key", "trackKey", "1"}}},
		{"genres", []core.Field{
			&core.TextField{Name: "name", Required: true, Max: 40},
			&core.TextField{Name: "norm", Required: true, Max: 80},
			&core.TextField{Name: "parent", Max: 40},
			&core.JSONField{Name: "aliases", MaxSize: 4 << 10},
			&core.BoolField{Name: "custom"},
			&core.TextField{Name: "createdBy", Max: 24},
		}, [][3]string{{"idx_genres_norm", "norm", "1"}}},
		{"library_tracks", []core.Field{
			&core.TextField{Name: "trackKey", Required: true, Max: 64},
			&core.JSONField{Name: "track", Required: true, MaxSize: 64 << 10},
			&core.JSONField{Name: "genres", MaxSize: 4 << 10},
			&core.BoolField{Name: "genreEdited"},
			&core.JSONField{Name: "tags", MaxSize: 8 << 10},
			&core.TextField{Name: "enrichment", Max: 16},
			&core.NumberField{Name: "enrichAttempts"},
			&core.NumberField{Name: "enrichAfter"},
			&core.NumberField{Name: "tagRules"},
			&core.NumberField{Name: "removed"},
			&core.BoolField{Name: "pinned"},
			&core.TextField{Name: "addedBy", Max: 24},
			&core.NumberField{Name: "addedAt"},
		}, [][3]string{{"idx_library_tracks_key", "trackKey", "1"}, {"idx_library_tracks_enrichment", "enrichment, enrichAfter", ""}}},
		{"library_collections", []core.Field{
			&core.TextField{Name: "kind", Required: true, Max: 16},
			&core.TextField{Name: "mode", Required: true, Max: 16},
			&core.TextField{Name: "title", Max: 300},
			&core.TextField{Name: "subtitle", Max: 300},
			&core.TextField{Name: "link", Max: 2000},
			&core.TextField{Name: "sourceUri", Max: 12000},
			&core.TextField{Name: "sourceKey", Max: 64},
			&core.TextField{Name: "service", Max: 32},
			&core.TextField{Name: "albumart", Max: 2000},
			&core.JSONField{Name: "genres", MaxSize: 4 << 10},
			&core.TextField{Name: "createdBy", Max: 24},
			&core.NumberField{Name: "createdAt"},
			&core.NumberField{Name: "syncedAt"},
			&core.TextField{Name: "syncError", Max: 500},
		}, [][3]string{{"idx_library_collections_source", "sourceKey", ""}}},
		{"library_items", []core.Field{
			&core.TextField{Name: "collection", Required: true, Max: 15},
			&core.TextField{Name: "trackKey", Required: true, Max: 64},
			&core.NumberField{Name: "position"},
		}, [][3]string{{"idx_library_items_unique", "collection, trackKey", "1"}, {"idx_library_items_track", "trackKey", ""}}},
		{"track_likes", []core.Field{
			&core.TextField{Name: "trackKey", Required: true, Max: 64},
			&core.TextField{Name: "person", Required: true, Max: 24},
			&core.NumberField{Name: "votedAt"},
		}, [][3]string{{"idx_track_likes_unique_vote", "trackKey, person", "1"}, {"idx_track_likes_person", "person", ""}}},

		{"track_downvotes", []core.Field{
			&core.TextField{Name: "trackKey", Required: true, Max: 64},
			&core.TextField{Name: "person", Required: true, Max: 24},
			&core.NumberField{Name: "votedAt"},
		}, [][3]string{{"idx_track_downvotes_unique_vote", "trackKey, person", "1"}, {"idx_track_downvotes_person", "person", ""}}},

		{LegacyDevices, []core.Field{
			&core.TextField{Name: "token"},
			&core.TextField{Name: "person"},
		}, [][3]string{{"idx_legacy_devices_token", "token", "1"}}},
		{Plays, []core.Field{
			&core.NumberField{Name: "startedAt"},
			&core.NumberField{Name: "endedAt"},
			&core.NumberField{Name: "listened"},
			&core.NumberField{Name: "duration"},
			&core.TextField{Name: "ref", Max: 400},
			&core.TextField{Name: "trackKey", Max: 64},
			&core.JSONField{Name: "track", MaxSize: 64 << 10},
			&core.JSONField{Name: "genres", MaxSize: 4 << 10},
			&core.TextField{Name: "origin", Max: 16},
			&core.NumberField{Name: "request", OnlyInt: true},
			&core.TextField{Name: "person", Max: 24},
			&core.TextField{Name: "vibe", Max: 80},
			&core.TextField{Name: "vibeBy", Max: 24},
			&core.TextField{Name: "ending", Max: 16},
			&core.TextField{Name: "endedBy", Max: 24},
			&core.NumberField{Name: "peakVolume"},
			&core.TextField{Name: "session", Max: 10},
			&core.BoolField{Name: "estimated"},
		}, [][3]string{{"idx_plays_started", "startedAt", ""}, {"idx_plays_session", "session", ""},
			{"idx_plays_track", "trackKey", ""}, {"idx_plays_open", "endedAt", ""}}},
		{PlayEvents, []core.Field{
			&core.NumberField{Name: "at"},
			&core.TextField{Name: "kind", Max: 16},
			&core.TextField{Name: "person", Max: 24},
			&core.TextField{Name: "play", Max: 15},
			&core.TextField{Name: "session", Max: 10},
			&core.JSONField{Name: "data", MaxSize: 8 << 10},
		}, [][3]string{{"idx_play_events_at", "at", ""}, {"idx_play_events_kind", "kind, at", ""}}},
	}
	for _, spec := range base {
		if existing, err := app.FindCollectionByNameOrId(spec.name); err == nil {
			// Fields added since the collection was made join it, empty.
			added := false
			for _, field := range spec.fields {
				if existing.Fields.GetByName(field.GetName()) == nil {
					existing.Fields.Add(field)
					added = true
				}
			}
			if added {
				if err := app.Save(existing); err != nil {
					return fmt.Errorf("%s fields: %w", spec.name, err)
				}
			}
			continue
		}
		collection := core.NewBaseCollection(spec.name)
		collection.Fields.Add(spec.fields...)
		for _, index := range spec.indexes {
			collection.AddIndex(index[0], index[2] == "1", index[1], "")
		}
		if err := app.Save(collection); err != nil {
			return fmt.Errorf("%s collection: %w", spec.name, err)
		}
	}
	if err := ensureProfileCollections(app); err != nil {
		return err
	}
	if err := seedGenres(app); err != nil {
		return err
	}
	if err := retagLibrary(app); err != nil {
		return err
	}
	if err := backfillPlays(app); err != nil {
		return fmt.Errorf("play log backfill: %w", err)
	}
	// Office Likes became the library: liked tracks move in once, kept by their likes.
	_, err = app.DB().NewQuery(`INSERT INTO library_tracks
		(trackKey, track, genres, genreEdited, tags, enrichment, enrichAttempts, enrichAfter, pinned, addedBy, addedAt)
		SELECT l.trackKey, l.track, coalesce(nullif(l.genres, ''), '[]'), l.genreEdited, '[]', 'pending', 0, 0, 0,
			coalesce((SELECT v.person FROM track_likes v WHERE v.trackKey = l.trackKey ORDER BY v.votedAt LIMIT 1), ''),
			coalesce((SELECT min(v.votedAt) FROM track_likes v WHERE v.trackKey = l.trackKey), 0)
		FROM liked_tracks l WHERE true ON CONFLICT(trackKey) DO NOTHING`).Execute()
	return err
}

// retagLibrary looks up again every track whose genres were found under older
// rules and that nobody has edited: its new genres replace the old.
func retagLibrary(app core.App) error {
	tracks, err := app.FindCollectionByNameOrId("library_tracks")
	if err != nil {
		return err
	}
	added := false
	for _, field := range []core.Field{
		&core.NumberField{Name: "tagRules"},
		&core.NumberField{Name: "removed"},
		&core.JSONField{Name: "enrichFailure", MaxSize: 4 << 10},
		&core.TextField{Name: "discogsUrl", Max: 100},
		&core.TextField{Name: "recordingMbid", Max: 36},
		&core.TextField{Name: "artistMbid", Max: 36},
	} {
		if tracks.Fields.GetByName(field.GetName()) == nil {
			tracks.Fields.Add(field)
			added = true
		}
	}
	if added {
		if err := app.Save(tracks); err != nil {
			return fmt.Errorf("library_tracks fields: %w", err)
		}
	}
	_, err = app.DB().NewQuery(`UPDATE library_tracks SET enrichment = 'retag', enrichAttempts = 0, enrichAfter = 0
		WHERE genreEdited = 0 AND enrichment IN ('done', 'none') AND tagRules < {:rules}`).
		Bind(dbx.Params{"rules": tagRules}).Execute()
	if err != nil {
		return err
	}
	return releaseMusicBrainzRetries(app)
}

// releaseMusicBrainzRetries reschedules lookups that were waiting on the
// retired MusicBrainz web service. Their genres, tags and edits stay as they
// are; only the retry state is cleared, so the next pass uses ListenBrainz.
func releaseMusicBrainzRetries(app core.App) error {
	_, err := app.DB().NewQuery(`UPDATE library_tracks
		SET enrichment = CASE WHEN enrichment = 'failed' THEN 'pending' ELSE enrichment END,
			enrichAttempts = 0, enrichAfter = 0, enrichFailure = NULL
		WHERE enrichment IN ('pending', 'failed', 'retag')
		  AND json_valid(enrichFailure) AND lower(coalesce(json_extract(enrichFailure, '$.reason'), '')) LIKE '%musicbrainz%'`).Execute()
	return err
}
