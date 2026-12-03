package library

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/rflpazini/retroheat/internal/catalog"
)

// Record is one release as a crawled source describes it: a Redump disc
// page, a VGCollect item, a Media Arts Database record or a DAT entry. The
// crawler writes them to <source>-<platform>.jsonl, outside every repository.
type Record struct {
	Source    string           `json:"source"`
	SourceID  string           `json:"source_id"`
	URL       string           `json:"url"`
	Platform  catalog.Platform `json:"platform"`
	Region    catalog.Region   `json:"region"`
	RegionRaw string           `json:"region_raw"`
	Title     string           `json:"title"`
	// TitleNative is the title in Japanese script, when the source has one.
	TitleNative string `json:"title_native,omitempty"`
	Serial      string `json:"serial"`
	// Serials are all the serials the source lists for the release (a
	// reprint's, the disc's and the box's), Serial among them.
	Serials  []string `json:"serials,omitempty"`
	Codes    []string `json:"codes"`
	CodesRaw []string `json:"codes_raw"`
	// Kind is game, demo, beta, proto, kiosk, bundle, app or other; games
	// and bundles (a game boxed with an accessory) feed the library.
	Kind string `json:"kind"`
	// Disc is "1/2" on a disc of a multi-disc release.
	Disc string `json:"disc"`
	// Year is the release year, when the source gives one.
	Year int `json:"year,omitempty"`

	// game is the cartridge's game code ("NZSJ"), which ties an N64 DAT
	// entry to the boxes of the same cartridge; Build sets it.
	game string
}

// ReadRecords reads every <source>-<platform>.jsonl in dir, in name order. A
// line that is not a record is counted and skipped rather than failing the
// build: the crawler may be appending to the file being read.
func ReadRecords(dir string) (records []Record, bad int, err error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	if err != nil {
		return nil, 0, err
	}
	if _, err := os.Stat(dir); err != nil {
		return nil, 0, fmt.Errorf("records: %w", err)
	}
	slices.Sort(paths)
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, 0, err
		}
		sc := bufio.NewScanner(bytes.NewReader(data))
		sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
		for sc.Scan() {
			line := bytes.TrimSpace(sc.Bytes())
			if len(line) == 0 {
				continue
			}
			var r Record
			if err := json.Unmarshal(line, &r); err != nil {
				bad++
				continue
			}
			records = append(records, r)
		}
		if err := sc.Err(); err != nil {
			return nil, 0, fmt.Errorf("%s: %w", filepath.Base(path), err)
		}
	}
	return records, bad, nil
}
