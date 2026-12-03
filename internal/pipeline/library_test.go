package pipeline

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cmerk2021/slskify/internal/match"
	"github.com/cmerk2021/slskify/internal/slskd"
	"github.com/cmerk2021/slskify/internal/spotify"
	"github.com/cmerk2021/slskify/internal/store"
)

type fakeLibrary struct {
	mu       sync.Mutex
	files    map[string]string // title → library path
	quality  map[string]match.QualityInfo
	replaced [][2]string
}

func (f *fakeLibrary) FindExisting(t spotify.Track) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.files[t.Title], nil
}

func (f *fakeLibrary) Inspect(path string) (match.QualityInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.quality[path], nil
}

func (f *fakeLibrary) ReplaceExisting(old, replacement string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replaced = append(f.replaced, [2]string{old, replacement})
	return replacement, nil
}

func (f *fakeLibrary) Replaced() [][2]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][2]string(nil), f.replaced...)
}

const libMP3 = "/music/Oasis/Morning Glory/03 Wonderwall.mp3"

func mp3Quality(kbps int) match.QualityInfo {
	return match.Classify(match.File{Path: libMP3, BitRate: kbps})
}

func libraryOptions(lib *fakeLibrary) Options {
	opts := testOptions()
	opts.Organizer = &fakeOrganizer{}
	opts.Library = lib
	return opts
}

func (h *harness) searchCount() int {
	h.sl.mu.Lock()
	defer h.sl.mu.Unlock()
	return len(h.sl.searches)
}

func (h *harness) waitReason(i int, sub string) TrackView {
	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if v := h.r.Snapshot().Tracks[i]; strings.Contains(v.Reason, sub) {
			return v
		}
		time.Sleep(2 * time.Millisecond)
	}
	v := h.r.Snapshot().Tracks[i]
	h.t.Fatalf("track %d: want reason containing %q, got %s (%s)", i, sub, v.State, v.Reason)
	return TrackView{}
}

// A track already in the library at the preset's best quality is done
// without searching; the others are searched as usual.
func TestLibraryExistingBestQualityIsDone(t *testing.T) {
	flac := "/music/Nightly/THE VOID/01 Ultraviolet.flac"
	lib := &fakeLibrary{
		files:   map[string]string{"Ultraviolet": flac},
		quality: map[string]match.QualityInfo{flac: match.Classify(match.File{Path: flac, BitDepth: 16, SampleRate: 44100})},
	}
	sl := &fakeSlskd{responses: func(q string) []slskd.Response {
		return []slskd.Response{{Username: "u", HasFreeUploadSlot: true, UploadSpeed: 1e6, Files: []slskd.File{voidFile("u", "Glasshouse", 2)}}}
	}}
	opts := libraryOptions(lib)
	h := newHarness(t, sl, opts, voidTrack(1, "Ultraviolet"), voidTrack(2, "Glasshouse"))
	h.start(opts, nil)
	v := h.waitState(0, store.StateDone)
	if v.OutputPath != flac || v.ExistingPath != flac || !strings.Contains(v.Reason, "already in library") {
		t.Fatalf("existing track: %+v", v.Track)
	}
	h.waitState(1, store.StateDone)
	sl.mu.Lock()
	searches := append([]string(nil), sl.searches...)
	sl.mu.Unlock()
	for _, q := range searches {
		if strings.Contains(q, "ultraviolet") {
			t.Fatalf("existing track was searched: %v", searches)
		}
	}
	if enq := sl.Enqueued(); len(enq) != 1 {
		t.Fatalf("only the missing track should download: %v", enq)
	}
}

// A lower-quality library copy goes to review; keeping it finishes the
// track without a search.
func TestLibraryLowerQualityReviewKeep(t *testing.T) {
	lib := &fakeLibrary{files: map[string]string{"Wonderwall": libMP3}, quality: map[string]match.QualityInfo{libMP3: mp3Quality(320)}}
	sl := &fakeSlskd{}
	opts := libraryOptions(lib)
	h := newHarness(t, sl, opts, wonderwall)
	h.start(opts, nil)
	v := h.waitState(0, store.StateNeedsReview)
	if !strings.Contains(v.Reason, "MP3 320") || v.ExistingPath != libMP3 {
		t.Fatalf("review: %q %q", v.Reason, v.ExistingPath)
	}
	if err := h.r.KeepExisting(v.ID); err != nil {
		t.Fatal(err)
	}
	v = h.waitState(0, store.StateDone)
	if v.OutputPath != libMP3 || h.searchCount() != 0 {
		t.Fatalf("kept: %+v, searches %d", v.Track, h.searchCount())
	}
}

// Upgrading searches, downloads a better file and replaces the library
// copy.
func TestLibraryUpgradeReplaces(t *testing.T) {
	lib := &fakeLibrary{files: map[string]string{"Wonderwall": libMP3}, quality: map[string]match.QualityInfo{libMP3: mp3Quality(320)}}
	sl := &fakeSlskd{responses: func(string) []slskd.Response { return []slskd.Response{goodResponse("a", 9e6)} }}
	opts := libraryOptions(lib)
	h := newHarness(t, sl, opts, wonderwall)
	h.start(opts, nil)
	v := h.waitState(0, store.StateNeedsReview)
	if err := h.r.Upgrade(v.ID); err != nil {
		t.Fatal(err)
	}
	v = h.waitState(0, store.StateDone)
	rep := lib.Replaced()
	if len(rep) != 1 || rep[0][0] != libMP3 || rep[0][1] != "/music/Wonderwall.flac" {
		t.Fatalf("replaced %v", rep)
	}
	if v.ExistingPath != "" || v.OutputPath != "/music/Wonderwall.flac" || !strings.Contains(v.Reason, "replaced 03 Wonderwall.mp3") {
		t.Fatalf("upgraded: %+v", v.Track)
	}
}

// When the search finds nothing better than the library copy, nothing is
// downloaded and the track returns to review.
func TestLibraryUpgradeNothingBetter(t *testing.T) {
	lib := &fakeLibrary{files: map[string]string{"Wonderwall": libMP3}, quality: map[string]match.QualityInfo{libMP3: mp3Quality(320)}}
	sl := &fakeSlskd{responses: func(string) []slskd.Response {
		return []slskd.Response{{Username: "m", HasFreeUploadSlot: true, UploadSpeed: 1e6, Files: []slskd.File{{
			Filename: `@@m\Music\Oasis\(What's The Story) Morning Glory\03 - Wonderwall.mp3`,
			Size:     10_000_000, Extension: "mp3", Length: intp(258), BitRate: intp(320)}}}}
	}}
	opts := libraryOptions(lib)
	h := newHarness(t, sl, opts, wonderwall)
	h.start(opts, nil)
	v := h.waitState(0, store.StateNeedsReview)
	if err := h.r.Upgrade(v.ID); err != nil {
		t.Fatal(err)
	}
	v = h.waitReason(0, "better than the library copy")
	if v.State != store.StateNeedsReview || len(sl.Enqueued()) != 0 {
		t.Fatalf("reason %q, enqueued %v", v.Reason, sl.Enqueued())
	}
	if err := h.r.KeepExisting(v.ID); err != nil {
		t.Fatal(err)
	}
	h.waitState(0, store.StateDone)
}

func TestLibraryNotUsedWithoutOption(t *testing.T) {
	sl := &fakeSlskd{responses: func(string) []slskd.Response { return []slskd.Response{goodResponse("a", 9e6)} }}
	opts := testOptions()
	h := newHarness(t, sl, opts, wonderwall)
	h.start(opts, nil)
	if v := h.waitState(0, store.StateDone); v.ExistingPath != "" {
		t.Fatalf("%+v", v.Track)
	}
}
