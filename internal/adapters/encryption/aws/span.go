package aws

import (
	"context"
	"errors"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/encryption"
)

// outcomeCanceled is the encryption.outcome value for caller cancellation.
const outcomeCanceled = "canceled"

// startSpan starts the Client span of an encryption operation: the AWS Encryption SDK calls KMS
// and DynamoDB, and nothing below it records those calls. The returned function records the
// operation's result and ends the span.
func startSpan(ctx context.Context, name string) (context.Context, func(err error)) {
	ctx, span := otel.Tracer("encryption").Start(ctx, name, trace.WithSpanKind(trace.SpanKindClient))
	span.SetAttributes(attribute.String("encryption.key_type", "aws_kms"))
	return ctx, func(err error) {
		recordResult(ctx, span, err)
		span.End()
	}
}

// recordResult sets the error status when the operation failed. ctx is the caller's context, not
// the one with the adapter's DynamoDB timeout, so that timeout stays a failure.
func recordResult(ctx context.Context, span trace.Span, err error) {
	if err == nil {
		return
	}
	if ctx.Err() != nil && errors.Is(err, context.Canceled) {
		span.SetAttributes(attribute.String("encryption.outcome", outcomeCanceled))
		return
	}
	var encryptionErr *encryption.EncryptionError
	if errors.As(err, &encryptionErr) {
		span.SetAttributes(attribute.String("error.type", string(encryptionErr.Kind)))
	}
	span.SetStatus(codes.Error, "encryption operation failed")
}
