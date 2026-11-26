package bootstrap

import (
	"context"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/mfg"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
)

// mfgOrderProfiles answers MFG's port for the document profile of the order a subcontract operation
// serves (WBS S7-03, apparel plugin design 5.4) from TRD's OrderProfile v1,
// brant_trd.order_profile_v1, run with MFG's own executor inside MFG's read: no lock, no data
// scope, as PUR runs it for its commitment lines. MFG has no Context Map edge to TRD (its only
// upstream is PUR, R23), so the composition root adapts TRD's published SQL instead of MFG importing
// TRD's api (as qltItems does for QLT and CAT).
type mfgOrderProfiles struct{}

var _ mfg.OrderProfiles = mfgOrderProfiles{}

func (mfgOrderProfiles) OrderProfile(ctx context.Context, exec bentopg.Executor, orderID string) (string, bool, error) {
	return trdapi.ScanOrderProfile(exec.QueryRow(ctx, trdapi.OrderProfileSQL, trdapi.OrderProfileArgs(orderID)...).Scan)
}
