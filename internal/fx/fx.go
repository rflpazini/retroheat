// Package fx reads the day's dollar rate in reais, so a shelf in Brazil can
// read its asking prices in the money it pays with. The rate is a
// conversion, not a price: the boards stay in dollars, the currency eBay's
// listings are in, and the site multiplies at display time.
package fx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"
)

// Rate is one dollar in reais on a given day, and who said so.
type Rate struct {
	USDBRL float64 `json:"usd_brl"`
	// Date is the day of the quote, YYYY-MM-DD. On a weekend or a Brazilian
	// holiday it is the last business day before the run.
	Date   string `json:"date"`
	Source string `json:"source"`
}

// Source answers with the most recent rate as of now.
type Source interface {
	Latest(ctx context.Context, now time.Time) (Rate, error)
}

// PTAXSource is what the site credits for a live rate.
const PTAXSource = "Banco Central do Brasil, PTAX (selling rate)"

// DefaultPTAXURL is the Banco Central's open data service. It needs no key.
const DefaultPTAXURL = "https://olinda.bcb.gov.br"

// lookback is how far back the query reaches. The PTAX is published on
// business days only, so a run on a Monday after a long holiday weekend still
// needs to see the Thursday before it.
const lookback = 10 * 24 * time.Hour

// PTAX reads the Banco Central's PTAX, the official reference rate Brazilian
// banks and the Receita Federal use. The selling rate is the one a buyer of
// dollars pays, which is the side a collector importing a game is on.
type PTAX struct {
	BaseURL string
	HTTP    *http.Client
}

func NewPTAX() *PTAX {
	return &PTAX{BaseURL: DefaultPTAXURL, HTTP: &http.Client{Timeout: 20 * time.Second}}
}

type ptaxQuote struct {
	Venda float64 `json:"cotacaoVenda"`
	// "2026-12-01 13:09:28.716": Brasília time, no zone in the string.
	When string `json:"dataHoraCotacao"`
}

type ptaxResponse struct {
	Value []ptaxQuote `json:"value"`
}

// ErrNoRate means the service answered with no quote in the window.
var ErrNoRate = errors.New("no PTAX quote in the last ten days")

func (p *PTAX) Latest(ctx context.Context, now time.Time) (Rate, error) {
	// The service takes dates as MM-DD-YYYY inside OData parameter aliases,
	// quotes included; the path's parentheses and at-signs are literal.
	from := now.Add(-lookback).UTC().Format("01-02-2006")
	to := now.UTC().Format("01-02-2006")
	url := strings.TrimRight(p.BaseURL, "/") +
		"/olinda/servico/PTAX/versao/v1/odata/CotacaoDolarPeriodo(dataInicial=@dataInicial,dataFinalCotacao=@dataFinalCotacao)" +
		"?@dataInicial='" + from + "'&@dataFinalCotacao='" + to + "'&$format=json&$select=cotacaoVenda,dataHoraCotacao"

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return Rate{}, err
	}
	req.Header.Set("Accept", "application/json")
	client := p.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return Rate{}, fmt.Errorf("ptax: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return Rate{}, fmt.Errorf("ptax: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var r ptaxResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&r); err != nil {
		return Rate{}, fmt.Errorf("ptax: decode: %w", err)
	}
	return newest(r)
}

// newest picks the latest quote in the window. The service lists them in
// order, but the pick does not depend on it.
func newest(r ptaxResponse) (Rate, error) {
	quotes := slices.DeleteFunc(slices.Clone(r.Value), func(q ptaxQuote) bool {
		return q.Venda <= 0 || len(q.When) < len(time.DateOnly)
	})
	if len(quotes) == 0 {
		return Rate{}, ErrNoRate
	}
	best := quotes[0]
	for _, q := range quotes[1:] {
		if q.When > best.When {
			best = q
		}
	}
	day := best.When[:len(time.DateOnly)]
	if _, err := time.Parse(time.DateOnly, day); err != nil {
		return Rate{}, fmt.Errorf("ptax: unreadable quote time %q", best.When)
	}
	return Rate{USDBRL: round4(best.Venda), Date: day, Source: PTAXSource}, nil
}

// Fixed is a rate that never changes, for sample data: a fresh checkout's
// site shows reais without a network call, and two runs write the same bytes.
type Fixed struct{ USDBRL float64 }

func (f Fixed) Latest(_ context.Context, now time.Time) (Rate, error) {
	return Rate{USDBRL: round4(f.USDBRL), Date: now.UTC().Format(time.DateOnly), Source: "fixed rate (sample data)"}, nil
}

func round4(f float64) float64 { return math.Round(f*10000) / 10000 }
