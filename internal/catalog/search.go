package catalog

// searchWords names each console in every spelling sellers use, as
// SCHEMA.md asks of every query. A query built for a game nobody wrote one
// for (a scanned box, a library game on a shelf) ends with its platform's.
var searchWords = map[Platform]string{
	PS2:       `(ps2, "playstation 2")`,
	PS3:       `(ps3, "playstation 3")`,
	GameCube:  `(gamecube, "game cube")`,
	PSP:       `(psp, "playstation portable")`,
	Vita:      `(vita, psvita)`,
	SNES:      `(snes, "super nintendo")`,
	N64:       `(n64, "nintendo 64")`,
	Dreamcast: `dreamcast`,
	GB:        `(gameboy, "game boy")`,
	GBC:       `(gbc, "game boy color", "gameboy color")`,
	GBA:       `(gba, "game boy advance", "gameboy advance")`,
}

// SearchWords is the group of the platform's names a keyword query ends
// with; a platform without one falls back to its id.
func (p Platform) SearchWords() string {
	if w, ok := searchWords[p]; ok {
		return w
	}
	return string(p)
}
