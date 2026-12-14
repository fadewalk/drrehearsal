// Package approval implements out-of-band sign-off for approval gates.
//
// The v0.4 gate asked two names at the same terminal. That records two
// keystrokes, not two people: whoever runs the drill can type both. A ticket
// moves the signature to the other person's machine. The requester writes a
// ticket for one step of one drill file; each approver signs it with their own
// key and sends back a small JSON file; the run only starts the step when the
// signatures verify against keys the change board has registered.
//
// What this proves: the approval was made by the holder of a specific key,
// over this exact drill file and this exact step, before the expiry time, and
// the file was not edited afterwards.
// What it does not prove: that the person named in the trust file is the human
// who holds that key. That is the board's job when it registers a fingerprint.
package approval

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fadewalk/drrehearsal/internal/signature"
)

const (
	TicketVersion   = "drrehearsal.dev/approval-ticket/v1"
	ApprovalVersion = "drrehearsal.dev/approval/v1"
)

// Ticket is the request: one step of one drill file, valid until ExpiresAt.
// It carries no secrets, so it can travel over chat or a ticket system.
type Ticket struct {
	Version     string    `json:"version"`
	Drill       string    `json:"drill"`
	SpecDigest  string    `json:"specDigest"`
	Step        string    `json:"step"`
	StepName    string    `json:"stepName"`
	RequestedBy string    `json:"requestedBy"`
	RequestedAt time.Time `json:"requestedAt"`
	ExpiresAt   time.Time `json:"expiresAt"`
	Nonce       string    `json:"nonce"`
}

// Statement is the part an approver signs. It is kept separate from the
// envelope so the signed bytes are unambiguous.
type Statement struct {
	Version    string    `json:"version"`
	Ticket     Ticket    `json:"ticket"`
	Approver   string    `json:"approver"`
	ApprovedAt time.Time `json:"approvedAt"`
}

// Signed is the file an approver sends back: the statement, their public key
// and the Ed25519 signature over the statement bytes.
type Signed struct {
	Statement
	PublicKey string `json:"publicKey"`
	Signature string `json:"signature"`
}

// Digest is the SHA-256 of the drill file exactly as it sits on disk. A ticket
// covers bytes, not a parsed document: editing a comment invalidates it, which
// is the safe direction to fail.
func Digest(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// NewTicket builds a request for one step. The caller has already checked that
// the step exists and is an approval gate.
func NewTicket(drillPath, drillName, stepID, stepName, requestedBy string, ttl time.Duration, now time.Time) (Ticket, error) {
	digest, err := Digest(drillPath)
	if err != nil {
		return Ticket{}, err
	}
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return Ticket{}, err
	}
	now = now.UTC().Truncate(time.Second)
	return Ticket{
		Version:     TicketVersion,
		Drill:       drillName,
		SpecDigest:  digest,
		Step:        stepID,
		StepName:    stepName,
		RequestedBy: requestedBy,
		RequestedAt: now,
		ExpiresAt:   now.Add(ttl),
		Nonce:       hex.EncodeToString(nonce),
	}, nil
}

// Sign approves a ticket with the approver's private key.
func Sign(t Ticket, name string, priv ed25519.PrivateKey, now time.Time) (Signed, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Signed{}, errors.New("approver name is required")
	}
	if len(priv) != ed25519.PrivateKeySize {
		return Signed{}, errors.New("approval: invalid private key")
	}
	t.normalize()
	s := Signed{
		Statement: Statement{
			Version:    ApprovalVersion,
			Ticket:     t,
			Approver:   name,
			ApprovedAt: now.UTC().Truncate(time.Second),
		},
	}
	pub, ok := priv.Public().(ed25519.PublicKey)
	if !ok {
		return Signed{}, errors.New("approval: private key has no public half")
	}
	pubPEM, err := signature.EncodePublic(pub)
	if err != nil {
		return Signed{}, err
	}
	s.PublicKey = string(pubPEM)
	raw := statementBytes(s.Statement)
	s.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, raw))
	return s, nil
}

// Verify checks the signature, the ticket's scope and the expiry. It returns
// the key fingerprint so the caller can match it against a trust list.
func Verify(s Signed, expectDigest string, now time.Time) (string, error) {
	if s.Version != ApprovalVersion {
		return "", fmt.Errorf("approval: unknown version %q", s.Version)
	}
	if s.Ticket.Version != TicketVersion {
		return "", fmt.Errorf("approval: unknown ticket version %q", s.Ticket.Version)
	}
	if strings.TrimSpace(s.Approver) == "" {
		return "", errors.New("approval: approver name is empty")
	}
	if s.Ticket.Step == "" {
		return "", errors.New("approval: ticket names no step")
	}
	if s.Ticket.SpecDigest == "" || s.Ticket.SpecDigest != expectDigest {
		return "", fmt.Errorf("approval: ticket is for drill %s…, not the file being run", short(s.Ticket.SpecDigest))
	}
	if s.Ticket.RequestedAt.IsZero() {
		return "", errors.New("approval: ticket has no request time")
	}
	if s.ApprovedAt.IsZero() {
		return "", errors.New("approval: approvedAt is missing")
	}
	if s.Ticket.ExpiresAt.IsZero() {
		return "", errors.New("approval: ticket has no expiry")
	}
	if !now.Before(s.Ticket.ExpiresAt) {
		return "", fmt.Errorf("approval: ticket expired at %s", s.Ticket.ExpiresAt.UTC().Format(time.RFC3339))
	}
	if s.ApprovedAt.After(s.Ticket.ExpiresAt) {
		return "", errors.New("approval: signature was made after the ticket expired")
	}
	pub, err := signature.LoadPublic([]byte(s.PublicKey))
	if err != nil {
		return "", err
	}
	sig, err := base64.StdEncoding.DecodeString(s.Signature)
	if err != nil {
		return "", fmt.Errorf("approval: signature is not base64: %w", err)
	}
	if len(sig) != ed25519.SignatureSize || !ed25519.Verify(pub, statementBytes(normalizeStatement(s.Statement)), sig) {
		return "", errors.New("approval: signature does not match this ticket and key")
	}
	return signature.Fingerprint(pub), nil
}

// statementBytes is the exact byte string that gets signed. Times are
// normalised to UTC so the same ticket verifies on machines in another zone.
func statementBytes(s Statement) []byte {
	s = normalizeStatement(s)
	raw, err := json.Marshal(s)
	if err != nil {
		// Statement only holds strings and time.Time; Marshal cannot fail.
		panic(err)
	}
	return raw
}

func normalizeStatement(s Statement) Statement {
	s.Ticket.normalize()
	s.ApprovedAt = s.ApprovedAt.UTC()
	return s
}

func (t *Ticket) normalize() {
	t.RequestedAt = t.RequestedAt.UTC()
	t.ExpiresAt = t.ExpiresAt.UTC()
}

// WriteFile writes JSON with an indent: these files are read by humans too.
func WriteFile(path string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	return os.WriteFile(path, raw, 0o644)
}

func ReadTicket(path string) (Ticket, error) {
	var t Ticket
	if err := readJSON(path, &t); err != nil {
		return Ticket{}, err
	}
	t.normalize()
	return t, nil
}

func ReadSigned(path string) (Signed, error) {
	var s Signed
	if err := readJSON(path, &s); err != nil {
		return Signed{}, err
	}
	s.Ticket.normalize()
	s.ApprovedAt = s.ApprovedAt.UTC()
	return s, nil
}

func readJSON(path string, v any) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// Trust maps an approver name to the fingerprint the board registered for
// them. Names are not unique by nature, keys are.
type Trust map[string]string

// LoadTrust reads "name fingerprint" lines. Comments start with #. A
// "SHA256:" prefix is accepted so fingerprints copied from cosign-style
// output still parse.
func LoadTrust(path string) (Trust, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	t := Trust{}
	for i, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			return nil, fmt.Errorf("%s:%d: expected \"name fingerprint\"", path, i+1)
		}
		name := fields[0]
		fp := normalizeFingerprint(fields[1])
		if fp == "" {
			return nil, fmt.Errorf("%s:%d: %q is not a 16-hex fingerprint", path, i+1, fields[1])
		}
		if _, dup := t[name]; dup {
			return nil, fmt.Errorf("%s:%d: %q is listed twice", path, i+1, name)
		}
		t[name] = fp
	}
	if len(t) == 0 {
		return nil, fmt.Errorf("%s: no approvers listed", path)
	}
	return t, nil
}

func normalizeFingerprint(s string) string {
	s = strings.TrimPrefix(strings.TrimPrefix(s, "SHA256:"), "sha256:")
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) != 16 {
		return ""
	}
	if _, err := hex.DecodeString(s); err != nil {
		return ""
	}
	return s
}

// Approved is a verified signature plus the fingerprint it was checked
// against, so the caller can record the key without re-verifying.
type Approved struct {
	Signed
	Fingerprint string
}

// Set is the verified pile of approvals for one run. It is consumed step by
// step; an approval is never reused.
type Set struct {
	mu     sync.Mutex
	byStep map[string][]Approved
	used   map[string]int
	trust  Trust
}

// LoadSet reads approval files, verifies each against the drill digest and the
// trust list, and rejects duplicates within a step.
func LoadSet(paths []string, expectDigest string, trust Trust, now time.Time) (*Set, error) {
	if len(paths) == 0 {
		return nil, errors.New("no approval files given")
	}
	if len(trust) == 0 {
		return nil, errors.New("approvals need a trust file: a signature proves the file was not edited, not who signed it")
	}
	set := &Set{byStep: map[string][]Approved{}, used: map[string]int{}, trust: trust}
	for _, path := range paths {
		s, err := ReadSigned(path)
		if err != nil {
			return nil, err
		}
		fp, err := Verify(s, expectDigest, now)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
		}
		want, ok := trust[s.Approver]
		if !ok {
			return nil, fmt.Errorf("%s: %q is not on the trust list", filepath.Base(path), s.Approver)
		}
		if want != fp {
			return nil, fmt.Errorf("%s: key %s does not match the fingerprint registered for %q (%s)",
				filepath.Base(path), fp, s.Approver, want)
		}
		for _, other := range set.byStep[s.Ticket.Step] {
			if other.Approver == s.Approver {
				return nil, fmt.Errorf("step %q: %q approved twice; approvers must be distinct", s.Ticket.Step, s.Approver)
			}
			if other.Fingerprint == fp {
				return nil, fmt.Errorf("step %q: the same key signed twice; approvers must be distinct", s.Ticket.Step)
			}
		}
		set.byStep[s.Ticket.Step] = append(set.byStep[s.Ticket.Step], Approved{Signed: s, Fingerprint: fp})
	}
	for step := range set.byStep {
		sort.Slice(set.byStep[step], func(i, j int) bool {
			return set.byStep[step][i].ApprovedAt.Before(set.byStep[step][j].ApprovedAt)
		})
	}
	return set, nil
}

// Take returns the next unused approval for a step.
func (s *Set) Take(step string) (Approved, bool) {
	if s == nil {
		return Approved{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.used[step]
	list := s.byStep[step]
	if i >= len(list) {
		return Approved{}, false
	}
	s.used[step] = i + 1
	return list[i], true
}

// Count is how many approvals the set holds for a step.
func (s *Set) Count(step string) int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.byStep[step])
}

// Names lists the approvers held for a step, in signed order.
func (s *Set) Names(step string) []string {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.byStep[step]
	out := make([]string, len(list))
	for i, a := range list {
		out[i] = a.Approver
	}
	return out
}

// Steps lists the steps that have at least one approval.
func (s *Set) Steps() []string {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.byStep))
	for step := range s.byStep {
		out = append(out, step)
	}
	sort.Strings(out)
	return out
}

func short(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}
