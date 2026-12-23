package lyrics

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func jsonReply(t *testing.T, v any) http.HandlerFunc {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return reply(string(data))
}

// The part of a title before a dash is the artist on the page of an uploader.
// In the tags of a track it is the song.
func TestLookupSearches(t *testing.T) {
	tests := []struct {
		name  string
		query Query
		want  []string // the searches when nothing is found
	}{
		{"no dash", Query{Artist: "Radiohead", Title: "Videotape"}, []string{"Radiohead Videotape"}},
		{"a live version", Query{Artist: "Johnny Cash", Title: "Hurt - Live"}, []string{"Johnny Cash Hurt"}},
		{"a live version with a place", Query{Artist: "Queen", Title: "Love Of My Life - Live At Wembley Stadium / July 1986"}, []string{"Queen Love Of My Life"}},
		{"a remaster", Query{Artist: "U2", Title: "One - Remastered 2021"}, []string{"U2 One"}},
		{"a remaster with the year first", Query{Artist: "Pink Floyd", Title: "Time - 2011 Remaster"}, []string{"Pink Floyd Time"}},
		{"an edit", Query{Artist: "Lady Gaga", Title: "Shallow - Radio Edit"}, []string{"Lady Gaga Shallow"}},
		{"a dash in brackets", Query{Artist: "Bobby Byrd", Title: "Try Me (Live - 1972)"}, []string{"Bobby Byrd Try Me"}},
		{"another addition, or a file saved from a page", Query{Artist: "7clouds", Title: "Toto - Africa (Lyrics)"}, []string{"7clouds Toto - Africa", "Toto Africa"}},
		// Body Count also has a song that is called "Body Count".
		{"the artist in the title", Query{Artist: "Body Count", Title: "Body Count - Cop Killer"}, []string{"Body Count Cop Killer"}},
		{"a page", Query{Artist: "Queen Official", Title: "Queen – Bohemian Rhapsody (Official Video)", Uploader: true}, []string{"Queen Bohemian Rhapsody"}},
		{"a page of the artist", Query{Artist: "Coldplay", Title: "Yellow - Live", Uploader: true}, []string{"Coldplay Yellow", "Yellow Live"}},
		{"the channel of 1 artist", Query{Artist: "Lars Demian - Topic", Title: "Pank", Uploader: true}, []string{"Lars Demian Pank"}},
		{"another addition on the channel of 1 artist", Query{Artist: "Lady Gaga - Topic", Title: `Shallow - From "A Star Is Born"`, Uploader: true}, []string{`Lady Gaga Shallow - From "A Star Is Born"`, `Shallow From "A Star Is Born"`}},
		{"a page title with 2 parts after the song", Query{Artist: "BBC Music", Title: "U2 - With Or Without You | U2 At The BBC", Uploader: true}, []string{"U2 With Or Without You"}},
		{"a page with the song in quotes", Query{Artist: "HYBE LABELS", Title: "BTS (방탄소년단) 'Butter' Official MV", Uploader: true}, []string{"BTS Butter"}},
		{"a file saved from such a page", Query{Artist: "HYBE LABELS", Title: "BTS (방탄소년단) 'Butter' Official MV"}, []string{"HYBE LABELS BTS", "BTS Butter"}},
		{"a page with the song in brackets", Query{Artist: "周杰倫 Jay Chou", Title: "周杰倫 Jay Chou【晴天 Sunny Day】-Official Music Video", Uploader: true}, []string{"Jay Chou 晴天"}},
		{"a page with labels around the names", Query{Artist: "1theK", Title: "[MV] IU(아이유) _ Palette(팔레트)", Uploader: true}, []string{"IU Palette"}},
		{"a page with a label at the end", Query{Artist: "officialpsy", Title: "PSY - GENTLEMAN M/V", Uploader: true}, []string{"PSY GENTLEMAN"}},
		{"a page with an apostrophe", Query{Artist: "Michael Jackson", Title: "Don't Stop 'Til You Get Enough", Uploader: true}, []string{"Michael Jackson Don't Stop 'Til You Get Enough"}},
		{"names in 2 scripts", Query{Artist: "Fujii Kaze 藤井風", Title: "きらり Kirari"}, []string{"Fujii Kaze きらり"}},
		{"an artist in brackets", Query{Artist: "[Alexandros]", Title: "Adventure"}, []string{"[Alexandros] Adventure"}},
		{"a label before the title", Query{Artist: "Eagles", Title: "[HD] Hotel California"}, []string{"Eagles Hotel California"}},
		{"no artist", Query{Title: "Hurt"}, nil},
		{"no title", Query{Artist: "Johnny Cash"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log := serveLyrics(t, lyricsAPI{lrclib: reply(`[]`), search: reply(`{"result":{}}`)}, false)
			if _, err := Lookup(context.Background(), "", tt.query); !errors.Is(err, ErrNotFound) {
				t.Fatalf("err = %v, want ErrNotFound", err)
			}
			if !slices.Equal(log.queries, tt.want) {
				t.Fatalf("searches = %q, want %q", log.queries, tt.want)
			}
		})
	}
}

// A service that fails gets no second search, but the other service does.
func TestLookupAsksAFailedServiceOnce(t *testing.T) {
	log := serveLyrics(t, lyricsAPI{lrclib: status(503), search: reply(`{"result":{}}`)}, false)
	_, err := Lookup(context.Background(), "", Query{Artist: "7clouds", Title: "Toto - Africa"})
	if err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want the LRCLIB error", err)
	}
	if want := []string{"/api/search", "/api/search/get", "/api/search/get"}; !slices.Equal(log.paths, want) {
		t.Fatalf("requests = %q, want %q", log.paths, want)
	}
}

// LRCLIB and NetEase also return other songs that have the words of a search.
func TestLookupChecksResults(t *testing.T) {
	result := func(artist, title string, secs float64) lrcResponse {
		return lrcResponse{ArtistName: artist, TrackName: title, Duration: secs, SyncedLyrics: "[00:01.00]" + artist + " / " + title}
	}
	plain := func(artist, title string, secs float64) lrcResponse {
		return lrcResponse{ArtistName: artist, TrackName: title, Duration: secs, PlainLyrics: "plain"}
	}
	tests := []struct {
		name    string
		query   Query
		results []lrcResponse
		want    string // the first line, empty for no lyrics
	}{
		{
			name:    "another song of the album",
			query:   Query{Artist: "Bonobo", Title: "Black Sands", Length: 409 * time.Second},
			results: []lrcResponse{result("Bonobo", "Stay The Same Featuring Andreya Triana", 285)},
		},
		{
			name:    "a longer title",
			query:   Query{Artist: "Interpol", Title: "Interpol"},
			results: []lrcResponse{result("Interpol", "Interpol - NYC", 260)},
		},
		{
			name:    "the song of another artist",
			query:   Query{Artist: "Telander", Title: "Stay", Length: 240 * time.Second},
			results: []lrcResponse{result("Rihanna", "Stay", 240)},
		},
		{
			name:    "a later result is the song",
			query:   Query{Artist: "Lars Demian", Title: "Pank"},
			results: []lrcResponse{result("Lars Demian", "06 - Stjärnan & Karriären - Lars Demian", 253), result("Lars Demian", "Pank", 259)},
			want:    "Lars Demian / Pank",
		},
		{
			name:    "the nearest length",
			query:   Query{Artist: "MGMT", Title: "Kids", Length: 303 * time.Second},
			results: []lrcResponse{result("MGMT", "MGMT - Kids (Official Video)", 367), result("MGMT", "Kids", 303), result("MGMT", "Kids (Edit)", 299)},
			want:    "MGMT / Kids",
		},
		{
			name:    "the first result when the length is unknown",
			query:   Query{Artist: "MGMT", Title: "Kids"},
			results: []lrcResponse{result("MGMT", "MGMT - Kids", 367), result("MGMT", "Kids", 303)},
			want:    "MGMT / MGMT - Kids",
		},
		{
			name:    "synced lyrics before plain lyrics",
			query:   Query{Artist: "MGMT", Title: "Kids", Length: 303 * time.Second},
			results: []lrcResponse{plain("MGMT", "Kids", 303), result("MGMT", "Kids", 290)},
			want:    "MGMT / Kids",
		},
		{
			name:    "plain lyrics",
			query:   Query{Artist: "MGMT", Title: "Kids", Length: 303 * time.Second},
			results: []lrcResponse{plain("MGMT", "Kids", 367)},
			want:    "plain",
		},
		{
			name:    "accents, case, signs and additions",
			query:   Query{Artist: "Sigur Rós", Title: "Hoppípolla & Með - Live"},
			results: []lrcResponse{result("SIGUR ROS", "Hoppipolla and Með (Remastered) HQ", 270)},
			want:    "SIGUR ROS / Hoppipolla and Með (Remastered) HQ",
		},
		{
			name:    "a title that starts with a bracket",
			query:   Query{Artist: "Blue Öyster Cult", Title: "(Don't Fear) The Reaper"},
			results: []lrcResponse{result("Blue Oyster Cult", "Don’t Fear the Reaper", 308)},
			want:    "Blue Oyster Cult / Don’t Fear the Reaper",
		},
		{
			name:    "spaces in a name",
			query:   Query{Artist: "AC/DC", Title: "Thunderstruck"},
			results: []lrcResponse{result("ACDC", "Thunder Struck", 292)},
			want:    "ACDC / Thunder Struck",
		},
		{
			name:    "names of only signs",
			query:   Query{Artist: "!!!", Title: "???"},
			results: []lrcResponse{result("Artist", "???", 200), result("!!!", "Song", 200), result("!!!", "???", 200)},
			want:    "!!! / ???",
		},
		{
			name:    "guests in another place",
			query:   Query{Artist: "Eminem, Rihanna", Title: "Love The Way You Lie"},
			results: []lrcResponse{result("Eminem", "Love The Way You Lie feat. Rihanna", 263)},
			want:    "Eminem / Love The Way You Lie feat. Rihanna",
		},
		{
			name:    "2 artists in another order",
			query:   Query{Artist: "Queen & David Bowie", Title: "Under Pressure"},
			results: []lrcResponse{result("David Bowie; Queen", "Under Pressure", 248)},
			want:    "David Bowie; Queen / Under Pressure",
		},
		{
			name:    "the last name first",
			query:   Query{Artist: "Cash, Johnny", Title: "Hurt"},
			results: []lrcResponse{result("Johnny Cash", "Hurt", 218)},
			want:    "Johnny Cash / Hurt",
		},
		{
			name:    "the last name first without a comma",
			query:   Query{Artist: "Utada Hikaru", Title: "First Love"},
			results: []lrcResponse{result("Hikaru Utada", "First Love", 258)},
			want:    "Hikaru Utada / First Love",
		},
		{
			name:    "a part of the names",
			query:   Query{Artist: "Hall & Oates", Title: "Maneater"},
			results: []lrcResponse{result("Daryl Hall & John Oates", "Maneater", 271)},
			want:    "Daryl Hall & John Oates / Maneater",
		},
		{
			name:    "a name that repeats a common word",
			query:   Query{Artist: "The The", Title: "This Is the Day"},
			results: []lrcResponse{result("The Cranberries", "This Is The Day", 255)},
		},
		{
			name:    "letters that are not accents",
			query:   Query{Artist: "Bjorn Eidsvag", Title: "Pa svai"},
			results: []lrcResponse{result("Bjørn Eidsvåg", "På svai", 230)},
			want:    "Bjørn Eidsvåg / På svai",
		},
		{
			name:    "a station that sends the song first",
			query:   Query{Artist: "Hurt", Title: "Johnny Cash"},
			results: []lrcResponse{result("Hurt", "Rapture", 283), result("Johnny Cash", "Hurt", 218)},
			want:    "Johnny Cash / Hurt",
		},
		{
			name:    "a station and a result with the artist as its title",
			query:   Query{Artist: "Umbrella", Title: "Rihanna"},
			results: []lrcResponse{result("Sean Kingston", "Rihanna (Umbrella)", 157)},
		},
		{
			name:    "the artist only in the title of the result",
			query:   Query{Artist: "The Killers", Title: "Mr. Brightside"},
			results: []lrcResponse{result("Lost Panda", "The Killers - Mr Brightside (Lyrics)", 224)},
			want:    "Lost Panda / The Killers - Mr Brightside (Lyrics)",
		},
		{
			name:    "another song with the name of the artist in its title",
			query:   Query{Artist: "Chicago", Title: "Hello"},
			results: []lrcResponse{result("Yes", "Hello Chicago", 133)},
		},
		{
			name:    "the name of the artist 2 times",
			query:   Query{Artist: "Oasis", Title: "Wonderwall"},
			results: []lrcResponse{result("oasis", "Oasis Wonderwall", 258)},
			want:    "oasis / Oasis Wonderwall",
		},
		{
			name:    "a tagged title that names another artist",
			query:   Query{Artist: "Telander", Title: "Rihanna Stay"},
			results: []lrcResponse{result("Rihanna", "Stay", 240)},
		},
		{
			name:    "an addition that the result does not have",
			query:   Query{Artist: "Lady Gaga", Title: `Shallow - From "A Star Is Born"`},
			results: []lrcResponse{result("Lady Gaga, Bradley Cooper", "Shallow", 216)},
			want:    "Lady Gaga, Bradley Cooper / Shallow",
		},
		{
			name:    "another script with the same length",
			query:   Query{Artist: "Kino", Title: "Группа крови", Length: 285 * time.Second},
			results: []lrcResponse{result("Кино", "Группа крови", 284.4)},
			want:    "Кино / Группа крови",
		},
		{
			name:    "both names of the artist",
			query:   Query{Artist: "Kenshi Yonezu", Title: "Lemon"},
			results: []lrcResponse{result("米津玄師 (Kenshi Yonezu)", "Lemon", 256)},
			want:    "米津玄師 (Kenshi Yonezu) / Lemon",
		},
		{
			name:    "a title in 2 scripts",
			query:   Query{Artist: "IU", Title: "Through the Night"},
			results: []lrcResponse{result("IU", "밤편지 (Through the Night)", 253)},
			want:    "IU / 밤편지 (Through the Night)",
		},
		{
			name:    "a result with 1 script of the title",
			query:   Query{Artist: "IU", Title: "밤편지 Through the Night"},
			results: []lrcResponse{result("IU", "Palette", 217), result("IU", "밤편지", 253)},
			want:    "IU / 밤편지",
		},
		{
			name:    "a result with a dash between the 2 scripts",
			query:   Query{Artist: "back number", Title: "水平線"},
			results: []lrcResponse{result("back number", "水平線 - Suiheisen", 288)},
			want:    "back number / 水平線 - Suiheisen",
		},
		{
			name:    "2 songs that share only the artist in the title",
			query:   Query{Artist: "SMTOWN", Title: "EXO 엑소 CALL ME BABY", Uploader: true},
			results: []lrcResponse{result("SMTOWN", "EXO 엑소 I'm Home", 219)},
		},
		{
			name:    "2 pages of 1 label that share the artist before the quote",
			query:   Query{Artist: "HYBE LABELS", Title: "NewJeans (뉴진스) 'Ditto' Official MV"},
			results: []lrcResponse{result("HYBE LABELS", "NewJeans (뉴진스) 'Hurt' Official MV", 182), result("NewJeans", "Ditto", 186)},
			want:    "NewJeans / Ditto",
		},
		{
			name:    "a song with the name of the artist",
			query:   Query{Artist: "BIGBANG", Title: "Bigbang"},
			results: []lrcResponse{result("BIGBANG", "BIGBANG - 뱅뱅뱅 M/V", 230), result("BIGBANG", "BIGBANG - (YG) Fantastic Baby", 233)},
		},
		{
			name:    "a remaster of a song with the name of the artist",
			query:   Query{Artist: "Black Sabbath", Title: "Black Sabbath - 2009 Remastered Version"},
			results: []lrcResponse{result("Black Sabbath", "Black Sabbath (Remaster)", 380)},
			want:    "Black Sabbath / Black Sabbath (Remaster)",
		},
		{
			name:    "2 artists in Latin letters",
			query:   Query{Artist: "Kino", Title: "Группа крови", Length: 285 * time.Second},
			results: []lrcResponse{result("Cover Band", "Группа крови", 285)},
		},
		{
			name:    "a common title of an artist in another script",
			query:   Query{Artist: "Telander", Title: "Stay", Length: 240 * time.Second},
			results: []lrcResponse{result("李昌燮", "STAY", 240)},
		},
		{
			name:    "another script with another length",
			query:   Query{Artist: "Kino", Title: "Группа крови", Length: 285 * time.Second},
			results: []lrcResponse{result("Цой", "Группа крови", 201)},
		},
		{
			name:    "a page with the song first",
			query:   Query{Artist: "J -KARAOKE", Title: "Lemon - 米津玄師｜歌詞あり", Uploader: true},
			results: []lrcResponse{result("米津玄師", "Lemon", 256)},
			want:    "米津玄師 / Lemon",
		},
		{
			name:    "a page of the artist with a remix",
			query:   Query{Artist: "Flume", Title: "Never Be Like You - Disclosure Remix", Uploader: true},
			results: []lrcResponse{result("Flume", "Never Be Like You (Disclosure Remix)", 350)},
			want:    "Flume / Never Be Like You (Disclosure Remix)",
		},
		{
			name:    "a page of an uploader with the name of a song",
			query:   Query{Artist: "이지금 [IU Official]", Title: "[IU] LILAC MV", Uploader: true},
			results: []lrcResponse{result("IU", "이 지금", 220)},
		},
		{
			name:    "a page title that names the artist without a dash",
			query:   Query{Artist: "Venix946", Title: "Kaizers Orchestra: Kontroll på kontinentet (Live)", Uploader: true},
			results: []lrcResponse{result("Kaizers Orchestra", "Kontroll på kontinentet", 241)},
			want:    "Kaizers Orchestra / Kontroll på kontinentet",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			serveLyrics(t, lyricsAPI{lrclib: jsonReply(t, tt.results), search: reply(`{"result":{}}`)}, false)
			lines, err := Lookup(context.Background(), "", tt.query)
			if tt.want == "" {
				if !errors.Is(err, ErrNotFound) {
					t.Fatalf("Lookup = %+v, %v, want ErrNotFound", lines, err)
				}
				return
			}
			if err != nil || len(lines) == 0 || lines[0].Text != tt.want {
				t.Fatalf("Lookup = %+v, %v, want %q", lines, err, tt.want)
			}
		})
	}
}

// When LRCLIB knows the track as one without words, the lyrics of another
// version are not its lyrics.
func TestLookupOfAnInstrumental(t *testing.T) {
	takeFive := Query{Artist: "Dave Brubeck", Title: "Take Five", Length: 324 * time.Second}
	instrumental := lrcResponse{ArtistName: "Dave Brubeck", TrackName: "Take Five", Duration: 324, Instrumental: true}
	sung := lrcResponse{ArtistName: "Carmen McRae, Dave Brubeck", TrackName: "Take Five", Duration: 137, SyncedLyrics: "[00:08.00]Won't you stop"}
	sameLength := sung
	sameLength.Duration = 325
	tests := []struct {
		name    string
		query   Query
		results []lrcResponse
		want    int // the number of lines
		netease bool
	}{
		{name: "only another version has words", query: takeFive, results: []lrcResponse{sung, instrumental}},
		{name: "a version of the same length has words", query: takeFive, results: []lrcResponse{instrumental, sameLength}, want: 1},
		{name: "the length is unknown", query: Query{Artist: "Dave Brubeck", Title: "Take Five"}, results: []lrcResponse{instrumental, sung}, want: 1},
		{
			name:    "lyrics without a word",
			query:   Query{Artist: "Van Halen", Title: "Eruption"},
			results: []lrcResponse{{ArtistName: "Van Halen", TrackName: "Eruption", SyncedLyrics: "[00:00.00]\r\n", PlainLyrics: " \r\n"}},
			netease: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log := serveLyrics(t, lyricsAPI{lrclib: jsonReply(t, tt.results), search: reply(`{"result":{}}`)}, false)
			lines, err := Lookup(context.Background(), "", tt.query)
			if len(lines) != tt.want || (tt.want == 0) != errors.Is(err, ErrNotFound) {
				t.Fatalf("Lookup = %+v, %v, want %d lines", lines, err, tt.want)
			}
			if asked := slices.Contains(log.paths, "/api/search/get"); asked != tt.netease {
				t.Fatalf("requests = %v, want NetEase = %t", log.paths, tt.netease)
			}
		})
	}
}

// NetEase answers a search with songs that only look like it.
func TestLookupChecksNetEaseSongs(t *testing.T) {
	const steely = `{"id":1,"name":"Reelin' In The Years","artists":[{"name":"Steely Dan"}],"duration":277000}`
	const cover = `{"id":2,"name":"Take On Me (Cover)","artists":[{"name":"Weezer"}],"duration":232000}`
	const live = `{"id":3,"name":"Take On Me (Live)","artists":[{"name":"a-ha"}],"duration":300000}`
	const album = `{"id":4,"name":"Take on Me","artists":[{"name":"a-ha"},{"name":"Guest"}],"duration":225400}`
	const noLyrics = `{"id":5,"name":"Take On Me","artists":[{"name":"a-ha"}],"duration":225000}`
	tests := []struct {
		name   string
		songs  []string
		length time.Duration
		want   []string // the songs whose lyrics cliamp asks for
	}{
		{name: "other songs", songs: []string{steely, cover}},
		{name: "a later song", songs: []string{steely, cover, live}, want: []string{"3"}},
		{name: "the same length", songs: []string{live, album}, length: 225 * time.Second, want: []string{"4"}},
		{name: "no song of the same length", songs: []string{live, album}, length: 260 * time.Second, want: []string{"3"}},
		{name: "the song of the same length has no lyrics", songs: []string{live, noLyrics, album}, length: 225 * time.Second, want: []string{"5", "3"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var asked []string
			serveLyrics(t, lyricsAPI{
				lrclib: reply(`[]`),
				search: reply(`{"result":{"songs":[` + strings.Join(tt.songs, ",") + `]}}`),
				lyric: func(w http.ResponseWriter, r *http.Request) {
					id := r.URL.Query().Get("id")
					asked = append(asked, id)
					if id == "5" {
						reply(`{"nolyric":true}`)(w, r)
						return
					}
					reply(`{"lrc":{"lyric":"[00:12.00]We're talking away"}}`)(w, r)
				},
			}, false)
			lines, err := Lookup(context.Background(), "", Query{Artist: "A-ha", Title: "Take On Me", Length: tt.length})
			if !slices.Equal(asked, tt.want) || len(lines) == 0 != (tt.want == nil) {
				t.Fatalf("Lookup = %+v, %v with songs %q, want songs %q", lines, err, asked, tt.want)
			}
		})
	}
}
