package effects

import (
	"strings"

	"github.com/strogmv/ang/angir/flowexpr"
)

type EffectKind string

const (
	EffectPure    EffectKind = ""
	EffectDB      EffectKind = "db"
	EffectAI      EffectKind = "ai"
	EffectStorage EffectKind = "storage"
	EffectSession EffectKind = "session"
	EffectEvents  EffectKind = "events"
	EffectHTTP    EffectKind = "http"
	EffectCache   EffectKind = "cache"
	EffectState   EffectKind = "state"
	EffectConfig  EffectKind = "config"
	EffectTime    EffectKind = "time"
	EffectID      EffectKind = "id"
	EffectCrypto  EffectKind = "crypto"
)

type SafetyTag string

const (
	RequireSessionPresent SafetyTag = "session.present"
	RequireQuotaChecked   SafetyTag = "quota.checked"
	RequireRateChecked    SafetyTag = "ratelimit.checked"
	RequireBudgetChecked  SafetyTag = "budget.checked"
	RequireTxOpen         SafetyTag = "tx.open"
	RequireIdempotencyKey SafetyTag = "idem.key"

	ProduceSessionPresent SafetyTag = "session.present"
	ProduceQuotaChecked   SafetyTag = "quota.checked"
	ProduceRateChecked    SafetyTag = "ratelimit.checked"
	ProduceBudgetChecked  SafetyTag = "budget.checked"
	ProduceTxOpen         SafetyTag = "tx.open"
	ProduceIdempotencyKey SafetyTag = "idem.key"
	ProduceTokensConsumed SafetyTag = "tokens.consumed"
)

type ActionLogos struct {
	Effect       EffectKind
	RequiresTags []SafetyTag
	ProducesTags []SafetyTag
	RequiresVars []string
	ProducesVar  string
	ChildTags    []SafetyTag
	TxCompatible bool
	RequiresTx   bool
}

var Registry = map[string]ActionLogos{
	"session.Get": {
		Effect:       EffectSession,
		ProducesTags: []SafetyTag{ProduceSessionPresent},
		ProducesVar:  "output",
		TxCompatible: true,
	},
	"quota.Check": {
		Effect:       EffectState,
		RequiresTags: []SafetyTag{RequireSessionPresent},
		ProducesTags: []SafetyTag{ProduceQuotaChecked},
		TxCompatible: true,
	},
	"ratelimit.Check": {
		Effect:       EffectState,
		ProducesTags: []SafetyTag{ProduceRateChecked},
		TxCompatible: true,
	},
	"budget.Check": {
		Effect:       EffectState,
		ProducesTags: []SafetyTag{ProduceBudgetChecked},
		TxCompatible: true,
	},
	"budget.Consume": {
		Effect:       EffectState,
		RequiresTags: []SafetyTag{RequireBudgetChecked},
		ProducesTags: []SafetyTag{ProduceTokensConsumed},
		TxCompatible: true,
	},
	"auth.RequireRole": {
		Effect:       EffectSession,
		RequiresTags: []SafetyTag{RequireSessionPresent},
		TxCompatible: true,
	},
	"auth.CheckRole": {
		Effect:       EffectSession,
		RequiresTags: []SafetyTag{RequireSessionPresent},
		TxCompatible: true,
	},
	"repo.Find": {
		Effect:       EffectDB,
		ProducesVar:  "output",
		TxCompatible: true,
	},
	"repo.Get": {
		Effect:       EffectDB,
		ProducesVar:  "output",
		TxCompatible: true,
	},
	"repo.List": {
		Effect:       EffectDB,
		ProducesVar:  "output",
		TxCompatible: true,
	},
	"repo.Save": {
		Effect:       EffectDB,
		TxCompatible: true,
	},
	"repo.Update": {
		Effect:       EffectDB,
		TxCompatible: true,
	},
	"repo.Delete": {
		Effect:       EffectDB,
		TxCompatible: true,
	},
	"db.Lock": {
		Effect:       EffectDB,
		RequiresTags: []SafetyTag{RequireTxOpen},
		RequiresTx:   true,
		ProducesVar:  "output",
		TxCompatible: true,
	},
	"db.SelectForUpdate": {
		Effect:       EffectDB,
		RequiresTags: []SafetyTag{RequireTxOpen},
		RequiresTx:   true,
		ProducesVar:  "output",
		TxCompatible: true,
	},
	"db.Insert": {
		Effect:       EffectDB,
		TxCompatible: true,
	},
	"db.Update": {
		Effect:       EffectDB,
		TxCompatible: true,
	},
	"openai.Chat": {
		Effect:       EffectAI,
		RequiresTags: []SafetyTag{RequireQuotaChecked, RequireBudgetChecked},
		ProducesTags: []SafetyTag{ProduceTokensConsumed},
		ProducesVar:  "output",
		TxCompatible: false,
	},
	"openai.Stream": {
		Effect:       EffectAI,
		RequiresTags: []SafetyTag{RequireQuotaChecked, RequireBudgetChecked},
		ProducesTags: []SafetyTag{ProduceTokensConsumed},
		ProducesVar:  "output",
		TxCompatible: false,
	},
	"storage.Upload": {
		Effect:       EffectStorage,
		TxCompatible: false,
	},
	"storage.Download": {
		Effect:       EffectStorage,
		ProducesVar:  "output",
		TxCompatible: false,
	},
	"http.Request": {
		Effect:       EffectHTTP,
		RequiresTags: []SafetyTag{RequireRateChecked},
		ProducesVar:  "output",
		TxCompatible: false,
	},
	"http.SOAP": {
		Effect:       EffectHTTP,
		RequiresTags: []SafetyTag{RequireRateChecked},
		ProducesVar:  "output",
		TxCompatible: false,
	},
	"http.Call": {
		Effect:       EffectHTTP,
		RequiresTags: []SafetyTag{RequireRateChecked},
		ProducesVar:  "output",
		TxCompatible: false,
	},
	"event.Publish": {
		Effect:       EffectEvents,
		TxCompatible: true,
	},
	"event.Outbox": {
		Effect:       EffectEvents,
		TxCompatible: true,
	},
	"cache.Get": {
		Effect:       EffectCache,
		ProducesVar:  "output",
		TxCompatible: true,
	},
	"cache.Set": {
		Effect:       EffectCache,
		TxCompatible: true,
	},
	"cache.Del": {
		Effect:       EffectCache,
		TxCompatible: true,
	},
	"config.Get": {
		Effect:       EffectConfig,
		ProducesVar:  "output",
		TxCompatible: true,
	},
	"model.Resolve": {
		Effect:       EffectConfig,
		ProducesVar:  "output",
		TxCompatible: true,
	},
	"stream.Emit": {
		Effect:       EffectPure,
		TxCompatible: false,
	},
	"secret.Get": {
		Effect:       EffectConfig,
		ProducesVar:  "output",
		TxCompatible: true,
	},
	"time.Now": {
		Effect:       EffectTime,
		ProducesVar:  "output",
		TxCompatible: true,
	},
	"uuid.New": {
		Effect:       EffectID,
		ProducesVar:  "output",
		TxCompatible: true,
	},
	"tx.Block": {
		Effect:       EffectDB,
		ChildTags:    []SafetyTag{ProduceTxOpen},
		TxCompatible: true,
	},
	"approval.Request": {
		Effect:       EffectState,
		ProducesVar:  "approvalId",
		TxCompatible: true,
	},
	"approval.Wait": {
		Effect:       EffectState,
		ProducesVar:  "decision",
		TxCompatible: false,
	},
	"approval.Decide": {
		Effect:       EffectState,
		TxCompatible: true,
	},
	"idem.DeriveKey": {
		Effect:       EffectState,
		ProducesTags: []SafetyTag{ProduceIdempotencyKey},
		ProducesVar:  "output",
		TxCompatible: true,
	},
	"idem.Check": {
		Effect:       EffectState,
		RequiresTags: []SafetyTag{RequireIdempotencyKey},
		TxCompatible: true,
	},
	"idem.SaveResult": {
		Effect:       EffectState,
		RequiresTags: []SafetyTag{RequireIdempotencyKey},
		TxCompatible: true,
	},
	"idempotency.DeriveKey": {
		Effect:       EffectState,
		ProducesTags: []SafetyTag{ProduceIdempotencyKey},
		ProducesVar:  "output",
		TxCompatible: true,
	},
	"idempotency.Check": {
		Effect:       EffectState,
		RequiresTags: []SafetyTag{RequireIdempotencyKey},
		TxCompatible: true,
	},
	"idempotency.SaveResult": {
		Effect:       EffectState,
		RequiresTags: []SafetyTag{RequireIdempotencyKey},
		TxCompatible: true,
	},
	"mapping.Assign": {
		Effect:       EffectPure,
		TxCompatible: true,
	},
	"mapping.Map": {
		Effect:       EffectPure,
		TxCompatible: true,
	},
	"logic.Check": {
		Effect:       EffectPure,
		TxCompatible: true,
	},
	"flow.If": {
		Effect:       EffectPure,
		TxCompatible: true,
	},
	"flow.For": {
		Effect:       EffectPure,
		TxCompatible: true,
	},
	"context.Trim": {
		Effect:       EffectPure,
		TxCompatible: true,
	},
}

func LookupLogos(action string) (ActionLogos, bool) {
	action = strings.TrimSpace(action)
	if logos, ok := Registry[action]; ok {
		return enrichLogos(action, logos), true
	}
	if logos, ok := inferByPrefix(action); ok {
		return enrichLogos(action, logos), true
	}
	return ActionLogos{}, false
}

func enrichLogos(action string, logos ActionLogos) ActionLogos {
	if len(logos.RequiresVars) == 0 {
		logos.RequiresVars = flowexpr.RefArgs(action)
	}
	return logos
}

func inferByPrefix(action string) (ActionLogos, bool) {
	switch {
	case strings.HasPrefix(action, "repo."), strings.HasPrefix(action, "db."):
		return ActionLogos{Effect: EffectDB, TxCompatible: true}, true
	case strings.HasPrefix(action, "openai."), strings.HasPrefix(action, "anthropic."), strings.HasPrefix(action, "claude."):
		return ActionLogos{Effect: EffectAI, TxCompatible: false}, true
	case strings.HasPrefix(action, "storage."), strings.HasPrefix(action, "fs."), strings.HasPrefix(action, "archive."), strings.HasPrefix(action, "pdf."), strings.HasPrefix(action, "exec."):
		return ActionLogos{Effect: EffectStorage, TxCompatible: false}, true
	case strings.HasPrefix(action, "session."), strings.HasPrefix(action, "auth."):
		return ActionLogos{Effect: EffectSession, TxCompatible: true}, true
	case strings.HasPrefix(action, "event."), strings.HasPrefix(action, "outbox."), strings.HasPrefix(action, "queue."), strings.HasPrefix(action, "dlq."), strings.HasPrefix(action, "notify."), strings.HasPrefix(action, "notification."):
		return ActionLogos{Effect: EffectEvents, TxCompatible: false}, true
	case strings.HasPrefix(action, "http."), strings.HasPrefix(action, "webhook."), strings.HasPrefix(action, "oauth2."), strings.HasPrefix(action, "mail."), strings.HasPrefix(action, "service."):
		return ActionLogos{Effect: EffectHTTP, TxCompatible: false}, true
	case strings.HasPrefix(action, "cache."):
		return ActionLogos{Effect: EffectCache, TxCompatible: true}, true
	case strings.HasPrefix(action, "state."), strings.HasPrefix(action, "quota."), strings.HasPrefix(action, "budget."), strings.HasPrefix(action, "ratelimit."), strings.HasPrefix(action, "idem."), strings.HasPrefix(action, "idempotency."), strings.HasPrefix(action, "dedupe."), strings.HasPrefix(action, "profile."), strings.HasPrefix(action, "concurrency."), strings.HasPrefix(action, "circuit."), strings.HasPrefix(action, "bulkhead."), strings.HasPrefix(action, "approval."):
		return ActionLogos{Effect: EffectState, TxCompatible: true}, true
	case strings.HasPrefix(action, "config."), strings.HasPrefix(action, "secret."):
		return ActionLogos{Effect: EffectConfig, TxCompatible: true}, true
	case strings.HasPrefix(action, "time."):
		return ActionLogos{Effect: EffectTime, TxCompatible: true}, true
	case strings.HasPrefix(action, "uuid."), strings.HasPrefix(action, "ulid."), strings.HasPrefix(action, "rand."):
		return ActionLogos{Effect: EffectID, TxCompatible: true}, true
	case strings.HasPrefix(action, "hash."), strings.HasPrefix(action, "hmac."), strings.HasPrefix(action, "crypto."), strings.HasPrefix(action, "jwt."):
		return ActionLogos{Effect: EffectCrypto, TxCompatible: true}, true
	case strings.HasPrefix(action, "mapping."), strings.HasPrefix(action, "logic."), strings.HasPrefix(action, "flow."), strings.HasPrefix(action, "field."), strings.HasPrefix(action, "entity."), strings.HasPrefix(action, "enum."), strings.HasPrefix(action, "list."), strings.HasPrefix(action, "map."), strings.HasPrefix(action, "str."), strings.HasPrefix(action, "cast."), strings.HasPrefix(action, "convert."), strings.HasPrefix(action, "num."), strings.HasPrefix(action, "math."), strings.HasPrefix(action, "regex."), strings.HasPrefix(action, "base64."), strings.HasPrefix(action, "url."), strings.HasPrefix(action, "query."), strings.HasPrefix(action, "json."), strings.HasPrefix(action, "jsonpath."), strings.HasPrefix(action, "parallel."), strings.HasPrefix(action, "batch."), strings.HasPrefix(action, "audit."), strings.HasPrefix(action, "rbac."), strings.HasPrefix(action, "policy."), strings.HasPrefix(action, "trace."), strings.HasPrefix(action, "metric."), strings.HasPrefix(action, "log."), strings.HasPrefix(action, "slo."), strings.HasPrefix(action, "fsm."), strings.HasPrefix(action, "plan."), strings.HasPrefix(action, "cue."):
		return ActionLogos{Effect: EffectPure, TxCompatible: true}, true
	default:
		return ActionLogos{}, false
	}
}
