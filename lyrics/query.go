package lyrics

import (
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Query holds the names and the length of the track whose lyrics Lookup
// searches on LRCLIB and NetEase.
type Query struct {
	Artist string
	Title  string
	// Length is the playing time of the track, or 0 when it is unknown.
	Length time.Duration
	// Uploader reports that Artist can be the uploader of a page. The title
	// then names the artist, as in "Artist - Song (Official Video)".
	Uploader bool
}

type song struct{ artist, title string }

// search is 1 search for the track of a Query.
type search struct {
	Query
	text  string
	songs []song // the songs that a result can be
}

func (q Query) search(songs ...song) search {
	text := cleanQuery(songs[0].artist) + " " + mainTitle(songs[0].title)
	return search{Query: q, text: strings.TrimSpace(text), songs: songs}
}

// searches returns the searches for q in their order.
//
// On the page of an uploader, the part of the title before a dash names the
// artist. In the tags of a track it names the song, and the rest is an
// addition such as "Live". A file that was saved from a page has the uploader
// as its artist, so its first search can find nothing.
func (q Query) searches() []search {
	// YouTube names the channel of 1 artist "Artist - Topic".
	artist := strings.TrimSuffix(q.Artist, " - Topic")
	left, right, ok := cutDash(q.Title)
	if !ok {
		// A radio station or a file name can have the order "Song - Artist".
		return []search{q.search(song{artist, q.Title}, song{q.Title, artist})}
	}
	// A result can leave out the addition.
	tags := q.search(song{artist, q.Title}, song{artist, left})
	// A page can also have the title "Song - Artist".
	page := q.search(song{left, right}, song{right, left})
	switch version := isVersion(right); {
	case version && !q.Uploader:
		return []search{tags}
	case !version && (q.Uploader || sameArtist(artistNames(left), artistNames(artist))):
		return []search{page}
	}
	return []search{tags, page}
}

// accepts reports whether a search result is one of the songs of s. The title
// must be equal, and the artist too. An artist can have names in 2 scripts, as
// "Кино" and "Kino". For a title that is not Latin, the length can be equal
// instead. A Latin title such as "Stay" belongs to too many songs for that.
func (s search) accepts(artist, title string, length time.Duration) bool {
	theirs, got := artistNames(artist), titleForms(title)
	return slices.ContainsFunc(s.songs, func(want song) bool {
		ours, titles := artistNames(want.artist), titleForms(want.title)
		same := sameArtist(ours, theirs)
		switch {
		case slices.ContainsFunc(got, func(t string) bool { return containsText(titles, t) }):
			return same || !isLatin(titles[0]) && !(isLatin(ours[0]) && isLatin(theirs[0])) && s.near(length)
		case sameText(withoutName(got[0], ours), titles[0]):
			// The title of the result names our artist: "Queen - Bohemian Rhapsody".
			return true
		case sameText(withoutName(titles[0], theirs), got[0]):
			// Our title names the artist of the result.
			return same || s.Uploader
		}
		return false
	})
}

// maxLengthDiff is the largest difference between the lengths of 2 copies of
// 1 recording.
const maxLengthDiff = 3 * time.Second

// near reports whether length is the length of the track. It is false when 1
// of the 2 lengths is unknown.
func (s search) near(length time.Duration) bool {
	return s.Length > 0 && length > 0 && s.distance(length) <= maxLengthDiff
}

// distance returns the difference between length and the length of the track,
// or 0 when the length of the track is unknown.
func (s search) distance(length time.Duration) time.Duration {
	if s.Length == 0 {
		return 0
	}
	return (s.Length - length).Abs()
}

var (
	bracketRegex = regexp.MustCompile(`\([^)]*\)?|\[[^\]]*\]?`)
	// dashRegex matches a dash or a bar between 2 parts of a title.
	dashRegex = regexp.MustCompile(`\s+[-‒–—―|｜]+\s+`)
	// featRegex matches the guests of a song.
	featRegex = regexp.MustCompile(`(?i)\s+(?:feat|ft|featuring)\b.*`)
	// versionRegex matches a folded text that names a version of a song, such
	// as "2011 remaster", "radio edit" or "live at wembley".
	versionRegex = regexp.MustCompile(`^(?:\d+ )?` +
		`(?:(?:live|acoustic|mono|stereo|remaster(?:ed)?|radio|single|album|original|extended|official|music|lyrics?) )*` +
		`(?:live|acoustic|mono|stereo|remaster(?:ed)?|version|edit|mix|remix|demo|instrumental|unplugged|session|video|audio)` +
		`(?: \d+)?$|^live (?:at|in|on|from) `)
	// listRegex matches what separates the names in a list of artists.
	listRegex = regexp.MustCompile(`(?i)[,;/&+、，]|\b(?:and|feat|ft|featuring|with|vs|x)\b`)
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
	return left, right, hasWord(left) && hasWord(right)
}

// isVersion reports whether the part of a title after a dash names a version
// of the song.
func isVersion(part string) bool {
	return versionRegex.MatchString(fold(part))
}

// mainTitle returns title without its additions. These are a version after a
// dash, the guests, labels such as "Official Video", and all that follows the
// first bracket or bar. A title of only additions stays as it is.
func mainTitle(title string) string {
	main := title
	if left, right, ok := cutDash(main); ok && isVersion(right) {
		main = left
	}
	if i := strings.IndexAny(main, "([（【|｜"); i >= 0 && hasWord(main[:i]) {
		main = main[:i]
	}
	if main = cleanQuery(featRegex.ReplaceAllString(main, "")); !hasWord(main) {
		return title
	}
	return main
}

// titleForms returns the folded forms of title: without its additions first,
// and then complete.
func titleForms(title string) []string {
	return []string{fold(mainTitle(title)), fold(title)}
}

// artistNames returns the folded names in artist. The complete text is first,
// then "Johnny Cash" for "Cash, Johnny", and then each name of a list such as
// "A, B feat. C".
func artistNames(artist string) []string {
	last, first, _ := strings.Cut(artist, ",")
	names := []string{fold(artist), fold(first + " " + last)}
	for _, name := range listRegex.Split(artist, -1) {
		if name = fold(name); name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// sameArtist reports whether 1 name is in both lists, or whether a complete
// name is a part of the other one, as in "Queen Official".
func sameArtist(a, b []string) bool {
	return slices.ContainsFunc(a, func(name string) bool { return containsText(b, name) }) ||
		containsWords(a[0], b[0]) || containsWords(b[0], a[0])
}

// withoutName returns title without a name at its start or its end. It returns
// title as it is when nothing else remains.
func withoutName(title string, names []string) string {
	for _, name := range names {
		if rest, ok := strings.CutPrefix(title, name+" "); ok && name != "" {
			return rest
		}
		if rest, ok := strings.CutSuffix(title, " "+name); ok && name != "" {
			return rest
		}
	}
	return title
}

func containsWords(text, words string) bool {
	return words != "" && strings.Contains(" "+text+" ", " "+words+" ")
}

func containsText(list []string, text string) bool {
	return slices.ContainsFunc(list, func(s string) bool { return sameText(s, text) })
}

// sameText reports whether 2 folded texts are equal. Spaces do not count, so
// "ac dc" is "acdc".
func sameText(a, b string) bool {
	return a != "" && strings.ReplaceAll(a, " ", "") == strings.ReplaceAll(b, " ", "")
}

// isLatin reports whether s has no letter of another script.
func isLatin(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsLetter(r) && !unicode.Is(unicode.Latin, r) })
}

func hasWord(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) })
}

// fold returns the words of s in lower case, without accents and punctuation.
// A name of only signs, such as the band "!!!", keeps its signs.
func fold(s string) string {
	if !hasWord(s) {
		return strings.TrimSpace(s)
	}
	var b strings.Builder
	for _, r := range norm.NFKD.String(strings.ToLower(s)) {
		switch {
		case unicode.IsLetter(r), unicode.IsNumber(r):
			b.WriteRune(r)
		case unicode.IsMark(r):
			// An accent does not end a word.
		case r == '&', r == '+':
			b.WriteString(" and ")
		default:
			b.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}
