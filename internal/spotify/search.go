package spotify

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// KindArtist is only used for search results: picking an artist drills
// down into a search of their releases rather than resolving directly.
const KindArtist Kind = "artist"

// SearchKinds are the result types searched by default, in display order.
var SearchKinds = []Kind{KindTrack, KindAlbum, KindArtist, KindPlaylist}

// SearchResult is one hit from Search. URI can be passed to Resolve
// (except for artists, see ArtistQuery).
type SearchResult struct {
	Kind     Kind
	ID       string
	URI      string
	Name     string
	Subtitle string // artists, year, owner, track count…
}

// SearchLimit is the per-type result count requested. Spotify caps this at
// 10 for development-mode apps (since February 2026).
const SearchLimit = 10

// LooksLikeLink reports whether s should be treated as a Spotify link/URI
// rather than a free-text search query.
func LooksLikeLink(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	return strings.HasPrefix(s, "spotify:") || strings.Contains(s, "://") ||
		strings.Contains(s, "spotify.com/") || strings.Contains(s, "spotify.link/") ||
		strings.Contains(s, "spotify.app.link/")
}

// ArtistQuery returns the search query that lists an artist's releases.
func ArtistQuery(name string) string {
	return `artist:"` + strings.ReplaceAll(name, `"`, "") + `"`
}

// Search runs a Spotify catalog search. kinds defaults to SearchKinds.
// Results are grouped by kind in the order given.
func (c *Client) Search(ctx context.Context, query string, kinds ...Kind) ([]SearchResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("empty search")
	}
	if len(kinds) == 0 {
		kinds = SearchKinds
	}
	types := make([]string, len(kinds))
	for i, k := range kinds {
		types[i] = string(k)
	}
	var resp struct {
		Tracks    *apiPaging[*apiTrack]     `json:"tracks"`
		Albums    *apiPaging[*apiAlbumInfo] `json:"albums"`
		Artists   *apiPaging[*apiArtist]    `json:"artists"`
		Playlists *apiPaging[*struct {
			apiPlaylist
			Tracks struct {
				Total int `json:"total"`
			} `json:"tracks"`
			Items struct {
				Total int `json:"total"`
			} `json:"items"`
		}] `json:"playlists"`
	}
	q := url.Values{"q": {query}, "type": {strings.Join(types, ",")}, "limit": {fmt.Sprint(SearchLimit)}}
	if err := c.get(ctx, "/search", q, &resp); err != nil {
		return nil, err
	}
	var out []SearchResult
	add := func(k Kind, id, name, sub string) {
		if id == "" || name == "" {
			return
		}
		out = append(out, SearchResult{Kind: k, ID: id, URI: "spotify:" + string(k) + ":" + id, Name: name, Subtitle: sub})
	}
	for _, k := range kinds {
		switch k {
		case KindTrack:
			if resp.Tracks == nil {
				continue
			}
			for _, t := range resp.Tracks.Items {
				if t == nil {
					continue
				}
				sub := strings.Join(artistNames(t.Artists), ", ")
				if t.Album != nil && t.Album.Name != "" {
					sub += " · " + t.Album.Name
					if y := yearOf(t.Album.ReleaseDate); y > 0 {
						sub += fmt.Sprintf(" (%d)", y)
					}
				}
				sub += fmt.Sprintf(" · %d:%02d", t.DurationMs/60000, t.DurationMs/1000%60)
				add(KindTrack, t.ID, t.Name, sub)
			}
		case KindAlbum:
			if resp.Albums == nil {
				continue
			}
			for _, a := range resp.Albums.Items {
				if a == nil {
					continue
				}
				sub := strings.Join(artistNames(a.Artists), ", ")
				if y := yearOf(a.ReleaseDate); y > 0 {
					sub += fmt.Sprintf(" · %d", y)
				}
				if a.AlbumType != "" {
					sub += " · " + a.AlbumType
				}
				if a.TotalTracks > 0 {
					sub += fmt.Sprintf(" · %d tracks", a.TotalTracks)
				}
				add(KindAlbum, a.ID, a.Name, sub)
			}
		case KindArtist:
			if resp.Artists == nil {
				continue
			}
			for _, a := range resp.Artists.Items {
				if a == nil {
					continue
				}
				sub := "artist"
				if len(a.Genres) > 0 {
					sub += " · " + strings.Join(a.Genres[:min(3, len(a.Genres))], ", ")
				}
				add(KindArtist, a.ID, a.Name, sub)
			}
		case KindPlaylist:
			if resp.Playlists == nil {
				continue
			}
			for _, p := range resp.Playlists.Items {
				if p == nil {
					continue
				}
				sub := "playlist"
				if p.Owner.DisplayName != "" {
					sub += " by " + p.Owner.DisplayName
				}
				if n := max(p.Tracks.Total, p.Items.Total); n > 0 {
					sub += fmt.Sprintf(" · %d tracks", n)
				}
				add(KindPlaylist, p.ID, p.Name, sub)
			}
		}
	}
	return out, nil
}
