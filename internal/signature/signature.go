// Package signature signs a finished run's evidence chain.
//
// The chain already proves that no record was edited after the fact. It does
// not prove who produced the chain, or that the last record is the one the
// operator saw: truncating the tail leaves the remaining records perfectly
// valid. A detached signature over (count, head) closes both gaps, and the
// public key becomes the thing you actually trust.
//
// The format is deliberately boring: Ed25519, PEM keys, one JSON file next to
// the records. It can be checked without this binary, with openssl.
package signature

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/fadewalk/drrehearsal/internal/evidence"
)

// FileName is the detached signature's name inside the evidence directory.
// It deliberately has no .json suffix: the writer numbers *.json records and
// verify globs them, so a JSON signature would be counted as a record.
const FileName = "signature.sig"

const (
	// Version of the file format.
	Version = "drrehearsal.dev/signature/v1"
	// Algorithm is the only one implemented.
	Algorithm = "ed25519"
)

// Manifest is the exact byte sequence that gets signed. Nothing derived from
// the filesystem is allowed in here after signing: verification rebuilds it
// from the records and compares.
type Manifest struct {
	Version   string    `json:"version"`
	RunID     string    `json:"runId"`
	Drill     string    `json:"drill"`
	Records   int       `json:"records"`
	Head      string    `json:"head"`
	Signer    string    `json:"signer"`
	SignedAt  time.Time `json:"signedAt"`
	Algorithm string    `json:"algorithm"`
}

// File is the on-disk signature: the manifest, the key that made it, and the
// signature itself. Keeping the public key here makes the file self-describing;
// it is not a trust anchor until the verifier compares it with a known key.
type File struct {
	Manifest
	PublicKey string `json:"publicKey"`
	Signature string `json:"signature"`
}

// Generate creates a new key pair as PKCS#8 / PKIX PEM blocks.
func Generate() (privPEM, pubPEM []byte, err error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	privDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, nil, err
	}
	pubDER, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, nil, err
	}
	privPEM = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privDER})
	pubPEM = pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})
	return privPEM, pubPEM, nil
}

// EncodePublic renders an Ed25519 public key as a PKIX PEM block, matching
// the .pub file keygen writes. Callers that only hold the private key can use
// it to embed the public half in a signed document.
func EncodePublic(pub ed25519.PublicKey) ([]byte, error) {
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), nil
}

// LoadPrivate parses an Ed25519 private key from PEM.
func LoadPrivate(raw []byte) (ed25519.PrivateKey, error) {
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, errors.New("private key: no PEM block found")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("private key: %w", err)
	}
	priv, ok := key.(ed25519.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("private key: expected ed25519, got %T", key)
	}
	return priv, nil
}

// LoadPublic parses an Ed25519 public key from PEM.
func LoadPublic(raw []byte) (ed25519.PublicKey, error) {
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, errors.New("public key: no PEM block found")
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("public key: %w", err)
	}
	pub, ok := key.(ed25519.PublicKey)
	if !ok {
		return nil, fmt.Errorf("public key: expected ed25519, got %T", key)
	}
	return pub, nil
}

// Sign reads the chain summary and produces the signature file.
func Sign(dir, runID, signer string, priv ed25519.PrivateKey) (File, error) {
	// Signing a chain that is already broken would turn tampering into an
	// anchored fact, so refuse before the key touches anything.
	if err := evidence.Verify(dir); err != nil {
		return File{}, err
	}
	records, head, drill, err := evidence.Head(dir)
	if err != nil {
		return File{}, err
	}
	if records == 0 {
		return File{}, fmt.Errorf("no evidence records in %s", dir)
	}
	pub, ok := priv.Public().(ed25519.PublicKey)
	if !ok {
		return File{}, errors.New("private key has no ed25519 public half")
	}
	pubPEM, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return File{}, err
	}

	m := Manifest{
		Version:   Version,
		RunID:     runID,
		Drill:     drill,
		Records:   records,
		Head:      head,
		Signer:    signer,
		SignedAt:  time.Now().UTC(),
		Algorithm: Algorithm,
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return File{}, err
	}
	sig := ed25519.Sign(priv, raw)

	return File{
		Manifest:  m,
		PublicKey: string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubPEM})),
		Signature: base64.StdEncoding.EncodeToString(sig),
	}, nil
}

// Write stores the signature next to the records.
func Write(dir string, f File) (string, error) {
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, FileName)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		return "", fmt.Errorf("write signature: %w", err)
	}

	// The three companion files are what an outside verifier needs: the exact
	// signed bytes, the signature itself, and the public key. With them
	// "openssl pkeyutl -verify" is a complete check, no binary required.
	payload, err := json.Marshal(f.Manifest)
	if err != nil {
		return "", err
	}
	sig, err := base64.StdEncoding.DecodeString(f.Signature)
	if err != nil {
		return "", err
	}
	extra := map[string][]byte{
		FileName + ".manifest": payload,
		FileName + ".bin":      sig,
		FileName + ".pub":      []byte(f.PublicKey),
	}
	for name, body := range extra {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o644); err != nil {
			return "", fmt.Errorf("write %s: %w", name, err)
		}
	}
	return path, nil
}

// Read loads a signature file; a missing file is reported as os.ErrNotExist.
func Read(dir string) (File, error) {
	raw, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil {
		return File{}, err
	}
	var f File
	if err := json.Unmarshal(raw, &f); err != nil {
		return File{}, fmt.Errorf("signature: %w", err)
	}
	if f.Version != Version {
		return File{}, fmt.Errorf("signature: unknown version %q", f.Version)
	}
	return f, nil
}

// Verified is the outcome of checking a signature against the chain.
type Verified struct {
	Signer   string
	SignedAt time.Time
	Records  int
	Head     string
}

// Check rebuilds the manifest from the evidence directory, compares it with
// what was signed, and verifies the signature with the supplied public key.
// Passing nil means "use the key embedded in the file", which proves only that
// the file is self-consistent; the caller is told so through Trusted.
func Check(dir string, f File, trusted ed25519.PublicKey) (Verified, error) {
	if err := evidence.Verify(dir); err != nil {
		return Verified{}, err
	}
	records, head, drill, err := evidence.Head(dir)
	if err != nil {
		return Verified{}, err
	}
	if records != f.Records {
		return Verified{}, fmt.Errorf("signature covers %d records, directory has %d", f.Records, records)
	}
	if head != f.Head {
		return Verified{}, fmt.Errorf("signature covers head %s, directory ends at %s", f.Head, head)
	}
	if drill != f.Drill {
		return Verified{}, fmt.Errorf("signature is for drill %q, records say %q", f.Drill, drill)
	}

	m := f.Manifest
	m.Records = records
	m.Head = head
	m.Drill = drill
	raw, err := json.Marshal(m)
	if err != nil {
		return Verified{}, err
	}
	sig, err := base64.StdEncoding.DecodeString(f.Signature)
	if err != nil {
		return Verified{}, fmt.Errorf("signature: %w", err)
	}

	pub := trusted
	if pub == nil {
		pub, err = LoadPublic([]byte(f.PublicKey))
		if err != nil {
			return Verified{}, fmt.Errorf("signature: %w", err)
		}
	}
	if len(sig) != ed25519.SignatureSize || !ed25519.Verify(pub, raw, sig) {
		return Verified{}, errors.New("signature does not match this chain and key")
	}
	return Verified{Signer: f.Signer, SignedAt: f.SignedAt, Records: f.Records, Head: f.Head}, nil
}

// Fingerprint is a short, stable identifier for a public key, so two people
// can compare keys over a phone call without reading base64.
func Fingerprint(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:])[:16]
}
