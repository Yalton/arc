package gate

import (
	"time"

	"github.com/Yalton/arc/internal/beads"
)

// activeTileContracts loads active bead tile contracts for root. Replaced in tests.
var activeTileContracts = func(root string) ([]beads.TileContract, error) {
	if !beads.HasWorkspace(root) {
		return nil, nil
	}
	c, _ := beads.Open(root)
	if c == nil {
		return nil, nil
	}
	c.Timeout = 2 * time.Second
	return beads.ActiveTileContracts(c)
}

// checkTile enforces active/claimed bead "numbered tile" contracts
// (allowed_paths and read_only_interfaces) during local pre-commit / working-tree
// gate runs. Whole-tree (--all) and PR (--base) runs skip this check unless
// TileContracts are explicitly supplied on ctx.
func checkTile(ctx *Context) ([]Finding, error) {
	if ctx.Changes == nil {
		return nil, nil
	}
	contracts := ctx.TileContracts
	if contracts == nil {
		if ctx.All || ctx.Base {
			return nil, nil
		}
		var err error
		contracts, err = activeTileContracts(ctx.Root)
		if err != nil {
			return []Finding{{
				Severity: Info,
				Message:  "tile check skipped: " + err.Error(),
			}}, nil
		}
	}
	if len(contracts) == 0 {
		return nil, nil
	}
	var out []Finding
	for _, fc := range ctx.Changes.Files {
		if v := beads.CheckContracts(contracts, fc.Path); v != nil {
			out = append(out, Finding{
				Severity: Error,
				Path:     fc.Path,
				Entry:    "bead:" + v.BeadID,
				Message:  v.Message,
			})
		}
	}
	return out, nil
}
