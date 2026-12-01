package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/cmerk2021/slskify/internal/spotify"
)

// ---- Spotify search results ----

type searchedMsg struct {
	query   string
	results []spotify.SearchResult
	err     error
}

type searchModel struct {
	query          string
	results        []spotify.SearchResult
	cursor, offset int
	// parent is the search this one drilled down from (artist → releases).
	parent *searchModel
}

// search runs a Spotify search; results arrive as searchedMsg.
func (m *Model) search(query string, kinds ...spotify.Kind) tea.Cmd {
	m.loading = fmt.Sprintf("Searching Spotify for %q", query)
	return func() tea.Msg {
		rs, err := m.app.Spotify.Search(m.ctx, query, kinds...)
		return searchedMsg{query: query, results: rs, err: err}
	}
}

// submitInput handles text entered on the picker (or passed on the command
// line): links are resolved directly, anything else is searched.
func (m *Model) submitInput(s string) tea.Cmd {
	s = strings.TrimSpace(s)
	if spotify.LooksLikeLink(s) {
		if _, _, err := spotify.ParseURL(s); err != nil {
			m.fail(err)
			m.screen = scrPicker
			return tea.Batch(m.picker.input.Focus(), m.loadRuns())
		}
		m.screen = scrLoading
		return m.resolve(s)
	}
	m.screen = scrLoading
	return m.search(s)
}

func (m *Model) handleSearched(msg searchedMsg) (tea.Model, tea.Cmd) {
	back := func() (tea.Model, tea.Cmd) {
		if m.searchRes != nil {
			m.screen = scrSearch
			return m, nil
		}
		m.screen = scrPicker
		return m, tea.Batch(m.picker.input.Focus(), m.loadRuns())
	}
	if msg.err != nil {
		m.fail(msg.err)
		return back()
	}
	if len(msg.results) == 0 {
		m.fail(fmt.Errorf("no Spotify results for %q", msg.query))
		return back()
	}
	m.searchRes = &searchModel{query: msg.query, results: msg.results, parent: m.searchRes}
	m.screen = scrSearch
	return m, nil
}

func (m *Model) updateSearch(msg tea.Msg) (tea.Model, tea.Cmd) {
	s := m.searchRes
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	switch k.String() {
	case "esc", "backspace":
		m.searchRes = s.parent
		if m.searchRes != nil {
			return m, nil
		}
		m.screen = scrPicker
		return m, tea.Batch(m.picker.input.Focus(), m.loadRuns())
	case "up", "k":
		if s.cursor > 0 {
			s.cursor--
		}
	case "down", "j":
		if s.cursor < len(s.results)-1 {
			s.cursor++
		}
	case "pgup":
		s.cursor = max(0, s.cursor-10)
	case "pgdown":
		s.cursor = min(len(s.results)-1, s.cursor+10)
	case "tab":
		// jump to the next result group
		cur := s.results[s.cursor].Kind
		for i := s.cursor + 1; i < len(s.results); i++ {
			if s.results[i].Kind != cur {
				s.cursor = i
				return m, nil
			}
		}
		s.cursor = 0
	case "enter":
		r := s.results[s.cursor]
		m.screen = scrLoading
		if r.Kind == spotify.KindArtist {
			return m, m.search(spotify.ArtistQuery(r.Name), spotify.KindAlbum, spotify.KindTrack)
		}
		return m, m.resolve(r.URI)
	}
	return m, nil
}

func (s *searchModel) view(w, h int) (string, string) {
	lines := []string{stTitle.Render("Spotify search") + stDim.Render("  "+s.query), ""}
	listH := h - len(lines)
	// Group headers take a line each; size the window conservatively.
	var start, end int
	s.offset, start, end = window(s.cursor, s.offset, len(s.results), max(1, listH-len(spotify.SearchKinds)))
	var last spotify.Kind
	for i := start; i < end; i++ {
		r := s.results[i]
		if r.Kind != last {
			last = r.Kind
			lines = append(lines, stBold.Render(kindHeading(r.Kind)))
		}
		line := r.Name + stDim.Render("  "+r.Subtitle)
		if i == s.cursor {
			line = stSel.Render("› " + trunc(r.Name+"  "+r.Subtitle, w-3))
		} else {
			line = "  " + line
		}
		lines = append(lines, line)
	}
	enter := "download"
	if len(s.results) > 0 && s.results[s.cursor].Kind == spotify.KindArtist {
		enter = "show releases"
	}
	return fitLines(lines, w, h), helpLine("enter", enter, "↑↓", "select", "tab", "next group", "esc", "back")
}

func kindHeading(k spotify.Kind) string {
	switch k {
	case spotify.KindTrack:
		return "Songs"
	case spotify.KindAlbum:
		return "Albums"
	case spotify.KindArtist:
		return "Artists"
	case spotify.KindPlaylist:
		return "Playlists"
	}
	return string(k)
}
