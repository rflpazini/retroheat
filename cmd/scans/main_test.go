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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rflpazini/retroheat/internal/scanned"
)

// aCode is any run of digits as long as a barcode.
var aCode = regexp.MustCompile(`\d{12,14}`)

// noCodes fails when output names a barcode: the job runs in Actions, whose
// logs anyone can read, and barcodes live only in the database.
func noCodes(t *testing.T, outputs ...string) {
	t.Helper()
	for _, out := range outputs {
		if c := aCode.FindString(out); c != "" {
			t.Errorf("output names a code (%s):\n%s", c, out)
		}
	}
}

const scansCatalog = `platform: ps2
games:
  - id: silent-hill-2-ps2
    title: "Silent Hill 2"
    ebay: {query: "Silent Hill 2 PS2"}
`

func scansDirs(t *testing.T) (dataDir, catalogDir string) {
	t.Helper()
	dataDir, catalogDir = t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(catalogDir, "ps2.yaml"), []byte(scansCatalog), 0o600); err != nil {
		t.Fatal(err)
	}
	return dataDir, catalogDir
}

// noCredentials leaves the job without eBay or the queue.
func noCredentials(t *testing.T) {
	t.Helper()
	for _, k := range []string{"EBAY_CLIENT_ID", "EBAY_CLIENT_SECRET", "EBAY_BASE_URL", "SUPABASE_URL", "SUPABASE_SERVICE_ROLE_KEY"} {
		t.Setenv(k, "")
	}
}

// Every answer is kept in the database, so the job does not run without it.
func TestRunNeedsTheDatabase(t *testing.T) {
	noCredentials(t)
	dataDir, catalogDir := scansDirs(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-data", dataDir, "-catalog", catalogDir, "-codes", "2000000000015"}, &stdout, &stderr); code != 2 {
		t.Fatalf("exit %d, want 2: %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "SUPABASE_SERVICE_ROLE_KEY") {
		t.Errorf("stderr = %s", stderr.String())
	}
	noCodes(t, stdout.String(), stderr.String())
}

func TestRunWithNothingQueuedCallsNothing(t *testing.T) {
	wd := &world{}
	wd.serve(t, "")
	dataDir, catalogDir := scansDirs(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-data", dataDir, "-catalog", catalogDir}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "nothing to look up") || wd.lookups != 0 || len(wd.searched) != 0 {
		t.Errorf("stdout = %s; %d reads, eBay asked %v", stdout.String(), wd.lookups, wd.searched)
	}
	if _, err := os.Stat(filepath.Join(dataDir, scanned.FileName)); !os.IsNotExist(err) {
		t.Error("an empty run wrote the store")
	}
}

// world is the queue, the library's tables and eBay behind one server. The
// codes are made up (20…, shops' own numbering): the library knows …015 as a
// game the catalog lacks; eBay places …060 on a product and knows nothing of
// the rest.
type world struct {
	mu       sync.Mutex
	searched []string
	games    []map[string]any
	codes    []map[string]any
	misses   []map[string]any // what was in barcode_misses, then what was written
	lookups  int
	broken   bool   // library_codes reads fail, quoting a code
	noMisses bool   // barcode_misses reads fail, quoting a code
	refuse   bool   // library_games writes fail, quoting a code
	held     string // the library's PS2 games, as library_games answers
	heldRead int    // reads of library_games, each a page at a time
	heldFail bool   // reading library_games fails
	// ebayFails answers eBay's search for a code with this status.
	ebayFails map[string]int
}

func (wd *world) serve(t *testing.T, queue string) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/rest/v1/barcode_requests", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("offset") != "0" || queue == "" {
			fmt.Fprint(w, `[]`)
			return
		}
		fmt.Fprint(w, queue)
	})
	mux.HandleFunc("/rest/v1/library_codes", func(w http.ResponseWriter, r *http.Request) {
		wd.mu.Lock()
		defer wd.mu.Unlock()
		if wd.broken {
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `{"message":"timeout reading code 2000000000015"}`)
			return
		}
		if r.Method == http.MethodPost {
			var rows []map[string]any
			_ = json.NewDecoder(r.Body).Decode(&rows)
			wd.codes = append(wd.codes, rows...)
			w.WriteHeader(http.StatusCreated)
			return
		}
		wd.lookups++
		if r.URL.Query().Get("offset") == "0" && strings.Contains(r.URL.Query().Get("code"), "2000000000015") {
			fmt.Fprint(w, `[{"code":"2000000000015","game_id":"test-library-game-ps2","region":"NTSC-U","serial":null,"variant":null,"source":"redump","updated_at":"2026-12-01T00:00:00Z"}]`)
			return
		}
		fmt.Fprint(w, `[]`)
	})
	mux.HandleFunc("/rest/v1/barcode_misses", func(w http.ResponseWriter, r *http.Request) {
		wd.mu.Lock()
		defer wd.mu.Unlock()
		if wd.noMisses {
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `{"message":"timeout reading code 2000000000077"}`)
			return
		}
		if r.Method == http.MethodPost {
			var rows []map[string]any
			_ = json.NewDecoder(r.Body).Decode(&rows)
			wd.misses = append(wd.misses, rows...)
			w.WriteHeader(http.StatusCreated)
			return
		}
		var out []map[string]any
		for _, m := range wd.misses {
			if r.URL.Query().Get("offset") == "0" && strings.Contains(r.URL.Query().Get("code"), m["code"].(string)) {
				out = append(out, m)
			}
		}
		_ = json.NewEncoder(w).Encode(append([]map[string]any{}, out...))
	})
	mux.HandleFunc("/rest/v1/library_games", func(w http.ResponseWriter, r *http.Request) {
		wd.mu.Lock()
		defer wd.mu.Unlock()
		if r.Method == http.MethodGet {
			if r.URL.Query().Get("offset") == "0" {
				wd.heldRead++
			}
			switch {
			case wd.heldFail:
				w.WriteHeader(http.StatusServiceUnavailable)
				fmt.Fprint(w, `{"message":"unavailable"}`)
			case r.URL.Query().Get("platform") == "eq.ps2" && r.URL.Query().Get("offset") == "0" && wd.held != "":
				fmt.Fprint(w, wd.held)
			default:
				fmt.Fprint(w, `[]`)
			}
			return
		}
		if wd.refuse {
			w.WriteHeader(http.StatusConflict)
			fmt.Fprint(w, `{"message":"conflict on 2000000000060"}`)
			return
		}
		var rows []map[string]any
		_ = json.NewDecoder(r.Body).Decode(&rows)
		wd.games = append(wd.games, rows...)
		w.WriteHeader(http.StatusCreated)
	})
	mux.HandleFunc("/identity/v1/oauth2/token", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"access_token":"t","expires_in":7200}`)
	})
	mux.HandleFunc("/buy/browse/v1/item_summary/search", func(w http.ResponseWriter, r *http.Request) {
		wd.mu.Lock()
		gtin := r.URL.Query().Get("gtin")
		wd.searched = append(wd.searched, gtin)
		status := wd.ebayFails[gtin]
		wd.mu.Unlock()
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		if gtin == "2000000000060" {
			fmt.Fprint(w, `{"total":1,"itemSummaries":[{"itemId":"v1|1|0","title":"Okage Shadow King PS2","epid":"77"}]}`)
			return
		}
		fmt.Fprint(w, `{"total":0,"itemSummaries":[]}`)
	})
	mux.HandleFunc("/buy/browse/v1/item/", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"epid":"77","product":{"title":"Okage: Shadow King (Sony PlayStation 2, 2001)","gtins":["2000000000060"]}}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Setenv("SUPABASE_URL", srv.URL)
	t.Setenv("SUPABASE_SERVICE_ROLE_KEY", "key")
	t.Setenv("EBAY_CLIENT_ID", "id")
	t.Setenv("EBAY_CLIENT_SECRET", "secret")
	t.Setenv("EBAY_BASE_URL", srv.URL)
}

// fileNamesNoCode fails when the store names a barcode: the site publishes it.
func fileNamesNoCode(t *testing.T, dataDir string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dataDir, scanned.FileName))
	if err != nil {
		t.Fatal(err)
	}
	noCodes(t, string(data))
}

// A code the library knows costs no eBay call; what eBay teaches goes to the
// database, and scanned.json only gains the game eBay found, without its
// code. Nothing printed names a code.
func TestRunAsksTheDatabaseFirstAndRecordsEBaysAnswersThere(t *testing.T) {
	wd := &world{}
	wd.serve(t, `[{"code":"2000000000015","created_at":"2026-12-03T10:00:00Z"},{"code":"2000000000060","created_at":"2026-12-03T10:01:00Z"},{"code":"2000000000077","created_at":"2026-12-03T10:02:00Z"}]`)
	dataDir, catalogDir := scansDirs(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-data", dataDir, "-catalog", catalogDir}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if strings.Join(wd.searched, ",") != "2000000000060,2000000000077" {
		t.Errorf("eBay was asked about %v", wd.searched)
	}
	store, err := scanned.Read(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(store.Games) != 1 || store.Games[0].ID != "okage-shadow-king-ps2" {
		t.Errorf("store = %+v", store)
	}
	fileNamesNoCode(t, dataDir)
	if len(wd.games) != 1 || wd.games[0]["id"] != "okage-shadow-king-ps2" || wd.games[0]["platform"] != "ps2" || wd.games[0]["in_catalog"] != true {
		t.Errorf("games written = %v", wd.games)
	}
	if len(wd.codes) != 1 || wd.codes[0]["code"] != "2000000000060" || wd.codes[0]["game_id"] != "okage-shadow-king-ps2" || wd.codes[0]["source"] != "scan" {
		t.Errorf("codes written = %v", wd.codes)
	}
	if len(wd.misses) != 1 || wd.misses[0]["code"] != "2000000000077" || wd.misses[0]["checked"] != time.Now().UTC().Format(time.DateOnly) || wd.misses[0]["reason"] == nil {
		t.Errorf("misses written = %v", wd.misses)
	}
	if !strings.Contains(stdout.String(), "looked up 3 (1 in the library, no call): 0 matched, 2 added, 1 unresolved; 0 still queued") {
		t.Errorf("stdout = %s", stdout.String())
	}
	noCodes(t, stdout.String(), stderr.String())
}

// A box eBay names as a game only the library has takes that game's id, and
// only its code is written: the game's row stays the library's, and
// scanned.json gains nothing. A library game of another name holding the id
// eBay's name would get is left alone, and the box's game gets an id of its
// own. The library's games are read once a platform.
func TestRunFindsAGameOnlyTheLibraryHasAndMintsAroundOthers(t *testing.T) {
	for _, c := range []struct {
		name, held string
		games      int
		gameID     string
	}{
		{"the library's game", `[{"id":"okage-shadow-king-ps2","title":"Okage: Shadow King","platform":"ps2","region":"NTSC-U","year":2001,"in_catalog":false,"updated_at":"2026-12-01T00:00:00Z"}]`, 0, "okage-shadow-king-ps2"},
		{"another game on the id", `[{"id":"okage-shadow-king-ps2","title":"Shadow Hearts","platform":"ps2","region":"NTSC-U","year":2001,"in_catalog":false,"updated_at":"2026-12-01T00:00:00Z"}]`, 1, "okage-shadow-king-pal-ps2"},
	} {
		t.Run(c.name, func(t *testing.T) {
			wd := &world{held: c.held}
			wd.serve(t, `[{"code":"2000000000060","created_at":"2026-12-03T10:01:00Z"},{"code":"2000000000077","created_at":"2026-12-03T10:02:00Z"}]`)
			dataDir, catalogDir := scansDirs(t)
			var stdout, stderr bytes.Buffer
			if code := run([]string{"-data", dataDir, "-catalog", catalogDir}, &stdout, &stderr); code != 0 {
				t.Fatalf("exit %d: %s", code, stderr.String())
			}
			if len(wd.games) != c.games || (c.games == 1 && wd.games[0]["id"] != c.gameID) {
				t.Errorf("games written = %v", wd.games)
			}
			if len(wd.codes) != 1 || wd.codes[0]["game_id"] != c.gameID || wd.codes[0]["source"] != "scan" {
				t.Errorf("codes written = %v", wd.codes)
			}
			if wd.heldRead != 1 {
				t.Errorf("library_games read %d times, want once", wd.heldRead)
			}
			if store, _ := scanned.Read(dataDir); len(store.Games) != c.games || (c.games == 1 && store.Games[0].ID != c.gameID) {
				t.Errorf("scanned.json games = %+v", store.Games)
			}
			if !strings.Contains(stdout.String(), "looked up 2: 0 matched, 1 added, 1 unresolved; 0 still queued") {
				t.Errorf("stdout = %s", stdout.String())
			}
			noCodes(t, stdout.String(), stderr.String())
		})
	}
}

// Without the library's games no id is minted (it could be one a library
// game holds): the run stops, the box stays queued, and nothing is written.
func TestRunStopsWhenTheLibrarysGamesCannotBeRead(t *testing.T) {
	wd := &world{heldFail: true}
	wd.serve(t, `[{"code":"2000000000060","created_at":"2026-12-03T10:01:00Z"}]`)
	dataDir, catalogDir := scansDirs(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-data", dataDir, "-catalog", catalogDir}, &stdout, &stderr); code != 1 {
		t.Fatalf("exit %d, want 1: %s", code, stderr.String())
	}
	if len(wd.games)+len(wd.codes) != 0 {
		t.Errorf("wrote %v and %v", wd.games, wd.codes)
	}
	if !strings.Contains(stdout.String(), "1 still queued") || !strings.Contains(stderr.String(), "stopped early") || !strings.Contains(stderr.String(), "503") {
		t.Errorf("stdout = %s\nstderr = %s", stdout.String(), stderr.String())
	}
	noCodes(t, stdout.String(), stderr.String())
}

// A code eBay could not place lately waits; one it missed long ago is asked
// again. A run that only learns of misses leaves scanned.json alone.
func TestRunWaitsOutARecentMiss(t *testing.T) {
	wd := &world{misses: []map[string]any{
		{"code": "2000000000077", "checked": time.Now().UTC().AddDate(0, 0, -1).Format(time.DateOnly), "reason": "no product"},
		{"code": "2000000000084", "checked": "2026-01-01", "reason": "no product"},
	}}
	wd.serve(t, `[{"code":"2000000000077","created_at":"2026-12-03T10:00:00Z"},{"code":"2000000000084","created_at":"2026-12-03T10:01:00Z"}]`)
	dataDir, catalogDir := scansDirs(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-data", dataDir, "-catalog", catalogDir}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if strings.Join(wd.searched, ",") != "2000000000084" {
		t.Errorf("eBay was asked about %v", wd.searched)
	}
	if len(wd.misses) != 3 || wd.misses[2]["code"] != "2000000000084" {
		t.Errorf("misses = %v", wd.misses)
	}
	if _, err := os.Stat(filepath.Join(dataDir, scanned.FileName)); !os.IsNotExist(err) {
		t.Error("a run that added no game wrote the store")
	}
	if !strings.Contains(stdout.String(), "looked up 1: 0 matched, 0 added, 1 unresolved; 0 still queued") {
		t.Errorf("stdout = %s", stdout.String())
	}
	noCodes(t, stdout.String(), stderr.String())
}

// A code eBay does not answer for is a miss of the day, asked again
// tomorrow, so it cannot hold the head of the queue every run; it is stored
// even when a rate limit then stops the run.
func TestRunRecordsACodeEBayDidNotAnswerForEvenWhenItStopsEarly(t *testing.T) {
	wd := &world{ebayFails: map[string]int{"2000000000077": http.StatusInternalServerError, "2000000000084": http.StatusTooManyRequests}}
	wd.serve(t, `[{"code":"2000000000077","created_at":"2026-12-03T10:00:00Z"},{"code":"2000000000084","created_at":"2026-12-03T10:01:00Z"},{"code":"2000000000091","created_at":"2026-12-03T10:02:00Z"}]`)
	dataDir, catalogDir := scansDirs(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-data", dataDir, "-catalog", catalogDir}, &stdout, &stderr); code != 1 {
		t.Fatalf("exit %d, want 1 for the rate limit: %s", code, stderr.String())
	}
	if len(wd.misses) != 1 || wd.misses[0]["code"] != "2000000000077" || wd.misses[0]["reason"] != noAnswerReason || wd.misses[0]["checked"] != time.Now().UTC().Format(time.DateOnly) {
		t.Errorf("misses written = %v", wd.misses)
	}
	if !strings.Contains(stdout.String(), "1 codes eBay did not answer; asked again tomorrow") || !strings.Contains(stdout.String(), "2 still queued") {
		t.Errorf("stdout = %s", stdout.String())
	}
	noCodes(t, stdout.String(), stderr.String())
}

// Without the library's answers, eBay is not asked: it could spend calls on
// codes the library knows or missed lately, and the answers could not be
// stored anyway.
func TestRunStopsWhenTheDatabaseCannotBeRead(t *testing.T) {
	for _, wd := range []*world{{broken: true}, {noMisses: true}} {
		wd.serve(t, `[{"code":"2000000000060","created_at":"2026-12-03T10:00:00Z"}]`)
		dataDir, catalogDir := scansDirs(t)
		var stdout, stderr bytes.Buffer
		if code := run([]string{"-data", dataDir, "-catalog", catalogDir}, &stdout, &stderr); code != 1 {
			t.Fatalf("exit %d, want 1: %s", code, stderr.String())
		}
		if len(wd.searched) != 0 {
			t.Errorf("eBay was asked about %v", wd.searched)
		}
		if !strings.Contains(stderr.String(), "500") {
			t.Errorf("stderr = %s", stderr.String())
		}
		noCodes(t, stdout.String(), stderr.String())
	}
}

// The game eBay found is kept in scanned.json even when the database refuses
// it, and the failure is told without the code.
func TestRunKeepsTheFoundGameWhenTheDatabaseRefusesIt(t *testing.T) {
	wd := &world{refuse: true}
	wd.serve(t, `[{"code":"2000000000060","created_at":"2026-12-03T10:01:00Z"}]`)
	dataDir, catalogDir := scansDirs(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-data", dataDir, "-catalog", catalogDir}, &stdout, &stderr); code != 1 {
		t.Fatalf("exit %d, want 1: %s", code, stderr.String())
	}
	if store, _ := scanned.Read(dataDir); len(store.Games) != 1 {
		t.Errorf("eBay's find was lost: %+v", store)
	}
	if !strings.Contains(stderr.String(), "games not stored") || !strings.Contains(stderr.String(), "409") {
		t.Errorf("stderr = %s", stderr.String())
	}
	noCodes(t, stdout.String(), stderr.String())
}

func TestRunDryRunWritesNothing(t *testing.T) {
	wd := &world{}
	wd.serve(t, "")
	dataDir, catalogDir := scansDirs(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-data", dataDir, "-catalog", catalogDir, "-no-queue", "-dry-run", "-codes", "2000000000060,2000000000077"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(dataDir, scanned.FileName)); !os.IsNotExist(err) {
		t.Error("a dry run wrote the store")
	}
	if len(wd.games)+len(wd.codes)+len(wd.misses) != 0 {
		t.Error("a dry run wrote to the database")
	}
}

func TestRunRefusesWhatItCannotRead(t *testing.T) {
	(&world{}).serve(t, "")
	t.Setenv("EBAY_CLIENT_ID", "")
	dataDir, catalogDir := scansDirs(t)
	brokenData, brokenCatalog := t.TempDir(), t.TempDir()
	for path, content := range map[string]string{
		filepath.Join(brokenData, scanned.FileName): "{",
		filepath.Join(brokenCatalog, "ps2.yaml"):    "platform: ps2\ngames:\n  - id: Bad\n",
		filepath.Join(dataDir, "list.csv"):          "barcode\n2000000000077\n",
		filepath.Join(dataDir, "broken.csv"):        "\"unterminated\n",
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name string
		args []string
		want int
	}{
		{"unknown flag", []string{"-nope"}, 2},
		{"budget too small", []string{"-budget", "1"}, 2},
		{"broken catalog", []string{"-catalog", brokenCatalog}, 2},
		{"broken store", []string{"-data", brokenData, "-catalog", catalogDir}, 2},
		{"missing codes file", []string{"-data", dataDir, "-catalog", catalogDir, "-codes-file", filepath.Join(dataDir, "absent.csv")}, 2},
		{"broken codes file", []string{"-data", dataDir, "-catalog", catalogDir, "-codes-file", filepath.Join(dataDir, "broken.csv")}, 2},
		{"codes file without eBay", []string{"-data", dataDir, "-catalog", catalogDir, "-codes-file", filepath.Join(dataDir, "list.csv")}, 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if got := run(c.args, &stdout, &stderr); got != c.want {
				t.Errorf("exit %d, want %d: %s", got, c.want, stderr.String())
			}
		})
	}
}
