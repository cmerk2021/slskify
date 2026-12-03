package pipeline

import (
	"context"
	"fmt"

	"github.com/cmerk2021/slskify/internal/match"
	"github.com/cmerk2021/slskify/internal/spotify"
	"github.com/cmerk2021/slskify/internal/store"
)

// Library finds tracks already in the music library. *organize.Organizer
// implements it.
type Library interface {
	// FindExisting returns the library file for t, or "" if there is none.
	FindExisting(t spotify.Track) (string, error)
	// Inspect reads a local file's audio quality.
	Inspect(path string) (match.QualityInfo, error)
	// ReplaceExisting removes old once replacement (its upgrade) has been
	// organized, returning the replacement's final path.
	ReplaceExisting(old, replacement string) (string, error)
}

// existingQuality caches what is known about a track's library copy.
type existingQuality struct {
	label string
	tier  int // policy tier; candidates must beat it to replace the file
	known bool
}

// checkLibrary looks up every pending track that has not been checked yet
// in the music library. A copy that already meets the run's quality
// preset marks the track done; a copy the preset could improve on sends
// it to review, to keep it or search for an upgrade.
func (r *Runner) checkLibrary(ctx context.Context) {
	if r.opts.Library == nil {
		return
	}
	r.mu.Lock()
	var todo []*trackState
	for _, ts := range r.tracks {
		if ts.State == store.StatePending && ts.ExistingPath == "" && !ts.libraryChecked {
			todo = append(todo, ts)
		}
	}
	r.mu.Unlock()
	found := false
	for _, ts := range todo {
		if ctx.Err() != nil {
			return
		}
		r.mu.Lock()
		ts.libraryChecked = true
		track := ts.Track.Track
		r.mu.Unlock()
		path, err := r.opts.Library.FindExisting(track)
		if err != nil {
			r.addError(fmt.Sprintf("%s – %s: library check: %v", track.PrimaryArtist(), track.Title, err))
			continue
		}
		if path == "" {
			continue
		}
		q, qerr := r.opts.Library.Inspect(path)
		r.mu.Lock()
		if ts.State != store.StatePending {
			r.mu.Unlock()
			continue // the user acted on it meanwhile
		}
		ts.ExistingPath = path
		if qerr == nil {
			tier, _ := r.opts.Policy.TierOf(q)
			ts.existing = &existingQuality{label: q.Label, tier: tier, known: true}
		} else {
			ts.existing = &existingQuality{label: "unknown quality"}
		}
		label := ts.existing.label
		upgrade := qerr != nil || r.opts.Policy.CanUpgrade(q)
		if !upgrade {
			ts.OutputPath = path
		}
		r.mu.Unlock()
		if upgrade {
			why := "the quality preset prefers better"
			if qerr != nil {
				why = "could not read its quality: " + qerr.Error()
			}
			r.toReview(ts, fmt.Sprintf("already in library as %s (%s); keep it or upgrade", label, why))
			continue
		}
		found = true
		r.setState(ts, store.StateDone, fmt.Sprintf("already in library (%s): %s", q.Label, path))
	}
	if found {
		r.writePlaylist()
	}
}

// existingTier returns the policy tier of a track's library copy (to only
// accept better candidates when upgrading). ok is false when the track has
// no library copy or its quality cannot be read.
func (r *Runner) existingTier(ts *trackState) (tier int, label string, ok bool) {
	r.mu.Lock()
	path, ex := ts.ExistingPath, ts.existing
	r.mu.Unlock()
	if path == "" || r.opts.Library == nil {
		return 0, "", false
	}
	if ex == nil {
		ex = &existingQuality{label: "unknown quality"}
		if q, err := r.opts.Library.Inspect(path); err == nil {
			ex.tier, _ = r.opts.Policy.TierOf(q)
			ex.label, ex.known = q.Label, true
		}
		r.mu.Lock()
		ts.existing = ex
		r.mu.Unlock()
	}
	return ex.tier, ex.label, ex.known
}

// limitToUpgrades makes candidates no better than the library copy (tier
// >= tier) ineligible for automatic download and returns the remaining
// auto count.
func limitToUpgrades(cands []*match.Candidate, tier int) int {
	n := 0
	for _, c := range cands {
		if c.AutoEligible && c.Tier >= tier {
			c.AutoEligible = false
		}
		if c.AutoEligible {
			n++
		}
	}
	return n
}

// KeepExisting resolves a track by keeping the copy already in the music
// library.
func (r *Runner) KeepExisting(trackID int64) error {
	ts := r.get(trackID)
	if ts == nil {
		return fmt.Errorf("unknown track %d", trackID)
	}
	r.mu.Lock()
	if !reviewable[ts.State] {
		r.mu.Unlock()
		return ErrNotReviewable
	}
	path := ts.ExistingPath
	if path == "" {
		r.mu.Unlock()
		return fmt.Errorf("track is not in the library")
	}
	prevOutput := ts.OutputPath
	ts.OutputPath = path
	r.mu.Unlock()
	if !r.setState(ts, store.StateDone, "kept existing library copy: "+path) {
		r.mu.Lock()
		ts.OutputPath = prevOutput
		r.mu.Unlock()
		return ErrNotReviewable
	}
	r.writePlaylist()
	return nil
}

// Upgrade searches for a better copy of a track that is already in the
// music library. A download replaces the library copy; only candidates of
// a better quality tier are downloaded automatically.
func (r *Runner) Upgrade(trackID int64) error {
	ts := r.get(trackID)
	if ts == nil {
		return fmt.Errorf("unknown track %d", trackID)
	}
	r.mu.Lock()
	if !reviewable[ts.State] {
		r.mu.Unlock()
		return ErrNotReviewable
	}
	if ts.ExistingPath == "" {
		r.mu.Unlock()
		return fmt.Errorf("track is not in the library")
	}
	ts.Query = ""
	r.mu.Unlock()
	if !r.setState(ts, store.StatePending, "searching for a better copy than the library's") {
		return ErrNotReviewable
	}
	r.searchQ.PushFront(trackID)
	return nil
}
