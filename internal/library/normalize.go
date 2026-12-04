package library

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/rflpazini/retroheat/internal/catalog"
)

// NormalizeCode turns a barcode the way a source prints it into the 13-digit
// form every lookup uses. Sources space the digits ("0 00001 00005 4"),
// leave HTML behind ("2 000001 000076 &gt;") and print the 5-digit add-on
// some US GameCube boxes carry after the UPC ("0 00001 00004 7 00101"); the
// add-on is not part of the product's code. Anything that still fails the
// check digit is refused, since a misread digit points at another product.
func NormalizeCode(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	for _, tail := range []string{"&gt;", ">"} {
		s = strings.TrimSpace(strings.TrimSuffix(s, tail))
	}
	var digits strings.Builder
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			digits.WriteRune(r)
		case r == ' ' || r == '-':
		default:
			return "", false
		}
	}
	code := digits.String()
	if n := len(code); n == 12+5 || n == 13+5 {
		code = code[:n-5]
	}
	return catalog.NormalizeGTIN(code)
}

var (
	bracketTag = regexp.MustCompile(`\s*\[[^\]]*\]`)
	discSuffix = regexp.MustCompile(`(?i)\s*\((?:disc|disk)\s*\d+[^)]*\)\s*$`)
	printNote  = regexp.MustCompile(`\s*\([^()]*\)\s*$`)
	// budgetLine is a Japanese budget reprint's name ("PlayStation 2 the
	// Best", "Konami the Best", "Taito Best"), which sources append with or
	// without a separator.
	budgetLine = regexp.MustCompile(`(?i)\s*(?:-\s*)?\b(?:playstation\s*®?\s*[1-3]\s*®?|psp|konami|capcom|koei|spike|codemasters|sega|taito|namco|bandai|hudson|atlus|tecmo|ubisoft|premium)\s+(?:the\s+)?best$`)
	// No-Intro and VGCollect file "The Legend of Zelda" under L: "Legend of
	// Zelda, The: Ocarina of Time", and the DATs do it in every language
	// ("Herr der Ringe, Der", "Fantastici 4, I"). The article is moved back
	// where the box prints it.
	invertedArticle = regexp.MustCompile(`^(.*?), (The|A|An|Der|Die|Das|Ein|Eine|Le|La|Les|Un|Une|El|Los|Las|Una|Il|Lo|I|Gli)(:| -|$)(.*)$`)
)

// CleanTitle undoes what sources do to a title for their own indexes: a
// trailing article, a region tag in brackets, a disc number.
func CleanTitle(title string) string {
	s := bracketTag.ReplaceAllString(title, "")
	s = discSuffix.ReplaceAllString(s, "")
	s = strings.Join(strings.Fields(s), " ")
	return invertedArticle.ReplaceAllString(s, "$2 $1$3$4")
}

// displayTitle is a title as a game is named: CleanTitle without what a
// reprint adds, the print note VGCollect puts in trailing parentheses
// ("(00101)", "(Made in Japan)"), a budget line ("PlayStation 2 the Best",
// "Taito Best") or a reprint label ("- Greatest Hits"). An edition label
// ("- Collector's Edition") stays: it may be the only title a game has.
func displayTitle(title string) string {
	s := CleanTitle(title)
	for _, re := range []*regexp.Regexp{printNote, budgetLine} {
		if t := strings.TrimSpace(re.ReplaceAllString(s, "")); t != "" {
			s = t
		}
	}
	return stripLabels(s, isReprint)
}

// BaseTitle is the title without any edition or reprint label: every print
// and edition of a game is the same game to a scanner. A subtitle is kept.
func BaseTitle(title string) string {
	return stripLabels(displayTitle(title), func(seg string) bool { return isReprint(seg) || isEdition(seg) })
}

// stripLabels drops trailing " - " or ": " segments that are labels.
func stripLabels(s string, label func(string) bool) string {
	for {
		cut := max(strings.LastIndex(s, " - "), strings.LastIndex(s, ": "))
		if cut <= 0 || !label(s[cut+2:]) {
			return s
		}
		s = strings.TrimSpace(s[:cut])
	}
}

var reprintLabels = map[string]bool{
	"greatest hits": true, "players choice": true, "platinum": true, "platinum hits": true,
	"essentials": true, "nintendo selects": true, "favorites": true,
}

func isReprint(segment string) bool {
	k := normalize(segment)
	return reprintLabels[k] || strings.HasSuffix(k, "the best")
}

func isEdition(segment string) bool { return strings.HasSuffix(normalize(segment), "edition") }

// TitleKey is how two titles are compared: lowercase, "&" spelled out,
// accents and punctuation dropped, spaces collapsed, a leading "the"
// ignored. It keeps an edition label; BaseKey drops it.
func TitleKey(title string) string {
	k := normalize(CleanTitle(title))
	return strings.TrimPrefix(k, "the ")
}

// BaseKey is TitleKey of the BaseTitle.
func BaseKey(title string) string { return TitleKey(BaseTitle(title)) }

// normalize lowercases, folds accents, drops apostrophes (so "Demon's" and
// "Demons" agree) and turns every other non-alphanumeric run into one space.
// Letters outside ASCII after folding (kana, kanji) are dropped. An umlaut is
// spelled out ("Türme" as "Tuerme"), the way the DATs write it.
func normalize(s string) string {
	s = accents.Replace(umlauts.Replace(strings.ReplaceAll(strings.ToLower(s), "&", " and ")))
	var b strings.Builder
	space := false
	for _, r := range s {
		switch {
		case r == '\'' || r == '’':
		case r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteRune(r)
			space = false
		default:
			space = true
		}
	}
	return b.String()
}

var umlauts = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue")

// accents folds the accented letters game titles use ("Pokémon", "Ōkami")
// to the ASCII a catalog id is written in. Anything else outside ASCII is
// dropped.
var accents = strings.NewReplacer(
	"á", "a", "à", "a", "â", "a", "ã", "a", "ä", "a", "å", "a", "ā", "a",
	"é", "e", "è", "e", "ê", "e", "ë", "e", "ē", "e",
	"í", "i", "ì", "i", "î", "i", "ï", "i", "ī", "i",
	"ó", "o", "ò", "o", "ô", "o", "õ", "o", "ö", "o", "ō", "o", "ø", "o",
	"ú", "u", "ù", "u", "û", "u", "ü", "u", "ū", "u",
	"ç", "c", "ñ", "n", "ß", "ss",
)

// Slug writes a title the way catalog ids are written: lowercase ASCII words
// joined by hyphens, accents dropped and "&" spelled out. A title with no
// Latin letters has none, and the caller picks something else.
func Slug(s string) string {
	s = accents.Replace(strings.ReplaceAll(strings.ToLower(s), "&", " and "))
	var b strings.Builder
	dash := false
	for _, r := range s {
		switch {
		case r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

// SerialKey compares serials however they are spaced: "SLUS 20510" and
// "SLUS-20510" are one serial.
func SerialKey(serial string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(serial) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// gameCode is the 4-character game code of an N64 cartridge: what an N64 DAT
// lists ("NZSJ"), and the part of the serial a box prints ("NUS-NZSJ-JPN",
// "NUS-P-NZSJ") that names the cartridge. Other platforms have none here.
func gameCode(p catalog.Platform, serial string) string {
	if p != catalog.N64 {
		return ""
	}
	tokens := strings.FieldsFunc(serial, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	if len(tokens) == 1 && len(tokens[0]) == 4 {
		return tokens[0]
	}
	if len(tokens) == 0 || tokens[0] != "NUS" {
		return ""
	}
	for _, t := range tokens[1:] {
		if len(t) == 4 {
			return t
		}
	}
	return ""
}

// retailCode reports whether a 13-digit code can be printed on a box a shop
// sells. A source's barcode field sometimes holds a placeholder (all zeros)
// or a code GS1 keeps off retail goods: 20-29, and UPC number systems 2 and 4
// (02, 04), are numbered by the shop itself for in-store and variable-measure
// items, and 98-99 are coupons. Such a code names whatever the field happened
// to hold, never the game.
func retailCode(code string) bool {
	distinct := map[rune]bool{}
	for _, r := range code {
		distinct[r] = true
	}
	if len(distinct) <= 2 {
		return false
	}
	for _, p := range []string{"2", "02", "04", "98", "99"} {
		if strings.HasPrefix(code, p) {
			return false
		}
	}
	return true
}
