package flowsem

import (
	"testing"

	"github.com/strogmv/ang/angir/flowexpr"
)

// RAW_GO_EXPR_IN_ASSIGN follows the rule of every other expression a step
// holds (flowexpr.Safe), as the normalizer's mapping.Assign check does.
func TestIsSafeMappingAssignValueIsTheOneRule(t *testing.T) {
	for _, value := range []string{
		"req.UserID",
		"_webhookBuyer || _webhookSeller",
		"port.ReleaseTenderStockRequest{CompanyID: award.WinnerCompanyID, AwardID: award.ID}",
		"strings.TrimSpace(req.Name)",
		"len(req.Lines)",
		"port.X{ID: s.UserRepo.NextID(ctx)}",
		"func() int { return 1 }()",
		"a + b",
	} {
		want, _ := flowexpr.SafeSource(value)
		if got := isSafeMappingAssignValue(value); got != want {
			t.Errorf("isSafeMappingAssignValue(%q) = %v, flowexpr.Safe says %v", value, got, want)
		}
	}
	if !isSafeMappingAssignValue("") {
		t.Error("an empty value is reported as missing, not as raw Go")
	}
}
