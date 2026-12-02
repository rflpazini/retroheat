package ebay

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/rflpazini/retroheat/internal/catalog"
	"github.com/rflpazini/retroheat/internal/provider"
)

/*
  A box the catalog does not know is looked up by its barcode: eBay's search
  finds the listings attached to the product carrying the code, and that
  product's title names the game, the platform and often the year, the way
  "Silent Hill 2 (PlayStation 2, 2001)" does. Two calls per code, made by the
  scheduled job and remembered in data/scanned.json, so a phone scanning the
  same box tomorrow reads the answer from the site's own files.
*/

// Resolution is what eBay's catalog says a barcode is.
type Resolution struct {
	// Code is the 13-digit form that was looked up.
	Code         string
	EPID         string
	ProductTitle string
	// Name is the product title without the platform, year and edition.
	Name     string
	Platform catalog.Platform
	Variant  catalog.Variant
	// Region is the market the box was printed for, from the product title
	// when it says, else from the code (see RegionOf).
	Region catalog.Region
	Year   int
	// Listings is how many listings carried the code on the search.
	Listings int
}

// Unresolved says why a code could not be turned into a game. It is an
// answer, not a fault: the job records it and asks again weeks later.
type Unresolved struct {
	Reason string
	// ProductTitle is the product eBay named, when there was one: a platform
	// the site does not track yet still says what the box is.
	ProductTitle string
}

func (u *Unresolved) Error() string { return u.Reason }

// ResolveCode looks a barcode up in eBay's catalog: one search by code, one
// read of the best-attested product. It returns *Unresolved when the answer
// is that the code cannot be placed, and another error when eBay did not
// answer.
func (c *Client) ResolveCode(ctx context.Context, gtin string) (Resolution, error) {
	code, ok := catalog.NormalizeGTIN(gtin)
	if !ok {
		return Resolution{}, &Unresolved{Reason: "not a valid barcode"}
	}
	// Identifying a box needs any listing attached to its product, not the
	// US-located, fixed-price ones prices are taken from: a Japanese or
	// European box is mostly listed from abroad or at auction.
	var sr searchResponse
	params := url.Values{"gtin": {code}, "category_ids": {videoGamesCategory}, "limit": {"50"}}
	if err := c.getJSON(ctx, "/buy/browse/v1/item_summary/search", params, &sr); err != nil {
		if errors.Is(err, provider.ErrRateLimited) {
			return Resolution{}, err
		}
		return Resolution{}, fmt.Errorf("resolve %s: %w", code, err)
	}
	items := sr.ItemSummaries
	if len(items) == 0 {
		return Resolution{}, &Unresolved{Reason: "no eBay US listing carries this code"}
	}
	byEPID := map[string][]string{}
	for _, it := range items {
		if it.EPID != "" {
			byEPID[it.EPID] = append(byEPID[it.EPID], it.ItemID)
		}
	}
	if len(byEPID) == 0 {
		return Resolution{}, &Unresolved{Reason: "listings carry the code but none is attached to an eBay product"}
	}
	epids := make([]string, 0, len(byEPID))
	for e := range byEPID {
		epids = append(epids, e)
	}
	slices.SortFunc(epids, func(a, b string) int {
		return cmp.Or(cmp.Compare(len(byEPID[b]), len(byEPID[a])), cmp.Compare(a, b))
	})
	best := epids[0]
	p, err := c.Product(ctx, byEPID[best][0])
	if err != nil {
		if errors.Is(err, provider.ErrRateLimited) {
			return Resolution{}, err
		}
		return Resolution{}, fmt.Errorf("resolve %s: %w", code, err)
	}
	res, why := ParseProduct(p, code)
	if why != "" {
		return Resolution{}, &Unresolved{Reason: why, ProductTitle: p.Title}
	}
	res.EPID = best
	res.Listings = len(items)
	return res, nil
}

// trailing is the "(PlayStation 2, 2001)" eBay ends a game product's title with.
var trailing = regexp.MustCompile(`\s*\(([^()]*)\)\s*$`)

var yearRe = regexp.MustCompile(`\b(19[7-9]\d|20[0-3]\d)\b`)

// editionNoise is what is left of an edition once its words are gone:
// "[Greatest Hits]", "- Platinum", empty brackets.
var editionNoise = regexp.MustCompile(`\s*(\[\s*\]|\(\s*\)|[-–:]\s*$)`)

// ParseProduct reads an eBay product as a game: its name, the platform among
// those the site tracks, the edition and the year. The product must list the
// code, or the search matched something else. A reason is returned instead
// when it cannot be read.
func ParseProduct(p Product, code string) (Resolution, string) {
	if strings.TrimSpace(p.Title) == "" {
		return Resolution{}, "the eBay product has no title"
	}
	listed := false
	for _, g := range p.GTINs {
		if n, ok := catalog.NormalizeGTIN(strings.TrimPrefix(g, "0")); ok && n == code {
			listed = true
		}
		if n, ok := catalog.NormalizeGTIN(g); ok && n == code {
			listed = true
		}
	}
	if !listed {
		return Resolution{}, "the eBay product does not list this code"
	}
	lower := strings.ToLower(p.Title)
	platform, ok := trackedPlatform(lower)
	if !ok {
		inside := ""
		if m := trailing.FindStringSubmatch(p.Title); m != nil {
			inside = strings.TrimSpace(strings.Split(m[1], ",")[0])
		}
		if inside == "" {
			return Resolution{}, "the eBay product names no platform the site tracks"
		}
		return Resolution{}, "platform not tracked yet: " + inside
	}
	name := p.Title
	year := 0
	if m := trailing.FindStringSubmatch(p.Title); m != nil {
		name = p.Title[:len(p.Title)-len(m[0])]
		if y := yearRe.FindString(m[1]); y != "" {
			year, _ = strconv.Atoi(y)
		}
	}
	variant := catalog.VariantNone
	for _, e := range editions {
		if e.re.MatchString(strings.ToLower(name)) {
			variant = e.variant
			// The edition regexes are written in lowercase; the title is not.
			name = regexp.MustCompile(`(?i)`+e.re.String()).ReplaceAllString(name, " ")
			break
		}
	}
	// A platform still named inside the title ("Silent Hill 2 PS2") is not
	// part of the game's name.
	name = regexp.MustCompile(`(?i)`+productPlatform[platform].String()).ReplaceAllString(name, " ")
	name = editionNoise.ReplaceAllString(strings.Join(strings.Fields(name), " "), "")
	name = strings.TrimSpace(name)
	if name == "" {
		return Resolution{}, "the eBay product title is only a platform"
	}
	return Resolution{Code: code, ProductTitle: p.Title, Name: name, Platform: platform, Variant: variant, Region: RegionOf(code, p.Title), Year: year}, ""
}

// RegionOf names the market a box was printed for. The product title wins
// when it says (eBay lists imports as "Japan Import" or "PAL"); otherwise the
// code decides: a JAN (45, 49) is Japanese, a UPC is North American, and any
// other EAN-13 is European or Australian, both PAL. Brazil's own prefixes
// (789, 790) were printed for a market whose games run on North American
// consoles, so they count as NTSC-U.
func RegionOf(code, productTitle string) catalog.Region {
	title := madeInJapan.Replace(strings.ToLower(productTitle))
	switch {
	case excluded(title, japaneseTerms):
		return catalog.RegionNTSCJ
	case excluded(title, palTerms):
		return catalog.RegionPAL
	case strings.HasPrefix(code, "45"), strings.HasPrefix(code, "49"):
		return catalog.RegionNTSCJ
	case strings.HasPrefix(code, "0"), strings.HasPrefix(code, "789"), strings.HasPrefix(code, "790"):
		return catalog.RegionNTSCU
	default:
		return catalog.RegionPAL
	}
}

// trackedPlatform finds the platform a product title names, the longer Game
// Boy names first so a Color game is not read as a plain Game Boy one.
func trackedPlatform(lowerTitle string) (catalog.Platform, bool) {
	for _, p := range platformOrder {
		if platformNamed(p, lowerTitle) {
			return p, true
		}
	}
	return "", false
}
