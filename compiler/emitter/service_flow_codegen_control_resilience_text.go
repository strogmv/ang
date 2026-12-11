package emitter

import (
	"fmt"
	"strings"

	"github.com/strogmv/ang/compiler/flowir"
)

// renderFlowTryText, renderFlowRetryText, renderFlowFallbackText and
// renderFlowTimeoutText write the step as Go text when its *AST renderer
// cannot build the statements.
func renderFlowTryText(st *flowRenderState, step flowir.TypedStep, action flowir.FlowTry, indent int, sfx string) string {
	pad := strings.Repeat("\t", indent)
	doSteps, catchSteps := step.Children["_do"], step.Children["_catch"]
	if len(doSteps) == 0 {
		return ""
	}
	retries, backoffMs := action.Retries, action.BackoffMS

	var b strings.Builder
	writeFlowCapturedVarDecls(&b, st, pad, indent, doSteps, catchSteps)
	b.WriteString(fmt.Sprintf("%s{\n", pad))

	tryRunV, tryErrV, tryMaxV, tryBackoffV := "_tryRun"+sfx, "_tryErr"+sfx, "_tryMax"+sfx, "_tryBackoff"+sfx
	b.WriteString(fmt.Sprintf("%s\t%s := %d\n", pad, tryMaxV, retries))
	b.WriteString(fmt.Sprintf("%s\tif %s < 0 { %s = 0 }\n", pad, tryMaxV, tryMaxV))
	b.WriteString(fmt.Sprintf("%s\t%s := %d\n", pad, tryBackoffV, backoffMs))
	b.WriteString(fmt.Sprintf("%s\t%s := func() error {\n", pad, tryRunV))
	tryState := cloneFlowState(st)
	tryState.returnErrOnly = true
	b.WriteString(renderTypedFlowSteps(tryState, doSteps, indent+2))
	b.WriteString(fmt.Sprintf("%s\t\treturn nil\n", pad))
	b.WriteString(fmt.Sprintf("%s\t}\n", pad))
	b.WriteString(fmt.Sprintf("%s\tvar %s error\n", pad, tryErrV))
	b.WriteString(fmt.Sprintf("%s\tfor _tryAttempt := 0; _tryAttempt <= %s; _tryAttempt++ {\n", pad, tryMaxV))
	b.WriteString(fmt.Sprintf("%s\t\t%s = %s()\n", pad, tryErrV, tryRunV))
	b.WriteString(fmt.Sprintf("%s\t\tif %s == nil {\n", pad, tryErrV))
	b.WriteString(fmt.Sprintf("%s\t\t\tbreak\n", pad))
	b.WriteString(fmt.Sprintf("%s\t\t}\n", pad))
	b.WriteString(fmt.Sprintf("%s\t\tif _tryAttempt < %s && %s > 0 {\n", pad, tryMaxV, tryBackoffV))
	b.WriteString(fmt.Sprintf("%s\t\t\ttime.Sleep(time.Duration(%s) * time.Millisecond)\n", pad, tryBackoffV))
	b.WriteString(fmt.Sprintf("%s\t\t}\n", pad))
	b.WriteString(fmt.Sprintf("%s\t}\n", pad))
	b.WriteString(fmt.Sprintf("%s\tif %s != nil {\n", pad, tryErrV))
	b.WriteString(fmt.Sprintf("%s\t\t_flowLastError = %s\n", pad, tryErrV))
	if len(catchSteps) > 0 {
		b.WriteString(renderTypedFlowSteps(cloneFlowState(st), catchSteps, indent+2))
	} else {
		b.WriteString(errReturn(st, pad+"\t\t", tryErrV))
	}
	b.WriteString(fmt.Sprintf("%s\t}\n", pad))
	b.WriteString(fmt.Sprintf("%s}\n", pad))
	return b.String()
}

func renderFlowRetryText(st *flowRenderState, step flowir.TypedStep, action flowir.FlowRetry, indent int, sfx string) string {
	pad := strings.Repeat("\t", indent)
	doSteps, catchSteps := step.Children["_do"], step.Children["_catch"]
	if len(doSteps) == 0 {
		return ""
	}
	attempts, backoffMs := action.Attempts, action.BackoffMS

	runV, errV, attemptsV, backoffV := "_retryRun"+sfx, "_retryErr"+sfx, "_retryAttempts"+sfx, "_retryBackoff"+sfx
	var b strings.Builder
	writeFlowCapturedVarDecls(&b, st, pad, indent, doSteps, catchSteps)
	b.WriteString(fmt.Sprintf("%s{\n", pad))
	b.WriteString(fmt.Sprintf("%s\t%s := %d\n", pad, attemptsV, attempts))
	b.WriteString(fmt.Sprintf("%s\t%s := %d\n", pad, backoffV, backoffMs))
	b.WriteString(fmt.Sprintf("%s\t%s := func() error {\n", pad, runV))
	retryState := cloneFlowState(st)
	retryState.returnErrOnly = true
	b.WriteString(renderTypedFlowSteps(retryState, doSteps, indent+2))
	b.WriteString(fmt.Sprintf("%s\t\treturn nil\n", pad))
	b.WriteString(fmt.Sprintf("%s\t}\n", pad))
	b.WriteString(fmt.Sprintf("%s\tvar %s error\n", pad, errV))
	b.WriteString(fmt.Sprintf("%s\tfor _tryAttempt := 0; _tryAttempt < %s; _tryAttempt++ {\n", pad, attemptsV))
	b.WriteString(fmt.Sprintf("%s\t\t%s = %s()\n", pad, errV, runV))
	b.WriteString(fmt.Sprintf("%s\t\tif %s == nil {\n", pad, errV))
	b.WriteString(fmt.Sprintf("%s\t\t\tbreak\n", pad))
	b.WriteString(fmt.Sprintf("%s\t\t}\n", pad))
	b.WriteString(fmt.Sprintf("%s\t\tif _tryAttempt+1 < %s && %s > 0 {\n", pad, attemptsV, backoffV))
	b.WriteString(fmt.Sprintf("%s\t\t\ttime.Sleep(time.Duration(%s) * time.Millisecond)\n", pad, backoffV))
	b.WriteString(fmt.Sprintf("%s\t\t}\n", pad))
	b.WriteString(fmt.Sprintf("%s\t}\n", pad))
	b.WriteString(fmt.Sprintf("%s\tif %s != nil {\n", pad, errV))
	b.WriteString(fmt.Sprintf("%s\t\t_flowLastError = %s\n", pad, errV))
	if len(catchSteps) > 0 {
		b.WriteString(renderTypedFlowSteps(cloneFlowState(st), catchSteps, indent+2))
	} else {
		b.WriteString(errReturn(st, pad+"\t\t", errV))
	}
	b.WriteString(fmt.Sprintf("%s\t}\n", pad))
	b.WriteString(fmt.Sprintf("%s}\n", pad))
	return b.String()
}

func renderFlowFallbackText(st *flowRenderState, step flowir.TypedStep, action flowir.FlowFallback, indent int, sfx string) string {
	pad := strings.Repeat("\t", indent)
	mainSteps, fallbackSteps := step.Children["_do"], step.Children["_fallback"]
	if len(mainSteps) == 0 || len(fallbackSteps) == 0 {
		return ""
	}
	runV, errV := "_fbRun"+sfx, "_fbErr"+sfx
	var b strings.Builder
	writeFlowCapturedVarDecls(&b, st, pad, indent, mainSteps, fallbackSteps)
	b.WriteString(fmt.Sprintf("%s{\n", pad))
	b.WriteString(fmt.Sprintf("%s\t%s := func() error {\n", pad, runV))
	fbState := cloneFlowState(st)
	fbState.returnErrOnly = true
	b.WriteString(renderTypedFlowSteps(fbState, mainSteps, indent+2))
	b.WriteString(fmt.Sprintf("%s\t\treturn nil\n", pad))
	b.WriteString(fmt.Sprintf("%s\t}\n", pad))
	b.WriteString(fmt.Sprintf("%s\t%s := %s()\n", pad, errV, runV))
	b.WriteString(fmt.Sprintf("%s\tif %s != nil {\n", pad, errV))
	b.WriteString(fmt.Sprintf("%s\t\t_flowLastError = %s\n", pad, errV))
	b.WriteString(renderTypedFlowSteps(cloneFlowState(st), fallbackSteps, indent+2))
	b.WriteString(fmt.Sprintf("%s\t}\n", pad))
	b.WriteString(fmt.Sprintf("%s}\n", pad))
	return b.String()
}

func renderFlowTimeoutText(st *flowRenderState, step flowir.TypedStep, action flowir.FlowTimeout, indent int, sfx string) string {
	pad := strings.Repeat("\t", indent)
	duration := normalizeFlowExpr(action.Duration.Source)
	doSteps, onTimeout := step.Children["_do"], step.Children["_onTimeout"]
	if duration == "" || len(doSteps) == 0 {
		return ""
	}
	toCtxV, toCancelV, toRunV, toErrV := "_toCtx"+sfx, "_toCancel"+sfx, "_toRun"+sfx, "_toErr"+sfx
	var b strings.Builder
	writeFlowCapturedVarDecls(&b, st, pad, indent, doSteps, onTimeout)
	b.WriteString(fmt.Sprintf("%s{\n", pad))
	b.WriteString(fmt.Sprintf("%s\t%s, %s := context.WithTimeout(ctx, %s)\n", pad, toCtxV, toCancelV, duration))
	b.WriteString(fmt.Sprintf("%s\tdefer %s()\n", pad, toCancelV))
	b.WriteString(fmt.Sprintf("%s\t%s := func(ctx context.Context) error {\n", pad, toRunV))
	toState := cloneFlowState(st)
	toState.returnErrOnly = true
	b.WriteString(renderTypedFlowSteps(toState, doSteps, indent+2))
	b.WriteString(fmt.Sprintf("%s\t\treturn nil\n", pad))
	b.WriteString(fmt.Sprintf("%s\t}\n", pad))
	b.WriteString(fmt.Sprintf("%s\t%s := %s(%s)\n", pad, toErrV, toRunV, toCtxV))
	b.WriteString(fmt.Sprintf("%s\tif %s != nil {\n", pad, toErrV))
	b.WriteString(fmt.Sprintf("%s\t\t_flowLastError = %s\n", pad, toErrV))
	b.WriteString(fmt.Sprintf("%s\t\tif %s.Err() == context.DeadlineExceeded {\n", pad, toCtxV))
	if len(onTimeout) > 0 {
		b.WriteString(renderTypedFlowSteps(cloneFlowState(st), onTimeout, indent+3))
	} else {
		b.WriteString(errReturn(st, pad+"\t\t\t", "errors.New(http.StatusGatewayTimeout, \"TIMEOUT\", \"flow step timed out\")"))
	}
	b.WriteString(fmt.Sprintf("%s\t\t} else {\n", pad))
	b.WriteString(errReturn(st, pad+"\t\t\t", toErrV))
	b.WriteString(fmt.Sprintf("%s\t\t}\n", pad))
	b.WriteString(fmt.Sprintf("%s\t}\n", pad))
	b.WriteString(fmt.Sprintf("%s}\n", pad))
	return b.String()
}

// writeFlowCapturedVarDecls declares, before the block, the variables its
// branches declare (backlog 41, 53), and marks them declared in st so the
// branches assign them and the steps after the block read them.
func writeFlowCapturedVarDecls(b *strings.Builder, st *flowRenderState, pad string, indent int, branches ...[]flowir.TypedStep) {
	newVars := collectTypedFlowBranchNewVars(st, indent, branches...)
	for _, varName := range sortedFlowCapturedVarNames(newVars) {
		b.WriteString(fmt.Sprintf("%svar %s %s\n", pad, varName, newVars[varName].typ))
	}
	declareFlowCapturedVars(st, newVars)
}
