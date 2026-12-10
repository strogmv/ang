package compiler

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/strogmv/ang/angir/normalizer"
)

var routeParam = regexp.MustCompile(`\{[^}]*\}`)

// checkOperationConflicts refuses operations the router and api/openapi.yaml
// cannot keep apart: two on one route (the method, a WebSocket being the GET
// that upgrades, and the path with its parameter names left out), and
// operationIds that differ only in case (one operationId to the many tools
// and generated clients that fold case). Every conflict is listed, each
// pair in name order.
func checkOperationConflicts(endpoints []normalizer.Endpoint) error {
	sorted := append([]normalizer.Endpoint(nil), endpoints...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].RPC < sorted[j].RPC })
	describe := func(ep normalizer.Endpoint) string {
		return fmt.Sprintf("%s %s (%s)", strings.ToUpper(ep.Method), ep.Path, ep.RPC)
	}
	at := func(ep normalizer.Endpoint) string {
		if ep.Source == "" {
			return ""
		}
		return " at " + ep.Source
	}
	var problems []string
	routes := map[string]normalizer.Endpoint{}
	names := map[string]normalizer.Endpoint{}
	for _, ep := range sorted {
		method := strings.ToUpper(ep.Method)
		if method == "WS" {
			method = "GET"
		}
		route := method + " " + routeParam.ReplaceAllString(strings.TrimRight(ep.Path, "/"), "{}")
		if first, ok := routes[route]; ok {
			problems = append(problems, fmt.Sprintf("%s and %s are one route%s%s", describe(first), describe(ep), at(first), at(ep)))
		} else {
			routes[route] = ep
		}
		folded := strings.ToLower(ep.RPC)
		if first, ok := names[folded]; ok && first.RPC != ep.RPC {
			problems = append(problems, fmt.Sprintf("operationIds %s and %s differ only in case%s%s", first.RPC, ep.RPC, at(first), at(ep)))
		} else if !ok {
			names[folded] = ep
		}
	}
	if len(problems) == 0 {
		return nil
	}
	sort.Strings(problems)
	return fmt.Errorf("operations conflict (rename one or give it another route):\n  %s", strings.Join(problems, "\n  "))
}
