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

// search returns the search for the first of songs. LRCLIB finds only records
// with each word of the text. Of a name in 2 scripts, the text has the part
// that most records have: an artist in Latin letters and the original title.
func (q Query) search(songs ...song) search {
	text := inScript(shortTitle(songs[0].artist), true) + " " + inScript(shortTitle(songs[0].title), false)
	return search{Query: q, text: strings.TrimSpace(text), songs: songs}
}

// searches returns the searches for q in their order.
//
// On the page of an uploader, the part of the title before a dash or a quote
// names the artist. In the tags of a track it names the song, and the rest is
// an addition such as "Live". A file that was saved from a page has the
// uploader as its artist, so its first search can find nothing.
func (q Query) searches() []search {
	// YouTube names the channel of 1 artist "Artist - Topic". Its titles are
	// the titles of the songs, as in the tags of a track.
	if artist, ok := strings.CutSuffix(q.Artist, " - Topic"); ok {
		q.Artist, q.Uploader = artist, false
	}
	whole := song{q.Artist, q.Title}
	left, right, ok := cutTitle(q.Title)
	if !ok {
		if q.Uploader {
			return []search{q.search(whole)}
		}
		// A radio station or a file name can have the order "Song - Artist".
		return []search{q.search(whole, song{q.Title, q.Artist})}
	}
	// A result can leave out the addition.
	tags := q.search(whole, song{q.Artist, left})
	// A page can also have the title "Song - Artist", or the uploader can be
	// the artist.
	page := q.search(song{left, right}, song{right, left}, whole)
	switch version := isVersion(right); {
	case version && !q.Uploader:
		return []search{tags}
	case !version && (q.Uploader || sameArtist(artistNames(left), artistNames(q.Artist))):
		return []search{page}
	}
	return []search{tags, page}
}

// accepts reports whether a search result is one of the songs of s. The title
// must be equal, and the artist too. An artist can have names in 2 scripts, as
// "Кино" and "Kino". For a title that is not Latin, the length can be equal
// instead. A Latin title such as "Stay" belongs to too many songs for that.
func (s search) accepts(artist, title string, length time.Duration) bool {
	theirs, results := artistNames(artist), titleForms(title)
	_, _, parts := cutTitle(title)
	if _, _, ok := cutTitle(s.Title); ok && parts {
		// The short forms of 2 such titles can be only the artist, as in "BTS
		// (방탄소년단) - Butter" and "BTS (방탄소년단) - Dynamite".
		results = results[:shortForms]
	}
	return slices.ContainsFunc(s.songs, func(want song) bool {
		ours := artistNames(want.artist)
		same := sameArtist(ours, theirs)
		near := !(isLatin(ours[0]) && isLatin(theirs[0])) && s.near(length)
		for i, title := range titleForms(want.title) {
			for j, result := range results {
				if i >= shortForms && j >= shortForms {
					continue
				}
				// A short form can be only the name of the artist.
				isName := (i >= shortForms || j >= shortForms) && (containsText(ours, result) || containsText(theirs, result))
				if sameText(title, result) && !isName && (same || near && !isLatin(result)) {
					return true
				}
				// The title of the result names our artist: "Queen - Bohemian
				// Rhapsody". But "Hello Chicago" is not "Hello" by Chicago.
				if j != fullForm && (same || parts) && sameText(withoutName(result, ours), title) {
					return true
				}
				// Our title names the artist of the result.
				if i != fullForm && (same || s.Uploader) && sameText(withoutName(title, theirs), result) {
					return true
				}
			}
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
	// dashRegex matches a dash or a bar between 2 parts of a title. The names
	// of files and pages can have "_" there.
	dashRegex = regexp.MustCompile(`\s+[-‒–—―|｜_]+\s+`)
	// quoteRegex matches a page title with a song in quotes. A label such as
	// "【MV】" can be in front.
	quoteRegex = regexp.MustCompile(`^(?:【[^】]*】)?(.*?)(?:[「『《【]|\s['"‘“])(.{2,}?)(?:[」』》】]|['"’”](?:\s|$))`)
	// featRegex matches the guests of a song.
	featRegex = regexp.MustCompile(`(?i)\s+(?:feat|ft|featuring)\b.*`)
	// versionRegex matches a folded text that names a version of a song, such
	// as "2011 remaster", "radio edit" or "live at wembley".
	versionRegex = regexp.MustCompile(`^(?:\d+ )?` +
		`(?:(?:live|acoustic|mono|stereo|remaster(?:ed)?|radio|single|album|original|extended|official|music|lyrics?) )*` +
		`(?:live|acoustic|mono|stereo|remaster(?:ed)?|version|edit|mix|remix|demo|instrumental|unplugged|session|video|audio|m ?v)` +
		`(?: \d+)?$|^live (?:at|in|on|from) `)
	// listRegex matches what separates the names in a list of artists.
	listRegex = regexp.MustCompile(`(?i)[,;/&+、，]|\b(?:and|feat|ft|featuring|with|vs|x)\b`)
)

// cutTitle returns the 2 parts of a title such as "Artist - Song", which are
// around its first dash outside brackets. A page title without a dash can have
// the song in quotes, as "BTS 'Butter' Official MV". It reports false when 1
// of the parts has no word.
func cutTitle(title string) (left, right string, ok bool) {
	// The dots keep the places of the other text.
	hidden := bracketRegex.ReplaceAllStringFunc(title, func(s string) string { return strings.Repeat(".", len(s)) })
	if loc := dashRegex.FindStringIndex(hidden); loc != nil {
		left, right = title[:loc[0]], title[loc[1]:]
	} else if loc := quoteRegex.FindStringSubmatchIndex(hidden); loc != nil {
		left, right = title[loc[2]:loc[3]], title[loc[4]:loc[5]]
	}
	left, right = strings.TrimSpace(left), strings.TrimSpace(right)
	return left, right, hasWord(left) && hasWord(right)
}

// isVersion reports whether the part of a title after a dash names a version
// of the song.
func isVersion(part string) bool {
	return versionRegex.MatchString(fold(part))
}

// plainTitle returns title without a version after a dash, guests, and labels
// such as "(Official Video)". A title of only such parts stays as it is.
func plainTitle(title string) string {
	plain := title
	if left, right, ok := cutTitle(title); ok && isVersion(right) {
		plain = left
	}
	if plain = cleanQuery(featRegex.ReplaceAllString(plain, "")); !hasWord(plain) {
		return title
	}
	return plain
}

// shortTitle is plainTitle of the text before the first bracket or bar. Words
// such as "HD" can follow a label in brackets.
func shortTitle(title string) string {
	if i := strings.IndexAny(title, "([（【|｜"); i >= 0 && hasWord(title[:i]) {
		title = title[:i]
	}
	return plainTitle(title)
}

// The indexes of the forms that titleForms returns. The short forms can miss
// words of the title, so 2 of them can be equal for 2 songs. An example is
// "EXO 엑소 CALL ME BABY" and "EXO 엑소 I'm Home".
const (
	plainForm = iota
	fullForm
	shortForms
)

// titleForms returns the folded forms of title for a comparison. The short
// forms are shortTitle and the parts of a title in 2 scripts, such as
// "Through the Night (밤편지)".
func titleForms(title string) []string {
	forms := []string{plainForm: fold(plainTitle(title)), fullForm: fold(title), shortForms: fold(shortTitle(title))}
	for _, form := range forms {
		for _, latin := range []bool{true, false} {
			if part := inScript(form, latin); part != form {
				forms = append(forms, part)
			}
		}
	}
	return forms
}

// inScript returns the words of s in Latin letters, or the words in another
// script. It returns s when all its words are in 1 script.
func inScript(s string, latin bool) string {
	var words []string
	var found, other bool
	for _, word := range strings.Fields(s) {
		switch {
		case !strings.ContainsFunc(word, unicode.IsLetter):
			// A number belongs to both parts, and a sign to none.
			if hasWord(word) {
				words = append(words, word)
			}
		case isLatin(word) == latin:
			found = true
			words = append(words, word)
		default:
			other = true
		}
	}
	if !found || !other {
		return s
	}
	return strings.Join(words, " ")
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

// sameArtist reports whether 1 name is in both lists. The complete names can
// also have the same words in another order, as "Utada Hikaru", or 1 of them
// can have all names of the other one, as "Queen Official".
func sameArtist(a, b []string) bool {
	return slices.ContainsFunc(a, func(name string) bool { return containsText(b, name) }) ||
		slices.Equal(sortedWords(a[0]), sortedWords(b[0])) || hasNames(a[0], b) || hasNames(b[0], a)
}

func sortedWords(s string) []string {
	return slices.Sorted(slices.Values(strings.Fields(s)))
}

// hasNames reports whether text has the complete name in names, or each name
// of a list. So "Daryl Hall and John Oates" has "Hall & Oates".
func hasNames(text string, names []string) bool {
	list := names[2:] // without the 2 forms of the complete text
	if len(list) < 2 {
		list = names[:1]
	}
	return !slices.ContainsFunc(list, func(name string) bool { return !strings.Contains(" "+text+" ", " "+name+" ") })
}

// withoutName returns title without a name at its start or its end, or "" when
// it has no such name.
func withoutName(title string, names []string) string {
	for _, name := range names {
		if rest, ok := strings.CutPrefix(title, name+" "); ok && name != "" {
			return rest
		}
		if rest, ok := strings.CutSuffix(title, " "+name); ok && name != "" {
			return rest
		}
	}
	return ""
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

// plainLetters replaces the Latin letters that have no accent to drop.
var plainLetters = strings.NewReplacer("ø", "o", "æ", "ae", "œ", "oe", "ł", "l", "đ", "d", "ð", "d", "þ", "th", "ß", "ss", "ı", "i")

// fold returns the words of s in lower case, without accents and punctuation.
// A name of only signs, such as the band "!!!", keeps its signs.
func fold(s string) string {
	if !hasWord(s) {
		return strings.TrimSpace(s)
	}
	var b strings.Builder
	for _, r := range plainLetters.Replace(strings.ToLower(norm.NFKD.String(s))) {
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
