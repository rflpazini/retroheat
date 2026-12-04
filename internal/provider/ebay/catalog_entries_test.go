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
