package library

import (
	"testing"

	"github.com/rflpazini/retroheat/internal/catalog"
)

func TestNormalizeCodeReadsEveryWayASourcePrintsABarcode(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, raw, want string
		ok              bool
	}{
		{"US UPC with spaces, as Redump prints it", "0 00001 00005 4", "0000001000054", true},
		{"twelve digits", "000001000054", "0000001000054", true},
		{"thirteen digits", "0000001000054", "0000001000054", true},
		{"US GameCube UPC with its 5-digit add-on", "0 00001 00004 7 00101", "0000001000047", true},
		{"EAN with the trailing &gt; Redump leaves", "2 000001 000076 &gt;", "2000001000076", true},
		{"EAN with a bare >", "2000001000076>", "2000001000076", true},
		{"EAN-13 with a 5-digit add-on", "2000001000052 12345", "2000001000052", true},
		{"wrong check digit", "0 00001 00005 5", "", false},
		{"too short", "12345", "", false},
		{"letters", "SLUS-21822", "", false},
		{"empty", "", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, ok := NormalizeCode(c.raw)
			if got != c.want || ok != c.ok {
				t.Errorf("NormalizeCode(%q) = %q, %v; want %q, %v", c.raw, got, ok, c.want, c.ok)
			}
		})
	}
}

// A source sometimes fills the barcode field with a placeholder or with a
// code no shop shelf carries: GS1 keeps 20-29 (and UPC number systems 2 and
// 4) for in-store and variable-measure items, and 98-99 for coupons. A box
// printed with one would name whatever the field happened to hold.
func TestRetailCodeRefusesPlaceholdersAndRestrictedRanges(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, code string
		want       bool
	}{
		{"a US box", "0000002001005", true},
		{"three distinct digits", "0000000000017", true},
		{"UPC number system 3", "0300000000018", true},
		{"a Japanese box", "4500000000018", true},
		{"an ISBN", "9780000000019", true},
		{"all zeros", "0000000000000", false},
		{"two distinct digits", "5000000000005", false},
		{"GS1 restricted 2x", "2000000000015", false},
		{"UPC number system 2", "0200000000011", false},
		{"UPC number system 4", "0400000000015", false},
		{"coupon 98x", "9800000000014", false},
		{"coupon 99x", "9900000000011", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := retailCode(c.code); got != c.want {
				t.Errorf("retailCode(%q) = %v, want %v", c.code, got, c.want)
			}
		})
	}
}

func TestCleanTitleUndoesTheWaysSourcesMangleATitle(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"Legend of Zelda, The: Ocarina of Time":    "The Legend of Zelda: Ocarina of Time",
		"Legend of Zelda, The - Ocarina of Time":   "The Legend of Zelda - Ocarina of Time",
		"King of Dragons, The":                     "The King of Dragons",
		"Alien: Isolation - Nostromo Edition [MX]": "Alien: Isolation - Nostromo Edition",
		"Resident Evil 4 (Disc 2)":                 "Resident Evil 4",
		"  Silent Hill 2  ":                        "Silent Hill 2",
	}
	for in, want := range cases {
		if got := CleanTitle(in); got != want {
			t.Errorf("CleanTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBaseTitleDropsEditionAndReprintLabels(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"Spider-Man: Web of Shadows - Amazing Allies Edition":                "Spider-Man: Web of Shadows",
		"Sonic Riders - Greatest Hits":                                       "Sonic Riders",
		"Mario Golf: Toadstool Tour - Player's Choice":                       "Mario Golf: Toadstool Tour",
		"Shadow of Memories - Konami the Best":                               "Shadow of Memories",
		".hack//G.U. Vol. 3: Aruku Youna Hayasa de - PlayStation 2 the Best": ".hack//G.U. Vol. 3: Aruku Youna Hayasa de",
		"Legend of Zelda, The: Ocarina of Time - Collectors Edition":         "The Legend of Zelda: Ocarina of Time",
		"V-Rally 3 - Platinum":                                               "V-Rally 3",
		"Sports Champions - Essentials":                                      "Sports Champions",
		"Brink: Special Edition":                                             "Brink",
		// Japanese budget lines, often with no separator.
		"The Elder Scrolls V: Skyrim PlayStation®3 the Best": "The Elder Scrolls V: Skyrim",
		"DiRT 2 Codemasters the Best":                        "DiRT 2",
		"Spider-Man 2 - Taito Best":                          "Spider-Man 2",
		"Best of the Best":                                   "Best of the Best",
		// VGCollect notes a print variant in trailing parentheses.
		"Luigi's Mansion (00100)":                    "Luigi's Mansion",
		"Killer Instinct Gold (Rareware)":            "Killer Instinct Gold",
		"Contra III: The Alien Wars (Made in Japan)": "Contra III: The Alien Wars",
		"Aaahh!!! Real Monsters (SNS-ANNE-USA)":      "Aaahh!!! Real Monsters",
		"(Untitled)":                                 "(Untitled)",
		// A subtitle is part of the title, not a label.
		"Tom Clancy's Splinter Cell - Chaos Theory": "Tom Clancy's Splinter Cell - Chaos Theory",
		// A title that is nothing but the label keeps it.
		"Special Edition": "Special Edition",
	}
	for in, want := range cases {
		if got := BaseTitle(in); got != want {
			t.Errorf("BaseTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTitleKeyMatchesTheSameTitleHoweverItIsWritten(t *testing.T) {
	t.Parallel()
	same := [][]string{
		{"Beyond Good & Evil", "Beyond Good and Evil", "beyond good and evil"},
		{"The Legend of Zelda: Ocarina of Time", "Legend of Zelda, The - Ocarina of Time", "Legend of Zelda: Ocarina of Time"},
		{"Pokémon Colosseum", "Pokemon Colosseum"},
		{"Ōkami", "Okami"},
		{"Spider-Man: Web of Shadows", "Spider-Man - Web of Shadows", "Spider Man  Web of Shadows"},
		{"Shin Sangoku Musou 7 真・三國無双７", "Shin Sangoku Musou 7"},
	}
	for _, group := range same {
		want := TitleKey(group[0])
		for _, title := range group[1:] {
			if got := TitleKey(title); got != want {
				t.Errorf("TitleKey(%q) = %q, want %q (as %q)", title, got, want, group[0])
			}
		}
	}
	if TitleKey("Silent Hill 2") == TitleKey("Silent Hill 3") {
		t.Error("different games share a key")
	}
	if TitleKey("Spider-Man: Web of Shadows - Amazing Allies Edition") == TitleKey("Spider-Man: Web of Shadows") {
		t.Error("TitleKey must keep the edition; BaseKey is the one that drops it")
	}
	if BaseKey("Spider-Man: Web of Shadows - Amazing Allies Edition") != TitleKey("Spider-Man: Web of Shadows") {
		t.Error("BaseKey must drop the edition label")
	}
}

func TestSlugWritesACatalogID(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"Pokémon Colosseum & Friends": "pokemon-colosseum-and-friends",
		"Spider-Man: Web of Shadows":  "spider-man-web-of-shadows",
		"真・三國無双":                      "",
		"  ":                          "",
	}
	for in, want := range cases {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSerialKeyIgnoresHowTheSerialIsSpaced(t *testing.T) {
	t.Parallel()
	if SerialKey("SLUS 20510") != SerialKey("slus-20510") {
		t.Error("the same serial written two ways must match")
	}
	if SerialKey("") != "" || SerialKey(" - ") != "" {
		t.Error("an empty serial has no key")
	}
}

// Redump writes European titles as the box does; the DATs move every
// article to the end ("Herr der Ringe, Der") and spell umlauts out ("ue").
func TestTitleKeyMatchesEuropeanTitlesTheWayTheDATsWriteThem(t *testing.T) {
	t.Parallel()
	for redump, dat := range map[string]string{
		"007: Liebesgrüsse aus Moskau":                           "007 - Liebesgruesse aus Moskau",
		"Der Herr der Ringe: Die zwei Türme":                     "Herr der Ringe, Der - Die zwei Tuerme",
		"Harry Potter och den flammande bägaren":                 "Harry Potter och den flammande baegaren",
		"Die Chroniken von Narnia: Der König von Narnia":         "Chroniken von Narnia, Die - Der Koenig von Narnia",
		"Les 4 Fantastiques":                                     "4 Fantastiques, Les",
		"Le Seigneur des Anneaux: Le Tiers Age":                  "Seigneur des Anneaux, Le - Le Tiers Age",
		"El Señor de los Anillos: Las Dos Torres":                "Senor de los Anillos, El - Las Dos Torres",
		"Una Serie de Catastróficas Desdichas de Lemony Snicket": "Serie de Catastroficas Desdichas de Lemony Snicket, Una",
		"I Fantastici 4":                                         "Fantastici 4, I",
		"Il Signore degli Anelli: Le Due Torri":                  "Signore degli Anelli, Il - Le Due Torri",
	} {
		if TitleKey(redump) != TitleKey(dat) {
			t.Errorf("TitleKey(%q) = %q, TitleKey(%q) = %q", redump, TitleKey(redump), dat, TitleKey(dat))
		}
	}
}

func TestGameCodeReadsEveryWayAnN64SerialIsWritten(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		platform catalog.Platform
		serial   string
		want     string
	}{
		{catalog.N64, "NZSJ", "NZSJ"},            // a DAT
		{catalog.N64, "NUS-NZSE-USA", "NZSE"},    // VGCollect
		{catalog.N64, "NUS-P-NAFJ", "NAFJ"},      // the Media Arts Database
		{catalog.N64, "NUS-R-NZSJ(JPN)", "NZSJ"}, // a bundle
		{catalog.N64, "NUS P NO7P", "NO7P"},
		{catalog.N64, "NUS-006(JPN)", ""}, // no game code printed
		{catalog.N64, "NM001-J1", ""},
		{catalog.N64, "", ""},
		{catalog.PS2, "SLUS", ""}, // only N64 serials carry one here
	} {
		if got := gameCode(c.platform, c.serial); got != c.want {
			t.Errorf("gameCode(%s, %q) = %q, want %q", c.platform, c.serial, got, c.want)
		}
	}
}
