// Package attest exports a drill run in the in-toto attestation format.
//
// The evidence chain and its Ed25519 signature already prove what happened,
// but in a private format. in-toto is the shared envelope the rest of the
// supply-chain world reads: a Statement v1 with a subject digest, a predicate
// type and a predicate, wrapped in a DSSE envelope when signed. Exporting the
// run this way lets cosign, witness or an OPA policy gate verify a rehearsal
// without knowing anything about drrehearsal.
package attest

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

const (
	// StatementType is the in-toto Statement v1 type URI.
	StatementType = "https://in-toto.io/Statement/v1"
	// PredicateType names the drrehearsal drill-run predicate.
	PredicateType = "https://drrehearsal.dev/attestation/v1"
	// PayloadType is the DSSE payload type of an in-toto statement.
	PayloadType = "application/vnd.in-toto+json"
)

// Statement is an in-toto Statement v1 carrying one drill run.
type Statement struct {
	Type          string    `json:"_type"`
	Subject       []Subject `json:"subject"`
	PredicateType string    `json:"predicateType"`
	Predicate     Predicate `json:"predicate"`
}

// Subject binds the statement to the evidence chain: the digest is the head
// hash of the last record, which commits to every record before it.
type Subject struct {
	Name   string            `json:"name"`
	Digest map[string]string `json:"digest"`
}

// Predicate is the drill-run claim: what was rehearsed, whether it passed,
// how it was measured and which chain it is anchored to.
type Predicate struct {
	Tool        string       `json:"tool,omitempty"`
	RunID       string       `json:"runId"`
	DrillName   string       `json:"drillName"`
	DrillTitle  string       `json:"drillTitle,omitempty"`
	Status      string       `json:"status"`
	StartedAt   time.Time    `json:"startedAt"`
	FinishedAt  time.Time    `json:"finishedAt"`
	RTOMs       int64        `json:"rtoMs"`
	RPOMs       int64        `json:"rpoMs"`
	Steps       int          `json:"steps"`
	Chain       Chain        `json:"evidence"`
	Signature   *Signature   `json:"evidenceSignature,omitempty"`
	Confidence  string       `json:"confidence,omitempty"`
	Assumptions []string     `json:"assumptions,omitempty"`
	Compliance  []Compliance `json:"compliance,omitempty"`
}

// Chain describes the hash-chained evidence the predicate refers to.
type Chain struct {
	Records   int    `json:"records"`
	Head      string `json:"head"`
	Algorithm string `json:"algorithm"`
}

// Signature records the detached evidence signature when the run was signed.
type Signature struct {
	Signer   string    `json:"signer"`
	SignedAt time.Time `json:"signedAt"`
	KeyID    string    `json:"keyId,omitempty"`
}

// Compliance is one framework mapping declared by the drill.
type Compliance struct {
	Framework string `json:"framework"`
	Level     string `json:"level,omitempty"`
}

// Envelope is a DSSE envelope over a Statement.
type Envelope struct {
	PayloadType string              `json:"payloadType"`
	Payload     string              `json:"payload"`
	Signatures  []EnvelopeSignature `json:"signatures"`
}

// EnvelopeSignature is one signature over the PAE of payloadType+payload.
type EnvelopeSignature struct {
	KeyID string `json:"keyid"`
	Sig   string `json:"sig"`
}

// PAE is the DSSE pre-authentication encoding:
// "DSSEv1" SP LEN(type) SP type SP LEN(body) SP body.
func PAE(payloadType string, payload []byte) []byte {
	return []byte(fmt.Sprintf("DSSEv1 %d %s %d %s", len(payloadType), payloadType, len(payload), payload))
}

// Sign wraps a statement in a DSSE envelope signed with an Ed25519 key. keyID
// is the short fingerprint of the matching public key, so a verifier knows
// which key the signer used.
func Sign(st Statement, keyID string, priv ed25519.PrivateKey) (Envelope, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return Envelope{}, errors.New("attest: sign requires an ed25519 private key")
	}
	payload, err := json.Marshal(st)
	if err != nil {
		return Envelope{}, err
	}
	sig := ed25519.Sign(priv, PAE(PayloadType, payload))
	return Envelope{
		PayloadType: PayloadType,
		Payload:     base64.StdEncoding.EncodeToString(payload),
		Signatures:  []EnvelopeSignature{{KeyID: keyID, Sig: base64.StdEncoding.EncodeToString(sig)}},
	}, nil
}

// Parse reads either a DSSE envelope or a plain statement. An envelope is
// returned when the document has a payloadType and a payload; the statement
// is decoded in both cases so callers can print what they found.
func Parse(raw []byte) (Statement, *Envelope, error) {
	var probe struct {
		PayloadType string `json:"payloadType"`
		Payload     string `json:"payload"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return Statement{}, nil, fmt.Errorf("attestation: %w", err)
	}
	if probe.PayloadType == "" && probe.Payload == "" {
		var st Statement
		if err := json.Unmarshal(raw, &st); err != nil {
			return Statement{}, nil, fmt.Errorf("attestation: %w", err)
		}
		if st.Type != StatementType {
			return Statement{}, nil, fmt.Errorf("attestation: _type is %q, want %q", st.Type, StatementType)
		}
		return st, nil, nil
	}

	var env Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return Statement{}, nil, fmt.Errorf("attestation: %w", err)
	}
	if env.PayloadType != PayloadType {
		return Statement{}, nil, fmt.Errorf("attestation: payloadType is %q, want %q", env.PayloadType, PayloadType)
	}
	payload, err := base64.StdEncoding.DecodeString(env.Payload)
	if err != nil {
		return Statement{}, nil, fmt.Errorf("attestation: payload: %w", err)
	}
	var st Statement
	if err := json.Unmarshal(payload, &st); err != nil {
		return Statement{}, nil, fmt.Errorf("attestation: payload: %w", err)
	}
	if st.Type != StatementType {
		return Statement{}, nil, fmt.Errorf("attestation: _type is %q, want %q", st.Type, StatementType)
	}
	return st, &env, nil
}

// Verify checks a DSSE envelope against a trusted public key and returns the
// statement it carries. A matching key id is not trusted on its own: the
// signature itself must verify.
func Verify(env Envelope, trusted ed25519.PublicKey) (Statement, error) {
	if env.PayloadType != PayloadType {
		return Statement{}, fmt.Errorf("attestation: payloadType is %q, want %q", env.PayloadType, PayloadType)
	}
	payload, err := base64.StdEncoding.DecodeString(env.Payload)
	if err != nil {
		return Statement{}, fmt.Errorf("attestation: payload: %w", err)
	}
	pae := PAE(env.PayloadType, payload)
	ok := false
	for _, s := range env.Signatures {
		sig, err := base64.StdEncoding.DecodeString(s.Sig)
		if err != nil || len(sig) != ed25519.SignatureSize {
			continue
		}
		if ed25519.Verify(trusted, pae, sig) {
			ok = true
			break
		}
	}
	if !ok {
		return Statement{}, errors.New("attestation: no signature matches this key")
	}
	var st Statement
	if err := json.Unmarshal(payload, &st); err != nil {
		return Statement{}, fmt.Errorf("attestation: payload: %w", err)
	}
	if st.Type != StatementType {
		return Statement{}, fmt.Errorf("attestation: _type is %q, want %q", st.Type, StatementType)
	}
	return st, nil
}
