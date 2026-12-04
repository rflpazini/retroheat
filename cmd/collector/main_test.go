package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rflpazini/retroheat/internal/catalog"
	"github.com/rflpazini/retroheat/internal/fx"
	"github.com/rflpazini/retroheat/internal/provider/ebay"
)

func TestPlanCallsFitsTheRunIntoTheQuotaLeft(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name                   string
		limit, remaining, need int
		wantAllowed            int
		wantProceed            bool
	}{
		{"plenty left", 2000, 5000, 1068, 2000, true},
		{"unlimited budget is capped at the quota", 0, 3000, 1068, 3000, true},
		{"less left than the budget caps the run", 2000, 900, 1068, 900, true},
		// 427 calls cannot price half of 1,068 games: the 8 October run spent
		// them, failed the health check and committed nothing.
		{"too little for a healthy run", 2000, 427, 1068, 0, false},
		{"nothing left", 2000, 0, 1068, 0, false},
		{"exactly half is healthy", 2000, 534, 1068, 534, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			allowed, proceed := planCalls(c.limit, c.remaining, c.need)
			if allowed != c.wantAllowed || proceed != c.wantProceed {
				t.Errorf("planCalls(%d, %d, %d) = %d, %v; want %d, %v",
					c.limit, c.remaining, c.need, allowed, proceed, c.wantAllowed, c.wantProceed)
			}
		})
	}
}

const testCatalog = `platform: ps2
games:
  - id: silent-hill-2-ps2
    title: "Silent Hill 2"
    ebay: {query: "Silent Hill 2 PS2"}
    barcodes: [{code: "000002000107"}]
`

// dirs is a catalog of one game and an empty data dir.
func dirs(t *testing.T) (dataDir, catalogDir string) {
	t.Helper()
	dataDir, catalogDir = t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(catalogDir, "ps2.yaml"), []byte(testCatalog), 0o600); err != nil {
		t.Fatal(err)
	}
	return dataDir, catalogDir
}

func TestRunCatalogOnlyRewritesTheCatalog(t *testing.T) {
	t.Parallel()
	dataDir, catalogDir := dirs(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-catalog-only", "-data", dataDir, "-catalog", catalogDir}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(dataDir, "catalog.json")); err != nil {
		t.Error(err)
	}
}

func TestRunWithSampleDataWritesTheBoards(t *testing.T) {
	t.Parallel()
	dataDir, catalogDir := dirs(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-fake", "-data", dataDir, "-catalog", catalogDir, "-v"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(dataDir, "meta.json")); err != nil {
		t.Error(err)
	}
}

func TestRunRefusesWhatItCannotRun(t *testing.T) {
	t.Parallel()
	dataDir, catalogDir := dirs(t)
	broken := t.TempDir()
	if err := os.WriteFile(filepath.Join(broken, "ps2.yaml"), []byte("platform: ps2\ngames:\n  - id: Bad\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		args []string
		want int
	}{
		{"unknown flag", []string{"-nope"}, 2},
		{"unknown platform", []string{"-fake", "-platforms", "ps9"}, 2},
		{"catalog-only with a broken catalog", []string{"-catalog-only", "-data", dataDir, "-catalog", broken}, 1},
		{"a run with a broken catalog", []string{"-fake", "-data", dataDir, "-catalog", broken}, 1},
		{"sample data cannot be audited", []string{"-fake", "-audit", "-data", dataDir, "-catalog", catalogDir}, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr bytes.Buffer
			if got := run(c.args, &stdout, &stderr); got != c.want {
				t.Errorf("exit %d, want %d: %s", got, c.want, stderr.String())
			}
		})
	}
}

// clearProviders leaves the run with no credentials of any kind.
func clearProviders(t *testing.T) {
	t.Helper()
	for _, k := range []string{"EBAY_CLIENT_ID", "EBAY_CLIENT_SECRET", "EBAY_BASE_URL", "PRICECHARTING_TOKEN", "SUPABASE_URL", "SUPABASE_SERVICE_ROLE_KEY", "GITHUB_ACTIONS"} {
		t.Setenv(k, "")
	}
}

func TestRunWithoutCredentialsSaysSo(t *testing.T) {
	clearProviders(t)
	dataDir, catalogDir := dirs(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-data", dataDir, "-catalog", catalogDir}, &stdout, &stderr); code != 2 {
		t.Errorf("exit %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "EBAY_CLIENT_ID") {
		t.Errorf("stderr = %s", stderr.String())
	}
}

// fakeEBay answers the token and quota calls; every search fails.
func fakeEBay(t *testing.T, remaining int) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/identity/v1/oauth2/token", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"access_token":"t","expires_in":7200}`)
	})
	mux.HandleFunc("/developer/analytics/v1_beta/rate_limit", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"rateLimits":[{"apiContext":"buy","apiName":"browse","resources":[{"name":"buy.browse","rates":[{"count":0,"limit":5000,"remaining":%d,"reset":"2026-12-04T08:00:00Z"}]}]}]}`, remaining)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "no", http.StatusInternalServerError) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	clearProviders(t)
	t.Setenv("EBAY_CLIENT_ID", "id")
	t.Setenv("EBAY_CLIENT_SECRET", "secret")
	t.Setenv("EBAY_BASE_URL", srv.URL)
}

func TestRunSkipsWhenTheQuotaCannotPriceHalfTheCatalog(t *testing.T) {
	fakeEBay(t, 0)
	t.Setenv("GITHUB_ACTIONS", "true")
	dataDir, catalogDir := dirs(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-data", dataDir, "-catalog", catalogDir, "-platforms", "ps2"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "::warning title=eBay quota too low::") {
		t.Errorf("stdout = %s", stdout.String())
	}
	if _, err := os.Stat(filepath.Join(dataDir, "meta.json")); !os.IsNotExist(err) {
		t.Error("a skipped run wrote data")
	}
}

func TestRunAuditPrintsEachGame(t *testing.T) {
	fakeEBay(t, 5000)
	_, catalogDir := dirs(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-audit", "-catalog", catalogDir, "-platforms", "ps2"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "silent-hill-2-ps2: ERROR") {
		t.Errorf("stdout = %s", stdout.String())
	}
	if code := run([]string{"-audit", "-catalog", filepath.Join(catalogDir, "absent")}, &stdout, &stderr); code != 1 {
		t.Errorf("an audit without a catalog: exit %d", code)
	}
}

type quotaFunc func() (ebay.Quota, error)

func (f quotaFunc) Quota(context.Context) (ebay.Quota, error) { return f() }

func TestCheckQuotaCapsSkipsOrCarriesOn(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "")
	_, catalogDir := dirs(t)
	log := slog.New(slog.DiscardHandler)
	ctx := context.Background()
	var out bytes.Buffer
	plenty := quotaFunc(func() (ebay.Quota, error) { return ebay.Quota{Limit: 5000, Remaining: 900}, nil })
	if limit, ok := checkQuota(ctx, log, &out, plenty, catalogDir, nil, 2000); !ok || limit != 900 {
		t.Errorf("capped: %d, %v", limit, ok)
	}
	unreadable := quotaFunc(func() (ebay.Quota, error) { return ebay.Quota{}, errors.New("down") })
	if limit, ok := checkQuota(ctx, log, &out, unreadable, catalogDir, nil, 2000); !ok || limit != 2000 {
		t.Errorf("unreadable quota: %d, %v", limit, ok)
	}
	if limit, ok := checkQuota(ctx, log, &out, plenty, filepath.Join(catalogDir, "absent"), nil, 2000); !ok || limit != 2000 {
		t.Errorf("unreadable catalog: %d, %v", limit, ok)
	}
	empty := quotaFunc(func() (ebay.Quota, error) { return ebay.Quota{Limit: 5000}, nil })
	if _, ok := checkQuota(ctx, log, &out, empty, catalogDir, []catalog.Platform{catalog.PS2}, 2000); ok {
		t.Error("an empty quota must skip the run")
	}
}

func TestProvidersAndStoresFollowTheEnvironment(t *testing.T) {
	clearProviders(t)
	t.Setenv("PRICECHARTING_TOKEN", "token")
	if p, err := selectProvider(false, time.Now()); err != nil || p.Name() != "pricecharting" {
		t.Errorf("provider = %v, %v", p, err)
	}
	if selectMirror() != nil || counterOf(nil) != nil || libraryOf(nil) != nil {
		t.Error("no Supabase without its credentials")
	}
	t.Setenv("SUPABASE_URL", "https://example.supabase.co")
	t.Setenv("SUPABASE_SERVICE_ROLE_KEY", "key")
	if m := selectMirror(); m == nil || counterOf(m) == nil || libraryOf(m) == nil {
		t.Error("the Supabase copy, counter and library follow its credentials")
	}
	if _, ok := selectFX(false).(*fx.PTAX); !ok {
		t.Error("a live run converts with the PTAX")
	}
}
