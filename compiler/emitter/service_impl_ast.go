package emitter

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/token"
	"regexp"
	"sort"
	"strings"

	"github.com/strogmv/ang/angir/normalizer"
	"github.com/strogmv/ang/compiler/servicerepos"
)

// serviceImplOptions are target options that change every <Service>Impl.
type serviceImplOptions struct {
	// ServiceConfig (target.service_config): an exported Cfg *config.Config
	// field, set by the constructor to config.Default() (the auth service:
	// to its cfg argument) and by the runtime container to the loaded config.
	ServiceConfig bool
}

func (e *Emitter) serviceImplOptions() serviceImplOptions {
	return serviceImplOptions{ServiceConfig: e.ServiceConfig}
}

func renderServiceImplTypeDecl(svc normalizer.Service, entities []normalizer.Entity, auth *normalizer.AuthDef, opts ...serviceImplOptions) (string, error) {
	repoEntities := serviceImplRepoEntities(svc, entities)
	deps := serviceImplServiceDeps(svc)

	fields := make([]*ast.Field, 0, len(repoEntities)+len(deps)+8)
	for _, ent := range repoEntities {
		fields = append(fields, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent(ExportName(ent) + "Repo")},
			Type:  mustParseExpr("port." + ExportName(ent) + "Repository"),
		})
	}
	for _, dep := range deps {
		fields = append(fields, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent(ExportName(dep) + "Service")},
			Type:  mustParseExpr("port." + ExportName(dep)),
		})
	}
	if serviceImplNeedsTx(svc) {
		fields = append(fields, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent("txManager")},
			Type:  mustParseExpr("port.TxManager"),
		})
		if serviceImplUsesTx(svc) {
			fields = append(fields, &ast.Field{
				Names: []*ast.Ident{ast.NewIdent("Tx")},
				Type:  mustParseExpr("port.TxManager"),
			})
		}
	}
	if auth != nil && auth.Service == svc.Name {
		fields = append(fields, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent("cfg")},
			Type:  mustParseExpr("*config.Config"),
		})
		fields = append(fields, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent("refreshStore")},
			Type:  mustParseExpr("port.RefreshTokenStore"),
		})
	}
	if implOptions(opts).ServiceConfig {
		fields = append(fields, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent("Cfg")},
			Type:  mustParseExpr("*config.Config"),
		})
	}
	if serviceImplHasPublishes(svc) {
		fields = append(fields, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent("publisher")},
			Type:  mustParseExpr("port.Publisher"),
		})
	}
	if serviceImplHasIdempotency(svc) {
		fields = append(fields, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent("idempotency")},
			Type:  mustParseExpr("port.IdempotencyStore"),
		})
	}
	if serviceImplHasOutbox(svc) {
		fields = append(fields, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent("outbox")},
			Type:  mustParseExpr("port.OutboxRepository"),
		})
	}
	if svc.RequiresS3 || serviceImplHasStorageActions(svc) {
		fields = append(fields, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent("storage")},
			Type:  mustParseExpr("port.FileStorage"),
		})
	}
	if serviceImplHasNotificationDispatch(svc) {
		fields = append(fields, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent("dispatcher")},
			Type:  mustParseExpr("port.NotificationDispatcher"),
		})
	}
	if serviceImplHasCacheActions(svc) {
		fields = append(fields, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent("cache")},
			Type:  mustParseExpr("*redis.Client"),
		})
	}
	if serviceImplHasMailSend(svc) {
		fields = append(fields, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent("mailer")},
			Type:  mustParseExpr("port.Mailer"),
		})
	}
	if serviceImplHasQueueDeliveryActions(svc) {
		fields = append(fields, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent("queuePublisher")},
			Type:  mustParseExpr("port.QueuePublisher"),
		})
	}
	if serviceImplHasStateActions(svc) {
		fields = append(fields, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent("stateStore")},
			Type:  mustParseExpr("port.StateStore"),
		})
	}
	if serviceImplHasPolicyActions(svc) {
		fields = append(fields, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent("policyEngine")},
			Type:  mustParseExpr("port.PolicyEngine"),
		})
	}

	gen := &ast.GenDecl{
		Tok: token.TYPE,
		Specs: []ast.Spec{
			&ast.TypeSpec{
				Name: ast.NewIdent(svc.Name + "Impl"),
				Type: &ast.StructType{
					Fields: &ast.FieldList{List: fields},
				},
			},
		},
	}

	var buf bytes.Buffer
	if err := format.Node(&buf, token.NewFileSet(), gen); err != nil {
		return "", fmt.Errorf("format service impl type %s: %w", svc.Name, err)
	}
	return buf.String(), nil
}

func renderServiceImplConstructorDecl(svc normalizer.Service, entities []normalizer.Entity, auth *normalizer.AuthDef, opts ...serviceImplOptions) (string, error) {
	repoEntities := serviceImplRepoEntities(svc, entities)
	deps := serviceImplServiceDeps(svc)

	params := make([]*ast.Field, 0, len(repoEntities)+len(deps)+8)
	elts := make([]ast.Expr, 0, len(repoEntities)+len(deps)+8)

	for _, ent := range repoEntities {
		paramName := lowerFirst(ExportName(ent)) + "Repo"
		fieldName := ExportName(ent) + "Repo"
		params = append(params, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent(paramName)},
			Type:  mustParseExpr("port." + ExportName(ent) + "Repository"),
		})
		elts = append(elts, &ast.KeyValueExpr{Key: ast.NewIdent(fieldName), Value: ast.NewIdent(paramName)})
	}
	for _, dep := range deps {
		paramName := lowerFirst(ExportName(dep)) + "Service"
		fieldName := ExportName(dep) + "Service"
		params = append(params, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent(paramName)},
			Type:  mustParseExpr("port." + ExportName(dep)),
		})
		elts = append(elts, &ast.KeyValueExpr{Key: ast.NewIdent(fieldName), Value: ast.NewIdent(paramName)})
	}
	if serviceImplNeedsTx(svc) {
		params = append(params, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent("txManager")},
			Type:  mustParseExpr("port.TxManager"),
		})
		elts = append(elts, &ast.KeyValueExpr{Key: ast.NewIdent("txManager"), Value: ast.NewIdent("txManager")})
		if serviceImplUsesTx(svc) {
			elts = append(elts, &ast.KeyValueExpr{Key: ast.NewIdent("Tx"), Value: ast.NewIdent("txManager")})
		}
	}
	if auth != nil && auth.Service == svc.Name {
		params = append(params, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent("cfg")},
			Type:  mustParseExpr("*config.Config"),
		})
		params = append(params, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent("refreshStore")},
			Type:  mustParseExpr("port.RefreshTokenStore"),
		})
		elts = append(elts, &ast.KeyValueExpr{Key: ast.NewIdent("cfg"), Value: ast.NewIdent("cfg")})
		elts = append(elts, &ast.KeyValueExpr{Key: ast.NewIdent("refreshStore"), Value: ast.NewIdent("refreshStore")})
	}
	if implOptions(opts).ServiceConfig {
		value := "config.Default()"
		if auth != nil && auth.Service == svc.Name {
			value = "config.OrDefault(cfg)"
		}
		elts = append(elts, &ast.KeyValueExpr{Key: ast.NewIdent("Cfg"), Value: mustParseExpr(value)})
	}
	if serviceImplHasPublishes(svc) {
		params = append(params, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent("publisher")},
			Type:  mustParseExpr("port.Publisher"),
		})
		elts = append(elts, &ast.KeyValueExpr{Key: ast.NewIdent("publisher"), Value: ast.NewIdent("publisher")})
	}
	if serviceImplHasIdempotency(svc) {
		params = append(params, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent("idempotency")},
			Type:  mustParseExpr("port.IdempotencyStore"),
		})
		elts = append(elts, &ast.KeyValueExpr{Key: ast.NewIdent("idempotency"), Value: ast.NewIdent("idempotency")})
	}
	if serviceImplHasOutbox(svc) {
		params = append(params, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent("outbox")},
			Type:  mustParseExpr("port.OutboxRepository"),
		})
		elts = append(elts, &ast.KeyValueExpr{Key: ast.NewIdent("outbox"), Value: ast.NewIdent("outbox")})
	}
	if svc.RequiresS3 || serviceImplHasStorageActions(svc) {
		params = append(params, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent("storage")},
			Type:  mustParseExpr("port.FileStorage"),
		})
		elts = append(elts, &ast.KeyValueExpr{Key: ast.NewIdent("storage"), Value: ast.NewIdent("storage")})
	}
	if serviceImplHasNotificationDispatch(svc) {
		params = append(params, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent("dispatcher")},
			Type:  mustParseExpr("port.NotificationDispatcher"),
		})
		elts = append(elts, &ast.KeyValueExpr{Key: ast.NewIdent("dispatcher"), Value: ast.NewIdent("dispatcher")})
	}
	if serviceImplHasCacheActions(svc) {
		params = append(params, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent("cache")},
			Type:  mustParseExpr("*redis.Client"),
		})
		elts = append(elts, &ast.KeyValueExpr{Key: ast.NewIdent("cache"), Value: ast.NewIdent("cache")})
	}
	if serviceImplHasMailSend(svc) {
		params = append(params, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent("mailer")},
			Type:  mustParseExpr("port.Mailer"),
		})
		elts = append(elts, &ast.KeyValueExpr{Key: ast.NewIdent("mailer"), Value: ast.NewIdent("mailer")})
	}
	if serviceImplHasQueueDeliveryActions(svc) {
		params = append(params, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent("queuePublisher")},
			Type:  mustParseExpr("port.QueuePublisher"),
		})
		elts = append(elts, &ast.KeyValueExpr{Key: ast.NewIdent("queuePublisher"), Value: ast.NewIdent("queuePublisher")})
	}
	if serviceImplHasStateActions(svc) {
		params = append(params, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent("stateStore")},
			Type:  mustParseExpr("port.StateStore"),
		})
		elts = append(elts, &ast.KeyValueExpr{Key: ast.NewIdent("stateStore"), Value: ast.NewIdent("stateStore")})
	}
	if serviceImplHasPolicyActions(svc) {
		params = append(params, &ast.Field{
			Names: []*ast.Ident{ast.NewIdent("policyEngine")},
			Type:  mustParseExpr("port.PolicyEngine"),
		})
		elts = append(elts, &ast.KeyValueExpr{Key: ast.NewIdent("policyEngine"), Value: ast.NewIdent("policyEngine")})
	}

	fd := &ast.FuncDecl{
		Name: ast.NewIdent("New" + svc.Name + "Impl"),
		Type: &ast.FuncType{
			Params: &ast.FieldList{List: params},
			Results: &ast.FieldList{List: []*ast.Field{
				{Type: mustParseExpr("*" + svc.Name + "Impl")},
			}},
		},
		Body: &ast.BlockStmt{
			List: []ast.Stmt{
				&ast.ReturnStmt{
					Results: []ast.Expr{
						&ast.UnaryExpr{
							Op: token.AND,
							X: &ast.CompositeLit{
								Type: ast.NewIdent(svc.Name + "Impl"),
								Elts: elts,
							},
						},
					},
				},
			},
		},
	}

	var buf bytes.Buffer
	if err := format.Node(&buf, token.NewFileSet(), fd); err != nil {
		return "", fmt.Errorf("format service impl constructor %s: %w", svc.Name, err)
	}
	return buf.String(), nil
}

// serviceImplRepoEntities lists the entities whose repositories the service
// implementation holds (servicerepos.Entities); the normalize phase gives
// each of them a repository (backlog 72).
func serviceImplRepoEntities(s normalizer.Service, entities []normalizer.Entity) []string {
	return servicerepos.Entities(s, entities)
}

func serviceImplServiceDeps(s normalizer.Service) []string {
	if len(s.Uses) == 0 {
		return nil
	}
	deps := append([]string{}, s.Uses...)
	sort.Strings(deps)
	return deps
}

func serviceImplNeedsTx(s normalizer.Service) bool {
	var scanSteps func([]normalizer.FlowStep) bool
	scanSteps = func(steps []normalizer.FlowStep) bool {
		for _, step := range steps {
			if step.Action == "tx.Block" || flowStepUsesTxManager(step) {
				return true
			}
			if v, ok := step.Args["_do"].([]normalizer.FlowStep); ok && scanSteps(v) {
				return true
			}
			if v, ok := step.Args["_ifNew"].([]normalizer.FlowStep); ok && scanSteps(v) {
				return true
			}
			if v, ok := step.Args["_ifExists"].([]normalizer.FlowStep); ok && scanSteps(v) {
				return true
			}
			if v, ok := step.Args["_then"].([]normalizer.FlowStep); ok && scanSteps(v) {
				return true
			}
			if v, ok := step.Args["_else"].([]normalizer.FlowStep); ok && scanSteps(v) {
				return true
			}
			if v, ok := step.Args["_default"].([]normalizer.FlowStep); ok && scanSteps(v) {
				return true
			}
			if cases, ok := step.Args["_cases"].(map[string][]normalizer.FlowStep); ok {
				for _, branch := range cases {
					if scanSteps(branch) {
						return true
					}
				}
			}
		}
		return false
	}
	for _, m := range s.Methods {
		if scanSteps(m.Flow) {
			return true
		}
		if implNeedsTx(m.Impl) || helpersNeedTx(m) {
			return true
		}
		if m.Transactional || txFieldRE.MatchString(normalizer.MethodCodeText(m)) {
			return true
		}
	}
	return false
}

// txFieldRE finds s.Tx — the transaction manager under its public name — in
// an operation's Go.
var txFieldRE = regexp.MustCompile(`\bs\.Tx\b`)

// serviceImplUsesTx reports whether an operation's Go reaches s.Tx: the
// service then gets the field Tx, the same port.TxManager as the txManager
// the generated tx.Block and transactional: true use (one constructor
// argument, two names). s.Tx.WithTx(ctx, func(ctx context.Context) error {
// … }) runs the closure in a transaction, or joins the one in ctx.
func serviceImplUsesTx(s normalizer.Service) bool {
	for _, m := range s.Methods {
		if txFieldRE.MatchString(normalizer.MethodCodeText(m)) {
			return true
		}
	}
	return false
}

// implNeedsTx reports whether an impl code block needs the TxManager field:
// declared with tx, or using s.txManager itself, as a raw logic.Call may.
func implNeedsTx(impl *normalizer.MethodImpl) bool {
	return impl != nil && (impl.RequiresTx || strings.Contains(impl.Code, "s.txManager"))
}

// helpersNeedTx reports whether a method helper the operation reaches uses
// s.txManager: the service then needs the field, as when the helper's Go was
// pasted into the operation.
func helpersNeedTx(m normalizer.Method) bool {
	return strings.Contains(m.HelperCode, "s.txManager")
}

// flowStepUsesTxManager keeps dependency injection aligned with an explicitly
// transactional raw logic.Call. Such a call owns its transaction itself and
// therefore must remain a flow.Block rather than be wrapped in a second
// tx.Block, but it still needs the generated TxManager dependency.
func flowStepUsesTxManager(step normalizer.FlowStep) bool {
	for _, key := range []string{"func", "code"} {
		value, ok := step.Args[key].(string)
		if ok && strings.Contains(value, "s.txManager") {
			return true
		}
	}
	return false
}

func serviceImplHasPublishes(s normalizer.Service) bool {
	var scanSteps func([]normalizer.FlowStep) bool
	scanSteps = func(steps []normalizer.FlowStep) bool {
		for _, step := range steps {
			if step.Action == "event.Publish" || step.Action == "event.Broadcast" || step.Action == "event.Wait" || step.Action == "event.Subscribe" {
				return true
			}
			if v, ok := step.Args["_do"].([]normalizer.FlowStep); ok && scanSteps(v) {
				return true
			}
			if v, ok := step.Args["_ifNew"].([]normalizer.FlowStep); ok && scanSteps(v) {
				return true
			}
			if v, ok := step.Args["_ifExists"].([]normalizer.FlowStep); ok && scanSteps(v) {
				return true
			}
			if v, ok := step.Args["_then"].([]normalizer.FlowStep); ok && scanSteps(v) {
				return true
			}
			if v, ok := step.Args["_else"].([]normalizer.FlowStep); ok && scanSteps(v) {
				return true
			}
			if v, ok := step.Args["_default"].([]normalizer.FlowStep); ok && scanSteps(v) {
				return true
			}
			if cases, ok := step.Args["_cases"].(map[string][]normalizer.FlowStep); ok {
				for _, branch := range cases {
					if scanSteps(branch) {
						return true
					}
				}
			}
		}
		return false
	}
	for _, m := range s.Methods {
		if len(m.Publishes) > 0 || scanSteps(m.Flow) {
			return true
		}
	}
	return false
}

func serviceImplHasNotificationDispatch(s normalizer.Service) bool {
	var scanSteps func([]normalizer.FlowStep) bool
	scanSteps = func(steps []normalizer.FlowStep) bool {
		for _, step := range steps {
			if step.Action == "notification.Dispatch" || step.Action == "notify.Dispatch" || step.Action == "notify.Send" || step.Action == "notify.Email" {
				return true
			}
			for _, childKey := range []string{"_do", "_ifNew", "_ifExists", "_then", "_else", "_default", "_catch", "_fallback", "_onTimeout", "_onMissing", "_onMismatch"} {
				if v, ok := step.Args[childKey].([]normalizer.FlowStep); ok && scanSteps(v) {
					return true
				}
			}
			if cases, ok := step.Args["_cases"].(map[string][]normalizer.FlowStep); ok {
				for _, branch := range cases {
					if scanSteps(branch) {
						return true
					}
				}
			}
		}
		return false
	}
	for _, m := range s.Methods {
		if scanSteps(m.Flow) {
			return true
		}
	}
	return false
}

func serviceImplHasIdempotency(s normalizer.Service) bool {
	for _, m := range s.Methods {
		if m.Idempotency {
			return true
		}
	}
	return false
}

func serviceImplHasOutbox(s normalizer.Service) bool {
	for _, m := range s.Methods {
		if m.Outbox {
			return true
		}
	}
	return serviceImplHasFlowAction(s, "event.Outbox")
}

func lowerFirst(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// serviceImplHasFlowAction returns true if any method flow contains the given action (recursive).
func serviceImplHasFlowAction(s normalizer.Service, action string) bool {
	var scanSteps func([]normalizer.FlowStep) bool
	scanSteps = func(steps []normalizer.FlowStep) bool {
		for _, step := range steps {
			if step.Action == action {
				return true
			}
			for _, childKey := range []string{"_do", "_then", "_else", "_ifNew", "_ifExists", "_default", "_catch", "_fallback", "_onTimeout", "_onMissing", "_onMismatch"} {
				if v, ok := step.Args[childKey].([]normalizer.FlowStep); ok && scanSteps(v) {
					return true
				}
			}
			if cases, ok := step.Args["_cases"].(map[string][]normalizer.FlowStep); ok {
				for _, branch := range cases {
					if scanSteps(branch) {
						return true
					}
				}
			}
			if branches, ok := step.Args["_branches"].(map[string][]normalizer.FlowStep); ok {
				for _, branch := range branches {
					if scanSteps(branch) {
						return true
					}
				}
			}
		}
		return false
	}
	for _, m := range s.Methods {
		if scanSteps(m.Flow) {
			return true
		}
	}
	return false
}

func serviceImplHasCacheActions(s normalizer.Service) bool {
	return serviceImplHasFlowAction(s, "cache.Get") ||
		serviceImplHasFlowAction(s, "cache.Set") ||
		serviceImplHasFlowAction(s, "cache.Del")
}

func serviceImplHasStorageActions(s normalizer.Service) bool {
	return serviceImplHasFlowAction(s, "storage.Upload") ||
		serviceImplHasFlowAction(s, "storage.Download") ||
		serviceImplHasFlowAction(s, "storage.GetURL") ||
		serviceImplHasFlowAction(s, "storage.Delete") ||
		serviceImplHasFlowAction(s, "storage.List")
}

func serviceImplHasMailSend(s normalizer.Service) bool {
	return serviceImplHasFlowAction(s, "mail.Send")
}

func serviceImplHasQueueDeliveryActions(s normalizer.Service) bool {
	return serviceImplHasFlowActionWithPrefix(s, "queue.") || serviceImplHasFlowAction(s, "dlq.Publish")
}

func serviceImplHasStateActions(s normalizer.Service) bool {
	if serviceImplHasFlowAction(s, "state.Get") ||
		serviceImplHasFlowAction(s, "state.Set") ||
		serviceImplHasFlowAction(s, "state.Delete") {
		return true
	}
	// Reliability primitives all use stateStore internally
	for _, prefix := range []string{"idem.", "idempotency.", "dedupe.", "ratelimit.", "quota.", "budget.", "profile.", "concurrency.", "circuit.", "bulkhead.", "approval."} {
		if serviceImplHasFlowActionWithPrefix(s, prefix) {
			return true
		}
	}
	return false
}

func serviceImplHasPolicyActions(s normalizer.Service) bool {
	return serviceImplHasFlowActionWithPrefix(s, "policy.")
}

// serviceImplHasFlowActionWithPrefix returns true if any method flow contains an action
// that starts with the given prefix (recursive).
func serviceImplHasFlowActionWithPrefix(s normalizer.Service, prefix string) bool {
	var scanSteps func([]normalizer.FlowStep) bool
	scanSteps = func(steps []normalizer.FlowStep) bool {
		for _, step := range steps {
			if strings.HasPrefix(step.Action, prefix) {
				return true
			}
			for _, childKey := range []string{"_do", "_then", "_else", "_ifNew", "_ifExists", "_default", "_catch", "_fallback", "_onTimeout", "_onMissing", "_onMismatch"} {
				if v, ok := step.Args[childKey].([]normalizer.FlowStep); ok && scanSteps(v) {
					return true
				}
			}
			if cases, ok := step.Args["_cases"].(map[string][]normalizer.FlowStep); ok {
				for _, branch := range cases {
					if scanSteps(branch) {
						return true
					}
				}
			}
			if branches, ok := step.Args["_branches"].(map[string][]normalizer.FlowStep); ok {
				for _, branch := range branches {
					if scanSteps(branch) {
						return true
					}
				}
			}
		}
		return false
	}
	for _, m := range s.Methods {
		if scanSteps(m.Flow) {
			return true
		}
	}
	return false
}

func implOptions(opts []serviceImplOptions) serviceImplOptions {
	if len(opts) == 0 {
		return serviceImplOptions{}
	}
	return opts[0]
}
