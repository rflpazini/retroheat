package library

// Prune is what a prune of the rows a build left behind does: the ids it
// deletes, and how many rows it keeps, each for its first reason.
type Prune struct {
	Delete []string
	// InCatalog: rows marked as the catalog's (the scan job's games).
	InCatalog int
	// Waiting: rows on a platform the catalog does not have yet, which a
	// build does not push.
	Waiting int
	// Held: rows a shelf, a saved list, a barcode report or a price history
	// names.
	Held int
	// Coded: rows a code still names once the push has written its codes.
	Coded int
}

// PlanPrune sorts the rows a build left behind (left, ids of prev rows) into
// those nobody needs and those kept. codes are the database's code rows
// naming them; pushing the codes the push writes, which move a code to the
// game the push gives it; held the ids people's shelves, saved lists and
// reports name, or that have price history. Every row in left is counted once.
func PlanPrune(left []string, prev []GameRow, codes, pushing []CodeRow, held map[string]bool) Prune {
	rows := make(map[string]GameRow, len(prev))
	for _, g := range prev {
		rows[g.ID] = g
	}
	moves := make(map[string]string, len(pushing))
	for _, c := range pushing {
		moves[c.Code] = c.GameID
	}
	named := map[string]bool{}
	for _, c := range codes {
		if to, ok := moves[c.Code]; !ok || to == c.GameID {
			named[c.GameID] = true
		}
	}
	var p Prune
	for _, id := range left {
		switch g := rows[id]; {
		case g.InCatalog:
			p.InCatalog++
		case !g.Platform.Valid():
			p.Waiting++
		case held[id]:
			p.Held++
		case named[id]:
			p.Coded++
		default:
			p.Delete = append(p.Delete, id)
		}
	}
	return p
}
