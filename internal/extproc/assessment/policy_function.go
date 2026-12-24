package assessment

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/open-policy-agent/opa/v1/ast"
	"github.com/open-policy-agent/opa/v1/rego"
	"github.com/open-policy-agent/opa/v1/types"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
)

// PolicyFunctionName is the name of the function that a policy calls to get the assessment.
const PolicyFunctionName = "aib.assessment"

var errRequested = rego.NewHaltError(errors.New("assessment requested"))

type (
	evaluationKey struct{}
	resultLogKey  struct{}
)

// Evaluation is the state of one policy evaluation. The function reads it from the context.
type Evaluation struct {
	mode config.AssessmentMode
	// assessment is nil if the first call of the function stops the evaluation.
	assessment *Assessment
	calls      atomic.Int32
}

// WithEvaluation gives evaluation to the policy evaluation that uses the returned context.
func WithEvaluation(ctx context.Context, evaluation *Evaluation) context.Context {
	return context.WithValue(ctx, evaluationKey{}, evaluation)
}

// EvaluationFromContext returns the state of the evaluation, or nil.
func EvaluationFromContext(ctx context.Context) *Evaluation {
	evaluation, _ := ctx.Value(evaluationKey{}).(*Evaluation)
	return evaluation
}

// WithResultLog returns a map that gets the result of the function in the form of the cache of the
// policy engine for non-deterministic functions. That cache itself would also hold the operands and
// the results of each other non-deterministic function, which can contain argument values.
func WithResultLog(ctx context.Context) (context.Context, map[string]any) {
	log := map[string]any{}
	return context.WithValue(ctx, resultLogKey{}, log), log
}

// Called reports whether the evaluation called the function.
func (e *Evaluation) Called() bool {
	return e != nil && e.calls.Load() > 0
}

// Recorded returns the assessment that the function returned in an enabled mode.
func (e *Evaluation) Recorded() (config.AssessmentMode, Assessment, bool) {
	if !e.Called() || e.assessment == nil || e.assessment.Status == statusDisabled {
		return "", Assessment{}, false
	}
	return e.mode, *e.assessment, true
}

// Requested reports whether err is the stop of an evaluation at the first call of the function.
func Requested(err error) bool {
	return errors.Is(err, errRequested)
}

// PolicyFunctionDeclaration returns the declaration that the policy engine and its tooling need.
func PolicyFunctionDeclaration() *ast.Builtin {
	return &ast.Builtin{Name: PolicyFunctionName, Decl: types.NewFunction(nil, types.A), Nondeterministic: true}
}

func init() {
	declaration := PolicyFunctionDeclaration()
	rego.RegisterBuiltinDyn(&rego.Function{
		Name:             declaration.Name,
		Decl:             declaration.Decl,
		Nondeterministic: declaration.Nondeterministic,
		Memoize:          true,
	}, func(bctx rego.BuiltinContext, _ []*ast.Term) (*ast.Term, error) {
		result := Assessment{Status: statusDisabled}
		if evaluation := EvaluationFromContext(bctx.Context); evaluation != nil {
			evaluation.calls.Add(1)
			if evaluation.assessment == nil {
				return nil, errRequested
			}
			result = *evaluation.assessment
		}
		value, err := ast.InterfaceToValue(result.Object())
		if err != nil {
			return nil, rego.NewHaltError(err)
		}
		if log, ok := bctx.Context.Value(resultLogKey{}).(map[string]any); ok {
			log[declaration.Name] = map[string]any{"[]": result.Object()}
		}
		return ast.NewTerm(value), nil
	})
}
