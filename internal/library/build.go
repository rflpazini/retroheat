package library

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/rflpazini/retroheat/internal/catalog"
)

// Stats is one platform's line of the build report.
type Stats struct {
	Platform  catalog.Platform
	Games     int
	Releases  int
	Codes     int
	WithCode  int // games with at least one code
	Matched   int // games the catalog tracks
	Conflicts int // codes dropped from this platform's games
}

// Conflict is a code dropped because two games claimed it.
type Conflict struct {
	Code   string
	Games  []string
	Reason string
}

// Existing is what the database already holds of the library: its games
// (id, title and platform are read) and the game each code names. People's
// shelves hold those ids, so a rebuild keeps them.
type Existing struct {
	Games []GameRow
	Codes []CodeRow
}

// IDs counts where the library games' ids came from: an existing row found
// by the game's title, or by a code the two share, or a new id. Unclaimed
// counts the existing library rows no game took this time; they stay in the
// database, and their ids stay theirs.
type IDs struct{ ByTitle, ByCode, New, Unclaimed int }

// Result is what Build made and what it had to drop.
type Result struct {
	IDs       IDs
	Files     []File
	Stats     []Stats
	Conflicts []Conflict
	// Skipped counts the records that are not a game or a bundle of one
	// (demos, betas, kiosk discs) or that cannot be placed (no title, no
	// usable platform).
	Skipped int
	// NotRetail counts the distinct codes the records carry that no retail
	// box prints (see retailCode); their records stay, without them.
	NotRetail int
	// LeftBehind names the existing library rows no game took this time,
	// IDs.Unclaimed of them, in id order.
	LeftBehind []string
}

// sources credits each crawled source in the files built from it.
var sources = map[string]Source{
	"redump":    {Name: "Redump", URL: "http://redump.org/"},
	"vgcollect": {Name: "VGCollect", URL: "https://vgcollect.com/"},
	"madb":      {Name: "Media Arts Database", URL: "https://mediaarts-db.artmuseums.go.jp/"},
	"dat":       {Name: "No-Intro and Redump DATs", URL: "https://datomatic.no-intro.org/"},
}

// sourceRank is the order a game's title is taken in: Redump writes the
// title the box prints, VGCollect close to it, the DATs file it under its
// first word, and the Media Arts Database is often romanised loosely.
var sourceRank = []string{"redump", "vgcollect", "dat", "madb"}

func rankOf(source string) int {
	if i := slices.Index(sourceRank, source); i >= 0 {
		return i
	}
	return len(sourceRank)
}

// Build groups the source records into one library file per platform and
// ties each game to the catalog entry it is, when there is one.
//
// A game is one title on one platform: the records whose titles agree once
// edition and reprint labels are dropped, in every region. A game the
// catalog tracks takes the catalog's id, found by a barcode the two share,
// else by title (the base entry, never a reprint tracked on its own). Every
// code then belongs to one game: the curated catalog's codes stay with its
// games, and a code two library games claim is dropped from both, since a
// scan that names the wrong game is worse than one that names none.
func Build(records []Record, games []catalog.Game, asOf string) Result {
	return BuildOnto(records, games, asOf, Existing{})
}

// BuildOnto is Build over a library the database already holds: each game
// keeps the id of the row that names it (by title, else by a shared code),
// every existing id is reserved, and no id ever passes to another game.
func BuildOnto(records []Record, games []catalog.Game, asOf string, prev Existing) Result {
	var res Result
	kept := make([]Record, 0, len(records))
	notRetail := map[string]bool{}
	for _, r := range records {
		r, refused, ok := clean(r)
		if !ok {
			res.Skipped++
			continue
		}
		for _, c := range refused {
			notRetail[c] = true
		}
		kept = append(kept, r)
	}
	res.NotRetail = len(notRetail)
	cat := indexCatalog(games)
	built := group(kept, cat)
	res.IDs, res.LeftBehind = assignIDs(built, cat, prev)
	res.Conflicts = settleCodes(built, cat)
	res.Files, res.Stats = files(built, kept, res.Conflicts, asOf)
	return res
}

// feedsLibrary are the kinds of record a scanner can meet on a shelf: a
// game, and a game boxed with an accessory, which has its own code and is
// still that game to whoever owns it.
var feedsLibrary = map[string]bool{"game": true, "bundle": true}

// bundleWording is 同梱版 ("bundled edition") as the Media Arts Database
// sometimes romanises it at the end of a bundle's title.
var bundleWording = regexp.MustCompile(`(?i)(\S)\s+d[oō]u?kon?ban$`)

// clean normalizes one record, or reports it unusable. The codes it refuses
// as not retail (retailCode) leave the record and are returned.
func clean(r Record) (_ Record, notRetail []string, ok bool) {
	if !feedsLibrary[r.Kind] || !platformRe.MatchString(string(r.Platform)) || CleanTitle(r.Title) == "" {
		return r, nil, false
	}
	if regionRank(r.Region) == len(regionOrder) {
		r.Region = ""
	}
	if r.Kind == "bundle" {
		r.Title = bundleWording.ReplaceAllString(r.Title, "$1")
	}
	r.Serial = strings.ToUpper(strings.TrimSpace(r.Serial))
	r.game = gameCode(r.Platform, r.Serial)
	if r.Source == "dat" {
		// A DAT lists the game code, never the serial a box prints.
		r.Serial = ""
	}
	var codes []string
	for _, c := range r.Codes {
		n, ok := NormalizeCode(c)
		if !ok || slices.Contains(codes, n) {
			continue
		}
		if !retailCode(n) {
			notRetail = append(notRetail, n)
			continue
		}
		codes = append(codes, n)
	}
	r.Codes = codes
	return r, notRetail, true
}

// catIndex is the curated catalog as Build consults it.
type catIndex struct {
	byID map[string]catalog.Game
	// owner is the entry each catalog code is printed for; base is the game
	// that entry is a print of.
	owner map[string]string
	base  map[string]string
	// byTitle finds a base entry by platform and title key.
	byTitle map[catalog.Platform]map[string]string
}

func reprint(v catalog.Variant) bool {
	return v == catalog.VariantGreatestHits || v == catalog.VariantPlayersChoice || v == catalog.VariantPlatinum
}

func indexCatalog(games []catalog.Game) catIndex {
	idx := catIndex{byID: map[string]catalog.Game{}, owner: map[string]string{}, base: map[string]string{}, byTitle: map[catalog.Platform]map[string]string{}}
	for _, g := range games {
		idx.byID[g.ID] = g
		if reprint(g.Variant) {
			continue
		}
		titles := idx.byTitle[g.Platform]
		if titles == nil {
			titles = map[string]string{}
			idx.byTitle[g.Platform] = titles
		}
		// A black-label entry is the first print, so it is a base entry, but
		// a plain entry of the same title is the better one.
		k := TitleKey(g.Title)
		if prev, ok := titles[k]; !ok || (idx.byID[prev].Variant != catalog.VariantNone && g.Variant == catalog.VariantNone) {
			titles[k] = g.ID
		}
	}
	for _, g := range games {
		base := g.ID
		if reprint(g.Variant) {
			base = idx.byTitle[g.Platform][TitleKey(g.Title)]
		}
		for _, bc := range g.Barcodes {
			if code, ok := catalog.NormalizeGTIN(bc.Code); ok {
				idx.owner[code] = g.ID
				idx.base[code] = base
			}
		}
	}
	return idx
}

// built is one library game while Build assembles it.
type built struct {
	platform catalog.Platform
	key      string // the base title key, or the catalog id when matched
	matched  string
	records  []Record
	game     Game
}

// keyOf is a title's key, or the title itself when it has no Latin letters
// to key on, so such titles never collapse into one game.
func keyOf(k, title string) string {
	if k == "" {
		return "#" + strings.ToLower(CleanTitle(title))
	}
	return k
}

// group forms the games: records by title key, each such group matched to
// the catalog, then groups that are one game (the same catalog entry, or the
// same title once labels are dropped) merged.
func group(records []Record, cat catIndex) []*built {
	type sub struct {
		platform catalog.Platform
		key      string
		records  []Record
		// title stands for the group: a record from a source whose titles
		// are reliable, when the group has one.
		title, from string
	}
	placed := placeByBox(records)
	subs := map[string]*sub{}
	var order []string
	for i, r := range records {
		key := placed[i]
		k := string(r.Platform) + "|" + key
		s, ok := subs[k]
		if !ok {
			s = &sub{platform: r.Platform, key: key}
			subs[k] = s
			order = append(order, k)
		}
		s.records = append(s.records, r)
		if s.title == "" || (looseTitles[s.from] && !looseTitles[r.Source]) {
			s.title, s.from = r.Title, r.Source
		}
	}
	slices.Sort(order)

	games := map[string]*built{}
	var out []*built
	for _, k := range order {
		s := subs[k]
		id := cat.match(s.platform, s.key, s.title, s.records)
		final := "id:" + id
		if id == "" {
			final = "base:" + string(s.platform) + "|" + keyOf(BaseKey(s.title), s.title)
		}
		b, ok := games[final]
		if !ok {
			b = &built{platform: s.platform, key: final, matched: id}
			games[final] = b
			out = append(out, b)
		}
		b.records = append(b.records, s.records...)
	}
	for _, b := range out {
		b.game = assemble(b, cat)
	}
	return out
}

// looseTitles are the sources whose romanisation of a Japanese title rarely
// agrees with anyone else's ("Bui rari 3" for V-Rally 3).
var looseTitles = map[string]bool{"madb": true}

// placeByBox is each record's title key, except that the records from a
// source with loose titles take the key of another source's record of the
// same box, when that box points at one game only. Loose records of one
// title are placed together, so none stays behind as a second game holding
// the same code. A shared box does not tie two loose titles: the loose
// source also misprints serials, and one would drag the other along.
//
// The surest box decides: a shared code, else a shared serial, else an N64
// game code. Titles that differ only by a label ("(Controller Pack)") point
// at one game, since Build groups them anyway.
func placeByBox(records []Record) []string {
	keys := make([]string, len(records))
	// titled holds, for each box, the title keys of the records from the
	// sources that title well, each with its base key.
	titled := map[string]map[string]string{}
	var loose []int
	for i, r := range records {
		keys[i] = keyOf(TitleKey(r.Title), r.Title)
		if looseTitles[r.Source] {
			loose = append(loose, i)
			continue
		}
		for _, b := range boxesOf(r) {
			if titled[b.name] == nil {
				titled[b.name] = map[string]string{}
			}
			titled[b.name][keys[i]] = keyOf(BaseKey(r.Title), r.Title)
		}
	}
	together := newSets(len(records))
	seen := map[string]int{}
	for _, i := range loose {
		together.join(i, []string{string(records[i].Platform) + "|" + keys[i]}, seen)
	}
	found := map[int]*[boxTiers]map[string]string{}
	for _, i := range loose {
		root := together.find(i)
		if found[root] == nil {
			found[root] = &[boxTiers]map[string]string{}
		}
		for _, b := range boxesOf(records[i]) {
			for k, base := range titled[b.name] {
				if found[root][b.tier] == nil {
					found[root][b.tier] = map[string]string{}
				}
				found[root][b.tier][k] = base
			}
		}
	}
	for _, i := range loose {
		if k, ok := placement(found[together.find(i)]); ok {
			keys[i] = k
		}
	}
	return keys
}

// placement is the key the surest box that points anywhere gives, when all
// it points at is one game.
func placement(tiers *[boxTiers]map[string]string) (string, bool) {
	for _, f := range tiers {
		if len(f) == 0 {
			continue
		}
		bases := map[string]bool{}
		for _, base := range f {
			bases[base] = true
		}
		if len(bases) != 1 {
			return "", false
		}
		return slices.Min(slices.Collect(maps.Keys(f))), true
	}
	return "", false
}

// boxRef is a box a record describes, named on its platform.
type boxRef struct {
	tier int // 0 a code, 1 a serial, 2 an N64 game code: surest first
	name string
}

const boxTiers = 3

// boxesOf names the boxes a record describes: its codes, its serials and its
// N64 game code.
func boxesOf(r Record) []boxRef {
	var out []boxRef
	for _, c := range r.Codes {
		out = append(out, boxRef{0, string(r.Platform) + "|code:" + c})
	}
	for _, s := range append([]string{r.Serial}, r.Serials...) {
		if k := SerialKey(s); k != "" {
			out = append(out, boxRef{1, string(r.Platform) + "|serial:" + k})
		}
	}
	if r.game != "" {
		out = append(out, boxRef{2, string(r.Platform) + "|game:" + r.game})
	}
	return out
}

// sets is a union-find over indexes.
type sets []int

func newSets(n int) sets {
	s := make(sets, n)
	for i := range s {
		s[i] = i
	}
	return s
}

func (s sets) find(i int) int {
	for s[i] != i {
		s[i] = s[s[i]]
		i = s[i]
	}
	return i
}

func (s sets) union(a, b int) {
	if ra, rb := s.find(a), s.find(b); ra != rb {
		s[max(ra, rb)] = min(ra, rb)
	}
}

// join puts i in one set with every earlier index that had one of its keys.
func (s sets) join(i int, keys []string, seen map[string]int) {
	for _, k := range keys {
		if j, ok := seen[k]; ok {
			s.union(i, j)
		} else {
			seen[k] = i
		}
	}
}

// match finds the catalog entry a group of same-titled records is: by a
// shared barcode first, then by title, then by title without its label.
func (c catIndex) match(p catalog.Platform, key, title string, records []Record) string {
	var byCode []string
	for _, r := range records {
		for _, code := range r.Codes {
			if id := c.base[code]; id != "" && c.byID[id].Platform == p && !slices.Contains(byCode, id) {
				byCode = append(byCode, id)
			}
		}
	}
	titles := c.byTitle[p]
	if len(byCode) == 1 {
		return byCode[0]
	}
	if id := titles[key]; id != "" && (len(byCode) == 0 || slices.Contains(byCode, id)) {
		return id
	}
	if len(byCode) > 1 {
		return ""
	}
	return titles[keyOf(BaseKey(title), title)]
}

// assemble turns a game's records into its releases, region and title.
func assemble(b *built, cat catIndex) Game {
	recs := slices.Clone(b.records)
	slices.SortFunc(recs, compareRecords)
	g := Game{Title: gameTitle(recs), Releases: releases(recs)}
	for _, r := range g.Releases {
		if r.Region != "" && (g.Region == "" || regionRank(r.Region) < regionRank(g.Region)) {
			g.Region = r.Region
		}
	}
	for _, r := range recs {
		if plausibleYear(r.Year) && (g.Year == 0 || r.Year < g.Year) {
			g.Year = r.Year
		}
	}
	if m, ok := cat.byID[b.matched]; ok && m.Info != nil && m.Info.Year != 0 {
		g.Year = m.Info.Year
	}
	return g
}

// gameTitle is the title of the first record (in compareRecords order) that
// carries no label at all, or else the first record's title without what a
// reprint adds: an edition label is then part of the only title the game
// has, a reprint label never is.
func gameTitle(sorted []Record) string {
	for _, r := range sorted {
		if t := CleanTitle(r.Title); t == BaseTitle(r.Title) {
			return t
		}
	}
	return displayTitle(sorted[0].Title)
}

// plausibleYear is the catalog's bound on a release year.
func plausibleYear(y int) bool { return y >= 1970 && y <= 2035 }

func compareRecords(a, b Record) int {
	return cmp.Or(
		cmp.Compare(regionRank(a.Region), regionRank(b.Region)),
		cmp.Compare(rankOf(a.Source), rankOf(b.Source)),
		strings.Compare(a.Source, b.Source),
		cmp.Compare(discNumber(a.Disc), discNumber(b.Disc)),
		strings.Compare(a.SourceID, b.SourceID),
	)
}

// discNumber reads "2/3" as 2; a single disc is disc 1.
func discNumber(disc string) int {
	n, err := strconv.Atoi(strings.TrimSpace(strings.SplitN(disc, "/", 2)[0]))
	if err != nil || n < 1 {
		return 1
	}
	return n
}

// releases joins the records that describe one box: those sharing a code,
// or the same serial in the same region. The discs of a multi-disc box share
// its code and become one release named by the first disc's serial.
func releases(recs []Record) []Release {
	boxes := newSets(len(recs))
	seen := map[string]int{}
	for i, r := range recs {
		var keys []string
		for _, c := range r.Codes {
			keys = append(keys, "code:"+c)
		}
		if s := SerialKey(r.Serial); s != "" {
			keys = append(keys, "serial:"+string(r.Region)+"|"+s)
		}
		boxes.join(i, keys, seen)
	}
	byRoot := map[int]*Release{}
	var out []*Release
	for i, r := range recs {
		root := boxes.find(i)
		rel, ok := byRoot[root]
		if !ok {
			// recs is sorted, so the root is the box's first disc from the
			// preferred source, and names the release.
			rel = &Release{Region: r.Region, Serial: r.Serial}
			byRoot[root] = rel
			out = append(out, rel)
		}
		if rel.Serial == "" {
			rel.Serial = r.Serial
		}
		for _, c := range r.Codes {
			if !slices.Contains(rel.Codes, c) {
				rel.Codes = append(rel.Codes, c)
			}
		}
		rel.From = append(rel.From, r.Source+":"+r.SourceID)
	}
	rels := make([]Release, len(out))
	for i, r := range out {
		slices.Sort(r.Codes)
		slices.Sort(r.From)
		rels[i] = *r
	}
	slices.SortFunc(rels, compareReleases)
	return rels
}

// assignIDs gives each game the catalog's id when matched. A library game
// takes the id of the existing row with its title, else of the existing row
// it shares the most codes with, each row going to one game; the rest get
// the catalog rule's slug, made unique against the catalog, every existing
// row and the other games. It returns the rows no game took, in id order.
func assignIDs(games []*built, cat catIndex, prev Existing) (IDs, []string) {
	var counts IDs
	taken := map[string]bool{}
	for id := range cat.byID {
		taken[id] = true
	}
	// The rows a library game may take: not the catalog's, which stay with
	// the catalog's games.
	byTitle := map[string][]string{}
	platformOf := map[string]catalog.Platform{}
	regionOfRow := map[string]catalog.Region{}
	for _, g := range prev.Games {
		taken[g.ID] = true
		if _, ok := cat.byID[g.ID]; ok {
			continue
		}
		k := GameKey(g.Platform, g.Title)
		byTitle[k] = append(byTitle[k], g.ID)
		platformOf[g.ID] = g.Platform
		if g.Region != nil {
			regionOfRow[g.ID] = *g.Region
		}
	}
	codeOf := map[string]string{}
	for _, c := range prev.Codes {
		if _, ok := platformOf[c.GameID]; ok {
			codeOf[c.Code] = c.GameID
		}
	}

	var library []*built
	for _, b := range games {
		if b.matched != "" {
			b.game.ID = b.matched
			continue
		}
		library = append(library, b)
	}
	// shares counts the codes b shares with each row of its platform.
	shares := func(b *built) map[string]int {
		n := map[string]int{}
		for _, r := range b.game.Releases {
			for _, c := range r.Codes {
				if id, ok := codeOf[c]; ok && platformOf[id] == b.platform {
					n[id]++
				}
			}
		}
		return n
	}
	// Rows go to games strongest tie first: by title, then by codes alone.
	claimed := map[string]bool{}
	var byTitleTies, byCodeTies []tie
	for i, b := range library {
		n := shares(b)
		for _, id := range byTitle[GameKey(b.platform, b.game.Title)] {
			score := 2 * n[id]
			if regionOfRow[id] == b.game.Region {
				score++
			}
			byTitleTies = append(byTitleTies, tie{game: i, id: id, score: score})
		}
		for id, k := range n {
			byCodeTies = append(byCodeTies, tie{game: i, id: id, score: k})
		}
	}
	counts.ByTitle = settle(library, byTitleTies, claimed)
	counts.ByCode = settle(library, byCodeTies, claimed)
	for _, b := range library {
		if b.game.ID != "" {
			continue
		}
		b.game.ID = newID(b, taken)
		taken[b.game.ID] = true
		counts.New++
	}
	var left []string
	for id := range platformOf {
		if !claimed[id] {
			left = append(left, id)
		}
	}
	slices.Sort(left)
	counts.Unclaimed = len(left)
	return counts, left
}

// GameKey is how a title names a game on a platform: a rebuild compares an
// existing row with a built game by it, and the scan job a product eBay
// names with the library's games, so both find a game the same way.
func GameKey(p catalog.Platform, title string) string {
	return string(p) + "|" + keyOf(BaseKey(title), title)
}

// tie is a library game and an existing row that may be it, and how
// strongly: shared codes, and for a title the region.
type tie struct {
	game  int
	id    string
	score int
}

// settle gives rows to games, strongest tie first, each row and each game
// once. Equal ties go in game order, the shortest id first, as newID handed
// them out, so a rebuild of the same records gives every game its id back.
// It returns how many games it placed.
func settle(games []*built, ties []tie, claimed map[string]bool) int {
	slices.SortFunc(ties, func(a, b tie) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(a.game, b.game), cmp.Compare(len(a.id), len(b.id)), strings.Compare(a.id, b.id))
	})
	placed := 0
	for _, t := range ties {
		if b := games[t.game]; b.game.ID == "" && !claimed[t.id] {
			b.game.ID = t.id
			claimed[t.id] = true
			placed++
		}
	}
	return placed
}

func newID(b *built, taken map[string]bool) string {
	base := Slug(b.game.Title)
	if base == "" {
		for _, r := range b.game.Releases {
			if base = Slug(r.Serial); base != "" {
				break
			}
		}
	}
	if base == "" {
		base = "game"
	}
	suffix := "-" + string(b.platform)
	// Room for the longest disambiguation below.
	if limit := MaxIDLength - len(suffix) - len("-ntsc-j-99"); len(base) > limit {
		base = strings.TrimRight(base[:limit], "-")
	}
	try := []string{base + suffix}
	if r := b.game.Region; r != "" && r != catalog.RegionNTSCU {
		try = append(try, base+"-"+Slug(string(r))+suffix)
	}
	for _, id := range try {
		if !taken[id] {
			return id
		}
	}
	for n := 2; ; n++ {
		if id := fmt.Sprintf("%s-%d%s", base, n, suffix); !taken[id] {
			return id
		}
	}
}

// settleCodes gives every code one game: the catalog's own codes stay with
// the catalog's game, and a code two library games claim leaves both.
func settleCodes(games []*built, cat catIndex) []Conflict {
	claims := map[string][]string{}
	for _, b := range games {
		for _, r := range b.game.Releases {
			for _, c := range r.Codes {
				if !slices.Contains(claims[c], b.game.ID) {
					claims[c] = append(claims[c], b.game.ID)
				}
			}
		}
	}
	drop := map[string]bool{}
	var conflicts []Conflict
	for code, ids := range claims {
		if owner, ok := cat.owner[code]; ok {
			others := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return id == owner || id == cat.base[code] })
			if len(others) == 0 {
				continue
			}
			for _, id := range others {
				drop[code+"|"+id] = true
			}
			conflicts = append(conflicts, Conflict{Code: code, Games: sortedSet(append(others, owner)),
				Reason: "the catalog lists it on " + owner})
			continue
		}
		if len(ids) > 1 {
			for _, id := range ids {
				drop[code+"|"+id] = true
			}
			conflicts = append(conflicts, Conflict{Code: code, Games: sortedSet(ids), Reason: "claimed by several library games"})
		}
	}
	for _, b := range games {
		for i, r := range b.game.Releases {
			r.Codes = slices.DeleteFunc(slices.Clone(r.Codes), func(c string) bool { return drop[c+"|"+b.game.ID] })
			if len(r.Codes) == 0 {
				r.Codes = nil
			}
			b.game.Releases[i] = r
		}
	}
	slices.SortFunc(conflicts, func(a, b Conflict) int { return strings.Compare(a.Code, b.Code) })
	return conflicts
}

func sortedSet(ids []string) []string {
	out := slices.Clone(ids)
	slices.Sort(out)
	return slices.Compact(out)
}

// files lays the games out one file per platform, with their sources and the
// platform's report line.
func files(games []*built, records []Record, conflicts []Conflict, asOf string) ([]File, []Stats) {
	byPlatform := map[catalog.Platform]*File{}
	credited := map[catalog.Platform]map[string]bool{}
	for _, r := range records {
		if credited[r.Platform] == nil {
			credited[r.Platform] = map[string]bool{}
		}
		credited[r.Platform][r.Source] = true
	}
	stats := map[catalog.Platform]*Stats{}
	var platforms []catalog.Platform
	for _, b := range games {
		f, ok := byPlatform[b.platform]
		if !ok {
			f = &File{Platform: b.platform, AsOf: asOf, Sources: []Source{}}
			for name := range credited[b.platform] {
				s, known := sources[name]
				if !known {
					s = Source{Name: name}
				}
				f.Sources = append(f.Sources, s)
			}
			byPlatform[b.platform] = f
			stats[b.platform] = &Stats{Platform: b.platform}
			platforms = append(platforms, b.platform)
		}
		f.Games = append(f.Games, b.game)
		st := stats[b.platform]
		st.Games++
		st.Releases += len(b.game.Releases)
		codes := 0
		for _, r := range b.game.Releases {
			codes += len(r.Codes)
		}
		st.Codes += codes
		if codes > 0 {
			st.WithCode++
		}
		if b.matched != "" {
			st.Matched++
		}
	}
	owner := map[string]catalog.Platform{}
	for _, b := range games {
		owner[b.game.ID] = b.platform
	}
	for _, c := range conflicts {
		counted := map[catalog.Platform]bool{}
		for _, id := range c.Games {
			if p, ok := owner[id]; ok && !counted[p] {
				stats[p].Conflicts++
				counted[p] = true
			}
		}
	}
	slices.Sort(platforms)
	out := make([]File, len(platforms))
	st := make([]Stats, len(platforms))
	for i, p := range platforms {
		out[i] = sorted(*byPlatform[p])
		st[i] = *stats[p]
	}
	return out, st
}
