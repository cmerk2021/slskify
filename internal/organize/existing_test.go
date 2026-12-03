package organize

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/cmerk2021/slskify/internal/spotify"
)

func newTestOrganizer(t *testing.T, template string) (*Organizer, string) {
	t.Helper()
	dl, mu := t.TempDir(), t.TempDir()
	o, err := New(dl, mu, template, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return o, mu
}

func TestFindExisting(t *testing.T) {
	o, mu := newTestOrganizer(t, "")
	tr := spotify.Track{Title: "Song", Artists: []string{"Artist"}, Album: "Album", TrackNumber: 3}
	if p, err := o.FindExisting(tr); err != nil || p != "" {
		t.Fatalf("empty library: %q %v", p, err)
	}
	dir := filepath.Join(mu, "Artist", "Album")
	write(t, filepath.Join(dir, "01 Other Song.mp3"), []byte("x"))
	write(t, filepath.Join(dir, "cover.jpg"), []byte("x"))
	if p, _ := o.FindExisting(tr); p != "" {
		t.Fatalf("matched another song: %q", p)
	}
	for _, name := range []string{"Song.flac", "03 Song.mp3", "03. Song.m4a", "1-03 - Song.mp3", "song.MP3"} {
		p := filepath.Join(dir, name)
		write(t, p, []byte("x"))
		if got, err := o.FindExisting(tr); err != nil || got != p {
			t.Errorf("%s: got %q %v", name, got, err)
		}
		os.Remove(p)
	}
}

func TestFindExistingByTitleTag(t *testing.T) {
	o, mu := newTestOrganizer(t, "")
	old := readTitle
	t.Cleanup(func() { readTitle = old })
	p := filepath.Join(mu, "Artist", "Album", "track07.mp3")
	write(t, p, []byte("x"))
	readTitle = func(path string) (string, error) {
		if path == p {
			return "Song (feat. X)", nil
		}
		return "", errors.New("no tags")
	}
	tr := spotify.Track{Title: "Song (feat. X)", Artists: []string{"Artist"}, Album: "Album"}
	if got, _ := o.FindExisting(tr); got != p {
		t.Fatalf("got %q", got)
	}
}

func TestReplaceExisting(t *testing.T) {
	o, mu := newTestOrganizer(t, "")
	dir := filepath.Join(mu, "A", "B")
	old := filepath.Join(dir, "Song.mp3")

	// Same format: the replacement got " (2)" because old was in the way.
	write(t, old, []byte("old"))
	repl := filepath.Join(dir, "Song (2).mp3")
	write(t, repl, []byte("new"))
	got, err := o.ReplaceExisting(old, repl)
	if err != nil || got != old {
		t.Fatalf("got %q %v", got, err)
	}
	if b, _ := os.ReadFile(old); string(b) != "new" {
		t.Fatalf("content %q", b)
	}
	if _, err := os.Stat(repl); !os.IsNotExist(err) {
		t.Fatal("(2) file left behind")
	}

	// Different format: old is removed, the new file stays.
	repl = filepath.Join(dir, "Song.flac")
	write(t, repl, []byte("flac"))
	if got, err := o.ReplaceExisting(old, repl); err != nil || got != repl {
		t.Fatalf("got %q %v", got, err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("old copy not removed")
	}

	// Never outside the library.
	outside := filepath.Join(t.TempDir(), "x.mp3")
	write(t, outside, []byte("x"))
	if _, err := o.ReplaceExisting(outside, repl); err == nil {
		t.Fatal("removed a file outside the library")
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatal(err)
	}
}

func TestInspectMP3(t *testing.T) {
	o, mu := newTestOrganizer(t, "")
	p := filepath.Join(mu, "a.mp3")
	write(t, p, mp3Fixture())
	q, err := o.Inspect(p)
	if err != nil {
		t.Fatal(err)
	}
	if q.Format != "mp3" || q.Lossless || q.Bitrate != 128 {
		t.Fatalf("%+v", q)
	}
}
