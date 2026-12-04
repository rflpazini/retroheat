package dataguard

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// PublishedFiles are the files the site serves that once listed barcodes.
// Barcodes live only in the database now, so these list none: barcodes.json
// stays, with an empty codes map, for installed old versions of the app, and
// scanned.json names games only.
var PublishedFiles = []string{"barcodes.json", "scanned.json"}

// CodesListed is a violation when data, the content of one of
// PublishedFiles, lists any code. It says how many, never which.
func CodesListed(name string, data []byte) []Violation {
	var f struct {
		Codes map[string]json.RawMessage `json:"codes"`
	}
	if err := json.Unmarshal(data, &f); err != nil {
		return []Violation{{name, "is not readable JSON"}}
	}
	if n := len(f.Codes); n > 0 {
		return []Violation{{name, fmt.Sprintf("lists %d codes; barcodes live only in the database", n)}}
	}
	return nil
}

// PublishedCodes checks PublishedFiles under the data directory dir. A file
// that is not there lists nothing.
func PublishedCodes(dir string) ([]Violation, error) {
	var out []Violation
	for _, name := range PublishedFiles {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, CodesListed(name, data)...)
	}
	return out, nil
}
