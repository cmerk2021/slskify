package organize

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"go.senan.xyz/taglib"

	"github.com/cmerk2021/slskify/internal/match"
	"github.com/cmerk2021/slskify/internal/spotify"
)

// maxTagScan bounds how many files of one folder have their tags read when
// no file name matches.
const maxTagScan = 200

// trackPrefix matches a leading track number like "03 ", "03. ", "3 - ",
// "1-03 " or "103_".
var trackPrefix = regexp.MustCompile(`^\s*(?:\d{1,2}[-.])?\d{1,3}\s*[-._)]?\s*`)

// uniqueSuffix is the " (2)" uniquePath adds.
var uniqueSuffix = regexp.MustCompile(` \(\d+\)$`)

// readTitle and readQuality read a file's title tag and audio properties.
// Variables so tests can stub TagLib.
var (
	readTitle = func(path string) (string, error) {
		tags, err := taglib.ReadTags(path)
		if err != nil {
			return "", err
		}
		return strings.Join(tags[taglib.Title], " "), nil
	}
	readQuality = func(path string) (match.QualityInfo, error) {
		props, err := taglib.ReadProperties(path)
		if err != nil {
			return match.QualityInfo{}, err
		}
		_, ext := splitExt(path)
		f := match.File{
			Path: path, Ext: ext, BitRate: int(props.BitRate), SampleRate: int(props.SampleRate),
			BitDepth: int(props.BitDepth), Length: int(props.Length.Seconds()),
		}
		switch strings.ToLower(props.InnerCodec) {
		case "alac":
			if f.BitDepth == 0 {
				f.BitDepth = 16
			}
		case "aac":
			f.BitDepth = 0
			if f.BitRate > 500 {
				f.BitRate = 500 // m4aIsLossless would otherwise guess ALAC
			}
		}
		return match.Classify(f), nil
	}
)

// FindExisting looks for t in the music library, where Organize would put
// it: the folder the path template renders to, holding an audio file (any
// format) whose name is the rendered file name, or the title with or
// without a leading track number, or (failing that) whose title tag is the
// title. It returns "" when there is none. Only stored metadata is used
// (no Spotify requests).
func (o *Organizer) FindExisting(t spotify.Track) (string, error) {
	md := Metadata{
		Title: t.Title, Artists: t.Artists, AlbumArtist: firstNonEmpty(t.AlbumArtist, t.PrimaryArtist()), Album: t.Album,
		TrackNumber: t.TrackNumber, TrackTotal: t.TotalTracks, DiscNumber: t.DiscNumber, Year: t.Year,
	}
	rel, err := RelPath(o.template, md, "")
	if err != nil {
		return "", err
	}
	dir := filepath.Join(o.music, filepath.Dir(rel))
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", dir, err)
	}
	want := map[string]bool{}
	for _, s := range []string{filepath.Base(rel), SanitizeName(t.Title, maxComponentBytes)} {
		if k := nameKey(s); k != "" {
			want[k] = true
		}
	}
	titleKey := nameKey(t.Title)
	var audio []string
	for _, e := range entries {
		if !e.Type().IsRegular() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		stem, ext := splitExt(e.Name())
		if !match.IsAudioExt(ext) {
			continue
		}
		if want[nameKey(stem)] || want[nameKey(trackPrefix.ReplaceAllString(stem, ""))] {
			return filepath.Join(dir, e.Name()), nil
		}
		audio = append(audio, e.Name())
	}
	if titleKey == "" || len(audio) > maxTagScan {
		return "", nil
	}
	for _, name := range audio {
		p := filepath.Join(dir, name)
		if title, err := readTitle(p); err == nil && nameKey(title) == titleKey {
			return p, nil
		}
	}
	return "", nil
}

// Inspect reads the audio quality of a local file.
func (o *Organizer) Inspect(path string) (match.QualityInfo, error) {
	return readQuality(path)
}

// ReplaceExisting deletes old (a library file being upgraded) now that its
// replacement has been organized to replacement. When the replacement got a
// " (2)" name only because old was in the way, it takes old's name. It
// returns the replacement's final path. old must be inside the library.
func (o *Organizer) ReplaceExisting(old, replacement string) (string, error) {
	if old == "" || old == replacement {
		return replacement, nil
	}
	if !within(old, o.library) && !within(old, o.music) {
		return replacement, fmt.Errorf("%s is outside the music directory; not removing it", old)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := os.Remove(old); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return replacement, fmt.Errorf("removing %s: %w", old, err)
	}
	if filepath.Dir(old) != filepath.Dir(replacement) || !strings.EqualFold(filepath.Ext(old), filepath.Ext(replacement)) {
		return replacement, nil
	}
	oldStem := strings.TrimSuffix(filepath.Base(old), filepath.Ext(old))
	newStem := strings.TrimSuffix(filepath.Base(replacement), filepath.Ext(replacement))
	if !uniqueSuffix.MatchString(newStem) || uniqueSuffix.ReplaceAllString(newStem, "") != oldStem {
		return replacement, nil
	}
	if _, err := os.Lstat(old); !errors.Is(err, fs.ErrNotExist) {
		return replacement, nil
	}
	if err := os.Rename(replacement, old); err != nil {
		return replacement, nil // the file is fine where it is
	}
	return old, nil
}
