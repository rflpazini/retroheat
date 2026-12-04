package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
)

// The codes here are made up, in a block no maker is given. The catalog
// lists none: its codes are the database's (ownedCodes).
const catalogYAML = `platform: ps2
games:
  - id: spider-man-web-of-shadows-ps2
    title: "Spider-Man: Web of Shadows"
    info: {year: 2008}
    ebay: {query: "Spider-Man Web of Shadows PS2"}
  - id: silent-hill-2-ps2
    title: "Silent Hill 2"
    variant: black-label
    ebay: {query: "Silent Hill 2 PS2"}
  - id: silent-hill-3-ps2
    title: "Silent Hill 3"
    ebay: {query: "Silent Hill 3 PS2"}
`

// Shaped like the contract's example and the source samples.
const redumpPS2 = `{"source":"redump","source_id":"27330","url":"http://redump.org/disc/27330/","platform":"ps2","region":"NTSC-U","region_raw":"USA","title":"Spider-Man: Web of Shadows - Amazing Allies Edition","serial":"SLUS-21822","codes":["0000001000016"],"codes_raw":["0 00001 00001 6"],"kind":"game","disc":"1/1"}
{"source":"redump","source_id":"2","platform":"ps2","region":"NTSC-U","title":"Silent Hill 2","serial":"SLUS-20228","codes":["0000001000030"],"kind":"game"}
{"source":"redump","source_id":"3","platform":"ps2","region":"NTSC-U","title":"Silent Hill 3","serial":"SLUS-20622","codes":["0000001000047","0000001000030"],"kind":"game"}
{"source":"redump","source_id":"4","platform":"ps2","region":"NTSC-U","title":"Star Wars: The Clone Wars","serial":"SLUS-20510","codes":["0000001000054"],"kind":"game"}
{"source":"redump","source_id":"5","platform":"ps2","region":"NTSC-U","title":"Memory Manager Plus","kind":"app"}
`

const vgcollectPS2 = `{"source":"vgcollect","source_id":"26393","platform":"ps2","region":"NTSC-U","title":"Spider-Man: Web of Shadows","serial":"SLUS-21822","codes":["0000001000016"],"kind":"game"}
{"source":"vgcollect","source_id":"9","platform":"ps2","region":"NTSC-J","title":"Okage","codes":["0000001000061","0000000000000"],"kind":"game"}
`

// The scan job's store names games only; what it matched is the database's.
const scannedJSON = `{"schema":2,"as_of":"2026-12-02","games":[]}`

func setup(t *testing.T) (catalogDir, recordsDir, dataDir string) {
	t.Helper()
	catalogDir, recordsDir, dataDir = t.TempDir(), t.TempDir(), t.TempDir()
	write(t, filepath.Join(catalogDir, "ps2.yaml"), catalogYAML)
	write(t, filepath.Join(recordsDir, "redump-ps2.jsonl"), redumpPS2)
	write(t, filepath.Join(recordsDir, "vgcollect-ps2.jsonl"), vgcollectPS2)
	write(t, filepath.Join(dataDir, "scanned.json"), scannedJSON)
	return catalogDir, recordsDir, dataDir
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// aCode is any run of digits as long as a barcode.
var aCode = regexp.MustCompile(`\d{12,14}`)

// noCodes fails when output names a barcode: they live only in the database,
// and this output lands in logs anyone can read.
func noCodes(t *testing.T, outputs ...string) {
	t.Helper()
	for _, out := range outputs {
		if c := aCode.FindString(out); c != "" {
			t.Errorf("output names a code (%s):\n%s", c, out)
		}
	}
}

func noDatabase(t *testing.T) {
	t.Helper()
	t.Setenv("SUPABASE_URL", "")
	t.Setenv("SUPABASE_SERVICE_ROLE_KEY", "")
}

// Without the database the library is built from the records and the
// catalog's titles alone, and says so; nothing is written.
func TestRunBuildsTheLibraryAndReportsCountsOnly(t *testing.T) {
	noDatabase(t)
	catalogDir, recordsDir, dataDir := setup(t)
	var stdout, stderr bytes.Buffer
	code := run([]string{"-records", recordsDir, "-catalog", catalogDir, "-data", dataDir}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{
		"platform  games  releases  codes  with code  matched  conflicts",
		"skipped 1 records that are not a game or cannot be placed; 0 unreadable lines",
		"1 codes dropped because two games claimed them",
		"1 codes dropped as not a retail code",
		// 3 catalog games and 2 of the library's, and the library's codes.
		"would push 5 games (3 in the catalog) and 4 codes: redump 3, vgcollect 1",
		"dry run: nothing written (-push writes to the database)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("report lacks %q:\n%s", want, out)
		}
	}
	noCodes(t, stdout.String(), stderr.String())
}

// The accuracy check: the library is rebuilt without the catalog's own
// codes, so a code can reach a catalog game only through its title, and each
// of the codes the database knows for the catalog is compared with where the
// library puts it.
func TestRunCompareChecksTheLibraryAgainstTheCatalogsCodes(t *testing.T) {
	db := &fakeDB{owned: ownedCodes}
	db.serve(t)
	catalogDir, recordsDir, dataDir := setup(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-records", recordsDir, "-catalog", catalogDir, "-data", dataDir, "-compare"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	for _, want := range []string{
		"compare: 4 codes the catalog knows; the library has 3 (75.0%)",
		"same game 1, another game 0, a game the catalog does not track 1, dropped as a conflict 1",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("compare lacks %q:\n%s", want, stdout.String())
		}
	}
	noCodes(t, stdout.String(), stderr.String())
}

// The catalog's codes are the database's, so there is nothing to compare
// without it.
func TestRunCompareNeedsTheDatabase(t *testing.T) {
	noDatabase(t)
	catalogDir, recordsDir, dataDir := setup(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-records", recordsDir, "-catalog", catalogDir, "-data", dataDir, "-compare"}, &stdout, &stderr); code != 2 {
		t.Fatalf("exit %d, want 2: %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "-compare need SUPABASE_URL and SUPABASE_SERVICE_ROLE_KEY") {
		t.Errorf("stderr = %s", stderr.String())
	}
}

// fakeDB is the library's tables behind PostgREST, as far as a push uses
// them: it answers reads of the owned codes and records every write.
type fakeDB struct {
	mu    sync.Mutex
	owned string // the JSON rows a read of owned codes answers
	// ownedLater, when set, answers every read of the owned codes after the
	// first, as if a scan or a report took a code while the push ran.
	ownedLater string
	ownedReads int
	// existing and public answer the reads of library_games and of the
	// public sources' codes; readFails makes a read of that table fail.
	existing, public string
	readFails        string
	writes           []string
	games            []map[string]any
	codes            []map[string]any
	fail             int
	// held answers the reads of who holds a game, by table; log is every
	// request, in order; deleted the games a prune removed; deleteFails
	// makes the prune's delete answer this status.
	held        map[string]string
	log         []string
	deleted     []string
	deleteFails int
	// codeState is the library's codes as the push leaves them: public's
	// rows, then every code row written.
	codeState map[string]map[string]any
}

func (f *fakeDB) serve(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer service-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		table := strings.TrimPrefix(r.URL.Path, "/rest/v1/")
		f.log = append(f.log, r.Method+" "+table)
		if f.codeState == nil {
			f.codeState = map[string]map[string]any{}
			var rows []map[string]any
			_ = json.Unmarshal([]byte(answer(true, f.public)), &rows)
			for _, row := range rows {
				f.codeState[row["code"].(string)] = row
			}
		}
		if r.Method == http.MethodDelete {
			f.writes = append(f.writes, "delete "+table)
			if f.deleteFails != 0 {
				w.WriteHeader(f.deleteFails)
				fmt.Fprint(w, `{"message":"update or delete on table \"library_games\" violates foreign key constraint"}`)
				return
			}
			ids := strings.Split(strings.TrimSuffix(strings.TrimPrefix(r.URL.Query().Get("id"), "in.("), ")"), ",")
			if r.URL.Query().Get("in_catalog") != "eq.false" {
				t.Errorf("a delete without the catalog filter: %s", r.URL)
			}
			var gone []map[string]any
			for _, id := range ids {
				f.deleted = append(f.deleted, id)
				gone = append(gone, map[string]any{"id": id})
			}
			_ = json.NewEncoder(w).Encode(gone)
			return
		}
		if r.Method == http.MethodGet {
			if table == f.readFails {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			first := r.URL.Query().Get("offset") == "0"
			if in := r.URL.Query().Get("game_id"); in != "" {
				ids := strings.Split(strings.TrimSuffix(strings.TrimPrefix(in, "in.("), ")"), ",")
				var rows []map[string]any
				if table == "library_codes" {
					for _, c := range f.codeState {
						if slices.Contains(ids, c["game_id"].(string)) {
							rows = append(rows, c)
						}
					}
				} else {
					var all []map[string]any
					_ = json.Unmarshal([]byte(answer(true, f.held[table])), &all)
					for _, h := range all {
						if slices.Contains(ids, h["game_id"].(string)) {
							rows = append(rows, h)
						}
					}
				}
				if !first || rows == nil {
					rows = []map[string]any{}
				}
				_ = json.NewEncoder(w).Encode(rows)
				return
			}
			switch {
			case table == "library_games" && r.URL.Query().Get("id") == "":
				fmt.Fprint(w, answer(first, f.existing))
				return
			case table == "library_codes" && r.URL.Query().Get("source") == "in.(redump,vgcollect,madb)":
				fmt.Fprint(w, answer(first, f.public))
				return
			case table != "library_codes" || r.URL.Query().Get("source") != "in.(catalog,scan,report)":
				t.Errorf("unexpected read %s", r.URL)
			}
			if first {
				f.ownedReads++
				if f.ownedReads > 1 && f.ownedLater != "" {
					fmt.Fprint(w, f.ownedLater)
					return
				}
				fmt.Fprint(w, f.owned)
				return
			}
			fmt.Fprint(w, `[]`)
			return
		}
		f.writes = append(f.writes, table)
		if f.fail != 0 && table == "library_codes" {
			w.WriteHeader(f.fail)
			fmt.Fprint(w, `{"message":"insert or update on table \"library_codes\" violates foreign key constraint","details":"Key (code)=(0000001000016) is not present."}`)
			return
		}
		var rows []map[string]any
		if err := json.NewDecoder(r.Body).Decode(&rows); err != nil {
			t.Error(err)
		}
		if table == "library_games" {
			f.games = append(f.games, rows...)
		} else {
			f.codes = append(f.codes, rows...)
			for _, row := range rows {
				f.codeState[row["code"].(string)] = row
			}
		}
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("SUPABASE_URL", srv.URL)
	t.Setenv("SUPABASE_SERVICE_ROLE_KEY", "service-key")
}

// answer is a read's first page, then an empty one.
func answer(first bool, rows string) string {
	if !first || rows == "" {
		return `[]`
	}
	return rows
}

// The database holds the catalog's codes, and gives Okage's box to another
// game by a scan. Spider-Man's is in the 20… range shops number their own
// goods with: the library refuses such a code from a source, but the
// database's own codes stand.
const ownedCodes = `[
{"code":"2000000000022","game_id":"spider-man-web-of-shadows-ps2","region":null,"serial":null,"variant":null,"source":"catalog","updated_at":"2026-12-01T00:00:00Z"},
{"code":"0000001000030","game_id":"silent-hill-2-ps2","region":null,"serial":null,"variant":"black-label","source":"catalog","updated_at":"2026-12-01T00:00:00Z"},
{"code":"0000001000047","game_id":"silent-hill-3-ps2","region":null,"serial":null,"variant":null,"source":"report","updated_at":"2026-12-01T00:00:00Z"},
{"code":"0000001000061","game_id":"okage-shadow-king-ps2","region":null,"serial":null,"variant":null,"source":"scan","updated_at":"2026-12-01T00:00:00Z"}]`

func TestRunPushWritesGamesThenCodesAndNeverTakesAnOwnedCode(t *testing.T) {
	db := &fakeDB{owned: ownedCodes}
	db.serve(t)
	catalogDir, recordsDir, dataDir := setup(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-records", recordsDir, "-catalog", catalogDir, "-data", dataDir, "-push"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	// The games with a year and those without go in batches of their own.
	if strings.Join(db.writes, ",") != "library_games,library_games,library_codes" {
		t.Errorf("writes = %v, want the games before the codes", db.writes)
	}
	codes := map[string]map[string]any{}
	for _, c := range db.codes {
		codes[c["code"].(string)] = c
	}
	// The contract's case: Redump's disc names the catalog's game, with the
	// serial and region on its box.
	if c := codes["0000001000016"]; c == nil || c["game_id"] != "spider-man-web-of-shadows-ps2" || c["source"] != "redump" || c["serial"] != "SLUS-21822" || c["region"] != "NTSC-U" {
		t.Errorf("the Redump disc = %v", c)
	}
	for code, c := range codes {
		if c["source"] == "catalog" || c["source"] == "scan" || c["source"] == "report" {
			t.Errorf("%s pushed as the %s's: the database owns those", code, c["source"])
		}
	}
	if _, taken := codes["0000001000061"]; taken {
		t.Error("the push took a code the database gives another game")
	}
	if !strings.Contains(stdout.String(), "pushed 5 games (3 in the catalog) and 2 codes: redump 2") || !strings.Contains(stdout.String(), "3 left to the database's own") {
		t.Errorf("stdout = %s", stdout.String())
	}
	noCodes(t, stdout.String(), stderr.String())
}

// A scan that takes a code while the push runs keeps it: the push reads the
// owned codes again just before it writes the codes.
func TestRunPushLeavesACodeAScanTookMeanwhile(t *testing.T) {
	later := strings.TrimSuffix(ownedCodes, "]") + `,{"code":"0000001000016","game_id":"okage-shadow-king-ps2","region":null,"serial":null,"variant":null,"source":"scan","updated_at":"2026-12-03T00:00:00Z"}]`
	db := &fakeDB{owned: ownedCodes, ownedLater: later}
	db.serve(t)
	catalogDir, recordsDir, dataDir := setup(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-records", recordsDir, "-catalog", catalogDir, "-data", dataDir, "-push"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	for _, c := range db.codes {
		if c["code"] == "0000001000016" {
			t.Errorf("the push overwrote the scan's code with %v", c)
		}
	}
	if !strings.Contains(stdout.String(), "pushed 5 games (3 in the catalog) and 1 codes: redump 1") || !strings.Contains(stdout.String(), "4 left to the database's own") {
		t.Errorf("stdout = %s", stdout.String())
	}
}

// Shelves hold the ids the database gave: a push keeps Okage under the id
// its row already has, and says where every library game's id came from.
func TestRunPushKeepsTheIDsTheDatabaseGave(t *testing.T) {
	db := &fakeDB{owned: ownedCodes, existing: `[{"id":"okage-2-ps2","title":"Okage","platform":"ps2","region":"NTSC-J","year":null,"in_catalog":false,"updated_at":"2026-12-03T00:00:00Z"}]`}
	db.serve(t)
	catalogDir, recordsDir, dataDir := setup(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-records", recordsDir, "-catalog", catalogDir, "-data", dataDir, "-push"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	var ids []string
	for _, g := range db.games {
		ids = append(ids, g["id"].(string))
	}
	if !slices.Contains(ids, "okage-2-ps2") || slices.Contains(ids, "okage-ps2") {
		t.Errorf("games pushed = %v, want Okage under okage-2-ps2", ids)
	}
	if want := "ids: 1 kept (1 by title, 0 by code), 1 new; 0 of the database's library games not in this build"; !strings.Contains(stdout.String(), want) {
		t.Errorf("stdout lacks %q:\n%s", want, stdout.String())
	}
}

// Without the games the database holds, a push could hand their ids to
// other games: it stops before writing anything.
func TestRunPushStopsWhenItCannotReadTheGames(t *testing.T) {
	for _, table := range []string{"library_games", "library_codes"} {
		db := &fakeDB{owned: ownedCodes, readFails: table}
		db.serve(t)
		catalogDir, recordsDir, dataDir := setup(t)
		var stdout, stderr bytes.Buffer
		if code := run([]string{"-records", recordsDir, "-catalog", catalogDir, "-data", dataDir, "-push"}, &stdout, &stderr); code != 1 {
			t.Errorf("%s unreadable: exit %d, want 1", table, code)
		}
		if len(db.writes) != 0 {
			t.Errorf("%s unreadable: wrote %v", table, db.writes)
		}
	}
}

// The database's library rows: Okage's and Clone Wars' this build takes by
// title; the rest it leaves behind. Clone Wars' old row loses its only code
// to the game that took Clone Wars' title; another keeps a code no source
// gives anyone now; one is on a shelf; one has price history; one is the
// scan job's.
const leftBehind = `[
{"id":"okage-2-ps2","title":"Okage","platform":"ps2","region":"NTSC-J","year":null,"in_catalog":false,"updated_at":"2026-12-01T00:00:00Z"},
{"id":"star-wars-the-clone-wars-ps2","title":"Star Wars: The Clone Wars","platform":"ps2","region":"NTSC-U","year":null,"in_catalog":false,"updated_at":"2026-12-01T00:00:00Z"},
{"id":"clone-wars-old-ps2","title":"Clone Wars (Old Name)","platform":"ps2","region":"NTSC-U","year":null,"in_catalog":false,"updated_at":"2026-12-01T00:00:00Z"},
{"id":"gone-ps2","title":"A Game No Source Has Now","platform":"ps2","region":null,"year":null,"in_catalog":false,"updated_at":"2026-12-01T00:00:00Z"},
{"id":"named-ps2","title":"A Game Named By A Code","platform":"ps2","region":null,"year":null,"in_catalog":false,"updated_at":"2026-12-01T00:00:00Z"},
{"id":"shelved-ps2","title":"A Game On A Shelf","platform":"ps2","region":null,"year":null,"in_catalog":false,"updated_at":"2026-12-01T00:00:00Z"},
{"id":"priced-ps2","title":"A Game Priced Once","platform":"ps2","region":null,"year":null,"in_catalog":false,"updated_at":"2026-12-01T00:00:00Z"},
{"id":"scanned-once-ps2","title":"A Game The Scan Job Added","platform":"ps2","region":null,"year":null,"in_catalog":true,"updated_at":"2026-12-01T00:00:00Z"}]`

const leftBehindCodes = `[
{"code":"0000001000054","game_id":"clone-wars-old-ps2","region":null,"serial":null,"variant":null,"source":"redump","updated_at":"2026-12-01T00:00:00Z"},
{"code":"0000001000085","game_id":"named-ps2","region":null,"serial":null,"variant":null,"source":"redump","updated_at":"2026-12-01T00:00:00Z"}]`

func pruneDB() *fakeDB {
	return &fakeDB{owned: ownedCodes, existing: leftBehind, public: leftBehindCodes, held: map[string]string{
		"collection_items": `[{"game_id":"shelved-ps2"}]`,
		"price_points":     `[{"game_id":"priced-ps2"},{"game_id":"priced-ps2"}]`,
	}}
}

// -prune deletes, after the push, the library rows this build left behind
// that nobody needs: Clone Wars' old row, whose only code the push moved,
// and the game no source has now. The others stay, and the counts add up to
// the rows the ids line says the build left behind. A dry run reads the
// same and counts the same, and deletes nothing.
func TestRunPushPrunesWhatNobodyNeeds(t *testing.T) {
	for _, dry := range []bool{false, true} {
		db := pruneDB()
		db.serve(t)
		catalogDir, recordsDir, dataDir := setup(t)
		args := []string{"-records", recordsDir, "-catalog", catalogDir, "-data", dataDir, "-push", "-prune"}
		want := "pruned 2, kept 2 held on shelves or priced, 1 named by a code, 1 the catalog's"
		if dry {
			args = append(args, "-dry-run")
			want = "would prune 2, keep 2 held on shelves or priced, 1 named by a code, 1 the catalog's"
		}
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code != 0 {
			t.Fatalf("dry %v: exit %d: %s", dry, code, stderr.String())
		}
		out := stdout.String()
		if !strings.Contains(out, "6 of the database's library games not in this build") || !strings.Contains(out, want) {
			t.Errorf("dry %v: stdout lacks %q:\n%s", dry, want, out)
		}
		noCodes(t, out, stderr.String())
		if dry {
			if len(db.writes) != 0 {
				t.Errorf("a dry run wrote %v", db.writes)
			}
			continue
		}
		slices.Sort(db.deleted)
		if !slices.Equal(db.deleted, []string{"clone-wars-old-ps2", "gone-ps2"}) {
			t.Errorf("deleted %v", db.deleted)
		}
		// The prune reads after the codes are written and deletes last.
		postCodes := slices.Index(db.log, "POST library_codes")
		firstHeld := slices.Index(db.log, "GET collection_items")
		if postCodes < 0 || firstHeld < postCodes || db.log[len(db.log)-1] != "DELETE library_games" {
			t.Errorf("requests in this order: %v", db.log)
		}
	}
}

// A prune that cannot read who holds a game, or the codes naming it,
// deletes nothing; one the database refuses part way says so.
func TestRunPruneStopsWhenItCannotReadOrDelete(t *testing.T) {
	for _, table := range []string{"collection_items", "saved_games", "barcode_reports", "price_points"} {
		db := pruneDB()
		db.readFails = table
		db.serve(t)
		catalogDir, recordsDir, dataDir := setup(t)
		var stdout, stderr bytes.Buffer
		if code := run([]string{"-records", recordsDir, "-catalog", catalogDir, "-data", dataDir, "-push", "-prune"}, &stdout, &stderr); code != 1 {
			t.Errorf("%s unreadable: exit %d, want 1", table, code)
		}
		if len(db.deleted) != 0 || !strings.Contains(stderr.String(), "who holds") {
			t.Errorf("%s unreadable: deleted %v; stderr %s", table, db.deleted, stderr.String())
		}
	}
	db := pruneDB()
	db.deleteFails = http.StatusConflict
	db.serve(t)
	catalogDir, recordsDir, dataDir := setup(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-records", recordsDir, "-catalog", catalogDir, "-data", dataDir, "-push", "-prune"}, &stdout, &stderr); code != 1 {
		t.Errorf("a refused delete: exit %d, want 1", code)
	}
	if !strings.Contains(stdout.String(), "pruned 0 of 2 before the database refused") || !strings.Contains(stderr.String(), "409") {
		t.Errorf("stdout %s\nstderr %s", stdout.String(), stderr.String())
	}
}

func TestRunPushDryRunReadsButWritesNothing(t *testing.T) {
	db := &fakeDB{owned: ownedCodes}
	db.serve(t)
	catalogDir, recordsDir, dataDir := setup(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-records", recordsDir, "-catalog", catalogDir, "-data", dataDir, "-push", "-dry-run"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if len(db.writes) != 0 {
		t.Errorf("a dry run wrote %v", db.writes)
	}
	if !strings.Contains(stdout.String(), "would push 5 games (3 in the catalog) and 2 codes") {
		t.Errorf("stdout = %s", stdout.String())
	}
}

// A failure says what failed without the codes the database quoted.
func TestRunPushReportsAFailureWithoutItsCodes(t *testing.T) {
	db := &fakeDB{owned: `[]`, fail: http.StatusConflict}
	db.serve(t)
	catalogDir, recordsDir, dataDir := setup(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-records", recordsDir, "-catalog", catalogDir, "-data", dataDir, "-push"}, &stdout, &stderr); code != 1 {
		t.Fatalf("exit %d, want 1: %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "409") {
		t.Errorf("stderr = %s", stderr.String())
	}
	noCodes(t, stdout.String(), stderr.String())
}

func TestRunFailsCleanly(t *testing.T) {
	noDatabase(t)
	catalogDir, recordsDir, dataDir := setup(t)
	badCatalog, badData := t.TempDir(), t.TempDir()
	write(t, filepath.Join(badCatalog, "ps2.yaml"), "platform: ps2\ngames:\n  - id: Bad\n")
	write(t, filepath.Join(badData, "scanned.json"), "{")
	cases := []struct {
		name string
		args []string
		want int
	}{
		{"unknown flag", []string{"-nope"}, 2},
		{"missing records", []string{"-records", filepath.Join(recordsDir, "absent"), "-catalog", catalogDir, "-data", dataDir}, 2},
		{"broken catalog", []string{"-records", recordsDir, "-catalog", badCatalog, "-data", dataDir}, 2},
		{"missing catalog", []string{"-records", recordsDir, "-catalog", filepath.Join(catalogDir, "absent"), "-data", dataDir}, 2},
		{"broken scanned.json", []string{"-records", recordsDir, "-catalog", catalogDir, "-data", badData}, 2},
		{"push without the database", []string{"-records", recordsDir, "-catalog", catalogDir, "-data", dataDir, "-push"}, 2},
		{"prune without a push", []string{"-records", recordsDir, "-catalog", catalogDir, "-data", dataDir, "-prune"}, 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if got := run(c.args, &stdout, &stderr); got != c.want {
				t.Errorf("exit %d, want %d; stderr: %s", got, c.want, stderr.String())
			}
		})
	}
}

func TestRunStopsWhenTheOwnedCodesCannotBeRead(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("SUPABASE_URL", srv.URL)
	t.Setenv("SUPABASE_SERVICE_ROLE_KEY", "service-key")
	catalogDir, recordsDir, dataDir := setup(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-records", recordsDir, "-catalog", catalogDir, "-data", dataDir, "-push"}, &stdout, &stderr); code != 1 {
		t.Errorf("exit %d, want 1: %s", code, stderr.String())
	}
}
