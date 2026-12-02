package fx_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rflpazini/retroheat/internal/fx"
)

// Tuesday 1 December 2026, the morning run.
var now = time.Date(2026, 12, 1, 9, 23, 0, 0, time.UTC)

func serve(t *testing.T, status int, file string) (*fx.PTAX, *http.Request) {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", file))
	if err != nil {
		t.Fatal(err)
	}
	var got http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = *r
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return &fx.PTAX{BaseURL: srv.URL, HTTP: srv.Client()}, &got
}

func TestPTAXTakesTheNewestSellingRate(t *testing.T) {
	t.Parallel()
	p, req := serve(t, http.StatusOK, "ptax_period.json")

	r, err := p.Latest(context.Background(), now)
	if err != nil {
		t.Fatal(err)
	}
	want := fx.Rate{USDBRL: 5.3417, Date: "2026-11-30", Source: fx.PTAXSource}
	if r != want {
		t.Errorf("rate = %+v, want %+v (the newest quote's selling side)", r, want)
	}

	// The window reaches back over a weekend and a holiday, in the
	// service's MM-DD-YYYY form.
	if !strings.Contains(req.URL.Path, "CotacaoDolarPeriodo(dataInicial=@dataInicial,dataFinalCotacao=@dataFinalCotacao)") {
		t.Errorf("path = %q", req.URL.Path)
	}
	q := req.URL.RawQuery
	for _, part := range []string{"@dataInicial='11-21-2026'", "@dataFinalCotacao='12-01-2026'", "$format=json"} {
		if !strings.Contains(q, part) {
			t.Errorf("query %q lacks %s", q, part)
		}
	}
}

func TestPTAXSaysWhenThereIsNoQuote(t *testing.T) {
	t.Parallel()
	p, _ := serve(t, http.StatusOK, "ptax_empty.json")
	if _, err := p.Latest(context.Background(), now); !errors.Is(err, fx.ErrNoRate) {
		t.Errorf("err = %v, want ErrNoRate", err)
	}
}

func TestPTAXReportsAServerError(t *testing.T) {
	t.Parallel()
	p, _ := serve(t, http.StatusServiceUnavailable, "ptax_empty.json")
	_, err := p.Latest(context.Background(), now)
	if err == nil || !strings.Contains(err.Error(), "503") {
		t.Errorf("err = %v, want the status named", err)
	}
}

func TestFixedIsTheSameEveryRun(t *testing.T) {
	t.Parallel()
	a, _ := fx.Fixed{USDBRL: 5.4}.Latest(context.Background(), now)
	b, _ := fx.Fixed{USDBRL: 5.4}.Latest(context.Background(), now.Add(12*time.Hour))
	if a != b || a.USDBRL != 5.4 || a.Date != "2026-12-01" {
		t.Errorf("fixed rates differ or are wrong: %+v, %+v", a, b)
	}
}
