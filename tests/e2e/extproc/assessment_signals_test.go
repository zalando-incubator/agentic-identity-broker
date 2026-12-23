// This test is not an acceptance scenario. It covers FR-061 and SR-007 of
// specs/20261123-194542-decision-model-tool-approvals/spec.md.
package extproc_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	extprocconfig "github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/extproc/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/extproc/helpers"
)

var _ = Describe("Signals of the tool call assessment", func() {
	const credential = "synthetic-decision-credential"
	var (
		spans  *tracetest.SpanRecorder
		reader *sdkmetric.ManualReader
		e      *assessmentEnvironment
	)

	BeforeEach(func() {
		spans = tracetest.NewSpanRecorder()
		reader = sdkmetric.NewManualReader()
		tracers := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
		meters := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
		previousTracers, previousMeters := otel.GetTracerProvider(), otel.GetMeterProvider()
		otel.SetTracerProvider(tracers)
		otel.SetMeterProvider(meters)
		DeferCleanup(func() {
			otel.SetTracerProvider(previousTracers)
			otel.SetMeterProvider(previousMeters)
			Expect(tracers.Shutdown(context.Background())).To(Succeed())
			Expect(meters.Shutdown(context.Background())).To(Succeed())
		})
		credentialFile := filepath.Join(GinkgoT().TempDir(), "token")
		Expect(os.WriteFile(credentialFile, []byte(credential+"\n"), 0o600)).To(Succeed())
		e = startAssessmentEnvironment(extprocconfig.AssessmentModeAutoApprove, func(cfg *extprocconfig.Config) {
			cfg.Authorization.Assessment.CredentialFile = credentialFile
			cfg.Authorization.Assessment.RequestTimeout = 300 * time.Millisecond
		})
	})

	AfterEach(func() { e.stop() })

	It("contain no argument value, definition text, question text, or credential", func() {
		external, internal := fixtures.ShareArguments("editor", externalDomain), fixtures.ShareArguments("reader", "example.com")
		expectWaiting(e.call("drive.share_file", external))
		e.list()
		expectWaiting(e.call("drive.share_file", external))
		e.answer(fixtures.InternalShareAnswers())
		Expect(e.call("drive.share_file", internal)).To(helpers.BeForwardedRequestBody())
		e.answer(fixtures.InternalShareAnswers()[1:])
		expectWaiting(e.call("drive.share_file", internal))
		e.endpoint.Respond(http.StatusInternalServerError, "synthetic endpoint failure")
		expectWaiting(e.call("drive.share_file", internal))
		e.endpoint.Delay(time.Minute)
		expectWaiting(e.call("drive.share_file", internal))
		Expect(e.endpoint.Requests()).To(HaveLen(5))
		Expect(e.endpoint.Requests()[0].Header.Get("Authorization")).To(Equal("Bearer " + credential))

		var signals strings.Builder
		statuses := map[string]bool{}
		for _, record := range e.logs.records() {
			encoded, err := json.Marshal(record)
			Expect(err).NotTo(HaveOccurred())
			signals.Write(encoded)
			if status, ok := record["assessment_status"].(string); ok {
				statuses[status] = true
			}
		}
		Expect(statuses).To(Equal(map[string]bool{"complete": true, "incomplete": true, "timeout": true, "unavailable": true, "definition_missing": true}))
		assessments := 0
		for _, span := range spans.Ended() {
			encoded, err := json.Marshal(tracetest.SpanStubFromReadOnlySpan(span))
			Expect(err).NotTo(HaveOccurred())
			signals.Write(encoded)
			for _, item := range span.Attributes() {
				_, _ = fmt.Fprintln(&signals, item.Key, item.Value.String())
			}
			if span.Name() == "extproc.assessment" {
				assessments++
			}
		}
		Expect(assessments).To(Equal(6))
		var metrics metricdata.ResourceMetrics
		Expect(reader.Collect(context.Background(), &metrics)).To(Succeed())
		encoded, err := json.Marshal(metrics)
		Expect(err).NotTo(HaveOccurred())
		signals.Write(encoded)
		Expect(signals.String()).To(ContainSubstring("extproc.assessment.requests"))

		forbidden := []string{
			credential, "1Zx9QpL0aB3", externalDomain, "example.com\"", "grantee_domain", "transfer_ownership",
			"The grantee gets access at once", "Access level to grant", "Make the grantee the owner",
			"Employees of Example Corp", "synthetic endpoint failure",
		}
		for _, question := range extprocconfig.DefaultAssessmentQuestions() {
			forbidden = append(forbidden, question.Instructions)
			for _, level := range question.Levels {
				forbidden = append(forbidden, level.Description)
			}
			if question.YesWhen != "" {
				forbidden = append(forbidden, question.YesWhen, question.NoWhen)
			}
		}
		for _, value := range forbidden {
			Expect(signals.String()).NotTo(ContainSubstring(value))
		}
	})
})
