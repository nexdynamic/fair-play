package settings

import (
	"fmt"
	"strings"
	"time"
)

// Playback and queue policy keys (docs/generalisation/playback.md). The web
// client mirrors them in apps/web/src/lib/playback-policy.ts. Every default is
// the behaviour Fair Play had before these settings existed.
const (
	QueueReset          = "queue.reset"          // when the queue starts afresh: daily, scheduled or manual
	QueueResetTime      = "queue.resetTime"      // HH:MM on the instance clock
	QueueResetDays      = "queue.resetDays"      // weekdays a scheduled reset runs on
	QueueTurnSize       = "queue.turnSize"       // tracks one person plays per turn
	QueuePerPerson      = "queue.perPerson"      // waiting requests a person may have; 0 is no limit
	QueueBatch          = "queue.batch"          // tracks one request may add; 0 is no limit
	QueueDuplicates     = "queue.duplicates"     // allow, person or queue
	QueueExplicit       = "queue.explicit"       // explicit tracks may be requested and played
	AccessGuestRequests = "access.guestRequests" // guests may request
	AccessGuestPlayback = "access.guestPlayback" // guests may play, pause, skip and change the volume
	PlaybackSkip        = "playback.skip"        // anyone or own
	PlaybackMaxVolume   = "playback.maxVolume"   // the loudest the player may be set
	PlaybackAutoplay    = "playback.autoplay"    // radio continues after the last request
	PlaybackStopTime    = "playback.stopTime"    // HH:MM on the instance clock music left on stops from; "" never
	VibesDefault        = "vibes.default"        // the vibe each queue session starts with
)

// Reset modes for QueueReset.
const (
	ResetDaily     = "daily"
	ResetScheduled = "scheduled"
	ResetManual    = "manual"
)

// Duplicate handling for QueueDuplicates.
const (
	DuplicatesAllow  = "allow"
	DuplicatesPerson = "person" // nobody queues a track they already have waiting
	DuplicatesQueue  = "queue"  // nobody queues a track anyone has waiting
)

// Skip policies for PlaybackSkip.
const (
	SkipAnyone = "anyone" // whoever may control playback skips any track
	SkipOwn    = "own"    // people skip their own requests; people who manage the queue skip anything
)

// MixVibe as the default vibe is the room's mix, whatever the room is called.
const MixVibe = "mix"

// Weekdays in the order QueueResetDays lists them.
var Weekdays = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}

func playbackDefinitions() []Definition {
	return []Definition{
		{Key: QueueReset, Kind: KindEnum, Scope: Public, Label: "Queue reset",
			Description: "When the queue, turns and vibe start afresh.",
			Default:     ResetDaily, Options: []string{ResetDaily, ResetScheduled, ResetManual}},
		{Key: QueueResetTime, Kind: KindString, Scope: Public, Label: "Reset time",
			Default: "00:00", Max: 5, Check: clockTime},
		{Key: QueueResetDays, Kind: KindString, Scope: Public, Label: "Reset days",
			Description: "Days a scheduled reset runs.", Default: strings.Join(Weekdays, ","), Max: 27, Check: weekdays},
		{Key: QueueTurnSize, Kind: KindInt, Scope: Public, Label: "Tracks per turn", Default: 1, Min: 1, Max: 5},
		{Key: QueuePerPerson, Kind: KindInt, Scope: Public, Label: "Waiting requests per person",
			Description: "0 for no limit.", Default: 0, Min: 0, Max: 500},
		{Key: QueueBatch, Kind: KindInt, Scope: Public, Label: "Tracks per request",
			Description: "0 for no limit.", Default: 0, Min: 0, Max: 500},
		{Key: QueueDuplicates, Kind: KindEnum, Scope: Public, Label: "Duplicate requests",
			Default: DuplicatesAllow, Options: []string{DuplicatesAllow, DuplicatesPerson, DuplicatesQueue}},
		{Key: QueueExplicit, Kind: KindBool, Scope: Public, Label: "Explicit tracks", Default: true},
		{Key: AccessGuestRequests, Kind: KindBool, Scope: Public, Label: "Guests can request", Default: true},
		{Key: AccessGuestPlayback, Kind: KindBool, Scope: Public, Label: "Guests can control playback",
			Description: "Play, pause, skip and volume.", Default: true},
		{Key: PlaybackSkip, Kind: KindEnum, Scope: Public, Label: "Skipping",
			Default: SkipAnyone, Options: []string{SkipAnyone, SkipOwn}},
		{Key: PlaybackMaxVolume, Kind: KindInt, Scope: Public, Label: "Maximum volume", Default: 100, Min: 1, Max: 100},
		{Key: PlaybackAutoplay, Kind: KindBool, Scope: Public, Label: "Radio after the queue", Default: true},
		{Key: PlaybackStopTime, Kind: KindString, Scope: Public, Label: "Stop for the day",
			Description: "From this time, music stops after 30 minutes with nobody using it. Empty never stops it.",
			Default:     "", Max: 5, Check: stopTime},
		{Key: VibesDefault, Kind: KindString, Scope: Public, Label: "Default vibe",
			Description: "“mix” for the whole library.", Default: "", Max: 80},
	}
}

// clockTime is HH:MM on a 24-hour clock.
func clockTime(v any) (any, error) {
	if _, err := ParseClock(v.(string)); err != nil {
		return nil, &Invalid{Key: QueueResetTime, Msg: "Choose a time such as 04:00."}
	}
	parsed, _ := ParseClock(v.(string))
	return fmt.Sprintf("%02d:%02d", int(parsed.Hours()), int(parsed.Minutes())%60), nil
}

// stopTime is a clock time, or "" for never.
func stopTime(v any) (any, error) {
	if v.(string) == "" {
		return "", nil
	}
	at, err := clockTime(v)
	if err != nil {
		return nil, &Invalid{Key: PlaybackStopTime, Msg: "Choose a time such as 18:30."}
	}
	return at, nil
}

// ParseClock reads HH:MM as the time after midnight.
func ParseClock(text string) (time.Duration, error) {
	at, err := time.Parse("15:04", strings.TrimSpace(text))
	if err != nil {
		return 0, err
	}
	return time.Duration(at.Hour())*time.Hour + time.Duration(at.Minute())*time.Minute, nil
}

// weekdays is a comma-separated set of mon…sun, normalised to week order.
func weekdays(v any) (any, error) {
	days, err := ParseWeekdays(v.(string))
	if err != nil || len(days) == 0 {
		return nil, &Invalid{Key: QueueResetDays, Msg: "Choose days such as mon,wed,fri."}
	}
	var out []string
	for i, name := range Weekdays {
		if days[time.Weekday((i+1)%7)] {
			out = append(out, name)
		}
	}
	return strings.Join(out, ","), nil
}

// ParseWeekdays reads a list such as "mon,fri".
func ParseWeekdays(text string) (map[time.Weekday]bool, error) {
	days := map[time.Weekday]bool{}
	for _, part := range strings.Split(text, ",") {
		part = strings.ToLower(strings.TrimSpace(part))
		if part == "" {
			continue
		}
		found := false
		for i, name := range Weekdays {
			if part == name {
				days[time.Weekday((i+1)%7)], found = true, true
			}
		}
		if !found {
			return nil, fmt.Errorf("unknown day %q", part)
		}
	}
	return days, nil
}
