package flowexpr

import (
	"fmt"
	"go/token"
	"sort"
	"strings"
)

// StepRef is a Go expression an argument of a flow step holds.
type StepRef struct {
	Arg  string
	Expr string
	// Local holds the names the step itself binds while it evaluates Expr:
	// the `as` of list.Filter, list.Find, list.Any, list.All and map.Build.
	Local map[string]struct{}
}

// StepRefs lists the Go expressions the arguments of a step with action and
// args hold, each (argument, expression) once, in the order of the action's
// entry in stepRefArgs; the values of a map argument by key. The scope checks
// of the normalizer and of flowsem read a step through it: each had its own
// table of these arguments and they disagreed on 53 of 175 actions (backlog
// 81), flowsem's for list.Filter even dropped the `as` variable.
func StepRefs(action string, args map[string]any) []StepRef {
	var out []StepRef
	seen := map[string]bool{}
	add := func(arg, expr string, local map[string]struct{}) {
		expr = strings.TrimSpace(expr)
		key := arg + "\x00" + expr
		if expr == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, StepRef{Arg: arg, Expr: expr, Local: local})
	}
	var local map[string]struct{}
	if as, _ := args["as"].(string); token.IsIdentifier(strings.TrimSpace(as)) {
		local = map[string]struct{}{strings.TrimSpace(as): {}}
	}
	for _, a := range stepRefArgs(action) {
		switch a.kind {
		case oneExpr:
			add(a.name, text(args[a.name]), nil)
		case exprList:
			for _, expr := range exprs(args[a.name]) {
				add(a.name, expr, nil)
			}
		case exprMap:
			for _, expr := range mapValues(args[a.name]) {
				add(a.name, expr, nil)
			}
		case scopedExpr:
			add(a.name, text(args[a.name]), local)
		case exprOrElse:
			if v := text(args[a.name]); v != "" {
				add(a.name, v, nil)
			} else {
				add(a.orElse, text(args[a.orElse]), nil)
			}
		}
	}
	return out
}

// RefArgs lists the arguments of action that hold Go expressions, in the
// order StepRefs reads them (flowsem's action catalog: requires_vars).
func RefArgs(action string) []string {
	var names []string
	seen := map[string]bool{}
	for _, a := range stepRefArgs(action) {
		for _, name := range []string{a.name, a.orElse} {
			if name != "" && !seen[name] {
				seen[name] = true
				names = append(names, name)
			}
		}
	}
	return names
}

type argKind uint8

const (
	oneExpr    argKind = iota // a string
	exprList                  // a string or a list of strings
	exprMap                   // the values of a map
	scopedExpr                // a string, read with the step's `as` bound
	exprOrElse                // a string, or else the string of orElse
)

type refArg struct {
	name   string
	kind   argKind
	orElse string
}

func argsOf(kind argKind, names []string) []refArg {
	out := make([]refArg, len(names))
	for i, name := range names {
		out[i] = refArg{name: name, kind: kind}
	}
	return out
}

func t(names ...string) []refArg      { return argsOf(oneExpr, names) }
func l(names ...string) []refArg      { return argsOf(exprList, names) }
func m(names ...string) []refArg      { return argsOf(exprMap, names) }
func scoped(names ...string) []refArg { return argsOf(scopedExpr, names) }
func firstOf(name, orElse string) []refArg {
	return []refArg{{name: name, kind: exprOrElse, orElse: orElse}}
}

func refs(parts ...[]refArg) []refArg {
	var out []refArg
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// stepRefArgs is the one table of the arguments of each action that hold Go
// expressions. An action it does not know is read for the arguments most
// actions use.
func stepRefArgs(action string) []refArg {
	switch action {
	case "repo.Find", "repo.Get", "repo.GetForUpdate", "repo.Save", "repo.Delete", "repo.List", "db.Get", "db.List", "db.Insert", "db.Update", "db.Delete", "db.Lock", "db.SelectForUpdate":
		return refs(t("input"))
	case "repo.Exists":
		return refs(t("input"))
	case "repo.Count":
		return refs(t("input"))
	case "repo.Query", "db.Query":
		return refs(t("input"), l("args"))
	case "repo.Upsert", "db.Upsert":
		return refs(t("input"))
	case "mapping.Assign":
		return refs(t("value"))
	case "mapping.Map":
		return refs(t("input", "from"))
	case "logic.Check", "flow.If", "flow.While":
		return refs(t("condition"))
	case "logic.Call", "service.Call":
		return refs(l("args"))
	case "flow.Switch":
		return refs(t("value"))
	case "flow.For":
		return refs(t("each"))
	case "list.Append":
		return refs(t("item"))
	case "list.Paginate":
		return refs(t("input", "offset", "limit"))
	case "list.Sort":
		return refs(t("items"))
	case "list.Enrich":
		return refs(t("items", "lookupInput"))
	case "math.Expr":
		return refs(t("expr"))
	case "value.Coalesce":
		return refs(l("values"))
	case "time.Add":
		return refs(t("input", "duration"))
	case "time.Sub":
		return refs(t("a", "b"))
	case "time.Diff":
		return refs(t("from", "to"))
	case "str.Normalize":
		return refs(t("input"))
	case "errors.New":
		return refs(t("message", "status", "code"))
	case "errors.Map":
		return refs(t("input"))
	case "enum.Validate":
		return refs(t("value"))
	case "auth.RequireRole":
		return refs(t("userID", "companyID"))
	case "auth.CheckRole":
		return refs(t("user"))
	case "rbac.CheckPermission":
		return refs(t("user"))
	case "audit.Log":
		return refs(t("actor", "company", "event"))
	case "entity.PatchNonZero", "entity.PatchValidated":
		return refs(t("target", "from"))
	case "field.CopyNonEmpty":
		return refs(t("from", "to"))
	case "storage.Download", "storage.GetURL", "storage.Delete":
		return refs(t("key"))
	case "storage.List":
		return refs(t("prefix"))
	case "jwt.Sign":
		return refs(t("claims", "secret"))
	case "jwt.Verify":
		return refs(t("token", "secret"))
	case "token.Generate":
		return refs(t("subject", "purpose", "claims", "secret", "ttl"))
	case "token.Verify":
		return refs(t("token", "purpose", "secret"))
	case "crypto.Hash":
		return refs(t("input"))
	case "event.Wait":
		return refs(t("timeout", "match"))
	case "event.Match":
		return refs(t("event", "match"))
	case "event.Publish", "event.Outbox", "event.Broadcast":
		return refs(t("payload"), m("payloadMap"))
	case "notification.Dispatch", "notify.Dispatch":
		return refs(t("userID", "entityID", "payload"))
	case "notify.Send", "notify.Email":
		return refs(t("to", "template", "text", "subject", "html", "data"))
	case "approval.Request":
		return refs(t("approvalKey", "title", "requestedBy", "approvers", "policy", "payload", "description", "deadline", "ttl"))
	case "approval.Wait":
		return refs(t("approvalId", "timeout"))
	case "approval.Decide":
		return refs(t("approvalId", "decision", "actor", "reason"))
	case "policy.Check":
		return refs(t("user", "companyID", "status", "code", "throw"))
	case "policy.Evaluate", "policy.Require", "policy.Decide":
		return refs(t("policyKey", "subject", "resource", "operation", "tenant", "attrs", "context", "status", "code", "throw"))
	case "exec.Run", "exec.Stream":
		return refs(t("cmd", "stdin", "timeout"), l("args"))
	case "fs.WriteFile":
		return refs(t("path", "data"))
	case "fs.ReadFile", "fs.Remove", "archive.ZipDir":
		return refs(t("path"))
	case "http.Call", "http.Request", "http.SOAP", "http.RetryPolicy":
		return refs(t("url", "body", "timeout", "auth"), m("headers", "query"))
	case "http.Paginate":
		return refs(t("url", "body", "timeout", "cursor", "next"), m("headers", "query"))
	case "queue.Enqueue", "dlq.Publish":
		return refs(t("subject", "payload", "reason", "timeout"))
	case "queue.Dequeue":
		return refs(t("subject", "timeout"))
	case "queue.Ack", "queue.Nack":
		return refs(t("subject", "messageID", "reason"))
	case "webhook.Send":
		return refs(t("url", "payload", "event"))
	case "webhook.VerifySignature":
		return refs(t("payload", "signature", "secret"))
	case "webhook.Ack":
		return refs(t("body"))
	case "state.Get":
		return refs(t("key", "default"))
	case "state.Set":
		return refs(t("key", "value", "ttl"))
	case "state.Delete":
		return refs(t("key"))
	case "idem.DeriveKey", "idempotency.DeriveKey":
		return refs(l("from"), t("prefix"))
	case "idem.Check", "idempotency.Check", "idem.SaveResult", "idempotency.SaveResult":
		return refs(t("key", "ttl"))
	case "dedupe.Once":
		return refs(t("key", "ttl"))
	case "ratelimit.Check", "ratelimit.Limit":
		return refs(t("key", "throw"))
	case "quota.Check":
		return refs(t("key", "throw"))
	case "budget.Check":
		return refs(t("key", "throw"))
	case "budget.Consume":
		return refs(t("key", "tokens", "ttl"))
	case "profile.Require":
		return refs(t("key", "tier", "throw"))
	case "context.Trim":
		return refs(t("input", "strategy"))
	case "openai.Chat":
		return refs(t("system", "system_context", "user_message", "history", "model", "budget", "prompt_cache_key"))
	case "stream.Emit":
		return refs(t("data"))
	case "concurrency.Limit", "concurrency.Run":
		return refs(t("key", "throw"))
	case "mutex.With":
		return refs(t("key", "wait", "poll", "throw"))
	case "circuit.Check", "circuit.RecordSuccess", "circuit.RecordFailure", "circuit.Breaker":
		return refs(t("name", "throw", "openTTL"))
	case "bulkhead.Acquire", "bulkhead.Run":
		return refs(t("name", "throw"))
	case "str.Format":
		return refs(t("template"), l("args"))
	case "str.Concat":
		return refs(l("parts"))
	case "str.StripMarkdown":
		return refs(t("input"))
	case "time.Format":
		return refs(t("input", "format"))
	case "math.Op", "num.Add", "num.Sub", "num.Mul", "num.Div":
		return refs(t("a", "b", "value"))
	case "jsonpath.Get", "jsonpath.Set":
		return refs(t("input", "path", "value"))
	case "cast.ToString", "json.Parse", "json.Marshal", "regex.Match", "regex.Replace", "base64.Encode", "base64.Decode", "url.Parse", "url.Build", "query.Encode", "query.Decode", "hash.Sum", "hash.HMAC", "oauth2.Token", "oauth2.Refresh", "crypto.Encrypt", "crypto.Decrypt", "secret.Get", "config.Get", "model.Resolve":
		return refs(t("input", "key", "path", "url", "value", "pattern", "replacement", "secret", "name"))
	case "template.Render":
		return refs(t("template", "data"))
	case "map.Get":
		return refs(t("input", "key", "default"))
	case "map.Has":
		return refs(t("input", "key"))
	case "map.Set":
		return refs(t("input", "key", "value"))
	case "map.Merge":
		return refs(t("left", "right"))
	case "flow.Call":
		return refs(m("args"))
	case "list.Filter", "list.Find", "list.Any", "list.All":
		return refs(t("from"), scoped("condition"))
	case "map.Build":
		return refs(t("from"), scoped("key", "value"))
	case "time.Parse":
		return refs(firstOf("value", "input"))
	case "storage.Upload":
		return refs(firstOf("data", "input"), t("key"))
	case "cache.Get", "cache.Del":
		return refs(t("key"))
	case "cache.Set":
		return refs(t("key", "value"))
	case "openai.Stream", "claude.Chat":
		return refs(t("system", "system_context", "user_message", "history", "model"))
	default:
		return refs(
			t("input", "from", "value", "to", "key", "data", "url", "path", "payload", "token", "claims",
				"subject", "messageID", "reason", "signature", "secret", "actor", "company", "user", "companyID",
				"target", "resource", "operation", "tenant", "attrs", "context", "timeout", "ttl", "deadline",
				"event", "body", "match", "id", "prefix", "a", "b", "name", "tier", "window", "tokens", "strategy"),
			l("args", "parts", "from"),
			m("headers", "query", "payloadMap"),
		)
	}
}

// text is a string argument; any other value holds no expression.
func text(v any) string {
	s, _ := v.(string)
	return s
}

func exprs(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case []string:
		return x
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			out = append(out, anyText(item))
		}
		return out
	}
	return nil
}

func mapValues(v any) []string {
	var keys []string
	values := map[string]string{}
	switch x := v.(type) {
	case map[string]string:
		for k, val := range x {
			keys = append(keys, k)
			values[k] = val
		}
	case map[string]any:
		for k, val := range x {
			keys = append(keys, k)
			values[k] = anyText(val)
		}
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, values[k])
	}
	return out
}

func anyText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

// Undeclared is a name an expression of a step reads that nothing declares.
type Undeclared struct {
	Arg  string // the argument holding the expression
	Name string
}

// UndeclaredNames lists the roots (Roots) of the expressions of a step that
// are neither known (KnownRoot), bound by the step (StepRef.Local) nor
// declared in the flow's scope, which declared reports: the one scope check
// of a step, the normalizer's and flowsem's UNDECLARED_FLOW_VAR.
func UndeclaredNames(action string, args map[string]any, declared func(name string) bool) []Undeclared {
	var out []Undeclared
	for _, ref := range StepRefs(action, args) {
		for _, root := range Roots(ref.Expr) {
			if _, local := ref.Local[root]; local || KnownRoot(root) || declared(root) {
				continue
			}
			out = append(out, Undeclared{Arg: ref.Arg, Name: root})
		}
	}
	return out
}
