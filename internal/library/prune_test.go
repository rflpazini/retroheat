package library

import (
	"slices"
	"testing"

	"github.com/rflpazini/retroheat/internal/catalog"
)

// A prune deletes only the rows a build left behind that are nobody's: not
// the catalog's, on a platform the build pushes, on no shelf, saved list or
// report, and named by no code once the push has moved the codes it moves.
// Every row left behind is counted once, so the counts add up to them.
func TestPlanPruneDeletesOnlyWhatIsNobodys(t *testing.T) {
	t.Parallel()
	prev := []GameRow{
		{ID: "gone-ps2", Platform: catalog.PS2},
		{ID: "moved-ps2", Platform: catalog.PS2},
		{ID: "shelved-ps2", Platform: catalog.PS2},
		{ID: "named-ps2", Platform: catalog.PS2},
		{ID: "scanned-ps2", Platform: catalog.PS2, InCatalog: true},
		{ID: "later-psvita", Platform: catalog.Platform("psvita")},
		{ID: "built-ps2", Platform: catalog.PS2},
	}
	left := []string{"gone-ps2", "moved-ps2", "shelved-ps2", "named-ps2", "scanned-ps2", "later-psvita"}
	codes := []CodeRow{
		{Code: "0000005000017", GameID: "moved-ps2", Source: SourceRedump},
		{Code: "0000005000024", GameID: "named-ps2", Source: SourceVGCollect},
		{Code: "0000005000031", GameID: "shelved-ps2", Source: SourceRedump},
	}
	// The push gives moved-ps2's only code to the game that took its place.
	pushing := []CodeRow{{Code: "0000005000017", GameID: "built-ps2", Source: SourceRedump}}
	held := map[string]bool{"shelved-ps2": true}

	got := PlanPrune(left, prev, codes, pushing, held)
	if !slices.Equal(got.Delete, []string{"gone-ps2", "moved-ps2"}) {
		t.Errorf("Delete = %v", got.Delete)
	}
	if got.Held != 1 || got.Coded != 1 || got.InCatalog != 1 || got.Waiting != 1 {
		t.Errorf("kept = %+v", got)
	}
	if n := len(got.Delete) + got.Held + got.Coded + got.InCatalog + got.Waiting; n != len(left) {
		t.Errorf("the counts add up to %d, want the %d rows left behind", n, len(left))
	}
}

// With nothing left behind there is nothing to read or delete.
func TestPlanPruneOfNothing(t *testing.T) {
	t.Parallel()
	if got := PlanPrune(nil, nil, nil, nil, nil); len(got.Delete)+got.Held+got.Coded+got.InCatalog+got.Waiting != 0 {
		t.Errorf("PlanPrune(nothing) = %+v", got)
	}
}
