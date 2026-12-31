// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package support

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/answerquality"
	packetrender "github.com/eshu-hq/eshu-api/internal/cli/support/packet/render"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/reportbundle"
	"github.com/eshu-hq/eshu-api/internal/serviceintel"
)

// Body caps bound each endpoint's request. Render, validate, and score take
// small captured artifacts (the 1 MiB SAML precedent); compose and capture
// take up to 8 MiB because real-world repository service stories and
// private-triage bundles routinely exceed 1 MiB. Oversize bodies fail closed
// with 413 before any decode work.
const (
	maxRenderBodyBytes   = packetrender.MaxBodyBytes
	maxComposeBodyBytes  = 8 << 20
	maxCaptureBodyBytes  = 8 << 20
	maxValidateBodyBytes = 1 << 20
	maxScoreBodyBytes    = 1 << 20
)

// Handlers serves the CLI-support endpoints. It carries no dependencies:
// every route is a pure function of its request body.
type Handlers struct{}

// Mount registers the five CLI-support routes.
func (h *Handlers) Mount(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v0/investigation/packet/render", h.renderPacket)
	mux.HandleFunc("POST /api/v0/service/report/compose", h.composeReport)
	mux.HandleFunc("POST /api/v0/report/bundle/capture", h.captureBundle)
	mux.HandleFunc("POST /api/v0/report/bundle/validate", h.validateBundle)
	mux.HandleFunc("POST /api/v0/answer-quality/score", h.scoreEvidence)
}

// decodeBody bounds r.Body at maxBytes and decodes exactly one JSON object
// into dst. Unknown fields are rejected: a misspelled field such as
// "dossire" would otherwise be ignored while the required-field check
// below passes on the remainder. Malformed JSON and an empty body fail with
// 400; an over-cap body fails with 413. It reports whether the caller may
// proceed.
func decodeBody(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			querycontract.WriteErrorEnvelope(w, r, http.StatusRequestEntityTooLarge, &querycontract.ErrorEnvelope{
				Code:    querycontract.ErrorCodeInvalidArgument,
				Message: fmt.Sprintf("request body exceeds %d bytes", maxBytes),
			})
			return false
		}
		msg := fmt.Sprintf("decode request body: %v", err)
		if errors.Is(err, io.EOF) {
			msg = "request body is required"
		}
		querycontract.WriteErrorEnvelope(w, r, http.StatusBadRequest, &querycontract.ErrorEnvelope{
			Code:    querycontract.ErrorCodeInvalidArgument,
			Message: msg,
		})
		return false
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		querycontract.WriteErrorEnvelope(w, r, http.StatusBadRequest, &querycontract.ErrorEnvelope{
			Code:    querycontract.ErrorCodeInvalidArgument,
			Message: "request body must hold one JSON object",
		})
		return false
	}
	return true
}

// refuseMissing writes the 400 for a missing required request field.
func refuseMissing(w http.ResponseWriter, r *http.Request, message string) {
	querycontract.WriteErrorEnvelope(w, r, http.StatusBadRequest, &querycontract.ErrorEnvelope{
		Code:    querycontract.ErrorCodeInvalidArgument,
		Message: message,
	})
}

// RenderRequest carries the already-fetched packet and the wanted format.
// Format defaults to JSON, mirroring ParseInvestigationPacketFormat.
type RenderRequest = packetrender.Request

// renderPacket renders a client-supplied packet by delegating to
// packet/render so eshu-api and go/coreserve callers
// run one exact implementation.
func (h *Handlers) renderPacket(w http.ResponseWriter, r *http.Request) {
	packetrender.ServeHTTP(w, r)
}

// ComposeRequest carries the captured dossier, its truth envelope, and the
// optional captured supply-chain inventory plus its truth — exactly the
// bytes the service-report command reads from its input files. Dossier is
// the GET /services/{name}/story data payload (service_identity,
// entrypoints, network_paths, deployment_lanes, api_surface,
// result_limits); a live story or workload-context response pasted whole
// (the {data, truth} envelope, or the top-level id/name context shape) is
// unwrapped by unwrapComposeEnvelope / serviceintel.FromServiceStory.
type ComposeRequest struct {
	Dossier          map[string]any               `json:"dossier"`
	Truth            *querycontract.TruthEnvelope `json:"truth"`
	SupplyChain      map[string]any               `json:"supply_chain,omitempty"`
	SupplyChainTruth *querycontract.TruthEnvelope `json:"supply_chain_truth,omitempty"`
}

// composeReport composes a service intelligence report from captured inputs,
// running the same FromServiceStory/FromSupplyChainInventory/Compose chain
// the offline command runs.
func (h *Handlers) composeReport(w http.ResponseWriter, r *http.Request) {
	var req ComposeRequest
	if !decodeBody(w, r, &req, maxComposeBodyBytes) {
		return
	}
	// FromServiceStory turns a missing dossier into an empty report that
	// always composes, so the endpoint answers 200 for no input without
	// this check.
	if len(req.Dossier) == 0 {
		refuseMissing(w, r, "dossier is required")
		return
	}
	dossier, truth, err := unwrapComposeEnvelope(req.Dossier, req.Truth)
	if err != nil {
		querycontract.WriteErrorEnvelope(w, r, http.StatusBadRequest, &querycontract.ErrorEnvelope{
			Code:    querycontract.ErrorCodeInvalidArgument,
			Message: err.Error(),
		})
		return
	}
	input := serviceintel.FromServiceStory(dossier, truth)
	if req.SupplyChain != nil {
		input.Sections = append(input.Sections,
			serviceintel.FromSupplyChainInventory(req.SupplyChain, input.Subject, req.SupplyChainTruth))
	}
	report := serviceintel.Compose(input)
	querycontract.WriteSuccess(w, r, http.StatusOK, report, report.Truth)
}

// unwrapComposeEnvelope accepts a live GET /services/{name}/story
// response pasted whole as the dossier (#13596, #13682):
//  1. When the dossier is a {data, truth} envelope (no non-empty
//     service_identity or id at its top level), it unwraps data and, when the
//     request carried no truth of its own, strictly decodes the envelope's
//     truth back into a TruthEnvelope.
//  2. When the request still has no truth (for example a default non-envelope
//     GET /services/{name}/story response pasted directly into {"dossier": ...}),
//     it extracts and strictly decodes answer_packet.truth from the dossier
//     payload when present.
//
// A bare dossier without truth or answer_packet.truth passes through with nil
// truth (composing unsupported instead of fabricating confidence). Any embedded
// truth that fails strict TruthEnvelope decoding (including unknown fields) or
// lacks a non-empty level returns an error so composeReport rejects it with 400
// invalid_argument.
func unwrapComposeEnvelope(dossier map[string]any, truth *querycontract.TruthEnvelope) (map[string]any, *querycontract.TruthEnvelope, error) {
	payload := dossier
	hasTopIdentity := false
	if identity, ok := dossier["service_identity"].(map[string]any); ok && len(identity) > 0 {
		hasTopIdentity = true
	} else if strings.TrimSpace(querycontract.StringVal(dossier, "id")) != "" {
		hasTopIdentity = true
	}

	if !hasTopIdentity {
		if data, ok := dossier["data"].(map[string]any); ok && len(data) > 0 {
			payload = data
			if truth == nil {
				if raw, present := dossier["truth"]; present && raw != nil {
					decoded, err := decodeEmbeddedTruth("dossier truth", raw)
					if err != nil {
						return nil, nil, err
					}
					truth = decoded
				}
			}
		}
	}

	if truth == nil {
		if packet, ok := payload["answer_packet"].(map[string]any); ok {
			if raw, present := packet["truth"]; present && raw != nil {
				decoded, err := decodeEmbeddedTruth("dossier answer_packet truth", raw)
				if err != nil {
					return nil, nil, err
				}
				truth = decoded
			}
		}
	}
	return payload, truth, nil
}

func decodeEmbeddedTruth(source string, raw any) (*querycontract.TruthEnvelope, error) {
	encoded, err := json.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("encode embedded %s: %w", source, err)
	}
	var decoded querycontract.TruthEnvelope
	dec := json.NewDecoder(bytes.NewReader(encoded))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&decoded); err != nil {
		return nil, fmt.Errorf("decode embedded %s: %w", source, err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return nil, fmt.Errorf("embedded %s must hold one JSON object", source)
	}
	if strings.TrimSpace(string(decoded.Level)) == "" {
		return nil, fmt.Errorf("embedded %s requires non-empty level", source)
	}
	return &decoded, nil
}

// captureBundle runs reportbundle.Capture over client-supplied inputs. The
// target is screened for embedded credentials with the same predicate the
// offline command runs, before Capture sees it. Every Capture error maps to
// 422: every failure reachable over the wire is an input refusal
// (unredactable input, tripped share-safe gate), because the envelope
// already survived a JSON round trip on the way in, so in-memory
// marshal/digest failures are unreachable. The message carries the
// diagnostic; the redaction rules keep secrets out of it.
func (h *Handlers) captureBundle(w http.ResponseWriter, r *http.Request) {
	var input reportbundle.CaptureInput
	if !decodeBody(w, r, &input, maxCaptureBodyBytes) {
		return
	}
	// SplitTargetQuery accepts an empty target and Capture answers 200 with
	// an empty bundle, so the fragment's required surface/target/envelope
	// need an explicit check. A real query envelope always carries data or
	// an error.
	if input.Surface == "" || input.Target == "" ||
		(input.Envelope.Data == nil && input.Envelope.Error == nil) {
		refuseMissing(w, r, "surface, target, and envelope are required")
		return
	}
	if err := reportbundle.CheckTargetCredentials(input.Target); err != nil {
		querycontract.WriteErrorEnvelope(w, r, http.StatusUnprocessableEntity, &querycontract.ErrorEnvelope{
			Code:    querycontract.ErrorCodeInvalidArgument,
			Message: err.Error(),
		})
		return
	}
	bundle, err := reportbundle.Capture(input)
	if err != nil {
		querycontract.WriteErrorEnvelope(w, r, http.StatusUnprocessableEntity, &querycontract.ErrorEnvelope{
			Code:    querycontract.ErrorCodeInvalidArgument,
			Message: err.Error(),
		})
		return
	}
	querycontract.WriteSuccess(w, r, http.StatusOK, bundle, bundle.Response.Truth)
}

// ValidateRequest carries the bundle file bytes plus the --require-public
// posture.
type ValidateRequest struct {
	Bundle        reportbundle.Bundle `json:"bundle"`
	RequirePublic bool                `json:"require_public,omitempty"`
}

// ValidateVerdict is the wire verdict for bundle validation: 200 always
// carries it, valid or not, because validation is a check, not a fetch.
type ValidateVerdict struct {
	Valid   bool   `json:"valid"`
	Message string `json:"message,omitempty"`
}

// validateBundle validates bundle bytes. An invalid bundle still answers
// 200 with valid:false — the verdict is the product, and the CLI maps it to
// its exit code.
func (h *Handlers) validateBundle(w http.ResponseWriter, r *http.Request) {
	var req ValidateRequest
	if !decodeBody(w, r, &req, maxValidateBodyBytes) {
		return
	}
	err := reportbundle.Validate(req.Bundle, reportbundle.ValidateOptions{
		RequirePublic: req.RequirePublic,
	})
	verdict := ValidateVerdict{Valid: err == nil}
	if err != nil {
		verdict.Message = err.Error()
	}
	querycontract.WriteSuccess(w, r, http.StatusOK, verdict, nil)
}

// scoreEvidence scores captured answer evidence, running the same
// ParseEvidence/Score chain the offline command runs.
func (h *Handlers) scoreEvidence(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxScoreBodyBytes)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			querycontract.WriteErrorEnvelope(w, r, http.StatusRequestEntityTooLarge, &querycontract.ErrorEnvelope{
				Code:    querycontract.ErrorCodeInvalidArgument,
				Message: fmt.Sprintf("request body exceeds %d bytes", maxScoreBodyBytes),
			})
			return
		}
		querycontract.WriteErrorEnvelope(w, r, http.StatusBadRequest, &querycontract.ErrorEnvelope{
			Code:    querycontract.ErrorCodeInvalidArgument,
			Message: fmt.Sprintf("read request body: %v", err),
		})
		return
	}
	// Strict structural check before ParseEvidence: it unmarshals with the
	// default decoder, so unknown fields and trailing values would
	// otherwise be silently ignored while scoring proceeds on the rest.
	strict := json.NewDecoder(bytes.NewReader(raw))
	strict.DisallowUnknownFields()
	var shape answerquality.Evidence
	if err := strict.Decode(&shape); err != nil {
		querycontract.WriteErrorEnvelope(w, r, http.StatusBadRequest, &querycontract.ErrorEnvelope{
			Code:    querycontract.ErrorCodeInvalidArgument,
			Message: fmt.Sprintf("decode answer-quality evidence: %v", err),
		})
		return
	}
	if err := strict.Decode(&struct{}{}); err != io.EOF {
		querycontract.WriteErrorEnvelope(w, r, http.StatusBadRequest, &querycontract.ErrorEnvelope{
			Code:    querycontract.ErrorCodeInvalidArgument,
			Message: "request body must hold one JSON object",
		})
		return
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		refuseMissing(w, r, "request body is required")
		return
	}
	evidence, err := answerquality.ParseEvidence(raw)
	if err != nil {
		querycontract.WriteErrorEnvelope(w, r, http.StatusBadRequest, &querycontract.ErrorEnvelope{
			Code:    querycontract.ErrorCodeInvalidArgument,
			Message: err.Error(),
		})
		return
	}
	querycontract.WriteSuccess(w, r, http.StatusOK, answerquality.Score(evidence), nil)
}
