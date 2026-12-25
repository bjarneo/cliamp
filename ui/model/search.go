package model

import (
	"sort"

	"github.com/bjarneo/cliamp/internal/fuzzy"
)

// updateSearch filters the playlist by the current search query, ranking
// matches by fuzzy relevance (best match first). With no query it keeps every
// row of the playlist, in the order and at the place that the playlist shows.
func (m *Model) updateSearch() {
	m.search.revision = m.playlist.Revision()
	m.search.results = nil
	m.search.cursor = 0
	m.search.scroll = 0
	if m.search.query == "" {
		m.search.results, _ = m.playlist.OrderWindowShallow(0, m.playlist.Len())
		m.search.cursor, m.search.scroll = m.plCursorRow(), m.plScroll
		m.searchMaybeAdjustScroll(m.effectivePlaylistVisible())
		return
	}
	names := m.playlist.DisplayNames()
	if m.showFilenames {
		indices, tracks := m.playlist.OrderWindowShallow(0, m.playlist.Len())
		names = make([]string, len(tracks))
		for i, track := range tracks {
			names[indices[i]] = m.trackRowName(track)
		}
	}
	m.search.results = fuzzyRank(m.search.query, len(names), func(i int) string {
		return names[i]
	})
}

// refreshSearch filters the playlist again when the queue changed under the open
// filter. The cursor keeps its row number.
func (m *Model) refreshSearch() {
	if !m.search.active || m.search.revision == m.playlist.Revision() {
		return
	}
	cursor, scroll := m.search.cursor, m.search.scroll
	m.updateSearch()
	m.search.cursor, m.search.scroll = cursor, scroll
	m.searchMaybeAdjustScroll(m.effectivePlaylistVisible())
}

// fuzzyRank returns the indices of the n items whose text fuzzy-matches
// query, best match first; equal scores keep their list order.
func fuzzyRank(query string, n int, text func(int) string) []int {
	return rankMatches(n, func(i int) (int, bool) {
		return fuzzy.Match(query, text(i))
	})
}

// bestMatch returns the score of the text that query matches best.
func bestMatch(query string, texts ...string) (score int, ok bool) {
	for _, text := range texts {
		if s, hit := fuzzy.Match(query, text); hit && (!ok || s > score) {
			score, ok = s, true
		}
	}
	return score, ok
}

// rankMatches returns the indices of the n items that score reports as
// matches, best score first; equal scores keep their list order.
func rankMatches(n int, score func(int) (int, bool)) []int {
	type match struct{ idx, score int }
	matches := make([]match, 0, n)
	for i := range n {
		if s, ok := score(i); ok {
			matches = append(matches, match{i, s})
		}
	}
	sort.SliceStable(matches, func(a, b int) bool {
		return matches[a].score > matches[b].score
	})
	if len(matches) == 0 {
		return nil
	}
	results := make([]int, len(matches))
	for i, mt := range matches {
		results[i] = mt.idx
	}
	return results
}
