package library

import (
	"strings"
	"testing"

	"github.com/rflpazini/retroheat/internal/catalog"
)

func spiderManFile() File {
	return File{
		Platform: catalog.PS2,
		AsOf:     "2026-12-03",
		Sources:  []Source{{Name: "VGCollect", URL: "https://vgcollect.com/"}, {Name: "Redump", URL: "http://redump.org/"}},
		Games: []Game{
			{ID: "zone-of-the-enders-ps2", Title: "Zone of the Enders", Region: catalog.RegionNTSCU,
				Releases: []Release{{Region: catalog.RegionNTSCU, Serial: "SLUS-20148", Codes: []string{"0000001000115"}, From: []string{"redump:1"}}}},
			{ID: "spider-man-web-of-shadows-ps2", Title: "Spider-Man: Web of Shadows - Amazing Allies Edition", Region: catalog.RegionNTSCU, Year: 2008,
				Releases: []Release{
					{Region: catalog.RegionPAL, Serial: "SLES-55361", From: []string{"redump:2"}},
					{Region: catalog.RegionNTSCU, Serial: "SLUS-21822", Codes: []string{"0000001000054"}, From: []string{"vgcollect:26393", "redump:27330"}},
				}},
		},
	}
}

func TestValidateReportsEveryBrokenRule(t *testing.T) {
	t.Parallel()
	f := spiderManFile()
	f.Games = append(f.Games,
		Game{ID: "Bad ID", Title: "x", Releases: []Release{{From: []string{"redump:9"}}}},
		Game{ID: "silent-hill-2-ps3", Title: "Silent Hill 2", Releases: []Release{{From: []string{"redump:10"}}}},
		Game{ID: "zone-of-the-enders-ps2", Title: "Zone of the Enders", Releases: []Release{{From: []string{"redump:11"}}}},
		Game{ID: "no-title-ps2", Title: " ", Releases: []Release{{From: []string{"redump:12"}}}},
		Game{ID: "no-releases-ps2", Title: "No Releases"},
		Game{ID: "bad-region-ps2", Title: "Bad Region", Region: "NTSC-K", Releases: []Release{{Region: "Korea", From: []string{"redump:13"}}}},
		Game{ID: "bad-code-ps2", Title: "Bad Code", Releases: []Release{{Codes: []string{"000001000054"}, From: []string{"redump:14"}}}},
		Game{ID: "shared-code-ps2", Title: "Shared Code", Releases: []Release{{Codes: []string{"0000001000054"}, From: []string{"redump:15"}}}},
		Game{ID: "no-from-ps2", Title: "No From", Releases: []Release{{}}},
		Game{ID: strings.Repeat("a", 120) + "-ps2", Title: "Long", Releases: []Release{{From: []string{"redump:16"}}}},
		Game{ID: "old-ps2", Title: "Old", Year: 1900, Releases: []Release{{From: []string{"redump:17"}}}},
	)
	err := Validate(f)
	if err == nil {
		t.Fatal("Validate accepted a broken file")
	}
	for _, want := range []string{
		`"Bad ID": must be a lowercase slug`,
		`"silent-hill-2-ps3": must end in -ps2`,
		`"zone-of-the-enders-ps2": duplicated`,
		"no-title-ps2: title is required",
		"no-releases-ps2: no releases",
		`bad-region-ps2: unknown region "NTSC-K"`,
		`bad-region-ps2: release has unknown region "Korea"`,
		`bad-code-ps2: code "000001000054" is not a normalized 13-digit code`,
		"shared-code-ps2: code 0000001000054 already belongs to spider-man-web-of-shadows-ps2",
		"no-from-ps2: release has no source",
		"longer than 120",
		"old-ps2: implausible release year 1900",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in:\n%v", want, err)
		}
	}
	if err := Validate(spiderManFile()); err != nil {
		t.Errorf("a valid file failed: %v", err)
	}
	if err := Validate(File{Platform: "PS 2"}); err == nil {
		t.Error("a platform that is not a slug must fail")
	}
}
