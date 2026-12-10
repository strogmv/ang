package flowexpr

import "testing"

func TestSafe(t *testing.T) {
	for expr, want := range map[string]bool{
		"req.UserID":                         true,
		`"active"`:                           true,
		"_webhookBuyer || _webhookSeller":    true,
		"!offer.Archived && offer.Total > 0": true,
		"time.Time{}":                        true,
		"port.ReleaseTenderStockRequest{CompanyID: award.WinnerCompanyID, AwardID: award.ID}": true,
		"uuid.NewString()":                              true,
		"time.Now().UTC().Format(time.RFC3339)":         true,
		"strings.TrimSpace(req.Name)":                   true,
		"port.X{ID: uuid.NewString()}":                  true,
		"a + b":                                         true,
		"len(req.Lines) * 2":                            true,
		"s.CompanyService.IsMember(ctx, req.CompanyID)": true,
		"[]byte(req.Body)":                              true,
		"map[string][]int{\"a\": {1, 2}}":               true,
		"[...]string{\"a\"}":                            true,
		"&port.X{ID: req.ID}":                           true,
		"items[len(items)-1]":                           true,
		"func() int { return 1 }()":                     false,
		"port.X{Run: func() {}}":                        false,
		"s.QuoteRepo.Delete(ctx, req.ID)":               false,
		"port.X{ID: s.UserRepo.NextID(ctx)}":            false,
		"[]port.X{port.X{ID: s.Tx.ID()}}":               false,
		"s.txManager.WithTx(ctx, nil)":                  false,
		"append(items, x)":                              false,
		"delete(m, k)":                                  false,
		"<-ch":                                          false,
		"v.(string)":                                    false,
		"a << 2":                                        false,
	} {
		got, err := SafeSource(expr)
		if err != nil {
			t.Errorf("%s: %v", expr, err)
			continue
		}
		if got != want {
			t.Errorf("Safe(%s) = %v, want %v", expr, got, want)
		}
	}
	if _, err := SafeSource("x :="); err == nil {
		t.Error("a statement does not parse as an expression")
	}
}
