package application

import (
	"fmt"

	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/quote"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
)

// refuseApparelCitations refuses a quote of another document profile that names a sample stage or
// cites a cost BOM: only the apparel freeze checks them (SampleGuard v1, CostBOMGuard v1).
func refuseApparelCitations(d quote.Data, path string) error {
	if d.CostBOM != nil {
		return plugin.ProfileMismatch(path + "/cost_bom_ref")
	}
	for i, l := range d.Lines {
		if l.SampleStage != "" {
			return plugin.ProfileMismatch(fmt.Sprintf("%s/lines/%d/sample_stage", path, i))
		}
	}
	return nil
}
