// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ssmhost

import (
	"errors"
	"fmt"

	"github.com/eshu-hq/eshu-sdk/factschema"

	"github.com/eshu-hq/eshu-api/internal/factmeta"
)

// SourceOrderKeyField is the node-row map key stamped with SourceOrderKey's output.
const SourceOrderKeyField = "source_order_key"

const (
	sourceOrderKeySeparator       = "|"
	sourceOrderKeyTimestampLayout = "2006-01-02T15:04:05.000000000Z"
)

// SourceOrderKey computes the deterministic order key for one contributing fact.
func SourceOrderKey(env factmeta.Envelope) string {
	return env.ObservedAt.UTC().Format(sourceOrderKeyTimestampLayout) + sourceOrderKeySeparator + env.FactID
}

// PreferMaxSourceOrderKey reports whether candidate should replace existing in a
// byUID deduplication map.
func PreferMaxSourceOrderKey(existing, candidate map[string]any) bool {
	if existing == nil {
		return true
	}
	candidateKey, candidateOK := candidate[SourceOrderKeyField].(string)
	existingKey, existingOK := existing[SourceOrderKeyField].(string)
	if !candidateOK || !existingOK {
		return true
	}
	return candidateKey > existingKey
}

// FactDecodeError wraps a classified *factschema.DecodeError.
type FactDecodeError struct {
	factKind string
	err      *factschema.DecodeError
}

// Error implements error.
func (e *FactDecodeError) Error() string {
	return fmt.Sprintf("decode %s payload: %s", e.factKind, e.err.Error())
}

// Unwrap exposes the underlying *factschema.DecodeError.
func (e *FactDecodeError) Unwrap() error { return e.err }

// Retryable reports that a decode failure is terminal.
func (e *FactDecodeError) Retryable() bool { return false }

// FailureClass returns the durable failure_class the dead-letter row carries.
func (e *FactDecodeError) FailureClass() string { return e.err.Classification }

// NewFactDecodeError wraps a decode error into a FactDecodeError.
func NewFactDecodeError(factKind string, err error) *FactDecodeError {
	var decodeErr *factschema.DecodeError
	if errors.As(err, &decodeErr) {
		return &FactDecodeError{factKind: factKind, err: decodeErr}
	}
	return &FactDecodeError{
		factKind: factKind,
		err: &factschema.DecodeError{
			FactKind:       factKind,
			Classification: factschema.ClassificationInputInvalid,
			Err:            err,
		},
	}
}

// QuarantinedFact records one malformed fact skipped during batch extraction.
type QuarantinedFact struct {
	FactID         string
	FactKind       string
	Field          string
	Classification string
	Reason         string
}

// PartitionDecodeFailures classifies err as either a per-fact input_invalid
// quarantine (ok == true) or a fatal batch error (fatal != nil).
func PartitionDecodeFailures(env factmeta.Envelope, err error) (QuarantinedFact, bool, error) {
	if err == nil {
		return QuarantinedFact{}, false, nil
	}
	if errors.Is(err, factschema.ErrUnsupportedSchemaMajor) {
		return QuarantinedFact{}, false, err
	}
	var decodeErr *factschema.DecodeError
	if errors.As(err, &decodeErr) && decodeErr.Classification == factschema.ClassificationInputInvalid {
		return QuarantinedFact{
			FactID:         env.FactID,
			FactKind:       env.FactKind,
			Field:          decodeErr.Field,
			Classification: decodeErr.Classification,
			Reason:         decodeErr.Error(),
		}, true, nil
	}
	return QuarantinedFact{}, false, err
}
