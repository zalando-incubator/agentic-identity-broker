package aws

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

// TestSpanStatus asserts the kind, the status and the result attributes of the encryption spans
// (OPENTELEMETRY.md sections 3.3 and 3.4).
func TestSpanStatus(t *testing.T) {
	const testKEK = "AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyA="
	adapter, _, err := NewAWSEncryption(testKEK, "", 0, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("create adapter: %v", err)
	}
	encryptionContext := map[string]string{"service_id": "oauth2"}
	ciphertext, err := adapter.Encrypt(context.Background(), []byte("token"), encryptionContext)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancelExpired := context.WithTimeout(context.Background(), 0)
	t.Cleanup(cancelExpired)
	timingOut := &AWSAdapter{
		logger: slog.New(slog.DiscardHandler),
		encryptionClient: &testMockEncryptionSDKClient{onCall: func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		}},
		dynamoDBTimeout: time.Millisecond,
	}

	tests := []struct {
		name      string
		span      string
		run       func() error
		errorType string
		outcome   string
	}{
		{
			name: "encrypt",
			span: "encryption.encrypt",
			run: func() error {
				_, err := adapter.Encrypt(context.Background(), []byte("token"), encryptionContext)
				return err
			},
		},
		{
			name: "decrypt",
			span: "encryption.decrypt",
			run: func() error {
				_, err := adapter.Decrypt(context.Background(), ciphertext, encryptionContext)
				return err
			},
		},
		{
			name: "decrypt context mismatch",
			span: "encryption.decrypt",
			run: func() error {
				_, err := adapter.Decrypt(context.Background(), ciphertext, map[string]string{"service_id": "github"})
				return err
			},
			errorType: "context_mismatch",
		},
		{
			name: "encrypt dynamodb timeout",
			span: "encryption.encrypt",
			run: func() error {
				_, err := timingOut.Encrypt(context.Background(), []byte("token"), encryptionContext)
				return err
			},
			errorType: "kek_unavailable",
		},
		{
			name: "decrypt caller deadline",
			span: "encryption.decrypt",
			run: func() error {
				_, err := adapter.Decrypt(expired, ciphertext, encryptionContext)
				return err
			},
			errorType: "kek_unavailable",
		},
		{
			name: "encrypt canceled by the caller",
			span: "encryption.encrypt",
			run: func() error {
				_, err := adapter.Encrypt(canceled, []byte("token"), encryptionContext)
				return err
			},
			outcome: "canceled",
		},
		{
			name: "decrypt canceled by the caller",
			span: "encryption.decrypt",
			run: func() error {
				_, err := adapter.Decrypt(canceled, ciphertext, encryptionContext)
				return err
			},
			outcome: "canceled",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := tracetest.NewSpanRecorder()
			provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
			previous := otel.GetTracerProvider()
			otel.SetTracerProvider(provider)
			t.Cleanup(func() {
				otel.SetTracerProvider(previous)
				_ = provider.Shutdown(context.Background())
			})

			err := tt.run()
			if wantErr := tt.errorType != "" || tt.outcome != ""; (err != nil) != wantErr {
				t.Fatalf("error = %v, want error %t", err, wantErr)
			}

			spans := recorder.Ended()
			if len(spans) != 1 || spans[0].Name() != tt.span {
				t.Fatalf("ended spans = %d, want one %s span", len(spans), tt.span)
			}
			span := spans[0]
			if span.SpanKind() != trace.SpanKindClient {
				t.Errorf("kind = %s, want client", span.SpanKind())
			}
			attributes := map[string]string{}
			for _, attr := range span.Attributes() {
				attributes[string(attr.Key)] = attr.Value.String()
			}
			if attributes["error.type"] != tt.errorType {
				t.Errorf("error.type = %q, want %q", attributes["error.type"], tt.errorType)
			}
			if attributes["encryption.outcome"] != tt.outcome {
				t.Errorf("encryption.outcome = %q, want %q", attributes["encryption.outcome"], tt.outcome)
			}
			wantStatus := codes.Unset
			if tt.errorType != "" {
				wantStatus = codes.Error
			}
			if span.Status().Code != wantStatus {
				t.Errorf("status = %s, want %s", span.Status().Code, wantStatus)
			}
		})
	}
}
