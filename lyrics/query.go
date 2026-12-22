package lyrics

import (
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Query holds the names of the track whose lyrics Lookup searches on LRCLIB
// and NetEase.
type Query struct {
	Artist string
	Title  string
	// Uploader reports that Artist can be the uploader of a page. The title
	// then names the artist, as in "Artist - Song (Official Video)".
	Uploader bool
}

// searches returns the texts of the searches for q in their order.
//
// On the page of an uploader, the part of the title before a dash names the
// artist. In the tags of a track it names the song, and the rest is an
// addition such as "Live". A file that was saved from a page has the uploader
// as its artist, so its first search can find nothing.
func (q Query) searches() []string {
	// YouTube names the channel of 1 artist "Artist - Topic".
	artist := strings.TrimSuffix(q.Artist, " - Topic")
	tags := searchText(artist, q.Title)
	left, right, ok := cutDash(q.Title)
	if !ok {
		return []string{tags}
	}
	page := searchText(left, right)
	switch version := isVersion(right); {
	case version && !q.Uploader:
		return []string{tags}
	case !version && (q.Uploader || fold(left) == fold(artist)):
		return []string{page}
	}
	return []string{tags, page}
}

func searchText(artist, title string) string {
	return strings.TrimSpace(cleanQuery(artist) + " " + mainTitle(title))
}

var (
	bracketRegex = regexp.MustCompile(`\([^)]*\)?|\[[^\]]*\]?`)
	// dashRegex matches a dash or a bar between 2 parts of a title.
	dashRegex = regexp.MustCompile(`\s+[-‒–—―|｜]+\s+`)
	// versionRegex matches a folded text that names a version of a song, such
	// as "2011 remaster", "radio edit" or "live at wembley".
	versionRegex = regexp.MustCompile(`^(?:\d+ )?` +
		`(?:(?:live|acoustic|mono|stereo|remaster(?:ed)?|radio|single|album|original|extended|official|music|lyrics?) )*` +
		`(?:live|acoustic|mono|stereo|remaster(?:ed)?|version|edit|mix|remix|demo|instrumental|unplugged|session|video|audio)` +
		`(?: \d+)?$|^live (?:at|in|on|from) `)
)

// cutDash returns the parts of title around its first dash outside brackets.
// It reports false when there is no such dash, or no word on 1 side.
func cutDash(title string) (left, right string, ok bool) {
	hidden := bracketRegex.ReplaceAllStringFunc(title, func(s string) string { return strings.Repeat("_", len(s)) })
	loc := dashRegex.FindStringIndex(hidden)
	if loc == nil {
		return "", "", false
	}
	left, right = strings.TrimSpace(title[:loc[0]]), strings.TrimSpace(title[loc[1]:])
	return left, right, fold(left) != "" && fold(right) != ""
}

// isVersion reports whether the part of a title after a dash names a version
// of the song.
func isVersion(part string) bool {
	return versionRegex.MatchString(fold(part))
}

// mainTitle returns title without a version after a dash and without labels
// such as "Official Video". A title of only labels stays as it is.
func mainTitle(title string) string {
	main := title
	if left, right, ok := cutDash(main); ok && isVersion(right) {
		main = left
	}
	if main = cleanQuery(main); fold(main) == "" {
		return title
	}
	return main
}

// fold returns the words of s in lower case, without accents and punctuation.
func fold(s string) string {
	var b strings.Builder
	for _, r := range norm.NFKD.String(strings.ToLower(s)) {
		switch {
		case unicode.IsLetter(r), unicode.IsNumber(r):
			b.WriteRune(r)
		case unicode.IsMark(r), strings.ContainsRune("'’‘`", r):
			// An accent or an apostrophe does not end a word.
		case r == '&', r == '+':
			b.WriteString(" and ")
		default:
			b.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}
