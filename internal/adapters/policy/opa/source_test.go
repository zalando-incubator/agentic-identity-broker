package opa

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

var governedDecision = decision("governed", "company.impersonation", "result")

func TestConsumerDescriptors(t *testing.T) {
	assert.Equal(t, Consumer{
		ConfigField:     "oauth2_authorization_server.impersonation.opa",
		EvaluateSpan:    "tokenexchange.impersonation.opa_evaluate",
		ActionAttribute: "impersonation.authorization.action", NameAttribute: "impersonation.rule",
		MetricPrefix: "tokenexchange.impersonation_opa", LogSubject: "impersonation policy",
		EventPrefix: "oauth2_server.impersonation_policy",
	}, ImpersonationConsumer)
	assert.Equal(t, Consumer{
		ConfigField:     "token_exchange.authorization.opa",
		EvaluateSpan:    "tokenexchange.token_exchange.opa_evaluate",
		ActionAttribute: "token_exchange.authorization.action",
		MetricPrefix:    "tokenexchange.token_exchange_opa", LogSubject: "token exchange policy",
		EventPrefix: "token_exchange.policy",
	}, TokenExchangeConsumer)
}

func TestConsumerSourcesHaveIndependentLifecycles(t *testing.T) {
	server := newBundleServer(t)
	server.publish(t, "policy", "r1", map[string]string{"/p.rego": allowPolicy}, governance(true))
	cfg := ports.OPAEngineConfig{Policy: ports.OPAPolicyLocation{ConfigFile: server.bootstrap(t, "", "policy")}}
	start := func(consumer Consumer) ports.PolicySource {
		t.Helper()
		src, err := NewPolicySource(cfg, []ports.PolicyDecisionRef{governedDecision}, requireDecisions("governed"), consumer, discardLogger())
		require.NoError(t, err)
		t.Cleanup(func() { src.Stop(context.Background()) })
		require.NoError(t, awaitReady(t, src, 10*time.Second))
		return src
	}
	impersonation, exchange := start(ImpersonationConsumer), start(TokenExchangeConsumer)
	first, held := impersonation.Current(), exchange.Current()
	assert.NotEqual(t, first.AdmissionID(), held.AdmissionID())
	impersonation.Stop(context.Background())
	impersonation.Stop(context.Background())
	server.publish(t, "policy", "r2", map[string]string{"/p.rego": allowPolicy}, governance(false))
	require.Eventually(t, func() bool { return exchange.Current().Label() == "policy=r2" }, 10*time.Second, 50*time.Millisecond)
	assert.Same(t, first, impersonation.Current())
	assert.Equal(t, ports.PolicyAllow, evaluate(t, held))
	assert.Equal(t, ports.PolicyDeny, evaluate(t, exchange.Current()))
}

func TestConsumerConfigurationErrors(t *testing.T) {
	for _, tc := range []struct {
		name     string
		consumer Consumer
		prefix   string
	}{
		{"impersonation", ImpersonationConsumer, ""},
		{"token exchange", TokenExchangeConsumer, "token_exchange.authorization.opa."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTree(t, dir, map[string]string{"invalid.yaml": "decision_logs: {}\n", "token.yaml": "services:\n  bundles:\n    url: https://example.com\n    credentials: {plugin: aib_bearer_token_file}\nbundles:\n  policy: {service: bundles, resource: policy.tar.gz}\nplugins:\n  aib_bearer_token_file:\n    path: relative\n"})
			for _, input := range []struct {
				location ports.OPAPolicyLocation
				err      string
			}{
				{ports.OPAPolicyLocation{}, "policy: invalid_document"},
				{ports.OPAPolicyLocation{Path: "relative"}, "policy.path: path_not_absolute"},
				{ports.OPAPolicyLocation{ConfigFile: "relative"}, "policy.config_file: path_not_absolute"},
				{ports.OPAPolicyLocation{ConfigFile: filepath.Join(dir, "invalid.yaml")}, "policy.config_file: unsupported_key key decision_logs"},
				{ports.OPAPolicyLocation{ConfigFile: filepath.Join(dir, "token.yaml")}, "plugins.aib_bearer_token_file.path: path_not_absolute"},
			} {
				src, err := NewPolicySource(ports.OPAEngineConfig{Policy: input.location}, []ports.PolicyDecisionRef{governedDecision}, admitAll, tc.consumer, discardLogger())
				assert.Nil(t, src)
				require.EqualError(t, err, tc.prefix+input.err)
			}
		})
	}
}

func startManaged(t *testing.T, bootstrap string, admit ports.PolicyAdmission, decisions ...ports.PolicyDecisionRef) ports.PolicySource {
	t.Helper()
	src, err := NewPolicySource(ports.OPAEngineConfig{
		Policy: ports.OPAPolicyLocation{ConfigFile: bootstrap},
	}, decisions, admit, ImpersonationConsumer, discardLogger())
	require.NoError(t, err)
	t.Cleanup(func() { src.Stop(context.Background()) })
	return src
}

func awaitReady(t *testing.T, src ports.PolicySource, timeout time.Duration) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return src.AwaitReady(ctx)
}

func evaluate(t *testing.T, rev ports.PolicyRevision) ports.PolicyAction {
	t.Helper()
	action, err := rev.Evaluate(context.Background(), "governed", ports.PolicyInput{})
	require.NoError(t, err)
	return action
}

func TestManagedSourceReadyOnFirstAdmittedSnapshot(t *testing.T) {
	server := newBundleServer(t)
	server.publish(t, "impersonation", "r1", map[string]string{"/p.rego": allowPolicy}, governance(true))
	src := startManaged(t, server.bootstrap(t, "", "impersonation"), requireDecisions("governed"), governedDecision)

	require.NoError(t, awaitReady(t, src, 10*time.Second))
	rev := src.Current()
	require.NotNil(t, rev)
	assert.Equal(t, "impersonation=r1", rev.Label())
	assert.NotEmpty(t, rev.AdmissionID())
	assert.Equal(t, ports.PolicyAllow, evaluate(t, rev))

	server.publish(t, "impersonation", "r2", map[string]string{"/p.rego": allowPolicy}, governance(false))
	require.Eventually(t, func() bool { return src.Current().Label() == "impersonation=r2" }, 10*time.Second, 50*time.Millisecond)
	assert.Equal(t, ports.PolicyDeny, evaluate(t, src.Current()))
	assert.Equal(t, ports.PolicyAllow, evaluate(t, rev), "a held revision is immutable")
	assert.NotEqual(t, rev.AdmissionID(), src.Current().AdmissionID())

	held := src.Current()
	server.publish(t, "impersonation", "r2", map[string]string{"/p.rego": allowPolicy}, governance(true))
	require.Eventually(t, func() bool { return src.Current().AdmissionID() != held.AdmissionID() }, 10*time.Second, 50*time.Millisecond)
	assert.Equal(t, held.Label(), src.Current().Label())
}

func TestManagedSourceKeepsTheActiveRevision(t *testing.T) {
	server := newBundleServer(t)
	server.publish(t, "impersonation", "r1", map[string]string{"/p.rego": allowPolicy}, governance(true))
	src := startManaged(t, server.bootstrap(t, "", "impersonation"), requireDecisions("governed"), governedDecision)
	require.NoError(t, awaitReady(t, src, 10*time.Second))
	r1 := src.Current()

	for name, publish := range map[string]func(){
		"compile failure": func() {
			server.publish(t, "impersonation", "bad", map[string]string{"/p.rego": "package company.impersonation\n\nresult := undefined_fn(1)\n"}, nil)
		},
		"prohibited builtin": func() {
			server.publish(t, "impersonation", "send", map[string]string{"/p.rego": "package company.impersonation\n\nimport rego.v1\n\nresult := http.send({\"method\": \"GET\", \"url\": \"http://127.0.0.1:1\"})\n"}, nil)
		},
		"decision absent": func() {
			server.publish(t, "impersonation", "absent", map[string]string{"/p.rego": "package other\n\nimport rego.v1\n\nresult := {\"action\": \"allow\"}\n"}, nil)
		},
		"fetch failure": func() { server.set(func(s *bundleServer) { s.failing = true }) },
	} {
		t.Run(name, func(t *testing.T) {
			server.mu.Lock()
			before := server.requests
			server.mu.Unlock()
			publish()
			require.Eventually(t, func() bool {
				server.mu.Lock()
				defer server.mu.Unlock()
				return server.requests > before+1
			}, 10*time.Second, 50*time.Millisecond)
			assert.Same(t, r1, src.Current())
			assert.Equal(t, ports.PolicyAllow, evaluate(t, src.Current()))
			server.set(func(s *bundleServer) { s.failing = false })
		})
	}
}

func TestManagedSourceRequiresEveryConfiguredBundleInOneSnapshot(t *testing.T) {
	server := newBundleServer(t)
	server.publish(t, "governance", "g1", map[string]string{"/p.rego": allowPolicy}, governance(true), "company", "governance")
	server.publish(t, "lookup", "l1", map[string]string{"/lookup.rego": "package lookup\n\nimport rego.v1\n\nx := http.send({\"method\": \"GET\", \"url\": \"http://127.0.0.1:1\"})\n"}, nil, "lookup")
	src := startManaged(t, server.bootstrap(t, "", "governance", "lookup"), requireDecisions("governed"), governedDecision)

	err := awaitReady(t, src, 3*time.Second)
	var notReady *ports.PolicyNotReadyError
	require.ErrorAs(t, err, &notReady)
	assert.Equal(t, string(reasonProhibitedBuiltin), notReady.Reason)
	assert.Nil(t, src.Current(), "a usable first-bundle subset is never admitted")

	server.publish(t, "lookup", "l2", map[string]string{"/lookup.rego": "package lookup\n\nimport rego.v1\n\nx := 1\n"}, nil, "lookup")
	require.NoError(t, awaitReady(t, src, 10*time.Second))
	assert.Equal(t, "governance=g1,lookup=l2", src.Current().Label())
}

func TestManagedSourceAllOrNothingAdmission(t *testing.T) {
	server := newBundleServer(t)
	server.publish(t, "impersonation", "r1", map[string]string{"/p.rego": allowPolicy}, governance(true))
	second := decision("second", "company.second", "result")
	src := startManaged(t, server.bootstrap(t, "", "impersonation"), requireDecisions("governed", "second"), governedDecision, second)

	err := awaitReady(t, src, 3*time.Second)
	var notReady *ports.PolicyNotReadyError
	require.ErrorAs(t, err, &notReady)
	assert.Equal(t, string(reasonDecisionAbsent), notReady.Reason)
	assert.Equal(t, "second", notReady.Name)
}

func TestManagedSourceStartupBoundWithoutBundles(t *testing.T) {
	server := newBundleServer(t)
	server.set(func(s *bundleServer) { s.failing = true })
	src := startManaged(t, server.bootstrap(t, "", "impersonation"), admitAll, governedDecision)
	start := time.Now()
	err := awaitReady(t, src, time.Second)
	require.Error(t, err)
	assert.Less(t, time.Since(start), 3*time.Second)
	assert.Nil(t, src.Current())
}

func TestManagedSourceEvaluatesWhileAFetchStalls(t *testing.T) {
	server := newBundleServer(t)
	server.publish(t, "impersonation", "r1", map[string]string{"/p.rego": allowPolicy}, governance(true))
	src := startManaged(t, server.bootstrap(t, "", "impersonation"), admitAll, governedDecision)
	require.NoError(t, awaitReady(t, src, 10*time.Second))
	server.set(func(s *bundleServer) { s.latency = 30 * time.Second })
	time.Sleep(1500 * time.Millisecond)
	start := time.Now()
	assert.Equal(t, ports.PolicyAllow, evaluate(t, src.Current()))
	assert.Less(t, time.Since(start), time.Second)
}

func TestManagedSourceRevisionSwapsUnderConcurrentEvaluation(t *testing.T) {
	server := newBundleServer(t)
	server.publish(t, "impersonation", "r0", map[string]string{"/p.rego": allowPolicy}, governance(true))
	src := startManaged(t, server.bootstrap(t, "", "impersonation"), admitAll, governedDecision)
	require.NoError(t, awaitReady(t, src, 10*time.Second))

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				rev := src.Current()
				first, err := rev.Evaluate(ctx, "governed", nil)
				if ctx.Err() != nil {
					return
				}
				assert.NoError(t, err)
				second, err := rev.Evaluate(ctx, "governed", nil)
				if ctx.Err() != nil {
					return
				}
				assert.NoError(t, err)
				assert.Equal(t, first, second, "one revision gives one answer")
			}
		}()
	}
	for i := 1; ctx.Err() == nil && i < 4; i++ {
		server.publish(t, "impersonation", "r", map[string]string{"/p.rego": allowPolicy}, governance(i%2 == 0))
		time.Sleep(1100 * time.Millisecond)
	}
	wg.Wait()
}

func TestConcurrentCandidatesKeepPolicyAndDataTogether(t *testing.T) {
	for _, consumer := range []Consumer{ImpersonationConsumer, TokenExchangeConsumer} {
		t.Run(consumer.LogSubject, func(t *testing.T) {
			s := &source{decisions: []ports.PolicyDecisionRef{governedDecision}, admit: requireDecisions("governed"),
				telemetry: newConsumerTelemetry(consumer, discardLogger()), instance: "concurrent", admitted: make(chan struct{})}
			candidate := func(generation int) candidateInput {
				return candidateInput{
					modules: map[string]string{"/p.rego": fmt.Sprintf(`package company.impersonation
import rego.v1
default result := {"action": "deny"}
result := {"action": "allow"} if data.snapshot.generation == %d
`, generation)},
					data:  map[string]any{"snapshot": map[string]any{"generation": generation}},
					label: "policy=", configured: []string{"policy"}, activated: []string{"policy"},
				}
			}
			require.True(t, s.consider(t.Context(), candidate(0)))
			held := s.Current()
			var wg sync.WaitGroup
			for worker := range 4 {
				wg.Go(func() {
					for iteration := range 8 {
						assert.True(t, s.consider(t.Context(), candidate(1+worker*8+iteration)))
						rev := s.Current()
						for range 2 {
							action, err := rev.Evaluate(t.Context(), "governed", nil)
							if err != nil {
								t.Errorf("evaluate concurrent revision: %v", err)
								return
							}
							assert.Equal(t, ports.PolicyAllow, action, "policy and data must come from the same candidate")
						}
						assert.Equal(t, "policy=", rev.Label())
					}
				})
			}
			wg.Wait()
			assert.NotEqual(t, held.AdmissionID(), s.Current().AdmissionID(), "an empty manifest revision is not identity")
			assert.Equal(t, ports.PolicyAllow, evaluate(t, held))
		})
	}
}

func TestCandidateAdmissionRequiresExactRulesAndCompleteBundles(t *testing.T) {
	for _, consumer := range []Consumer{ImpersonationConsumer, TokenExchangeConsumer} {
		t.Run(consumer.LogSubject, func(t *testing.T) {
			s := &source{decisions: []ports.PolicyDecisionRef{governedDecision}, admit: requireDecisions("governed"),
				telemetry: newConsumerTelemetry(consumer, discardLogger()), instance: "exact", admitted: make(chan struct{})}
			valid := candidateInput{modules: map[string]string{"/p.rego": allowPolicy}, data: governance(true),
				label: "policy=r1", configured: []string{"policy", "lookup"}, activated: []string{"policy", "lookup"}}
			require.True(t, s.consider(t.Context(), valid))
			held := s.Current()
			for _, tc := range []struct {
				name, module string
				data         map[string]any
				activated    []string
				reason       revisionReason
			}{
				{"data only", "package unrelated\nimport rego.v1\nvalue := true\n", map[string]any{"company": map[string]any{"impersonation": map[string]any{"result": map[string]any{"action": "allow"}}}}, valid.activated, reasonDecisionAbsent},
				{"nested only", "package company.impersonation.result\nimport rego.v1\naction := \"allow\"\n", nil, valid.activated, reasonDecisionAbsent},
				{"incomplete bundles", allowPolicy, governance(false), []string{"policy"}, reasonBundlesIncomplete},
			} {
				t.Run(tc.name, func(t *testing.T) {
					candidate := valid
					candidate.modules, candidate.data, candidate.activated = map[string]string{"/p.rego": tc.module}, tc.data, tc.activated
					assert.False(t, s.consider(t.Context(), candidate))
					require.NotNil(t, s.lastRejection)
					assert.Equal(t, tc.reason, s.lastRejection.reason)
					assert.Same(t, held, s.Current())
					assert.Equal(t, ports.PolicyAllow, evaluate(t, held))
				})
			}
		})
	}
}

func TestManagedSourceStopIsIdempotent(t *testing.T) {
	server := newBundleServer(t)
	path := server.bootstrap(t, "", "impersonation")
	src, err := NewPolicySource(ports.OPAEngineConfig{Policy: ports.OPAPolicyLocation{ConfigFile: path}},
		[]ports.PolicyDecisionRef{governedDecision}, admitAll, ImpersonationConsumer, discardLogger())
	require.NoError(t, err)
	src.Stop(context.Background())
	src.Stop(context.Background())
}

func TestManagedSourceRejectedBundleBlocksOtherBundlesUntilRepublished(t *testing.T) {
	server := newBundleServer(t)
	lookup := func(body string) map[string]string {
		return map[string]string{"/lookup.rego": "package lookup\n\nimport rego.v1\n\n" + body + "\n"}
	}
	server.publish(t, "governance", "g1", map[string]string{"/p.rego": allowPolicy}, governance(true), "company", "governance")
	server.publish(t, "lookup", "l1", lookup("x := 1"), nil, "lookup")
	src := startManaged(t, server.bootstrap(t, "", "governance", "lookup"), admitAll, governedDecision)
	require.NoError(t, awaitReady(t, src, 10*time.Second))
	active := src.Current()

	server.publish(t, "lookup", "l2", lookup(`x := http.send({"method": "GET", "url": "http://127.0.0.1:1"})`), nil, "lookup")
	time.Sleep(1500 * time.Millisecond)
	server.publish(t, "governance", "g2", map[string]string{"/p.rego": allowPolicy}, governance(false), "company", "governance")
	time.Sleep(2500 * time.Millisecond)
	assert.Same(t, active, src.Current(), "every candidate still contains the rejected lookup bundle")

	server.publish(t, "lookup", "l3", lookup("x := 2"), nil, "lookup")
	require.Eventually(t, func() bool { return src.Current().Label() == "governance=g2,lookup=l3" }, 10*time.Second, 50*time.Millisecond)
	assert.Equal(t, ports.PolicyDeny, evaluate(t, src.Current()))
}
