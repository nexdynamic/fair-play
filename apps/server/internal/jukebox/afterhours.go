package jukebox

// The automatic stop: a vibe, or a music service's own radio, plays for as
// long as nobody stops it, so an evening's music used to run through the
// night. From the time set in settings (playback.stopTime) the music stops
// once nobody has used Fair Play for half an hour. Someone still choosing
// music keeps it going, and starting again afterwards works as usual.
//
// Music somebody plays from outside Fair Play is theirs, and is left alone.

import (
	"context"
	"time"

	"github.com/nexdynamic/fair-play/internal/settings"
)

const (
	afterHoursEvery = time.Minute
	afterHoursQuiet = 30 * time.Minute
	// How long after the stop time the evening lasts: music put on the next
	// morning isn't left over from it.
	afterHoursLast = 10 * time.Hour
	stoppedForDay  = "Stopped for the day."
)

// watchAfterHours stops the music of an evening nobody is there for.
func (s *Server) watchAfterHours(ctx context.Context) {
	ticker := time.NewTicker(afterHoursEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := s.stopAfterHours(s.Cfg.Now()); err != nil {
				s.App.Logger().Warn("after hours stop", "error", err)
			}
		}
	}
}

// afterHours reports whether now falls in the evening that begins at stop.
func afterHours(now time.Time, stop time.Duration) bool {
	for _, back := range []int{0, -1} {
		day := now.AddDate(0, 0, back)
		began := time.Date(day.Year(), day.Month(), day.Day(), 0, int(stop.Minutes()), 0, 0, now.Location())
		if !now.Before(began) && now.Before(began.Add(afterHoursLast)) {
			return true
		}
	}
	return false
}

// lastUsed is when somebody last did something: used the player, liked a
// track or asked for one.
func (s *Server) lastUsed() (float64, error) {
	var row struct {
		At float64 `db:"at"`
	}
	err := s.db().NewQuery(`SELECT max(
		coalesce((SELECT max(at) FROM play_events WHERE person <> ''), 0),
		coalesce((SELECT max(created) FROM requests), 0),
		coalesce((SELECT max(votedAt) FROM track_likes), 0)) AS at`).One(&row)
	return row.At, err
}

// stopAfterHours stops the music if it is due at now, and reports whether it did.
func (s *Server) stopAfterHours(now time.Time) (bool, error) {
	text := s.Settings.String(settings.PlaybackStopTime)
	if text == "" || s.Cfg.ReadOnly {
		return false, nil
	}
	stop, err := settings.ParseClock(text)
	if err != nil || !afterHours(now.In(s.Zone()), stop) {
		return false, err
	}
	quiet := func() (bool, error) {
		used, err := s.lastUsed()
		return float64(now.Unix())-used >= afterHoursQuiet.Seconds(), err
	}
	if ok, err := quiet(); !ok || err != nil {
		return false, err
	}
	e := s.Engine
	e.gate.Lock()
	defer e.gate.Unlock()
	// Somebody may have acted while this waited for the player.
	if ok, err := quiet(); !ok || err != nil {
		return false, err
	}
	state, err := s.FetchVolumio("getState", nil, 0)
	if err != nil || Str(state, "status") != "play" {
		return false, err
	}
	if s.Plays.Outside() || (!Bool(e.state, "enabled") && !s.Plays.Playing()) {
		return false, nil
	}
	s.Plays.Ending(e, "stopped", "")
	if err := e.Release(stoppedForDay); err != nil {
		return false, err
	}
	// Tomorrow starts with whatever people choose, not tonight's vibe.
	e.Save("heldVibe", nil)
	if _, err := s.VolumioCommand("stop", nil); err != nil {
		return false, err
	}
	s.Plays.Event("auto-stop", "", nil, true)
	e.logf("after_hours_stop mono=%.6f", s.Mono())
	return true, nil
}
