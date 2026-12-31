package match

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

func song(title, artist string, seconds float64) source.Track {
	return source.Track{Title: title, Artist: artist, Duration: seconds}
}

func onAlbum(t source.Track, album string) source.Track {
	t.Album = album
	return t
}

// by is a track of a library that lists its artists.
func by(title string, names ...string) source.Track {
	t := song(title, strings.Join(names, ", "), 200)
	for _, n := range names {
		t.Artists = append(t.Artists, source.ArtistRef{Name: n})
	}
	return t
}

func named(title, artist string) source.Track { return song(title, artist, 200) }

// Names that real files and libraries write in more than one way.
func TestRealNamesAreComparedAsTheyAreWritten(t *testing.T) {
	tests := []struct {
		name string
		a, b source.Track
		want Verdict
	}{
		{"a comma inside one name", named("Earfquake", "Tyler, The Creator"), by("Earfquake", "Tyler, The Creator"), Same},
		{"a comma inside the first of two", named("Earfquake", "Tyler, The Creator"), by("Earfquake", "Tyler, The Creator", "Playboi Carti"), Same},
		{"a comma and an ampersand", named("September", "Earth, Wind & Fire"), by("September", "Earth, Wind & Fire"), Same},
		{"a comma and an ampersand with a guest", named("September", "Earth, Wind & Fire"), by("September", "Earth, Wind & Fire", "The Emotions"), Same},
		{"ampersand spelled out", named("Cecilia", "Simon & Garfunkel"), by("Cecilia", "Simon and Garfunkel"), Same},
		{"ampersand and the", named("Dreams", "Florence + The Machine"), by("Dreams", "Florence + the Machine"), Same},
		{"three names in one", named("Ohio", "Crosby, Stills, Nash & Young"), by("Ohio", "Crosby, Stills, Nash & Young"), Same},
		{"exclamation in a name", named("Sing", "Panic! At The Disco"), by("Sing", "Panic! at the Disco"), Same},
		{"dots in a name", named("Losing My Religion", "R.E.M."), by("Losing My Religion", "R.E.M."), Same},
		{"slash in a name", named("Thunderstruck", "AC/DC"), by("Thunderstruck", "AC/DC"), Same},
		{"stylized letters", named("Hollaback", "P!nk"), by("Hollaback", "P!nk"), Same},
		{"an x between two", named("Ferrari", "James Hype x Miggy Dela Rosa"), named("Ferrari", "James Hype"), Maybe},
		{"two joined by and", named("Under Pressure", "Queen & David Bowie"), by("Under Pressure", "Queen", "David Bowie"), Maybe},
		{"with an orchestra", named("Halogen (with Orchestra)", "Neon Tundra"), named("Halogen", "Neon Tundra"), Maybe},
		{"with strings", named("Halogen (With Strings)", "Neon Tundra"), named("Halogen", "Neon Tundra"), Maybe},
		{"with a choir", named("Halogen (with Choir)", "Neon Tundra"), named("Halogen", "Neon Tundra"), Maybe},
		{"with strings after a dash", named("Halogen - With Strings", "Neon Tundra"), named("Halogen", "Neon Tundra"), Maybe},
		{"featuring an orchestra", named("Halogen (feat. London Symphony Orchestra)", "Neon Tundra"), named("Halogen", "Neon Tundra"), Maybe},
		{"the orchestra on both", named("Halogen (with Orchestra)", "Neon Tundra"), named("Halogen - With Orchestra", "Neon Tundra"), Same},
		{"with someone not credited", named("Halogen (with Juno Vale)", "Neon Tundra"), named("Halogen", "Neon Tundra"), Maybe},
		{"duet with someone not credited", named("Halogen (Duet with Juno Vale)", "Neon Tundra"), named("Halogen", "Neon Tundra"), Maybe},
		{"with two, one not credited", named("Halogen (with Juno Vale & Mira)", "Neon Tundra"), by("Halogen", "Neon Tundra", "Juno Vale"), Maybe},
		{"with a credited guest", named("Halogen (with Juno Vale)", "Neon Tundra"), by("Halogen", "Neon Tundra", "Juno Vale"), Same},
		{"with a guest in the artist string", named("Halogen (with Juno Vale)", "Neon Tundra, Juno Vale"), named("Halogen", "Neon Tundra"), Same},
		{"with the same guest on both", named("Halogen (with Juno Vale)", "Neon Tundra"), named("Halogen (with Juno Vale)", "Neon Tundra"), Same},
		{"a featured guest", named("Halogen (feat. Juno Vale)", "Neon Tundra"), named("Halogen", "Neon Tundra"), Same},
		{"with is a word of the title", named("Stay With Me", "Neon Tundra"), named("Stay With Me", "Neon Tundra"), Same},
		{"taylor's version", named("All Too Well (Taylor's Version)", "Taylor Swift"), named("All Too Well", "Taylor Swift"), Maybe},
		{"from the vault", named("Nothing New (From The Vault)", "Taylor Swift"), named("Nothing New", "Taylor Swift"), Maybe},
		{"piano version", named("Halogen (Piano Version)", "Neon Tundra"), named("Halogen", "Neon Tundra"), Maybe},
		{"symphonic", named("Halogen (Symphonic)", "Neon Tundra"), named("Halogen", "Neon Tundra"), Maybe},
		{"mtv unplugged", named("Halogen (MTV Unplugged)", "Neon Tundra"), named("Halogen", "Neon Tundra"), Maybe},
		{"2.0", named("Halogen 2.0", "Neon Tundra"), named("Halogen", "Neon Tundra"), No},
		{"a numbered part", named("Halogen, Pt. 2", "Neon Tundra"), named("Halogen", "Neon Tundra"), No},
		{"remastered in brackets after a year", named("Heroes - 2017 Remaster", "David Bowie"), named("Heroes", "David Bowie"), Same},
		{"a dash in the artist", named("Blinding Lights", "The Weeknd - Topic"), named("Blinding Lights", "Weeknd"), Same},
		{"accents in a name", named("Halo", "Beyoncé"), named("Halo", "Beyonce"), Same},
		{"non-latin name with a comma list", by("夜に駆ける", "YOASOBI"), named("夜に駆ける", "YOASOBI"), Same},
		{"one name of a band with a comma", named("Earfquake", "Tyler"), by("Earfquake", "Tyler, The Creator"), No},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, Compare(tt.a, tt.b))
			assert.Equal(t, tt.want, Compare(tt.b, tt.a), "swapped")
		})
	}
}

func TestWhichSongsAreTheSameRecording(t *testing.T) {
	a := func(title string) source.Track { return song(title, "Neon Tundra", 200) }
	tests := []struct {
		name string
		a, b source.Track
		want Verdict
	}{
		{"equal", a("Halogen"), a("Halogen"), Same},
		{"case and accents", a("Café Déjà"), a("CAFE DEJA"), Same},
		{"punctuation and spacing", a("Don't Stop - Me"), a("Dont Stop, Me"), Same},
		{"curly apostrophe", a("Don’t Go"), a("Don't Go"), Same},
		{"ampersand", a("Rock & Roll"), a("Rock and Roll"), Same},
		{"special letters", a("Straße"), a("Strasse"), Same},
		{"remaster after a dash", a("Halogen - Remastered"), a("Halogen"), Same},
		{"remaster with a year", a("Halogen - Remastered 2011"), a("Halogen (2011 Remaster)"), Same},
		{"official video", a("Halogen (Official Music Video)"), a("Halogen"), Same},
		{"lyrics and quality", a("Halogen [Lyrics] [HD]"), a("Halogen"), Same},
		{"featured artist in brackets", a("Halogen (feat. Juno Vale)"), a("Halogen"), Same},
		{"featured artist bare", a("Halogen ft. Juno Vale"), a("Halogen"), Same},
		{"album version", a("Halogen (Album Version)"), a("Halogen"), Same},
		{"mono", a("Halogen - Mono"), a("Halogen"), Same},
		{"film song", a(`Halogen (From "Fold" Original Motion Picture Soundtrack)`), a("Halogen"), Same},
		{"length within 3 s", a("Halogen"), song("Halogen", "Neon Tundra", 203), Same},
		{"length further off", a("Halogen"), song("Halogen", "Neon Tundra", 204), Maybe},
		{"length unknown on one side", song("Halogen", "Neon Tundra", 0), a("Halogen"), Maybe},
		{"several artists, same first", song("Halogen", "Neon Tundra, Juno Vale", 200), a("Halogen"), Same},
		{"several artists with semicolons", song("Halogen", "Neon Tundra;Juno Vale", 200), a("Halogen"), Same},
		{"the before an artist", song("Halogen", "The Low Orchard", 200), song("Halogen", "Low Orchard", 200), Same},
		{"artist channel of a video service", song("Halogen", "Neon Tundra - Topic", 200), a("Halogen"), Same},

		// the doubtful ones of the check page
		{"radio edit against the song", a("Halogen (Radio Edit)"), a("Halogen"), Maybe},
		{"radio edit against live", a("Halogen (Radio Edit)"), a("Halogen (Live)"), Maybe},
		{"one of two credited artists", song("Ferry Lights", "Paper Lanterns & Juno Vale", 200), song("Ferry Lights", "Paper Lanterns", 200), Maybe},
		{"acoustic of one of two artists", song("Ferry Lights", "Paper Lanterns & Juno Vale", 200), song("Ferry Lights (acoustic)", "Paper Lanterns", 200), Maybe},
		{"night mix", a("Halogen - Remastered"), a("Halogen (Night Mix)"), Maybe},
		{"demo", a("Marram (demo)"), a("Marram"), Maybe},

		{"live", a("Halogen (Live)"), a("Halogen"), Maybe},
		{"live after a dash", a("Halogen - Live at the Pier"), a("Halogen"), Maybe},
		{"live in two places", a("Halogen (Live at the Pier)"), a("Halogen (Live in Oslo)"), Maybe},
		{"live in the same place", a("Halogen (Live at the Pier)"), a("Halogen - Live At The Pier"), Same},
		{"live version is live", a("Halogen (Live Version)"), a("Halogen (Live)"), Same},
		{"remix", a("Halogen (Juno Vale Remix)"), a("Halogen"), Maybe},
		{"instrumental", a("Halogen (Instrumental)"), a("Halogen"), Maybe},
		{"karaoke", a("Halogen (Karaoke Version)"), a("Halogen"), Maybe},
		{"cover", a("Halogen (Cover)"), a("Halogen"), Maybe},
		{"sped up", a("Halogen (Sped Up)"), a("Halogen"), Maybe},
		{"slowed", a("Halogen - Slowed + Reverb"), a("Halogen"), Maybe},
		{"re-recorded", a("Halogen (Neon's Version)"), a("Halogen"), Maybe},
		{"German acoustic", a("Halogen (Akustik Version)"), a("Halogen"), Maybe},
		{"German acoustic is acoustic", a("Halogen (Akustik Version)"), a("Halogen (Acoustic)"), Same},
		{"German shortened", a("Halogen (gekürzte Fassung)"), a("Halogen"), Maybe},
		{"live album only on one side", onAlbum(a("Halogen"), "Halogen"), onAlbum(a("Halogen"), "Harbour Songs (Live)"), Maybe},
		{"live album on both", onAlbum(a("Halogen"), "Live at the Pier"), onAlbum(a("Halogen"), "Live at the Pier"), Same},

		{"unplugged album only on one side", onAlbum(a("Halogen"), "Halogen"), onAlbum(a("Halogen"), "MTV Unplugged"), Maybe},
		{"unplugged in a place", onAlbum(a("Halogen"), "Halogen"), onAlbum(a("Halogen"), "Unplugged in Harbour Town"), Maybe},
		{"live is a word of the title", a("Live and Let Go"), a("Live and Let Go"), Same},
		{"mix is a word of the title", a("Mixed Signals"), a("Mixed Signals"), Same},
		{"an addition that is part of the title", a("Halogen (Part 2)"), a("Halogen (Part 1)"), No},
		{"an unknown addition on one side", a("Halogen (Interlude)"), a("Halogen"), Maybe},
		{"a bracket that opens the title", a("(Don't) Look Back"), a("Look Back"), No},
		{"words run together", a("Sun Flower"), a("Sunflower"), Maybe},

		{"another title", a("Halogen"), a("Argon"), No},
		{"another artist", a("Halogen"), song("Halogen", "Saltwater Choir", 200), No},
		{"no artist", song("Halogen", "", 200), a("Halogen"), Maybe},
		{"a title that folds to nothing", a("???"), a("???"), No},
		{"no title", a(""), a(""), No},

		{"Cyrillic", song("Последняя Осень", "ДДТ", 200), song("последняя осень", "ДДТ", 200), Same},
		{"Cyrillic short i is its own letter", a("мой"), a("мои"), No},
		{"Cyrillic yo for ye", a("Всё идёт"), a("Все идет"), Same},
		{"Japanese", song("夜に駆ける", "ヨアソビ", 200), song("夜に駆ける", "ヨアソビ", 200), Same},
		{"Japanese voiced marks count", a("かき"), a("がき"), No},
		{"Japanese full width", a("ＨＡＬＯ（Ｌｉｖｅ）"), a("Halo"), Maybe},
		{"Korean", song("봄날", "방탄소년단", 200), song("봄날", "방탄소년단", 200), Same},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, Compare(tt.a, tt.b))
			assert.Equal(t, tt.want, Compare(tt.b, tt.a), "swapped")
		})
	}
}

func TestOneKeyPerRecording(t *testing.T) {
	key := Key(song("Halogen", "Neon Tundra", 200))
	assert.NotEmpty(t, key)
	assert.Equal(t, key, Key(song("Halogen - Remastered 2011 (feat. Juno Vale)", "Neon Tundra, Juno Vale", 0)))
	assert.NotEqual(t, key, Key(song("Halogen (Live)", "Neon Tundra", 200)))
	assert.NotEqual(t, key, Key(song("Halogen", "Saltwater Choir", 200)))
	assert.Empty(t, Key(song("...", "Neon Tundra", 200)))
}

// An export that names no length is matched by what it does name.
func TestSameReleaseNeedsEverythingElseToAgree(t *testing.T) {
	want := onAlbum(song("Halogen", "Neon Tundra", 0), "Fold")
	tests := []struct {
		name string
		got  source.Track
		same bool
	}{
		{"title, artist and album", onAlbum(song("Halogen", "Neon Tundra", 200), "Fold"), true},
		{"a remastered album", onAlbum(song("Halogen", "Neon Tundra", 200), "Fold (Remastered 2011)"), true},
		{"another album", onAlbum(song("Halogen", "Neon Tundra", 200), "Best of"), false},
		{"a deluxe edition is another album", onAlbum(song("Halogen", "Neon Tundra", 200), "Fold II"), false},
		{"no album", song("Halogen", "Neon Tundra", 200), false},
		{"with strings", onAlbum(song("Halogen (with Strings)", "Neon Tundra", 200), "Fold"), false},
		{"with someone not credited", onAlbum(song("Halogen (with Juno Vale)", "Neon Tundra", 200), "Fold"), false},
		{"another version", onAlbum(song("Halogen (Live)", "Neon Tundra", 200), "Fold"), false},
		{"another artist", onAlbum(song("Halogen", "Saltwater Choir", 200), "Fold"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.same, Parse(want).SameRelease(Parse(tt.got)))
		})
	}
}
