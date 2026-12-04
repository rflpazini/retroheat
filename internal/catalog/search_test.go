package catalog

import "testing"

func TestSearchWordsNameTheConsoleTheWaySellersDo(t *testing.T) {
	t.Parallel()
	cases := map[Platform]string{
		PS2:       `(ps2, "playstation 2")`,
		GameCube:  `(gamecube, "game cube")`,
		Dreamcast: `dreamcast`,
		GBA:       `(gba, "game boy advance", "gameboy advance")`,
		SNES:      `(snes, "super nintendo")`,
		// A platform without a group of its own still names itself.
		Platform("xbox"): "xbox",
	}
	for p, want := range cases {
		if got := p.SearchWords(); got != want {
			t.Errorf("%s.SearchWords() = %q, want %q", p, got, want)
		}
	}
}

// Every platform has its group: a missing one would search for the title
// alone, on every console at once.
func TestSearchWordsCoverEveryPlatform(t *testing.T) {
	t.Parallel()
	for _, p := range Platforms {
		if searchWords[p] == "" {
			t.Errorf("searchWords has no group for %s", p)
		}
	}
}
