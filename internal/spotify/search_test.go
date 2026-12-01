package spotify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSearch(t *testing.T) {
	const tid, aid = "aaaaaaaaaaaaaaaaaaaaa1", "bbbbbbbbbbbbbbbbbbbbb1"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/v1/search" || q.Get("q") != "wonderwall" || q.Get("type") != "track,album,artist,playlist" {
			t.Errorf("unexpected request %s", r.URL)
		}
		writeJSON(w, map[string]any{
			"tracks": map[string]any{"items": []any{trackJSON(tid, "Wonderwall", 3), nil}},
			"albums": map[string]any{"items": []any{map[string]any{"id": aid, "name": "Morning Glory", "album_type": "album",
				"release_date": "1995-10-02", "total_tracks": 12, "artists": []map[string]any{{"name": "Oasis"}}}}},
			"artists":   map[string]any{"items": []any{map[string]any{"id": "ccccccccccccccccccccc1", "name": "Oasis", "genres": []string{"britpop"}}}},
			"playlists": map[string]any{"items": []any{nil, map[string]any{"id": "ddddddddddddddddddddd1", "name": "90s", "owner": map[string]any{"display_name": "me"}, "tracks": map[string]any{"total": 50}}}},
		})
	}))
	defer srv.Close()
	rs, err := newTestClient(srv).Search(context.Background(), " wonderwall ")
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 4 {
		t.Fatalf("got %d results: %+v", len(rs), rs)
	}
	want := []Kind{KindTrack, KindAlbum, KindArtist, KindPlaylist}
	for i, k := range want {
		if rs[i].Kind != k {
			t.Errorf("result %d kind %s, want %s", i, rs[i].Kind, k)
		}
	}
	if rs[0].URI != "spotify:track:"+tid || rs[0].Subtitle != "Artist, Feat · Album (2014) · 3:20" {
		t.Errorf("track: %+v", rs[0])
	}
	if rs[1].Subtitle != "Oasis · 1995 · album · 12 tracks" {
		t.Errorf("album: %+v", rs[1])
	}
	if rs[3].Subtitle != "playlist by me · 50 tracks" {
		t.Errorf("playlist: %+v", rs[3])
	}
	if _, _, err := ParseURL(rs[1].URI); err != nil {
		t.Errorf("result URI not resolvable: %v", err)
	}
}

func TestLooksLikeLink(t *testing.T) {
	for s, want := range map[string]bool{
		"https://open.spotify.com/track/x": true,
		"open.spotify.com/album/x":         true,
		"spotify:track:abc":                true,
		"daft punk":                        false,
		"AC/DC back in black":              false,
	} {
		if LooksLikeLink(s) != want {
			t.Errorf("%q: want %v", s, want)
		}
	}
}
