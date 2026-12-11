package normalizer

import (
	"strings"
	"testing"
)

func TestConditionsMayCallFunctionsWithoutEffects(t *testing.T) {
	allowed := []string{
		`isValidIBAN(req.Iban)`,
		`!isValidIBAN(req.Iban)`,
		`len(req.Items) > 0 && len(req.Items) <= 100`,
		`strings.HasPrefix(req.Code, "DE")`,
		`!req.StartsAt.IsZero() && req.StartsAt.Before(time.Now().UTC())`,
		`s.CanSubmitQuote(ctx, req.CompanyID)`,
		`s.CompanyService.IsMember(ctx, req.CompanyID, req.UserID)`,
		`utf8.RuneCountInString(strings.TrimSpace(req.Name)) <= 80`,
		`req.Total*100 >= float64(minCents)`,
	}
	for _, condition := range allowed {
		if msg := validateSafeConditionExpr(condition); msg != "" {
			t.Errorf("%s: %s", condition, msg)
		}
	}
	refused := []string{
		`s.QuoteRepo.Delete(ctx, req.ID) == nil`,
		`s.UserRepo.FindByID(ctx, req.ID) != nil`,
		`s.Tx.WithTx(ctx, nil) == nil`,
		`s.txManager.WithTx(ctx, nil) == nil`,
		`func() bool { return true }()`,
		`append(items, x) != nil`,
		`check(func() bool { return true })`,
		`x := 1`,
	}
	for _, condition := range refused {
		if msg := validateSafeConditionExpr(condition); msg == "" {
			t.Errorf("%s must be refused", condition)
		}
	}
}

// A condition, a mapping.Assign value and a call argument (logic.Call,
// service.Call, flow.Call, a query argument, an event payload value) follow
// one rule (flowexpr.Safe): mapping.Assign and the arguments refused every
// call — len(req.Lines) was an error there — while a composite literal in a
// mapping.Assign was accepted with anything inside it (backlog 56).
func TestOneExpressionRuleForConditionsValuesAndArguments(t *testing.T) {
	allowed := []string{
		`len(req.Lines)`,
		`strings.TrimSpace(req.Name)`,
		`s.CanSubmitQuote(ctx, req.CompanyID)`,
		`port.ReleaseRequest{CompanyID: req.CompanyID, At: time.Now().UTC()}`,
		`uuid.NewString()`,
		`[]byte(req.Body)`,
		`req.Total * 100`,
		`items[len(items)-1].ID`,
		`!req.Archived && req.Total > 0`,
		`map[string]any{"id": req.ID}`,
	}
	refused := []string{
		`s.QuoteRepo.Delete(ctx, req.ID)`,
		`port.X{ID: s.UserRepo.NextID(ctx)}`,
		`[]port.X{port.X{ID: s.Tx.ID()}}`,
		`func() int { return 1 }()`,
		`port.X{Run: func() {}}`,
		`append(items, x)`,
		`<-ch`,
		`v.(string)`,
	}
	checks := map[string]func(string) string{
		"condition":            validateSafeConditionExpr,
		"mapping.Assign value": validateMappingAssignSafeValue,
		"call argument":        validateSafeCallArgExpr,
	}
	for what, check := range checks {
		for _, expr := range allowed {
			if msg := check(expr); msg != "" {
				t.Errorf("%s %s: %s", what, expr, msg)
			}
		}
		for _, expr := range refused {
			if msg := check(expr); msg == "" {
				t.Errorf("%s %s must be refused", what, expr)
			}
		}
	}
}

// "{{" is not template syntax in a flow expression (backlog 88): every
// expression is Go, where "{{" opens a composite literal with an elided type
// or sits in a string literal. The checks skipped every value containing it,
// so a repository call inside []T{{…}} passed; bare template text now fails
// to parse, with a hint where template text belongs.
func TestExpressionsWithDoubleBracesAreChecked(t *testing.T) {
	checks := map[string]func(string) string{
		"condition":            validateSafeConditionExpr,
		"mapping.Assign value": func(v string) string { return validateValueExpr(v) + validateMappingAssignSafeValue(v) },
		"argument":             validateSafeCallArgExpr,
	}
	for name, check := range checks {
		for _, ok := range []string{
			`len([]port.Line{{ID: req.ID}}) > 0`,
			`map[string]port.Line{"a": {Name: strings.TrimSpace(req.Name)}} != nil`,
			`"Hello {{.Name}}" != req.Greeting`,
		} {
			if msg := check(ok); msg != "" {
				t.Errorf("%s %s: refused: %s", name, ok, msg)
			}
		}
		if msg := check(`len([]port.Line{{ID: s.TenderRepo.Delete(ctx, req.ID)}}) > 0`); !strings.Contains(msg, "Unsafe") {
			t.Errorf("%s: a repository call inside []T{{…}} is accepted: %q", name, msg)
		}
		if msg := check(`{{.Ready}}`); !strings.Contains(msg, "template text belongs inside a string literal") {
			t.Errorf("%s: template text is not refused with the hint: %q", name, msg)
		}
	}
}
