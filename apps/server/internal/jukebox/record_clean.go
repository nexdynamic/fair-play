package jukebox

// Track Record counts what people put on while somebody was there to hear it.
// The play log records what the speakers did, which isn't always that: a
// music service plays on by itself after the last request, a vibe left on
// runs through the night, and a stalled player can sit on one song for hours.
// settle reads the log with that in mind before any card is made. It only
// changes the story's own copy: the log keeps everything as it happened, so
// better rules here also correct the months already told.
//
// In order, it:
//
//  1. holds every play to its track's length, however long the player sat on it;
//  2. joins a track that carried on after the jukebox stopped or restarted
//     back to the play it belongs to;
//  3. tells a service's own radio carrying on after a Fair Play track from
//     somebody playing from their phone, and gives it back its origin (autoplay);
//  4. sets aside whatever played with nobody around.

import (
	"math"
	"regexp"
	"sort"
	"strings"
)

const (
	// A play whose length nobody reported stops counting here (a long mix).
	unknownLength = 3 * 3600.0
	// Music this close behind the last track is the same music carrying on.
	carryGap = 10 * 60.0
	// How long after the last sign of life people are still taken to be there.
	graceVibe     = 60 * 60.0
	graceRequest  = 4 * 3600.0
	graceAutoplay = 30 * 60.0
	// Two signs of life this close on one day have people there in between.
	betweenSigns = 8 * 3600.0
	// The day turns over here rather than at midnight: a late party is one day.
	dayTurns = 4 * 3600.0
	// A play has to last this long to count toward the tops and tastes.
	realListen = 30.0
)

var (
	// "Song • Luther Vandross • 3:51", "Stella Bossi • 53K views": the name with a search result's details around it.
	resultKind   = regexp.MustCompile(`(?i)^\s*(song|video|single|album|ep|episode|artist)\s*•\s*`)
	resultDetail = regexp.MustCompile(`(?i)\s*•\s*(\d+(:\d+)+|\d{4}|[\d.,]+\s*[kmb]?\s*(views|plays|subscribers)?)\s*$`)
	featuring    = regexp.MustCompile(`(?i)\s+[\(\[]?(feat\.?|ft\.?|featuring)\s.*$`)
	// What services append to a title without it being another song.
	edition = regexp.MustCompile(`(?i)\s*(-\s*|[\(\[])((\d{4}\s+)?(digital\s+)?remaster(ed)?(\s+\d{4})?(\s+version)?|(official\s+)?(music\s+|lyric\s+)?(video|audio|visuali[sz]er)|official|single version|album version|explicit)[\)\]]?\s*$`)
)

// cleanArtist is an artist's name without what a video site wraps it in.
func cleanArtist(name string) string {
	name = resultKind.ReplaceAllString(name, "")
	for {
		shorter := resultDetail.ReplaceAllString(name, "")
		if shorter == name {
			return strings.TrimSpace(name)
		}
		name = shorter
	}
}

// cleanTitle drops the edition a service names after a title.
func cleanTitle(title string) string {
	if shorter := strings.TrimSpace(edition.ReplaceAllString(title, "")); shorter != "" {
		return shorter
	}
	return title
}

// artistKeys groups the ways services write one artist. A list of names
// ("Naeleck, Vini Vici") goes to its first when that name also appears alone,
// so "Tyler, The Creator" stays whole.
func artistKeys(names []string) func(string) string {
	alone := map[string]bool{}
	base := func(name string) string {
		return strings.ToLower(strings.TrimSpace(featuring.ReplaceAllString(cleanArtist(name), "")))
	}
	for _, name := range names {
		alone[base(name)] = true
	}
	return func(name string) string {
		key := base(name)
		if first, _, listed := strings.Cut(key, ", "); listed && alone[first] {
			return first
		}
		return key
	}
}

// songKey groups one song's releases and uploads, whichever service played it.
func songKey(title, artist string) string {
	return strings.ToLower(cleanTitle(featuring.ReplaceAllString(title, ""))) + "\x00" + artist
}

func (p *ledgerPlay) service() string { return serviceOf(p.track) }

// picked: somebody chose it, by asking for it or by putting its vibe on.
func (p *ledgerPlay) picked() bool { return in(p.Origin, "request", "vibe") }

// real: it was heard for long enough to say something about taste.
func (p *ledgerPlay) real() bool {
	return p.Listened >= realListen || (p.Duration > 0 && p.Listened >= p.Duration/2)
}

// settle works through plays in time order (steps 1 to 3 above) and returns
// the ones that stand, failed ones included.
func settle(plays []*ledgerPlay, signs []float64) []*ledgerPlay {
	out := make([]*ledgerPlay, 0, len(plays))
	var last *ledgerPlay // the last one that sounded
	carrying := false    // whether `last` was a service carrying on
	for _, p := range plays {
		if p.Ending == "failed" {
			out = append(out, p)
			continue
		}
		limit := p.Duration
		if limit <= 0 {
			limit = unknownLength
		}
		p.Listened = math.Max(0, math.Min(p.Listened, limit))
		// A long pause or a stall isn't sound: the play ends where its music did.
		if p.EndedAt <= 0 || p.EndedAt-p.StartedAt > p.Listened+runGap {
			p.EndedAt = p.StartedAt + p.Listened
		}
		if p.Origin == "" {
			p.Origin = "outside"
		}
		if p.Origin != "outside" {
			last, carrying = p, false
			out = append(out, p)
			continue
		}
		if last != nil {
			near := p.StartedAt-last.EndedAt <= carryGap
			if near && last.song == p.song {
				last.Listened = math.Min(last.Listened+p.Listened, limit)
				last.EndedAt = math.Max(last.EndedAt, p.EndedAt)
				if last.Ending != "skipped" && last.Listened >= limit-finishSlack {
					last.Ending = "finished"
				}
				continue
			}
			// Carrying on: the same service, straight after a Fair Play track that played out or
			// after more of the same, even past a silence nobody broke. Music after
			// one that was cut off is somebody's doing.
			ours := carrying || (last.Origin != "outside" && last.Ending == "finished")
			if last.service() == p.service() && ours && (near || (carrying && !signBetween(signs, last.EndedAt, p.StartedAt))) {
				p.Origin = "autoplay"
				last, carrying = p, true
				out = append(out, p)
				continue
			}
		}
		last, carrying = p, false
		out = append(out, p)
	}
	return out
}

func signBetween(signs []float64, from, to float64) bool {
	i := sort.SearchFloat64s(signs, from)
	return i < len(signs) && signs[i] < to
}

// attended reports whether people were around for a play: somebody did
// something shortly before it, or did something both before and after it on
// the same day. signs are the moments people did something, in order; offset
// is the play's local time offset from UTC in seconds.
func attended(p *ledgerPlay, signs []float64, offset float64) bool {
	if p.Estimated {
		return true // rebuilt from a request, at the moment it was made
	}
	grace := graceVibe
	switch p.Origin {
	case "request":
		grace = graceRequest
	case "autoplay":
		grace = graceAutoplay
	}
	next := sort.SearchFloat64s(signs, p.StartedAt)
	hasNext := next < len(signs)
	hasBefore := next > 0
	if hasNext && signs[next]-p.StartedAt <= graceAutoplay {
		return true // whoever this was had just come in
	}
	if hasBefore && p.StartedAt-signs[next-1] <= grace {
		return true
	}
	if !hasBefore || !hasNext {
		return false
	}
	day := func(at float64) float64 { return math.Floor((at + offset - dayTurns) / 86400) }
	return signs[next]-signs[next-1] <= betweenSigns && day(signs[next]) == day(signs[next-1])
}

// takeovers are the times somebody played from outside Fair Play, one per
// stretch however many tracks it ran to.
func takeovers(plays []*ledgerPlay) []*ledgerPlay {
	var out []*ledgerPlay
	var last *ledgerPlay
	for _, p := range plays {
		if p.Origin == "outside" && p.real() &&
			(last == nil || last.Origin != "outside" || p.StartedAt-last.EndedAt > carryGap) {
			out = append(out, p)
		}
		if p.Origin != "outside" || p.real() {
			last = p
		}
	}
	return out
}
