// Command scans looks up the barcodes people scanned that the catalog did not
// know, and records what each one is in data/scanned.json: a box of a game
// the catalog has, a game it lacks (added as a shelf-only entry priced by the
// code), or a code eBay cannot place, with the reason. The collector serves
// what it finds on its next run, so a box scanned today scans to its game
// for everyone from then on, without anyone's phone ever calling eBay.
//
// The codes come from the scanner's lookup queue in Supabase (read with the
// service role), from -codes, or from -codes-file, which takes Price check's
// downloaded list or any file with one code per line.
package main

import (
	"context"
	"encoding/csv"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/rflpazini/retroheat/internal/catalog"
	"github.com/rflpazini/retroheat/internal/mirror"
	"github.com/rflpazini/retroheat/internal/provider/ebay"
	"github.com/rflpazini/retroheat/internal/scanned"
)

func main() { os.Exit(run()) }

func run() int {
	var (
		dataDir    = flag.String("data", "./data", "directory holding scanned.json and the collector output")
		catalogDir = flag.String("catalog", "./catalog", "directory holding the curated catalog")
		codesFlag  = flag.String("codes", "", "comma-separated barcodes to look up, besides the queue")
		codesFile  = flag.String("codes-file", "", "a file of barcodes: Price check's CSV (its barcode column) or one code per line")
		budgetN    = flag.Int("budget", 120, "most Browse calls to spend; each code costs up to 2")
		retryDays  = flag.Int("retry-days", 30, "days before an unresolved code is asked about again")
		noQueue    = flag.Bool("no-queue", false, "skip the Supabase queue even when its credentials are set")
		dryRun     = flag.Bool("dry-run", false, "look the codes up and report, but do not write scanned.json")
	)
	flag.Parse()
	if *budgetN < callsPerCode || *retryDays < 1 {
		fmt.Fprintf(os.Stderr, "scans: -budget must be at least %d and -retry-days at least 1\n", callsPerCode)
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	games, err := catalog.Load(*catalogDir)
	if err == nil {
		err = catalog.Validate(games)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "scans: catalog:", err)
		return 2
	}
	store, err := scanned.Read(*dataDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "scans:", err)
		return 2
	}

	var asked []string
	if url, key := os.Getenv("SUPABASE_URL"), os.Getenv("SUPABASE_SERVICE_ROLE_KEY"); url != "" && key != "" && !*noQueue {
		reqs, err := mirror.NewSupabase(url, key).BarcodeRequests(ctx)
		if err != nil {
			// The queue is one source; codes passed by hand still go ahead.
			fmt.Fprintln(os.Stderr, "scans: lookup queue not read:", err)
		}
		for _, r := range reqs {
			asked = append(asked, r.Code)
		}
	}
	if *codesFile != "" {
		codes, err := readCodes(*codesFile)
		if err != nil {
			fmt.Fprintln(os.Stderr, "scans:", err)
			return 2
		}
		asked = append(asked, codes...)
	}
	for _, c := range strings.Split(*codesFlag, ",") {
		if c = strings.TrimSpace(c); c != "" {
			asked = append(asked, c)
		}
	}

	now := time.Now().UTC()
	todo := queue(asked, scanned.Merge(games, store), store, now, time.Duration(*retryDays)*24*time.Hour)
	if len(todo) == 0 {
		fmt.Println("nothing to look up")
		return 0
	}

	id, secret := os.Getenv("EBAY_CLIENT_ID"), os.Getenv("EBAY_CLIENT_SECRET")
	if id == "" || secret == "" {
		fmt.Fprintf(os.Stderr, "scans: %d codes to look up; set EBAY_CLIENT_ID and EBAY_CLIENT_SECRET\n", len(todo))
		return 2
	}
	var opts []ebay.Option
	if base := os.Getenv("EBAY_BASE_URL"); base != "" {
		opts = append(opts, ebay.WithBaseURL(base))
	}
	client := ebay.New(id, secret, opts...)

	done, waiting, lookErr := lookup(ctx, client, &store, games, todo, *budgetN, now.Format(time.DateOnly))
	for _, line := range summary(done, waiting) {
		fmt.Println(line)
	}
	if !*dryRun && len(done) > 0 {
		store.AsOf = now.Format(time.DateOnly)
		// What was learned before a stop is kept: those calls are spent.
		if err := scanned.Write(*dataDir, store); err != nil {
			fmt.Fprintln(os.Stderr, "scans:", err)
			return 1
		}
	}
	if lookErr != nil {
		fmt.Fprintln(os.Stderr, "scans: stopped early:", lookErr)
		return 1
	}
	return 0
}

// readCodes reads a CSV with a "barcode" column (Price check's download, or
// a RetroHeat collection export), or else takes the first field of every line.
func readCodes(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return parseCodes(f)
}

func parseCodes(r io.Reader) ([]string, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true
	col := 0
	var out []string
	for line := 0; ; line++ {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("codes file line %d: %w", line+1, err)
		}
		if line == 0 {
			header := false
			for i, h := range rec {
				if strings.EqualFold(strings.TrimSpace(h), "barcode") {
					col, header = i, true
				}
			}
			if header {
				continue
			}
		}
		if col < len(rec) {
			if v := strings.TrimSpace(rec[col]); v != "" {
				out = append(out, v)
			}
		}
	}
}
