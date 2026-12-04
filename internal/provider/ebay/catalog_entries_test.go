package ebay

import (
	"testing"

	"github.com/rflpazini/retroheat/internal/catalog"
	"github.com/rflpazini/retroheat/internal/provider"
)

// repoEntry is one game exactly as the repository's catalog writes it, so a
// test can hold a real entry's query hints to real listing titles.
func repoEntry(t *testing.T, id string) catalog.Game {
	t.Helper()
	games, err := catalog.Load("../../../catalog")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	for _, g := range games {
		if g.ID == id {
			return g
		}
	}
	t.Fatalf("no catalog entry %q", id)
	return catalog.Game{}
}

// "Black" is a word sellers put on every first print ("Black Label", often
// cut to a trailing "Black") and on half the shooters of the era, so a plain
// title match let EA's whole catalogue into Black's buckets. Titles from the
// 2026-12-02 run.
func TestBlackPS2KeepsOtherBlackLabelGamesOut(t *testing.T) {
	t.Parallel()
	g := repoEntry(t, "black-ps2")
	media := mediaOf(g)
	keep := []string{
		"Black PS2 Disc Only Tested Sony PlayStation 2 Criterion EA Shooter 2006",
		"EA Black Sony PlayStation 2 PS2 2006 M NTSC-U/C Shooter No Manual",
		"--DISC ONLY-- BLACK (Playstation 2, PS2) 2006 EA",
		"EA Black Sony PlayStation 2 Greatest Hits Manual Included CIB Complete",
		"PS2 EA Black Greatest Hits CIB W/ Manual",
	}
	out := []string{
		"The Godfather The Game PS2 PlayStation 2 NEW Factory Sealed Black Label EA",
		"Def Jam Vendetta PS2 PlayStation 2 2003 Black Label CIB Complete EA Sports Big",
		"007 Agent Under Fire Sony PlayStation 2 PS2 Black Label Complete CIB EA Games",
		"SSX PS2 Black Label EA Sports Big Complete CIB Reg Card PlayStation 2 Tested",
		"Max Payne (Sony PlayStation 2, 2001) Third-Person Shooter - Black Label - CIB",
		"Delta Force: Black Hawk Down - PlayStation 2 - PS2 - Shooter Game - W/ Manual",
		"Madden NFL 2004 Sony PlayStation 2 PS2 Game Disc Only SLUS 20752 EA Sports Black",
		"NASCAR 07 Sony PlayStation 2 PS2 EA Sports Disc Only NTSC SLUS 21461 Black",
		"Men in Black II Alien Escape PlayStation 2 PS2 Video Game Shooter",
		"MEDAL OF HONOR: FRONTLINE Sony PS2 PlayStation 2 CIB Complete EA Black Label!",
		"James Bond 007 Agent Under Fire PS2 Black Playstation 2 - Complete - WARRANTY",
		"Tiger Woods PGA Tour 2005 PlayStation 2 PS2 EA Sports Disc Only SLUS 21002 Black",
		"FIFA 07 Soccer Sony PlayStation 2 PS2 Game Disc Only SLUS 21433 EA Sports Black",
		"NCAA Football 2003 PlayStation 2 PS2 EA Sports Disc Only SLUS 20530 Black",
		"NBA Live 2005 Sony PlayStation 2 PS2 EA Sports SLUS-21058 Disc Only Black",
		"2002 Sony PlayStation 2 Lord Rings Two Towers Game PS2 Black DISC ONLY LOTR EA",
	}
	judgeTitle := func(title string) verdict {
		return judge(provider.Listing{Title: title, PriceCents: 1500, Currency: "USD"}, g, media)
	}
	for _, title := range keep {
		if v := judgeTitle(title); !v.keep {
			t.Errorf("judge(%q) = %s, want it kept", title, v.label)
		}
	}
	for _, title := range out {
		if v := judgeTitle(title); v.keep {
			t.Errorf("judge(%q) = %s, want it left out", title, v.label)
		}
	}
}

// The Super Nintendo entries were written without a live audit, so each
// one's query hints are held here to the listings its search is known to
// return: the game itself loose and complete, and the sequels, ports,
// guides, reproductions, Super Famicom carts and SNES Classic consoles that
// share its words.
func TestSuperNintendoEntriesKeepTheirOwnGame(t *testing.T) {
	t.Parallel()
	cases := []struct {
		id   string
		keep []string
		out  []string
	}{
		{"super-metroid-snes",
			[]string{"Super Metroid SNES Super Nintendo Authentic Cartridge Tested", "Super Metroid (Super Nintendo, 1994) CIB Complete in Box"},
			[]string{"Super Metroid Nintendo Player's Guide SNES", "Super Metroid SNES Reproduction Cart", "Super Metroid Super Famicom SFC Nintendo", "Metroid Fusion Game Boy Advance GBA"}},
		{"chrono-trigger-snes",
			[]string{"Chrono Trigger SNES Authentic Cart Only", "Chrono Trigger Super Nintendo Complete CIB Box Manual"},
			[]string{"Chrono Trigger Nintendo DS Complete", "Chrono Trigger Super Famicom SFC Japan", "Chrono Trigger SNES repro cartridge", "Chrono Cross PS1 and Chrono Trigger SNES"}},
		{"earthbound-snes",
			[]string{"EarthBound SNES Super Nintendo Authentic Cartridge", "Earthbound SNES CIB Complete Box Manual Players Guide", "Earth Bound Super Nintendo cart"},
			[]string{"EarthBound Player's Guide Only SNES", "Earthbound SNES reproduction", "Mother 2 Earthbound Super Famicom SFC", "Mother 3 GBA Earthbound sequel"}},
		{"super-mario-world-snes",
			[]string{"Super Mario World SNES Authentic Cart", "Super Mario World Super Nintendo Complete in Box CIB"},
			[]string{"Super Mario World 2 Yoshi's Island SNES", "Super Mario All-Stars + Super Mario World SNES", "Super Mario Kart SNES Super Nintendo", "SNES Classic Edition Super Mario World Zelda", "Super Mario World SNES Reproduction"}},
		{"zelda-a-link-to-the-past-snes",
			[]string{"Legend of Zelda A Link to the Past SNES Authentic", "Zelda Link to the Past Super Nintendo CIB Complete"},
			[]string{"Legend of Zelda Link to the Past Four Swords GBA", "The Legend of Zelda A Link Between Worlds Nintendo 3DS", "Zelda Link to the Past Super Famicom SFC Japan", "Zelda Link to the Past SNES reproduction cart"}},
		{"donkey-kong-country-snes",
			[]string{"Donkey Kong Country SNES Super Nintendo Authentic Cart", "Donkey Kong Country SNES Complete in Box CIB"},
			[]string{"Donkey Kong Country 2 Diddy's Kong Quest SNES", "Donkey Kong Country 3 Dixie Kong's Double Trouble SNES", "Donkey Kong Country Competition Cartridge SNES", "Donkey Kong Country Returns Wii", "Donkey Kong Country Super Famicom SFC"}},
		{"final-fantasy-iii-snes",
			[]string{"Final Fantasy III SNES Authentic Cartridge", "Final Fantasy 3 Super Nintendo CIB Complete Box Manual Map"},
			[]string{"Final Fantasy II SNES Super Nintendo cart", "Final Fantasy III Nintendo DS", "Final Fantasy VI Super Famicom SFC", "Final Fantasy III SNES Reproduction"}},
		{"super-mario-rpg-snes",
			[]string{"Super Mario RPG Legend of the Seven Stars SNES Authentic", "Super Mario RPG Super Nintendo Complete CIB"},
			[]string{"Super Mario RPG Nintendo Switch 2023", "Super Mario All-Stars SNES Super Nintendo", "Super Mario RPG SNES Repro"}},
		{"mega-man-x-snes",
			[]string{"Mega Man X SNES Authentic Cart", "Megaman X Super Nintendo CIB Complete"},
			[]string{"Mega Man X2 SNES Super Nintendo", "Mega Man X3 SNES", "Mega Man X Collection GameCube", "Mega Man X Legacy Collection SNES style Switch", "Mega Man X Super Famicom Rockman X"}},
		{"super-castlevania-iv-snes",
			[]string{"Super Castlevania IV SNES Authentic Cart", "Super Castlevania 4 Super Nintendo CIB Complete"},
			[]string{"Castlevania Dracula X SNES Super Nintendo", "Castlevania Anniversary Collection Super Castlevania IV Switch", "Super Castlevania IV SNES Repro", "Super Castlevania IV Super Famicom SFC"}},
		{"street-fighter-ii-turbo-snes",
			[]string{"Street Fighter II Turbo SNES Authentic", "Street Fighter 2 Turbo Super Nintendo Complete CIB"},
			[]string{"Street Fighter II SNES Super Nintendo", "Super Street Fighter II SNES", "Street Fighter Alpha 2 SNES", "Street Fighter II Special Champion Edition Sega Genesis"}},
		{"kirby-super-star-snes",
			[]string{"Kirby Super Star SNES Authentic Cart", "Kirby Superstar Super Nintendo Complete CIB"},
			[]string{"Kirby Super Star Ultra Nintendo DS", "Kirby's Dream Course SNES Super Nintendo", "Kirby's Dream Land 3 SNES", "Kirby Super Star SNES reproduction"}},
	}
	for _, c := range cases {
		g := repoEntry(t, c.id)
		media := mediaOf(g)
		for _, title := range c.keep {
			if v := judge(provider.Listing{Title: title, PriceCents: 5000, Currency: "USD"}, g, media); !v.keep {
				t.Errorf("%s: judge(%q) = %s, want it kept", c.id, title, v.label)
			}
		}
		for _, title := range c.out {
			if v := judge(provider.Listing{Title: title, PriceCents: 5000, Currency: "USD"}, g, media); v.keep {
				t.Errorf("%s: judge(%q) = %s, want it left out", c.id, title, v.label)
			}
		}
	}
}

// Web of Shadows on PS2 is the 2D "Amazing Allies Edition", a different game
// from the open-world one on PS3, 360 and Wii, so those must stay out.
func TestSpiderManWebOfShadowsPS2(t *testing.T) {
	t.Parallel()
	g := repoEntry(t, "spider-man-web-of-shadows-ps2")
	media := mediaOf(g)
	keep := []string{
		"Spider-Man: Web of Shadows Amazing Allies Edition PS2 PlayStation 2 Complete CIB",
		"Spider-Man Web of Shadows (Sony PlayStation 2, 2008) Disc Only Tested",
		"Spiderman Web of Shadows PS2 Black Label Complete w/ Manual",
	}
	out := []string{
		"Spider-Man Web of Shadows PS3 PlayStation 3 Complete CIB",
		"Spider-Man: Web of Shadows (Nintendo Wii, 2008) Complete",
		"Spider-Man Web of Shadows Amazing Allies Edition Sony PSP UMD",
		"Spider-Man 2 PS2 PlayStation 2 Black Label Complete",
		"Spider-Man Friend or Foe PS2 PlayStation 2 Complete",
	}
	judgeTitle := func(title string) verdict {
		return judge(provider.Listing{Title: title, PriceCents: 1500, Currency: "USD"}, g, media)
	}
	for _, title := range keep {
		if v := judgeTitle(title); !v.keep {
			t.Errorf("judge(%q) = %s, want it kept", title, v.label)
		}
	}
	for _, title := range out {
		if v := judgeTitle(title); v.keep {
			t.Errorf("judge(%q) = %s, want it left out", title, v.label)
		}
	}
}
