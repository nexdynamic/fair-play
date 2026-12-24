package jukebox

import (
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
)

// heardSeconds is how long a play was heard, held to its track's length: a
// stalled player can sit on one song for hours.
const heardSeconds = `CASE WHEN duration > 0 THEN min(listened, duration) ELSE min(listened, 10800) END`

// myStats is one person's own numbers from the play log, for their profile:
// what they requested and how it went, and what they did around the music.
// Nobody else is named; office-wide stats are kept for Track Record.
func (s *Server) myStats(e *core.RequestEvent) (any, error) {
	if e.Auth == nil || e.Auth.Collection().Name != People {
		return nil, errJoinFirst
	}
	person := e.Auth.Id
	zone := s.Zone()
	now := s.Cfg.Now().In(zone)
	since := 0.0
	period := e.Request.URL.Query().Get("period")
	if period != "all" {
		period = "month"
		since = float64(time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, zone).Unix())
	}

	var rows []struct {
		StartedAt float64 `db:"startedAt"`
		Listened  float64 `db:"listened"`
		Duration  float64 `db:"duration"`
		TrackKey  string  `db:"trackKey"`
		Track     string  `db:"track"`
		Genres    string  `db:"genres"`
		Ending    string  `db:"ending"`
	}
	if err := s.db().NewQuery(`SELECT startedAt, ` + heardSeconds + ` AS listened, duration, trackKey, track, genres, ending FROM plays
		WHERE origin = 'request' AND person = {:person} AND startedAt >= {:since} ORDER BY startedAt`).
		Bind(dbx.Params{"person": person, "since": since}).All(&rows); err != nil {
		return nil, err
	}

	type tally struct {
		name, artist, art string
		plays             int
	}
	artists, tracks, genres := map[string]*tally{}, map[string]*tally{}, map[string]*tally{}
	count := func(into map[string]*tally, key, name, artist, art string) {
		if key == "" {
			return
		}
		item := into[key]
		if item == nil {
			item = &tally{name: name, artist: artist}
			into[key] = item
		}
		item.plays++
		if item.art == "" {
			item.art = art
		}
	}
	hours, weekdays := make([]int, 24), make([]int, 7)
	daily := map[string]int{}
	heard, finished, skipped, failed := 0.0, 0, 0, 0
	var first M
	for _, row := range rows {
		if row.Ending == "failed" {
			failed++
			continue
		}
		track := M{}
		_ = json.Unmarshal([]byte(row.Track), &track)
		if first == nil {
			first = M{"title": track["title"], "artist": track["artist"], "art": s.artOf(track), "at": row.StartedAt}
		}
		heard += row.Listened
		switch row.Ending {
		case "finished":
			finished++
		case "skipped":
			skipped++
		}
		art := s.artOf(track)
		artist := Str(track, "artist")
		count(artists, strings.ToLower(artist), artist, "", art)
		key := row.TrackKey
		if key == "" {
			key = strings.ToLower(Str(track, "title") + "\x00" + artist)
		}
		count(tracks, key, Str(track, "title"), artist, art)
		var tags []string
		_ = json.Unmarshal([]byte(row.Genres), &tags)
		for _, genre := range tags {
			count(genres, strings.ToLower(genre), genre, "", "")
		}
		at := time.Unix(int64(row.StartedAt), 0).In(zone)
		hours[at.Hour()]++
		weekdays[(int(at.Weekday())+6)%7]++
		daily[at.Format("2006-01-02")]++
	}
	played := len(rows) - failed

	top := func(from map[string]*tally, limit int) []M {
		items := make([]*tally, 0, len(from))
		for _, item := range from {
			items = append(items, item)
		}
		sort.SliceStable(items, func(i, j int) bool {
			if items[i].plays != items[j].plays {
				return items[i].plays > items[j].plays
			}
			return items[i].name < items[j].name
		})
		out := []M{}
		for i, item := range items {
			if i == limit {
				break
			}
			entry := M{"name": item.name, "plays": item.plays}
			if item.artist != "" {
				entry["artist"] = item.artist
			}
			if item.art != "" {
				entry["art"] = item.art
			}
			out = append(out, entry)
		}
		return out
	}

	// The last 30 days, and the longest run of working days with a request.
	days := []M{}
	for i := 29; i >= 0; i-- {
		day := now.AddDate(0, 0, -i).Format("2006-01-02")
		days = append(days, M{"day": day, "plays": daily[day]})
	}
	activeDays := len(daily)
	streak, run := 0, 0
	if len(daily) > 0 {
		keys := make([]string, 0, len(daily))
		for day := range daily {
			keys = append(keys, day)
		}
		sort.Strings(keys)
		start, _ := time.ParseInLocation("2006-01-02", keys[0], zone)
		for day := start; !day.After(now); day = day.AddDate(0, 0, 1) {
			if daily[day.Format("2006-01-02")] > 0 {
				run++
				streak = max(streak, run)
			} else if day.Weekday() != time.Saturday && day.Weekday() != time.Sunday {
				run = 0
			}
		}
	}

	scalar := func(query string) float64 {
		var row struct {
			N float64 `db:"n"`
		}
		_ = s.db().NewQuery(query).Bind(dbx.Params{"person": person, "since": since}).One(&row)
		return row.N
	}
	office := scalar(`SELECT coalesce(sum(` + heardSeconds + `), 0) AS n FROM plays WHERE startedAt >= {:since} AND ending <> 'failed' AND origin IN ('request', 'vibe')`)
	share := 0.0
	if office > 0 {
		share = heard / office
	}

	return M{
		"period": period, "since": since,
		"requests": played, "heard": heard, "finished": finished, "skipped": skipped, "failed": failed,
		"share": share, "artists": len(artists), "tracks": len(tracks),
		"topArtists": top(artists, 5), "topTracks": top(tracks, 5), "topGenres": top(genres, 6),
		"hours": hours, "weekdays": weekdays, "days": days, "activeDays": activeDays, "streak": streak,
		"first":         first,
		"skipsMade":     scalar(`SELECT count(*) AS n FROM play_events WHERE kind = 'skip' AND person = {:person} AND at >= {:since}`),
		"vibesStarted":  scalar(`SELECT count(*) AS n FROM play_events WHERE kind = 'vibe-on' AND person = {:person} AND at >= {:since}`),
		"vibeHeard":     scalar(`SELECT coalesce(sum(` + heardSeconds + `), 0) AS n FROM plays WHERE vibeBy = {:person} AND startedAt >= {:since}`),
		"volumeChanges": scalar(`SELECT count(*) AS n FROM play_events WHERE kind = 'volume' AND person = {:person} AND at >= {:since}`),
		"likesGiven":    scalar(`SELECT count(*) AS n FROM track_likes WHERE person = {:person} AND votedAt >= {:since}`),
		"added":         scalar(`SELECT count(*) AS n FROM library_tracks WHERE addedBy = {:person} AND addedAt >= {:since} AND removed = 0`),
	}, nil
}

// artOf is a play's artwork as the browser loads it.
func (s *Server) artOf(track M) string {
	return ArtURL(s.ArtSource(track["art"]))
}
