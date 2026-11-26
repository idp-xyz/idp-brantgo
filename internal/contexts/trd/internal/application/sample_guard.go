package application

import (
	"fmt"

	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/quote"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
)

// refuseApparelCitations refuses a quote of another document profile that names a sample stage,
// cites a cost BOM or states a delivery tolerance: only the apparel freeze checks the first two
// (SampleGuard v1, CostBOMGuard v1), and only an apparel contract ships short or over
// (ADR-BR-EXT-007).
func refuseApparelCitations(d quote.Data, path string) error {
	if d.CostBOM != nil {
		return plugin.ProfileMismatch(path + "/cost_bom_ref")
	}
	if d.DeliveryTolerance != nil {
		return plugin.ProfileMismatch(path + "/delivery_tolerance")
	}
	for i, l := range d.Lines {
		if l.SampleStage != "" {
			return plugin.ProfileMismatch(fmt.Sprintf("%s/lines/%d/sample_stage", path, i))
		}
	}
	return nil
}
