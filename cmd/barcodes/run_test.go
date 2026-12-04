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
)

// The catalog lists no code: they live in the database. Its games are PAL
// so the made-up codes (20…, shops' own numbering, read as PAL boxes) are
// boxes of their region.
const runCatalog = `platform: ps2
games:
  - id: silent-hill-2-ps2
    title: "Silent Hill 2"
    region: PAL
    ebay: {query: "Silent Hill 2 PS2"}
  - id: god-hand-ps2
    title: "God Hand"
    region: PAL
    ebay: {query: "God Hand PS2"}
`

// aCode is any run of digits as long as a barcode.
var aCode = regexp.MustCompile(`\d{12,14}`)

// noCodes fails when output names a barcode: barcodes live only in the
// database, and whatever a command prints can end up in a log.
func noCodes(t *testing.T, outputs ...string) {
	t.Helper()
	for _, out := range outputs {
		if c := aCode.FindString(out); c != "" {
			t.Errorf("output names a code (%s):\n%s", c, out)
		}
	}
}

// world is eBay and the library's tables behind one server. The database
// starts with God Hand's code from the catalog, with the box it is on, and
// Redump's record of the Silent Hill 2 box the harvest will find, which this
// command does not look after but must not strip.
type world struct {
	mu       sync.Mutex
	codes    []map[string]any // library_codes as it stands
	reports  string           // barcode_reports, as JSON
	upserted []map[string]any
	games    []map[string]any
	deleted  []string // the filters of each delete
	searches []string
	readFail bool // library_codes reads fail, quoting a code
	refuse   bool // library_codes writes fail, quoting a code
	search   int  // a status every keyword search answers, when set
	left     int  // Browse calls left today
}

func newWorld() *world {
	return &world{
		codes: []map[string]any{
			{"code": "2000000000022", "game_id": "god-hand-ps2", "region": "PAL", "serial": "SLES-54321", "variant": nil, "source": "catalog", "updated_at": "2026-12-01T00:00:00Z"},
			{"code": "2000000000015", "game_id": "silent-hill-2-ps2", "region": "PAL", "serial": "SLES-50382", "variant": nil, "source": "redump", "updated_at": "2026-12-01T00:00:00Z"},
		},
		reports: `[]`,
	}
}

func listings(title, epid string, n int) string {
	var items []string
	for i := range n {
		items = append(items, fmt.Sprintf(`{"itemId":"v1|%s%d|0","title":"%s PS2 Complete CIB","epid":"%s","price":{"value":"30.00","currency":"USD"}}`, epid, i, title, epid))
	}
	return fmt.Sprintf(`{"total":%d,"itemSummaries":[%s]}`, n, strings.Join(items, ","))
}

func (wd *world) serve(t *testing.T) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/rest/v1/library_codes", func(w http.ResponseWriter, r *http.Request) {
		wd.mu.Lock()
		defer wd.mu.Unlock()
		switch r.Method {
		case http.MethodGet:
			if wd.readFail {
				w.WriteHeader(http.StatusInternalServerError)
				fmt.Fprint(w, `{"message":"timeout near code 2000000000022"}`)
				return
			}
			out := []map[string]any{}
			if r.URL.Query().Get("offset") == "0" {
				sources, codes := r.URL.Query().Get("source"), r.URL.Query().Get("code")
				for _, c := range wd.codes {
					if (sources == "" || strings.Contains(sources, c["source"].(string))) && (codes == "" || strings.Contains(codes, c["code"].(string))) {
						out = append(out, c)
					}
				}
			}
			_ = json.NewEncoder(w).Encode(out)
		case http.MethodPost:
			if wd.refuse {
				w.WriteHeader(http.StatusConflict)
				fmt.Fprint(w, `{"message":"duplicate key","details":"Key (code)=(2000000000015) already exists."}`)
				return
			}
			var rows []map[string]any
			_ = json.NewDecoder(r.Body).Decode(&rows)
			wd.upserted = append(wd.upserted, rows...)
			w.WriteHeader(http.StatusCreated)
		case http.MethodDelete:
			wd.deleted = append(wd.deleted, r.URL.Query().Get("code")+" "+r.URL.Query().Get("source"))
			w.WriteHeader(http.StatusNoContent)
		}
	})
	mux.HandleFunc("/rest/v1/library_games", func(w http.ResponseWriter, r *http.Request) {
		wd.mu.Lock()
		defer wd.mu.Unlock()
		var rows []map[string]any
		_ = json.NewDecoder(r.Body).Decode(&rows)
		wd.games = append(wd.games, rows...)
		w.WriteHeader(http.StatusCreated)
	})
	mux.HandleFunc("/rest/v1/barcode_reports", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("offset") != "0" {
			fmt.Fprint(w, `[]`)
			return
		}
		fmt.Fprint(w, wd.reports)
	})
	mux.HandleFunc("/identity/v1/oauth2/token", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"access_token":"t","expires_in":7200}`)
	})
	mux.HandleFunc("/buy/browse/v1/item_summary/search", func(w http.ResponseWriter, r *http.Request) {
		wd.mu.Lock()
		q, gtin := r.URL.Query().Get("q"), r.URL.Query().Get("gtin")
		wd.searches = append(wd.searches, q+gtin)
		wd.mu.Unlock()
		if wd.search != 0 && q != "" {
			w.WriteHeader(wd.search)
			return
		}
		switch {
		case gtin == "2000000000046":
			fmt.Fprint(w, listings("Silent Hill 2", "77", 2))
		case gtin != "":
			fmt.Fprint(w, `{"total":0,"itemSummaries":[]}`)
		case strings.Contains(q, "Silent Hill 2"):
			fmt.Fprint(w, listings("Silent Hill 2", "77", 3))
		case strings.Contains(q, "God Hand"):
			fmt.Fprint(w, listings("God Hand", "88", 3))
		default:
			fmt.Fprint(w, `{"total":0,"itemSummaries":[]}`)
		}
	})
	mux.HandleFunc("/developer/analytics/v1_beta/rate_limit/", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"rateLimits":[{"apiName":"Browse","resources":[{"name":"buy.browse","rates":[{"remaining":%d,"reset":"2026-12-04T08:00:00Z"}]}]}]}`, wd.left)
	})
	mux.HandleFunc("/buy/browse/v1/item/", func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "|77") {
			fmt.Fprint(w, `{"epid":"77","product":{"title":"Silent Hill 2 (Sony PlayStation 2, 2001)","gtins":["2000000000015"]}}`)
			return
		}
		fmt.Fprint(w, `{"epid":"88","product":{"title":"God Hand (Sony PlayStation 2, 2006)","gtins":["2000000000022","2000000000053"]}}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Setenv("SUPABASE_URL", srv.URL)
	t.Setenv("SUPABASE_SERVICE_ROLE_KEY", "key")
	t.Setenv("EBAY_CLIENT_ID", "id")
	t.Setenv("EBAY_CLIENT_SECRET", "secret")
	t.Setenv("EBAY_BASE_URL", srv.URL)
}

func runDirs(t *testing.T) (catalogDir, cache string) {
	t.Helper()
	catalogDir = t.TempDir()
	if err := os.WriteFile(filepath.Join(catalogDir, "ps2.yaml"), []byte(runCatalog), 0o600); err != nil {
		t.Fatal(err)
	}
	return catalogDir, filepath.Join(t.TempDir(), "barcodes.json")
}

func byCode(rows []map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, r := range rows {
		out[r["code"].(string)] = r
	}
	return out
}

// The catalog's codes live in the database, so the command does not run
// without it.
func TestRunNeedsTheDatabase(t *testing.T) {
	for _, k := range []string{"SUPABASE_URL", "SUPABASE_SERVICE_ROLE_KEY"} {
		t.Setenv(k, "")
	}
	catalogDir, cache := runDirs(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-catalog", catalogDir, "-cache", cache, "-budget", "40"}, &stdout, &stderr); code != 2 {
		t.Fatalf("exit %d, want 2: %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "SUPABASE_SERVICE_ROLE_KEY") {
		t.Errorf("stderr = %s", stderr.String())
	}
}

// A harvest asks eBay only about entries the database has no code for, and
// stores what it finds there, as the catalog's, with the entry's game row
// first. Nothing printed names a code, not even with -v.
func TestRunHarvestsIntoTheDatabase(t *testing.T) {
	wd := newWorld()
	wd.serve(t)
	catalogDir, cache := runDirs(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-catalog", catalogDir, "-cache", cache, "-budget", "40", "-v"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if len(wd.searches) != 1 || !strings.Contains(wd.searches[0], "Silent Hill 2") {
		t.Errorf("eBay was searched for %v, want only the entry without a code", wd.searches)
	}
	if len(wd.games) != 1 || wd.games[0]["id"] != "silent-hill-2-ps2" || wd.games[0]["in_catalog"] != true {
		t.Errorf("games = %v", wd.games)
	}
	// Redump knew the box: the harvest makes it the catalog's and keeps the
	// region and serial printed on it.
	got := byCode(wd.upserted)
	if c := got["2000000000015"]; len(got) != 1 || c["game_id"] != "silent-hill-2-ps2" || c["source"] != "catalog" || c["serial"] != "SLES-50382" || c["region"] != "PAL" {
		t.Errorf("codes = %v", wd.upserted)
	}
	if len(wd.deleted) != 0 {
		t.Errorf("a harvest deleted %v", wd.deleted)
	}
	if !strings.Contains(stdout.String(), "stored 1 codes for 1 entries; removed 0") || !strings.Contains(stdout.String(), "silent-hill-2-ps2") {
		t.Errorf("stdout = %s", stdout.String())
	}
	noCodes(t, stdout.String(), stderr.String())
}

// Asked again, an entry keeps the code it had, with its source and the box
// it is on, and gains the new one.
func TestRunForceKeepsWhatAnEntryHadAndItsBox(t *testing.T) {
	wd := newWorld()
	wd.serve(t)
	catalogDir, cache := runDirs(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-catalog", catalogDir, "-cache", cache, "-budget", "40", "-force", "-only", "god-hand-ps2"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	got := byCode(wd.upserted)
	if c := got["2000000000022"]; c == nil || c["source"] != "catalog" || c["serial"] != "SLES-54321" || c["region"] != "PAL" {
		t.Errorf("the code it had = %v", c)
	}
	if c := got["2000000000053"]; c == nil || c["game_id"] != "god-hand-ps2" || c["source"] != "catalog" {
		t.Errorf("the new code = %v", c)
	}
	noCodes(t, stdout.String(), stderr.String())
}

func TestRunDryRunWritesNothing(t *testing.T) {
	wd := newWorld()
	wd.serve(t)
	catalogDir, cache := runDirs(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-catalog", catalogDir, "-cache", cache, "-budget", "40", "-dry-run"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if len(wd.upserted)+len(wd.games)+len(wd.deleted) != 0 {
		t.Errorf("a dry run wrote: %v %v %v", wd.games, wd.upserted, wd.deleted)
	}
}

// -rejudge takes out a code no remembered product vouches for any more,
// from the catalog's and the reports' codes only, with no eBay call.
func TestRunRejudgeRemovesWhatNoProductVouchesFor(t *testing.T) {
	wd := newWorld()
	wd.serve(t)
	t.Setenv("EBAY_CLIENT_ID", "")
	catalogDir, cache := runDirs(t)
	remembered := `{"schema":1,"games":{},"products":{"99":{"epid":"99","title":"Okami (Sony PlayStation 2, 2006)","gtins":["2000000000022"]}}}`
	if err := os.WriteFile(cache, []byte(remembered), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-catalog", catalogDir, "-cache", cache, "-rejudge"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if len(wd.deleted) != 1 || wd.deleted[0] != "in.(2000000000022) in.(catalog,report)" {
		t.Errorf("deleted %v", wd.deleted)
	}
	if len(wd.searches) != 0 {
		t.Errorf("eBay was asked %v", wd.searches)
	}
	if !strings.Contains(stdout.String(), "1 codes dropped from 1 entries") {
		t.Errorf("stdout = %s", stdout.String())
	}
	noCodes(t, stdout.String(), stderr.String())
}

// -reports checks the pairings people made against eBay and stores the ones
// that hold, as a report's; a pairing with a code the catalog has is noted.
func TestRunReportsChecksPairingsAndStoresThem(t *testing.T) {
	wd := newWorld()
	wd.reports = `[{"code":"2000000000046","game_id":"silent-hill-2-ps2","user_id":"u1"},{"code":"2000000000022","game_id":"silent-hill-2-ps2","user_id":"u2"}]`
	wd.serve(t)
	catalogDir, cache := runDirs(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-catalog", catalogDir, "-cache", cache, "-budget", "10", "-reports"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	got := byCode(wd.upserted)
	if c := got["2000000000046"]; len(got) != 1 || c["game_id"] != "silent-hill-2-ps2" || c["source"] != "report" {
		t.Errorf("codes = %v", wd.upserted)
	}
	if !strings.Contains(stdout.String(), "2 pairings from people, 1 codes confirmed") || !strings.Contains(stdout.String(), "belongs to god-hand-ps2") {
		t.Errorf("stdout = %s", stdout.String())
	}
	noCodes(t, stdout.String(), stderr.String())
}

// A pairing never takes a code a scan gives another game (a scan outranks a
// report), and costs no call; one a public source gives another game is
// checked and, confirmed, becomes the report's.
func TestRunReportsLeaveAScansCodeAndCorrectAPublicOne(t *testing.T) {
	wd := newWorld()
	wd.codes = append(wd.codes,
		map[string]any{"code": "2000000000060", "game_id": "okage-shadow-king-ps2", "region": nil, "serial": nil, "variant": nil, "source": "scan", "updated_at": "2026-12-01T00:00:00Z"},
		map[string]any{"code": "2000000000046", "game_id": "okage-shadow-king-ps2", "region": "NTSC-U", "serial": nil, "variant": nil, "source": "vgcollect", "updated_at": "2026-12-01T00:00:00Z"},
	)
	wd.reports = `[{"code":"2000000000060","game_id":"silent-hill-2-ps2","user_id":"u1"},{"code":"2000000000046","game_id":"silent-hill-2-ps2","user_id":"u2"}]`
	wd.serve(t)
	catalogDir, cache := runDirs(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-catalog", catalogDir, "-cache", cache, "-budget", "10", "-reports"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	got := byCode(wd.upserted)
	if _, taken := got["2000000000060"]; taken {
		t.Errorf("a report took the scan's code: %v", got["2000000000060"])
	}
	if c := got["2000000000046"]; c == nil || c["game_id"] != "silent-hill-2-ps2" || c["source"] != "report" {
		t.Errorf("the public source's code = %v, want the report's", c)
	}
	for _, s := range wd.searches {
		if strings.Contains(s, "2000000000060") {
			t.Error("eBay was asked about a code a scan owns")
		}
	}
	if !strings.Contains(stdout.String(), "belongs to okage-shadow-king-ps2") {
		t.Errorf("stdout = %s", stdout.String())
	}
	noCodes(t, stdout.String(), stderr.String())
}

func TestRunFailsWithoutNamingACode(t *testing.T) {
	broken := t.TempDir()
	if err := os.WriteFile(filepath.Join(broken, "ps2.yaml"), []byte("platform: ps2\ngames:\n  - id: Bad\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name  string
		setup func(*world)
		args  []string
		want  int
	}{
		{"unknown flag", nil, []string{"-nope"}, 2},
		{"negative budget", nil, []string{"-budget", "-1"}, 2},
		{"broken catalog", nil, []string{"-catalog", broken}, 2},
		{"unknown entry", nil, []string{"-only", "no-such-game-ps2"}, 2},
		{"codes unreadable", func(wd *world) { wd.readFail = true }, nil, 1},
		{"codes refused", func(wd *world) { wd.refuse = true }, nil, 1},
		{"reports refused", func(wd *world) {
			wd.refuse = true
			wd.reports = `[{"code":"2000000000046","game_id":"silent-hill-2-ps2","user_id":"u1"}]`
		}, []string{"-reports"}, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wd := newWorld()
			if c.setup != nil {
				c.setup(wd)
			}
			wd.serve(t)
			catalogDir, cache := runDirs(t)
			var stdout, stderr bytes.Buffer
			args := append([]string{"-catalog", catalogDir, "-cache", cache, "-budget", "40"}, c.args...)
			if got := run(args, &stdout, &stderr); got != c.want {
				t.Errorf("exit %d, want %d: %s", got, c.want, stderr.String())
			}
			noCodes(t, stdout.String(), stderr.String())
		})
	}
}

// What a run learned is remembered: run again, it asks eBay nothing new and
// stores the same codes. -limit asks about at most that many entries.
func TestRunRemembersWhatItLearned(t *testing.T) {
	wd := newWorld()
	wd.serve(t)
	catalogDir, cache := runDirs(t)
	for range 2 {
		var stdout, stderr bytes.Buffer
		if code := run([]string{"-catalog", catalogDir, "-cache", cache, "-budget", "40"}, &stdout, &stderr); code != 0 {
			t.Fatalf("exit %d: %s", code, stderr.String())
		}
	}
	if len(wd.searches) != 1 {
		t.Errorf("eBay was searched %d times, want once: %v", len(wd.searches), wd.searches)
	}
	if got := byCode(wd.upserted); len(wd.upserted) != 2 || got["2000000000015"]["game_id"] != "silent-hill-2-ps2" {
		t.Errorf("codes = %v", wd.upserted)
	}

	wd.searches = nil
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-catalog", catalogDir, "-cache", filepath.Join(t.TempDir(), "c.json"), "-budget", "40", "-force", "-limit", "1"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if len(wd.searches) != 1 {
		t.Errorf("-limit 1 searched %v", wd.searches)
	}
}

// A run stops between games when the day's share is spent or eBay rate
// limits, keeps what it found, and says to carry on later; a game eBay
// fails for is asked again next run.
func TestRunStopsWhenEBaySaysSo(t *testing.T) {
	cases := []struct {
		name   string
		search int
		budget string
		want   string
	}{
		{"budget", 0, "1", "the day's share is spent"},
		{"rate limit", http.StatusTooManyRequests, "40", "eBay is rate limiting"},
		{"server error", http.StatusInternalServerError, "40", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wd := newWorld()
			wd.search = c.search
			wd.serve(t)
			catalogDir, cache := runDirs(t)
			var stdout, stderr bytes.Buffer
			if code := run([]string{"-catalog", catalogDir, "-cache", cache, "-budget", c.budget, "-force"}, &stdout, &stderr); code != 0 {
				t.Fatalf("exit %d: %s", code, stderr.String())
			}
			if !strings.Contains(stdout.String(), c.want) {
				t.Errorf("stdout = %s", stdout.String())
			}
			if c.search == http.StatusInternalServerError && !strings.Contains(stderr.String(), "asked again next run") {
				t.Errorf("stderr = %s", stderr.String())
			}
			noCodes(t, stdout.String(), stderr.String())
		})
	}
}

// With no -budget the run spends what eBay says is left today, less what
// it keeps for the collector, and does not start when nothing would be left.
func TestRunSpendsWhatIsLeftToday(t *testing.T) {
	for _, c := range []struct {
		left int
		want int
		says string
	}{
		{40, 0, "40 calls left today, 10 kept for the collector, spending at most 30"},
		{5, 1, "5 Browse calls left today and the collector needs 10"},
	} {
		wd := newWorld()
		wd.left = c.left
		wd.serve(t)
		catalogDir, cache := runDirs(t)
		var stdout, stderr bytes.Buffer
		if code := run([]string{"-catalog", catalogDir, "-cache", cache, "-reserve", "10"}, &stdout, &stderr); code != c.want {
			t.Fatalf("exit %d, want %d: %s", code, c.want, stderr.String())
		}
		if !strings.Contains(stderr.String(), c.says) {
			t.Errorf("stderr = %s", stderr.String())
		}
	}
}

// -rejudge -dry-run says what it would drop and writes nothing.
func TestRunRejudgeDryRunWritesNothing(t *testing.T) {
	wd := newWorld()
	wd.serve(t)
	catalogDir, cache := runDirs(t)
	remembered := `{"schema":1,"games":{},"products":{"99":{"epid":"99","title":"Okami (Sony PlayStation 2, 2006)","gtins":["2000000000022"]}}}`
	if err := os.WriteFile(cache, []byte(remembered), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-catalog", catalogDir, "-cache", cache, "-rejudge", "-dry-run"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if len(wd.deleted)+len(wd.games) != 0 || !strings.Contains(stdout.String(), "1 codes dropped from 1 entries") {
		t.Errorf("deleted %v; stdout = %s", wd.deleted, stdout.String())
	}
	noCodes(t, stdout.String(), stderr.String())
}

// Without eBay's keys only -rejudge can run.
func TestRunWithoutEBayAsksForItsKeys(t *testing.T) {
	wd := newWorld()
	wd.serve(t)
	t.Setenv("EBAY_CLIENT_SECRET", "")
	catalogDir, cache := runDirs(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-catalog", catalogDir, "-cache", cache}, &stdout, &stderr); code != 2 {
		t.Fatalf("exit %d, want 2: %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "EBAY_CLIENT_ID") {
		t.Errorf("stderr = %s", stderr.String())
	}
}
