package library

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rflpazini/retroheat/internal/catalog"
)

// The catalog as the other branch has it: Web of Shadows carries the second
// US barcode (000001000061) and not the one Redump lists, so only the title
// can tie the Redump disc to it.
var testCatalog = []catalog.Game{
	{ID: "spider-man-web-of-shadows-ps2", Title: "Spider-Man: Web of Shadows", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Variant: catalog.VariantNone,
		Info: &catalog.Info{Year: 2008}, Barcodes: []catalog.Barcode{{Code: "000001000061"}}},
	{ID: "silent-hill-2-ps2", Title: "Silent Hill 2", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Variant: catalog.VariantBlackLabel,
		Barcodes: []catalog.Barcode{{Code: "000001000078"}, {Code: "000001000092", Variant: catalog.VariantGreatestHits}}},
	{ID: "silent-hill-3-ps2", Title: "Silent Hill 3", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Variant: catalog.VariantNone,
		Barcodes: []catalog.Barcode{{Code: "000001000108"}}},
	{ID: "ico-ps2", Title: "Ico", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Variant: catalog.VariantNone},
	{ID: "ico-greatest-hits-ps2", Title: "Ico", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Variant: catalog.VariantGreatestHits,
		Barcodes: []catalog.Barcode{{Code: "000001000139"}}},
	{ID: "spider-man-ps2", Title: "Spider-Man (2002)", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Variant: catalog.VariantNone},
}

// The Redump disc from the contract, as the crawler writes it.
var webOfShadows = Record{Source: "redump", SourceID: "27330", URL: "http://redump.org/disc/27330/", Platform: catalog.PS2,
	Region: catalog.RegionNTSCU, RegionRaw: "USA", Title: "Spider-Man: Web of Shadows - Amazing Allies Edition",
	Serial: "SLUS-21822", Codes: []string{"0000001000054"}, CodesRaw: []string{"0 00001 00005 4"}, Kind: "game", Disc: "1/1"}

func game(t *testing.T, res Result, id string) Game {
	t.Helper()
	for _, f := range res.Files {
		for _, g := range f.Games {
			if g.ID == id {
				return g
			}
		}
	}
	t.Fatalf("no game %s in %+v", id, res.Files)
	return Game{}
}

func TestBuildLandsTheRedumpDiscOnTheCatalogGame(t *testing.T) {
	t.Parallel()
	res := Build([]Record{webOfShadows}, testCatalog, "2026-12-03")
	g := game(t, res, "spider-man-web-of-shadows-ps2")
	if g.Year != 2008 || g.Region != catalog.RegionNTSCU || len(g.Releases) != 1 {
		t.Fatalf("game = %+v", g)
	}
	r := g.Releases[0]
	if r.Serial != "SLUS-21822" || !slices.Equal(r.Codes, []string{"0000001000054"}) || !slices.Equal(r.From, []string{"redump:27330"}) {
		t.Errorf("release = %+v", r)
	}
	if res.Stats[0].Matched != 1 {
		t.Errorf("stats = %+v", res.Stats)
	}
}

func TestBuildMergesSourcesDescribingTheSameBox(t *testing.T) {
	t.Parallel()
	vgc := Record{Source: "vgcollect", SourceID: "26393", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Title: "Spider-Man: Web of Shadows",
		Serial: "SLUS 21822", Codes: []string{"0000001000054"}, Kind: "game"}
	pal := Record{Source: "redump", SourceID: "40001", Platform: catalog.PS2, Region: catalog.RegionPAL, Title: "Spider-Man: Web of Shadows - Amazing Allies Edition",
		Serial: "SLES-55361", Codes: []string{"3000001000069"}, Kind: "game"}
	res := Build([]Record{vgc, webOfShadows, pal}, nil, "2026-12-03")
	if n := len(res.Files[0].Games); n != 1 {
		t.Fatalf("want one game for three records of one title, got %d: %+v", n, res.Files[0].Games)
	}
	g := res.Files[0].Games[0]
	if g.ID != "spider-man-web-of-shadows-ps2" || g.Title != "Spider-Man: Web of Shadows" {
		t.Errorf("unmatched game = %s %q", g.ID, g.Title)
	}
	if len(g.Releases) != 2 || !slices.Equal(g.Releases[0].From, []string{"redump:27330", "vgcollect:26393"}) || g.Releases[1].Region != catalog.RegionPAL {
		t.Errorf("releases = %+v", g.Releases)
	}
	if len(res.Conflicts) != 0 {
		t.Errorf("two sources agreeing is not a conflict: %+v", res.Conflicts)
	}
}

func TestBuildFoldsReprintsIntoTheirGame(t *testing.T) {
	t.Parallel()
	recs := []Record{
		{Source: "redump", SourceID: "1", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Title: "Sonic Riders", Serial: "SLUS-21331", Codes: []string{"0000001000016"}, Kind: "game"},
		{Source: "vgcollect", SourceID: "15755", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Title: "Sonic Riders - Greatest Hits", Serial: "SLUS-21331GH", Codes: []string{"000001000023"}, Kind: "game"},
	}
	res := Build(recs, nil, "2026-12-03")
	g := game(t, res, "sonic-riders-ps2")
	if len(g.Releases) != 2 || g.Title != "Sonic Riders" {
		t.Errorf("game = %+v", g)
	}
}

func TestBuildMatchesTheBaseEntryNeverAReprint(t *testing.T) {
	t.Parallel()
	recs := []Record{
		// Black label is the first print: it is the base entry.
		{Source: "redump", SourceID: "2", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Title: "Silent Hill 2", Serial: "SLUS-20228", Codes: []string{"0000001000085"}, Kind: "game"},
		// Ico has a base entry and a Greatest Hits entry with the same title.
		{Source: "redump", SourceID: "3", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Title: "Ico", Serial: "SCUS-97113", Kind: "game"},
		// A code the catalog lists on the reprint entry ties the box to the base game.
		{Source: "vgcollect", SourceID: "4", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Title: "ICO - Greatest Hits", Codes: []string{"0000001000139"}, Kind: "game"},
	}
	res := Build(recs, testCatalog, "2026-12-03")
	game(t, res, "silent-hill-2-ps2")
	ico := game(t, res, "ico-ps2")
	if len(ico.Releases) != 2 {
		t.Errorf("ico = %+v", ico)
	}
	for _, f := range res.Files {
		for _, g := range f.Games {
			if g.ID == "ico-greatest-hits-ps2" {
				t.Error("a reprint entry was matched")
			}
		}
	}
	if len(res.Conflicts) != 0 {
		t.Errorf("a code the catalog lists for this game is not a conflict: %+v", res.Conflicts)
	}
}

func TestBuildMatchesBySharedBarcodeBeforeTitle(t *testing.T) {
	t.Parallel()
	rec := Record{Source: "vgcollect", SourceID: "5", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Title: "Silent Hill 2: Restless Dreams",
		Codes: []string{"0000001000078"}, Kind: "game"}
	res := Build([]Record{rec}, testCatalog, "2026-12-03")
	game(t, res, "silent-hill-2-ps2")
}

func TestBuildGivesEveryCodeOneGame(t *testing.T) {
	t.Parallel()
	recs := []Record{
		// Two different games claim one code: neither keeps it.
		{Source: "redump", SourceID: "10", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Title: "Zone of the Enders", Codes: []string{"0000001000115", "0000001000122"}, Kind: "game"},
		{Source: "vgcollect", SourceID: "11", Platform: catalog.PS3, Region: catalog.RegionNTSCU, Title: "Zone of the Enders HD Collection", Codes: []string{"0000001000115"}, Kind: "game"},
		// Its codes point at two catalog games and its title picks one: the
		// code the curated catalog puts on the other game stays there.
		{Source: "redump", SourceID: "12", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Title: "Silent Hill 3", Codes: []string{"0000001000078", "0000001000108"}, Kind: "game"},
	}
	res := Build(recs, testCatalog, "2026-12-03")
	zoe := game(t, res, "zone-of-the-enders-ps2")
	if !slices.Equal(zoe.Releases[0].Codes, []string{"0000001000122"}) {
		t.Errorf("zoe codes = %v", zoe.Releases[0].Codes)
	}
	hd := game(t, res, "zone-of-the-enders-hd-collection-ps3")
	if len(hd.Releases[0].Codes) != 0 {
		t.Errorf("hd codes = %v", hd.Releases[0].Codes)
	}
	sh3 := game(t, res, "silent-hill-3-ps2")
	if !slices.Equal(sh3.Releases[0].Codes, []string{"0000001000108"}) {
		t.Errorf("silent hill 3 codes = %v", sh3.Releases[0].Codes)
	}
	if len(res.Conflicts) != 2 {
		t.Fatalf("conflicts = %+v", res.Conflicts)
	}
	if c := res.Conflicts[0]; c.Code != "0000001000078" || !slices.Equal(c.Games, []string{"silent-hill-2-ps2", "silent-hill-3-ps2"}) || !strings.Contains(c.Reason, "catalog") {
		t.Errorf("catalog conflict = %+v", c)
	}
	if c := res.Conflicts[1]; c.Code != "0000001000115" || len(c.Games) != 2 {
		t.Errorf("library conflict = %+v", c)
	}
	for _, f := range res.Files {
		if err := Validate(f); err != nil {
			t.Errorf("built an invalid file: %v", err)
		}
	}
}

func TestBuildCollapsesMultiDiscAndSkipsWhatIsNotAGame(t *testing.T) {
	t.Parallel()
	recs := []Record{
		{Source: "redump", SourceID: "21", Platform: catalog.GameCube, Region: catalog.RegionNTSCU, Title: "Resident Evil 4", Serial: "DL-DOL-G4BE-1-USA", Codes: []string{"0000001000030"}, Kind: "game", Disc: "2/2"},
		{Source: "redump", SourceID: "20", Platform: catalog.GameCube, Region: catalog.RegionNTSCU, Title: "Resident Evil 4", Serial: "DL-DOL-G4BE-0-USA", Codes: []string{"0 00001 00003 0 00100"}, Kind: "game", Disc: "1/2"},
		{Source: "redump", SourceID: "22", Platform: catalog.GameCube, Region: catalog.RegionNTSCU, Title: "Resident Evil 4 Preview Disc", Kind: "demo"},
		{Source: "redump", SourceID: "23", Platform: catalog.GameCube, Region: catalog.RegionNTSCU, Title: "", Kind: "game"},
		{Source: "redump", SourceID: "24", Platform: "Game Cube", Region: catalog.RegionNTSCU, Title: "Bad Platform", Kind: "game"},
	}
	res := Build(recs, nil, "2026-12-03")
	if len(res.Files) != 1 || len(res.Files[0].Games) != 1 {
		t.Fatalf("files = %+v", res.Files)
	}
	g := res.Files[0].Games[0]
	if len(g.Releases) != 1 || g.Releases[0].Serial != "DL-DOL-G4BE-0-USA" || !slices.Equal(g.Releases[0].Codes, []string{"0000001000030"}) {
		t.Errorf("multi-disc = %+v", g.Releases)
	}
	if res.Skipped != 3 {
		t.Errorf("skipped = %d, want 3", res.Skipped)
	}
}

func TestBuildKeepsIDsUniqueAndValid(t *testing.T) {
	t.Parallel()
	recs := []Record{
		// Its slug is a catalog id that names another game.
		{Source: "redump", SourceID: "30", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Title: "Spider-Man", Kind: "game"},
		// No Latin letters: the serial names it.
		{Source: "madb", SourceID: "31", Platform: catalog.PS2, Region: catalog.RegionNTSCJ, Title: "真・三國無双", Serial: "SLPM-65191", Kind: "game"},
		// A Korean release is a release of no tracked region.
		{Source: "redump", SourceID: "32", Platform: catalog.PS2, Region: "", RegionRaw: "Korea", Title: "Tekken 5", Codes: []string{"3000001000083"}, Kind: "game"},
		{Source: "redump", SourceID: "33", Platform: catalog.PS2, Region: "Korea", Title: "Tekken 5", Kind: "game"},
		{Source: "redump", SourceID: "34", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Title: strings.Repeat("Very Long Title ", 12), Kind: "game"},
	}
	res := Build(recs, testCatalog, "2026-12-03")
	if spidey := game(t, res, "spider-man-2-ps2"); spidey.Title != "Spider-Man" {
		t.Errorf("spider-man = %+v", spidey)
	}
	game(t, res, "slpm-65191-ps2")
	if tekken := game(t, res, "tekken-5-ps2"); tekken.Region != "" || len(tekken.Releases) != 2 {
		t.Errorf("tekken = %+v", tekken)
	}
	for _, g := range res.Files[0].Games {
		if len(g.ID) > MaxIDLength {
			t.Errorf("id too long: %s", g.ID)
		}
	}
	if err := Validate(res.Files[0]); err != nil {
		t.Error(err)
	}
}

func TestBuildCreditsItsSourcesAndCounts(t *testing.T) {
	t.Parallel()
	recs := []Record{
		webOfShadows,
		{Source: "vgcollect", SourceID: "26393", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Title: "Spider-Man: Web of Shadows", Serial: "SLUS-21822", Codes: []string{"0000001000054"}, Kind: "game"},
		{Source: "dat", SourceID: "Okage", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Title: "Okage - Shadow King", Kind: "game"},
		{Source: "madb", SourceID: "M1", Platform: "snes", Region: catalog.RegionNTSCJ, Title: "Chrono Trigger", Serial: "SHVC-ACTJ-JPN", Codes: []string{"3000001000044"}, Kind: "game"},
	}
	res := Build(recs, testCatalog, "2026-12-03")
	if len(res.Files) != 2 || res.Files[0].Platform != catalog.PS2 || res.Files[1].Platform != "snes" {
		t.Fatalf("files = %+v", res.Files)
	}
	names := []string{}
	for _, s := range res.Files[0].Sources {
		names = append(names, s.Name)
	}
	if strings.Join(names, ",") != "No-Intro and Redump DATs,Redump,VGCollect" {
		t.Errorf("ps2 sources = %v", names)
	}
	if res.Files[1].Sources[0].Name != "Media Arts Database" {
		t.Errorf("snes sources = %+v", res.Files[1].Sources)
	}
	want := Stats{Platform: catalog.PS2, Games: 2, Releases: 2, Codes: 1, WithCode: 1, Matched: 1}
	if res.Stats[0] != want {
		t.Errorf("stats = %+v, want %+v", res.Stats[0], want)
	}
	if res.Files[0].AsOf != "2026-12-03" {
		t.Error("as_of not set")
	}
}

// A placeholder or restricted-range code in a record is not a box anyone
// scans: the release stays, without it, and the report counts each such code
// once however many records carry it.
func TestBuildDropsCodesThatAreNotRetailAndCountsThem(t *testing.T) {
	t.Parallel()
	junk := []string{"0000000000000", "2000000000015", "0200000000011", "0400000000015", "9800000000014", "9900000000011"}
	recs := []Record{
		{Source: "vgcollect", SourceID: "1", Platform: catalog.PS3, Region: catalog.RegionNTSCU, Title: "Made-Up Creed",
			Codes: append([]string{"0000002001005"}, junk...), Kind: "game"},
		{Source: "redump", SourceID: "2", Platform: catalog.PS3, Region: catalog.RegionPAL, Title: "Made-Up Racer",
			Serial: "BLES-00001", Codes: []string{"0000000000000", "2000000000015"}, Kind: "game"},
	}
	res := Build(recs, nil, "2026-12-03")
	if g := game(t, res, "made-up-creed-ps3"); !slices.Equal(g.Releases[0].Codes, []string{"0000002001005"}) {
		t.Errorf("creed releases = %+v", g.Releases)
	}
	if g := game(t, res, "made-up-racer-ps3"); len(g.Releases) != 1 || len(g.Releases[0].Codes) != 0 {
		t.Errorf("racer releases = %+v", g.Releases)
	}
	if res.NotRetail != len(junk) {
		t.Errorf("NotRetail = %d, want %d", res.NotRetail, len(junk))
	}
}

func TestReadRecordsSkipsLinesItCannotRead(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	good := `{"source":"redump","source_id":"27330","platform":"ps2","region":"NTSC-U","title":"Spider-Man: Web of Shadows","codes":["0000001000054"],"kind":"game","year":2008}`
	if err := os.WriteFile(filepath.Join(dir, "redump-ps2.jsonl"), []byte(good+"\n\n{\"source\":\"red"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("not records"), 0o600); err != nil {
		t.Fatal(err)
	}
	recs, bad, err := ReadRecords(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || recs[0].SourceID != "27330" || bad != 1 {
		t.Errorf("records %+v, bad %d", recs, bad)
	}
	if _, _, err := ReadRecords(filepath.Join(dir, "absent")); err == nil {
		t.Error("a missing records dir must fail")
	}
}

func TestBuildTakesTheEarliestYearASourceGives(t *testing.T) {
	t.Parallel()
	recs := []Record{
		{Source: "vgcollect", SourceID: "1", Platform: "snes", Region: catalog.RegionNTSCU, Title: "Castlevania: Dracula X", Kind: "game", Year: 1995},
		{Source: "madb", SourceID: "2", Platform: "snes", Region: catalog.RegionNTSCJ, Title: "Castlevania - Dracula X", Kind: "game", Year: 1995},
		{Source: "vgcollect", SourceID: "3", Platform: "snes", Region: catalog.RegionPAL, Title: "Castlevania: Dracula X", Kind: "game", Year: 1996},
		// A year no catalog would accept is ignored.
		{Source: "dat", SourceID: "4", Platform: "snes", Region: catalog.RegionPAL, Title: "Castlevania: Dracula X", Kind: "game", Year: 1066},
	}
	g := game(t, Build(recs, nil, "2026-12-03"), "castlevania-dracula-x-snes")
	if g.Year != 1995 {
		t.Errorf("year = %d, want 1995", g.Year)
	}
	// The catalog's year wins for a game it tracks.
	g = game(t, Build([]Record{{Source: "redump", SourceID: "5", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Title: "Spider-Man: Web of Shadows", Kind: "game", Year: 2009}}, testCatalog, "2026-12-03"), "spider-man-web-of-shadows-ps2")
	if g.Year != 2008 {
		t.Errorf("matched year = %d, want the catalog's 2008", g.Year)
	}
}

// The Media Arts Database romanises loosely ("Bui rari 3" for V-Rally 3), so
// a record of it that shares a box with another source's joins that game
// rather than becoming a second one with its codes in dispute.
func TestBuildPlacesLooselyRomanisedRecordsByTheirBox(t *testing.T) {
	t.Parallel()
	recs := []Record{
		// Listed first, it must still not name the game.
		{Source: "madb", SourceID: "M1", Platform: catalog.PS2, Region: catalog.RegionNTSCJ, Title: "Bui rari 3 (Ubisoft)", Serial: "SLPM65191", Codes: []string{"3000001000020"}, Kind: "game"},
		{Source: "redump", SourceID: "1", Platform: catalog.PS2, Region: catalog.RegionNTSCJ, Title: "V-Rally 3", Serial: "SLPM-65191", Codes: []string{"3000001000020"}, Kind: "game"},
		{Source: "vgcollect", SourceID: "9", Platform: catalog.PS2, Region: catalog.RegionPAL, Title: "V-Rally 3 - Platinum", Serial: "SLES-50725-P", Codes: []string{"3000001000013"}, Kind: "game"},
		{Source: "madb", SourceID: "M2", Platform: catalog.PS2, Region: catalog.RegionNTSCJ, Title: "Sinsengumi gunookamiden", Serial: "SLPM65823", Codes: []string{"3000001000037"}, Kind: "game"},
	}
	res := Build(recs, nil, "2026-12-03")
	if len(res.Conflicts) != 0 {
		t.Errorf("conflicts = %+v", res.Conflicts)
	}
	vr := game(t, res, "v-rally-3-ps2")
	if len(vr.Releases) != 2 || !slices.Equal(vr.Releases[1].From, []string{"madb:M1", "redump:1"}) {
		t.Errorf("v-rally 3 = %+v", vr)
	}
	game(t, res, "sinsengumi-gunookamiden-ps2")
	if n := len(res.Files[0].Games); n != 2 {
		t.Errorf("games = %d, want 2", n)
	}
}

// A game is titled by a release that carries no edition label when there is
// one; otherwise the label is part of the only title it has. A print note is
// never part of a title.
func TestBuildTitlesAGameTheWayItsBoxDoes(t *testing.T) {
	t.Parallel()
	recs := []Record{
		{Source: "redump", SourceID: "1", Platform: catalog.GameCube, Region: catalog.RegionNTSCU, Title: "Legend of Zelda, The - Collector's Edition", Kind: "game"},
		{Source: "vgcollect", SourceID: "2", Platform: catalog.GameCube, Region: catalog.RegionNTSCU, Title: "Luigi's Mansion (00100)", Kind: "game"},
		{Source: "redump", SourceID: "3", Platform: catalog.GameCube, Region: catalog.RegionNTSCU, Title: "Sonic Adventure 2 - Battle - Player's Choice", Kind: "game"},
		{Source: "vgcollect", SourceID: "4", Platform: catalog.GameCube, Region: catalog.RegionPAL, Title: "Sonic Adventure 2: Battle", Kind: "game"},
		// A reprint label is never part of the title, even the only one.
		{Source: "vgcollect", SourceID: "5", Platform: catalog.GameCube, Region: catalog.RegionNTSCU, Title: "Sonic Riders - Player's Choice", Kind: "game"},
	}
	res := Build(recs, nil, "2026-12-03")
	for id, want := range map[string]string{
		"the-legend-of-zelda-collector-s-edition-gamecube": "The Legend of Zelda - Collector's Edition",
		"luigi-s-mansion-gamecube":                         "Luigi's Mansion",
		"sonic-adventure-2-battle-gamecube":                "Sonic Adventure 2: Battle",
		"sonic-riders-gamecube":                            "Sonic Riders",
	} {
		if g := game(t, res, id); g.Title != want {
			t.Errorf("%s title = %q, want %q", id, g.Title, want)
		}
	}
}

// A box that bundles the game with an accessory (the Media Arts Database's
// 同梱版) carries its own code: someone scanning it owns the game, so the
// record joins that game as a release rather than being skipped.
func TestBuildCountsABundleBoxAsAReleaseOfItsGame(t *testing.T) {
	t.Parallel()
	recs := []Record{
		{Source: "redump", SourceID: "1", Platform: catalog.PS2, Region: catalog.RegionNTSCJ, Title: "Sega Superstars", Serial: "SLPM-62554", Kind: "game"},
		{Source: "madb", SourceID: "M1", Platform: catalog.PS2, Region: catalog.RegionNTSCJ, Title: "Sega supa sutazu",
			TitleNative: "SEGA SUPERSTARS EyeToyカメラ同梱版", Serial: "SLPM62554", Codes: []string{"3000001000082"}, Kind: "bundle"},
	}
	res := Build(recs, nil, "2026-12-03")
	g := game(t, res, "sega-superstars-ps2")
	if len(g.Releases) != 1 || !slices.Equal(g.Releases[0].Codes, []string{"3000001000082"}) {
		t.Errorf("sega superstars = %+v", g)
	}
	if res.Skipped != 0 || len(res.Files[0].Games) != 1 {
		t.Errorf("skipped %d, games %+v", res.Skipped, res.Files[0].Games)
	}
}

// The Media Arts Database sometimes romanises the bundle wording too
// ("... dokonban", for 同梱版); without it the title is the game's.
func TestBuildStripsTheBundleWordingFromABundleTitle(t *testing.T) {
	t.Parallel()
	recs := []Record{
		{Source: "madb", SourceID: "M1", Platform: catalog.PS2, Region: catalog.RegionNTSCJ, Title: "Operetazu saido", Codes: []string{"3000001000099"}, Kind: "game"},
		{Source: "madb", SourceID: "M2", Platform: catalog.PS2, Region: catalog.RegionNTSCJ, Title: "Operetazu saido dokonban", Codes: []string{"3000001000105"}, Kind: "bundle"},
		{Source: "madb", SourceID: "M3", Platform: catalog.PS2, Region: catalog.RegionNTSCJ, Title: "Karaoke reboryushon dokoban", Kind: "bundle"},
	}
	res := Build(recs, nil, "2026-12-03")
	g := game(t, res, "operetazu-saido-ps2")
	if g.Title != "Operetazu saido" || len(g.Releases) != 2 {
		t.Errorf("operetazu saido = %+v", g)
	}
	if g := game(t, res, "karaoke-reboryushon-ps2"); g.Title != "Karaoke reboryushon" {
		t.Errorf("karaoke = %+v", g)
	}
}

// An N64 DAT lists the 4-character game code ("NZSJ"), not the serial the
// box prints ("NUS-NZSJ-JPN", "NUS-P-NZSJ"): the code ties the records of
// one cartridge together, but it never names a release.
func TestBuildTiesN64BoxesByGameCodeButNeverNamesOneWithIt(t *testing.T) {
	t.Parallel()
	recs := []Record{
		{Source: "dat", SourceID: "d1", Platform: catalog.N64, Region: catalog.RegionNTSCJ, Title: "Legend of Zelda, The - Majora's Mask", Serial: "NZSJ", Kind: "game"},
		{Source: "dat", SourceID: "d2", Platform: catalog.N64, Region: catalog.RegionNTSCU, Title: "Legend of Zelda, The - Majora's Mask", Serial: "NZSE", Kind: "game"},
		{Source: "vgcollect", SourceID: "v1", Platform: catalog.N64, Region: catalog.RegionNTSCU, Title: "The Legend of Zelda: Majora's Mask", Serial: "NUS-NZSE-USA", Codes: []string{"3000001000112"}, Kind: "game"},
		{Source: "madb", SourceID: "M1", Platform: catalog.N64, Region: catalog.RegionNTSCJ, Title: "Za rejendo obu zeruda mujura no kamen", Serial: "NUS-R-NZSJ(JPN)", Codes: []string{"3000001000129"}, Kind: "bundle"},
	}
	res := Build(recs, nil, "2026-12-03")
	if n := len(res.Files[0].Games); n != 1 {
		t.Fatalf("games = %+v", res.Files[0].Games)
	}
	g := game(t, res, "the-legend-of-zelda-majora-s-mask-n64")
	if g.Title != "The Legend of Zelda: Majora's Mask" {
		t.Errorf("title = %q", g.Title)
	}
	serials := map[string]string{}
	for _, r := range g.Releases {
		if r.Serial == "NZSJ" || r.Serial == "NZSE" {
			t.Errorf("a DAT game code names a release: %+v", r)
		}
		for _, c := range r.Codes {
			serials[c] = r.Serial
		}
	}
	if serials["3000001000112"] != "NUS-NZSE-USA" || serials["3000001000129"] != "NUS-R-NZSJ(JPN)" {
		t.Errorf("boxes = %v", serials)
	}
}

// A record may list several serials (a reprint's, a promo's, the disc's
// and the box's); each one places it with the game of that box.
func TestBuildTiesRecordsByEverySerialTheyList(t *testing.T) {
	t.Parallel()
	recs := []Record{
		{Source: "redump", SourceID: "1", Platform: catalog.PS2, Region: catalog.RegionNTSCJ, Title: "Memories Off #5 Encore", Serial: "SLPM-66791", Kind: "game"},
		{Source: "madb", SourceID: "M1", Platform: catalog.PS2, Region: catalog.RegionNTSCJ, Title: "Memorizu ofu 5 ankoru",
			Serial: "CF00-15022", Serials: []string{"CF00-15022", "SLPM 66791"}, Codes: []string{"3000001000136"}, Kind: "bundle"},
		{Source: "redump", SourceID: "2", Platform: catalog.GameCube, Region: catalog.RegionNTSCU, Title: "Luigi's Mansion",
			Serial: "DL-DOL-GLME-USA", Serials: []string{"DL-DOL-GLME-USA", "DL-DOL-GLME-USA-01"}, Kind: "game"},
		{Source: "vgcollect", SourceID: "3", Platform: catalog.GameCube, Region: catalog.RegionNTSCU, Title: "Luigi's Mansion - Player's Choice",
			Serial: "DL-DOL-GLME-USA-01", Codes: []string{"0000001000146"}, Kind: "game"},
	}
	res := Build(recs, nil, "2026-12-03")
	mo := game(t, res, "memories-off-5-encore-ps2")
	if len(mo.Releases) != 2 || mo.Releases[0].Serial != "CF00-15022" || !slices.Equal(mo.Releases[0].Codes, []string{"3000001000136"}) {
		t.Errorf("memories off = %+v", mo)
	}
	// A code keeps the serial of its own box, not another print's.
	lm := game(t, res, "luigi-s-mansion-gamecube")
	if len(lm.Releases) != 2 || lm.Releases[1].Serial != "DL-DOL-GLME-USA-01" || !slices.Equal(lm.Releases[1].Codes, []string{"0000001000146"}) {
		t.Errorf("luigi's mansion = %+v", lm)
	}
	if n := len(res.Files[0].Games) + len(res.Files[1].Games); n != 2 {
		t.Errorf("games = %d, want 2", n)
	}
}

// Records of one loosely romanised title move together: when one of them is
// placed by its box, the others follow rather than staying behind as a
// second game with the same code.
func TestBuildMovesALooseTitleWithAllItsRecords(t *testing.T) {
	t.Parallel()
	recs := []Record{
		{Source: "dat", SourceID: "d1", Platform: catalog.N64, Region: catalog.RegionNTSCJ, Title: "Blast Dozer", Serial: "NBDJ", Kind: "game"},
		{Source: "madb", SourceID: "M1", Platform: catalog.N64, Region: catalog.RegionNTSCJ, Title: "Burasutodoza", Serial: "NUS-P-NBDJ", Codes: []string{"3000001000143"}, Kind: "game"},
		{Source: "madb", SourceID: "M2", Platform: catalog.N64, Region: catalog.RegionNTSCJ, Title: "Burasutodoza", Codes: []string{"3000001000143"}, Kind: "game"},
		{Source: "madb", SourceID: "M3", Platform: catalog.N64, Region: catalog.RegionNTSCJ, Title: "Burasutodoza dokonban", Codes: []string{"3000001000150"}, Kind: "bundle"},
	}
	res := Build(recs, nil, "2026-12-03")
	if len(res.Conflicts) != 0 {
		t.Errorf("conflicts = %+v", res.Conflicts)
	}
	g := game(t, res, "blast-dozer-n64")
	var codes []string
	for _, r := range g.Releases {
		codes = append(codes, r.Codes...)
	}
	slices.Sort(codes)
	if !slices.Equal(codes, []string{"3000001000143", "3000001000150"}) || len(res.Files[0].Games) != 1 {
		t.Errorf("blast dozer = %+v, games %d", g, len(res.Files[0].Games))
	}
}

// When the sources that title well disagree ("Blastdozer" in the DAT, "Blast
// Dozer" on VGCollect), a shared code outweighs a shared serial, which
// outweighs a shared game code; titles that differ only by a label
// ("(Controller Pack)") are one game and do not disagree.
func TestBuildPlacesALooseRecordByItsStrongestBox(t *testing.T) {
	t.Parallel()
	recs := []Record{
		{Source: "dat", SourceID: "d1", Platform: catalog.N64, Region: catalog.RegionNTSCJ, Title: "Blastdozer", Serial: "NBCJ", Kind: "game"},
		{Source: "vgcollect", SourceID: "v1", Platform: catalog.N64, Region: catalog.RegionNTSCJ, Title: "Blast Dozer", Serial: "NUS-NBCJ-JPN", Codes: []string{"3000001000167"}, Kind: "game"},
		{Source: "madb", SourceID: "M1", Platform: catalog.N64, Region: catalog.RegionNTSCJ, Title: "Burasutodoza", Serial: "NUS-NBCJ-JPN", Codes: []string{"3000001000167"}, Kind: "game"},
		{Source: "dat", SourceID: "d2", Platform: catalog.N64, Region: catalog.RegionNTSCJ, Title: "64 Oozumou", Serial: "NOSJ", Kind: "game"},
		{Source: "vgcollect", SourceID: "v2", Platform: catalog.N64, Region: catalog.RegionNTSCJ, Title: "64 Oozumou (Controller Pack)", Serial: "NUS-P-NOSJ(JPN)", Codes: []string{"3000001000174"}, Kind: "game"},
		{Source: "vgcollect", SourceID: "v3", Platform: catalog.N64, Region: catalog.RegionNTSCJ, Title: "64 Oozumou", Serial: "NUS-P-NOSJ(JPN)", Codes: []string{"3000001000181"}, Kind: "game"},
		{Source: "madb", SourceID: "M2", Platform: catalog.N64, Region: catalog.RegionNTSCJ, Title: "64 ozumo", Serial: "NUS-NOSJ-JPN", Codes: []string{"3000001000174"}, Kind: "game"},
	}
	res := Build(recs, nil, "2026-12-03")
	if len(res.Conflicts) != 0 {
		t.Errorf("conflicts = %+v", res.Conflicts)
	}
	var ids []string
	for _, g := range res.Files[0].Games {
		ids = append(ids, g.ID)
	}
	if want := []string{"64-oozumou-n64", "blast-dozer-n64", "blastdozer-n64"}; !slices.Equal(ids, want) {
		t.Errorf("games = %v, want %v", ids, want)
	}
}

// The loose source misprints serials too (Pebble Beach filed under Dai
// Bakushou's SHVC-G8): a box two loose titles share does not tie them, so
// each goes where its own surest box points.
func TestBuildDoesNotDragOneLooseTitleWithAnother(t *testing.T) {
	t.Parallel()
	recs := []Record{
		{Source: "vgcollect", SourceID: "v1", Platform: "snes", Region: catalog.RegionNTSCJ, Title: "New 3D Golf Simulation: Pebble Beach no Hatou", Serial: "SHVC-GB", Codes: []string{"3000001000198"}, Kind: "game"},
		{Source: "vgcollect", SourceID: "v2", Platform: "snes", Region: catalog.RegionNTSCJ, Title: "Daibakushou: Jinsei Gekijou: DokiDoki Seishun Hen", Serial: "SHVC-G8", Kind: "game"},
		{Source: "madb", SourceID: "M1", Platform: "snes", Region: catalog.RegionNTSCJ, Title: "Peburu bichi no hato", Serial: "SHVC-G8", Codes: []string{"3000001000198"}, Kind: "game"},
		{Source: "madb", SourceID: "M2", Platform: "snes", Region: catalog.RegionNTSCJ, Title: "Daibakusho jinse gekijo dokidoki seishun hen", Serial: "SHVC-G8", Codes: []string{"3000001000204"}, Kind: "game"},
	}
	res := Build(recs, nil, "2026-12-03")
	codes := map[string]string{}
	for _, g := range res.Files[0].Games {
		for _, r := range g.Releases {
			for _, c := range r.Codes {
				codes[c] = g.ID
			}
		}
	}
	if codes["3000001000198"] != "new-3d-golf-simulation-pebble-beach-no-hatou-snes" || codes["3000001000204"] != "daibakushou-jinsei-gekijou-dokidoki-seishun-hen-snes" {
		t.Errorf("codes = %v", codes)
	}
}

// libraryIDs maps each library game's title to its id.
func libraryIDs(res Result) map[string]string {
	out := map[string]string{}
	for _, f := range res.Files {
		for _, g := range f.Games {
			out[g.Title] = g.ID
		}
	}
	return out
}

func rec(id, title string, codes ...string) Record {
	return Record{Source: "redump", SourceID: id, Platform: catalog.PS2, Region: catalog.RegionNTSCU, Title: title, Codes: codes, Kind: "game"}
}

// Shelves hold the ids the database gave: a rebuild keeps each one with the
// game it names, found by its title, else by a code the two share, and
// never hands one to another game.
func TestBuildOntoKeepsTheIDsTheDatabaseGave(t *testing.T) {
	t.Parallel()
	prev := Existing{
		Games: []GameRow{
			{ID: "made-up-quest-2-ps2", Title: "Made-Up Quest", Platform: catalog.PS2},
			{ID: "made-up-racer-ps2", Title: "Made-Up Racer: Old Name", Platform: catalog.PS2},
			{ID: "made-up-golf-ps2", Title: "Made-Up Golf Tour", Platform: catalog.PS2},
		},
		Codes: []CodeRow{
			{Code: "0000004000020", GameID: "made-up-racer-ps2", Source: SourceRedump},
		},
	}
	recs := []Record{
		rec("1", "Made-Up Quest", "0000004000013"),
		rec("2", "Made-Up Racer: New Name", "0000004000020"),
		rec("3", "Made-Up Golf", "0000004000037"),
	}
	res := BuildOnto(recs, nil, "2026-12-03", prev)
	ids := libraryIDs(res)
	want := map[string]string{
		"Made-Up Quest":           "made-up-quest-2-ps2", // by its title
		"Made-Up Racer: New Name": "made-up-racer-ps2",   // by the code they share
	}
	for title, id := range want {
		if ids[title] != id {
			t.Errorf("%s = %s, want %s", title, ids[title], id)
		}
	}
	// Made-Up Golf is another game than Made-Up Golf Tour: it gets an id of
	// its own, and Tour's stays reserved.
	if id := ids["Made-Up Golf"]; id == "made-up-golf-ps2" || id == "" {
		t.Errorf("Made-Up Golf = %q, want an id of its own", id)
	}
	if got, want := res.IDs, (IDs{ByTitle: 1, ByCode: 1, New: 1, Unclaimed: 1}); got != want {
		t.Errorf("IDs = %+v, want %+v", got, want)
	}
	// The row no game took is named, one per unclaimed row.
	if !slices.Equal(res.LeftBehind, []string{"made-up-golf-ps2"}) {
		t.Errorf("LeftBehind = %v", res.LeftBehind)
	}
}

// An id goes to one game. When two games point at the same row, the one
// with its title takes it and the other gets an id no row has.
func TestBuildOntoGivesAnExistingIDToOneGame(t *testing.T) {
	t.Parallel()
	prev := Existing{
		Games: []GameRow{
			{ID: "made-up-quest-ps2", Title: "Made-Up Quest", Platform: catalog.PS2},
			{ID: "made-up-quest-racing-ps2", Title: "Something Else Entirely", Platform: catalog.PS2},
		},
		Codes: []CodeRow{{Code: "0000004000044", GameID: "made-up-quest-ps2", Source: SourceVGCollect}},
	}
	recs := []Record{
		rec("1", "Made-Up Quest"),
		rec("2", "Made-Up Quest Racing", "0000004000044"),
	}
	res := BuildOnto(recs, nil, "2026-12-03", prev)
	ids := libraryIDs(res)
	if ids["Made-Up Quest"] != "made-up-quest-ps2" {
		t.Errorf("Made-Up Quest = %s", ids["Made-Up Quest"])
	}
	for _, g := range prev.Games {
		if ids["Made-Up Quest Racing"] == g.ID {
			t.Errorf("Made-Up Quest Racing took %s, another game's id", g.ID)
		}
	}
}

// The catalog's ids stay the catalog's: a row under a catalog id is never
// handed to a library game, whatever its title.
func TestBuildOntoLeavesCatalogIDsToTheCatalog(t *testing.T) {
	t.Parallel()
	prev := Existing{Games: []GameRow{{ID: "ico-ps2", Title: "Made-Up Ico Clone", Platform: catalog.PS2, InCatalog: true}}}
	res := BuildOnto([]Record{rec("1", "Made-Up Ico Clone")}, testCatalog, "2026-12-03", prev)
	if id := libraryIDs(res)["Made-Up Ico Clone"]; id == "ico-ps2" {
		t.Errorf("a library game took the catalog's id %s", id)
	}
}

// Fed its own output, a build keeps every id and makes none.
func TestBuildOntoItsOwnOutputChangesNoID(t *testing.T) {
	t.Parallel()
	recs := []Record{
		rec("1", "Made-Up Quest", "0000004000013"),
		{Source: "redump", SourceID: "2", Platform: catalog.PS2, Region: catalog.RegionPAL, Title: "Made-Up Quest", Codes: []string{"0000004000051"}, Kind: "game"},
		{Source: "madb", SourceID: "3", Platform: catalog.PS2, Region: catalog.RegionNTSCJ, Title: "Made-Up Quest", Codes: []string{"0000004000068"}, Kind: "game"},
		rec("4", "Made-Up Racer", "0000004000020"),
	}
	first := Build(recs, testCatalog, "2026-12-03")
	again := BuildOnto(recs, testCatalog, "2026-12-03", existingOf(first))
	if !maps.Equal(libraryIDs(first), libraryIDs(again)) || again.IDs.New != 0 || again.IDs.Unclaimed != 0 {
		t.Errorf("ids moved: %v then %v (%+v)", libraryIDs(first), libraryIDs(again), again.IDs)
	}
}

// existingOf is what a push of res leaves in the database.
func existingOf(res Result) Existing {
	var prev Existing
	for _, f := range res.Files {
		for _, g := range f.Games {
			prev.Games = append(prev.Games, GameRow{ID: g.ID, Title: g.Title, Platform: f.Platform, Region: regionOf(g.Region)})
			for _, r := range g.Releases {
				for _, c := range r.Codes {
					prev.Codes = append(prev.Codes, CodeRow{Code: c, GameID: g.ID, Source: SourceRedump})
				}
			}
		}
	}
	return prev
}

// Two games of one title (a US and a Japanese release the sources keep
// apart) each keep their own row: with no code to tell them apart, the
// region does.
func TestAssignIDsBreaksATitleTieByRegion(t *testing.T) {
	t.Parallel()
	jp, us := catalog.RegionNTSCJ, catalog.RegionNTSCU
	prev := Existing{Games: []GameRow{
		{ID: "made-up-hd-edition-ntsc-j-ps3", Title: "Made-Up HD Edition", Platform: catalog.PS3, Region: &jp},
		{ID: "made-up-hd-edition-ps3", Title: "Made-Up HD Edition", Platform: catalog.PS3, Region: &us},
	}}
	games := []*built{
		{platform: catalog.PS3, game: Game{Title: "Made-Up HD Edition", Region: catalog.RegionNTSCU}},
		{platform: catalog.PS3, game: Game{Title: "Made-Up HD Edition", Region: catalog.RegionNTSCJ}},
	}
	assignIDs(games, indexCatalog(nil), prev)
	if games[0].game.ID != "made-up-hd-edition-ps3" || games[1].game.ID != "made-up-hd-edition-ntsc-j-ps3" {
		t.Errorf("ids = %s, %s", games[0].game.ID, games[1].game.ID)
	}
}

// GameKey is the one way a title names a game on a platform, for a rebuild
// and for the scan job alike: however a source writes it, with or without an
// edition label, but never across platforms, and titles with no Latin
// letters stay apart.
func TestGameKeyNamesAGameOnAPlatform(t *testing.T) {
	t.Parallel()
	same := [][2]string{
		{"Okage: Shadow King", "Okage - Shadow King"},
		{"Okage: Shadow King", "The Okage Shadow King: Collector's Edition"},
		{"Demon's Souls", "Demons Souls"},
	}
	for _, p := range same {
		if GameKey(catalog.PS2, p[0]) != GameKey(catalog.PS2, p[1]) {
			t.Errorf("%q and %q are one game", p[0], p[1])
		}
	}
	if GameKey(catalog.PS2, "Okage: Shadow King") == GameKey(catalog.PS3, "Okage: Shadow King") {
		t.Error("one title on two platforms is two games")
	}
	if GameKey(catalog.PS2, "Okage: Shadow King") == GameKey(catalog.PS2, "Shadow Hearts") {
		t.Error("two titles are two games")
	}
	if GameKey(catalog.PS2, "テイルズ") == GameKey(catalog.PS2, "ファイナル") {
		t.Error("titles with no Latin letters collapsed into one game")
	}
}
