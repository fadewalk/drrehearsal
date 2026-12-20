// Package bundle packages one run into a single file an auditor can open.
//
// The evidence directory is already self-contained, but it is a directory:
// easy to lose one file while copying, impossible to attach to a ticket. A
// bundle is the same records plus the report, a manifest of hashes, and a
// verify script that needs nothing but sh, sha256sum and openssl.
package bundle

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/fadewalk/drrehearsal/internal/evidence"
	"github.com/fadewalk/drrehearsal/internal/report"
	"github.com/fadewalk/drrehearsal/internal/signature"
	"github.com/fadewalk/drrehearsal/internal/store"
)

// Manifest describes the bundle without requiring the reader to unzip it first.
type Manifest struct {
	Format      string    `json:"format"`
	Version     string    `json:"toolVersion"`
	RunID       string    `json:"runId"`
	DrillName   string    `json:"drillName"`
	DrillTitle  string    `json:"drillTitle,omitempty"`
	Status      string    `json:"status"`
	StartedAt   time.Time `json:"startedAt"`
	FinishedAt  time.Time `json:"finishedAt"`
	RTOMs       int64     `json:"rtoMs"`
	RPOMs       int64     `json:"rpoMs"`
	Records     int       `json:"records"`
	Head        string    `json:"head"`
	GeneratedAt time.Time `json:"generatedAt"`
	Files       []File    `json:"files"`
	Signature   *SigInfo  `json:"signature,omitempty"`
}

// File is one member of the bundle and its digest.
type File struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// SigInfo is the signature that covers the chain, copied from signature.sig.
type SigInfo struct {
	Signer   string    `json:"signer"`
	SignedAt time.Time `json:"signedAt"`
	Records  int       `json:"records"`
	Head     string    `json:"head"`
}

// Options is one export request.
type Options struct {
	Out         string
	Run         store.Run
	Steps       []store.Step
	Segments    []store.Segment
	Meta        store.RunMeta
	EvidenceDir string
	Version     string
}

// Write builds the zip and returns the manifest it wrote.
func Write(opt Options) (Manifest, error) {
	entries, err := os.ReadDir(opt.EvidenceDir)
	if err != nil {
		return Manifest{}, fmt.Errorf("read evidence: %w", err)
	}
	var evFiles []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		evFiles = append(evFiles, e.Name())
	}
	sort.Strings(evFiles)
	if len(evFiles) == 0 {
		return Manifest{}, fmt.Errorf("no evidence files in %s", opt.EvidenceDir)
	}

	m := Manifest{
		Format:      "drrehearsal.dev/bundle/v1",
		Version:     opt.Version,
		RunID:       opt.Run.ID,
		DrillName:   opt.Run.DrillName,
		DrillTitle:  opt.Run.DrillTitle,
		Status:      opt.Run.Status,
		StartedAt:   opt.Run.StartedAt,
		FinishedAt:  opt.Run.FinishedAt,
		RTOMs:       opt.Run.RTOMs,
		RPOMs:       opt.Run.RPOMs,
		GeneratedAt: time.Now().UTC(),
	}

	records, head, _, err := evidence.Head(opt.EvidenceDir)
	if err != nil {
		return Manifest{}, err
	}
	m.Records, m.Head = records, head

	if f, err := signature.Read(opt.EvidenceDir); err == nil {
		if _, err := signature.Check(opt.EvidenceDir, f, nil); err != nil {
			return Manifest{}, fmt.Errorf("refusing to bundle a broken signature: %w", err)
		}
		m.Signature = &SigInfo{Signer: f.Signer, SignedAt: f.SignedAt, Records: f.Records, Head: f.Head}
	}

	var textReport, htmlReport bytes.Buffer
	extra := report.Extra{Segments: opt.Segments, Meta: opt.Meta}
	if err := report.WriteText(&textReport, report.FromStore(opt.Run, opt.Steps, extra)); err != nil {
		return Manifest{}, err
	}
	if err := report.WriteHTML(&htmlReport, report.FromStore(opt.Run, opt.Steps, extra)); err != nil {
		return Manifest{}, err
	}

	out, err := os.Create(opt.Out)
	if err != nil {
		return Manifest{}, fmt.Errorf("create bundle: %w", err)
	}
	defer out.Close()
	zw := zip.NewWriter(out)

	readme := readmeFor(m)
	if err := addBytes(zw, "README.txt", []byte(readme), 0o644); err != nil {
		return Manifest{}, err
	}
	if err := addBytes(zw, "report.txt", textReport.Bytes(), 0o644); err != nil {
		return Manifest{}, err
	}
	if err := addBytes(zw, "report.html", htmlReport.Bytes(), 0o644); err != nil {
		return Manifest{}, err
	}
	if err := addBytes(zw, "verify.sh", []byte(verifyScript), 0o755); err != nil {
		return Manifest{}, err
	}

	// Hash every file before the manifest is written, so SHA256SUMS and
	// manifest.json describe exactly the bytes that went into the archive.
	var sums []string
	for _, name := range evFiles {
		raw, err := os.ReadFile(filepath.Join(opt.EvidenceDir, name))
		if err != nil {
			return Manifest{}, err
		}
		sum := sha256.Sum256(raw)
		m.Files = append(m.Files, File{Name: "evidence/" + name, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(raw))})
		sums = append(sums, fmt.Sprintf("%s  evidence/%s\n", hex.EncodeToString(sum[:]), name))
		if err := addBytes(zw, "evidence/"+name, raw, 0o644); err != nil {
			return Manifest{}, err
		}
	}
	// The generated files are covered too: a bundle whose report was swapped
	// is not more trustworthy than one whose records were.
	for name, raw := range map[string][]byte{
		"README.txt":  []byte(readme),
		"report.txt":  textReport.Bytes(),
		"report.html": htmlReport.Bytes(),
		"verify.sh":   []byte(verifyScript),
	} {
		sum := sha256.Sum256(raw)
		m.Files = append(m.Files, File{Name: name, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(raw))})
		sums = append(sums, fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), name))
	}
	sort.Slice(m.Files, func(i, j int) bool { return m.Files[i].Name < m.Files[j].Name })
	sort.Strings(sums)

	if err := addBytes(zw, "SHA256SUMS", []byte(strings.Join(sums, "")), 0o644); err != nil {
		return Manifest{}, err
	}
	rawManifest, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return Manifest{}, err
	}
	if err := addBytes(zw, "manifest.json", rawManifest, 0o644); err != nil {
		return Manifest{}, err
	}
	if err := zw.Close(); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

// addBytes writes one deterministic member.
func addBytes(zw *zip.Writer, name string, raw []byte, mode os.FileMode) error {
	h := &zip.FileHeader{Name: name, Method: zip.Deflate}
	h.SetMode(mode)
	w, err := zw.CreateHeader(h)
	if err != nil {
		return err
	}
	_, err = w.Write(raw)
	return err
}

func readmeFor(m Manifest) string {
	var b strings.Builder
	fmt.Fprintf(&b, "drrehearsal bundle — %s\n\n", m.RunID)
	fmt.Fprintf(&b, "drill      %s\n", m.DrillName)
	if m.DrillTitle != "" {
		fmt.Fprintf(&b, "title      %s\n", m.DrillTitle)
	}
	fmt.Fprintf(&b, "status     %s\n", m.Status)
	fmt.Fprintf(&b, "started    %s\n", m.StartedAt.Format(time.RFC3339))
	fmt.Fprintf(&b, "finished   %s\n", m.FinishedAt.Format(time.RFC3339))
	fmt.Fprintf(&b, "records    %d\n", m.Records)
	fmt.Fprintf(&b, "head       %s\n", m.Head)
	if m.Signature != nil {
		fmt.Fprintf(&b, "signed by  %s at %s\n", m.Signature.Signer, m.Signature.SignedAt.Format(time.RFC3339))
	} else {
		fmt.Fprintln(&b, "signed by  (unsigned)")
	}
	fmt.Fprintf(&b, "tool       drrehearsal %s\n\n", m.Version)

	b.WriteString("Contents\n")
	b.WriteString("  report.txt / report.html   the run as a report\n")
	b.WriteString("  evidence/                  one JSON record per step, hash-chained\n")
	b.WriteString("  SHA256SUMS                 every file's digest\n")
	b.WriteString("  manifest.json              machine-readable description of this bundle\n")
	b.WriteString("  verify.sh                  checks the digests and the signature\n\n")

	b.WriteString("Verify\n")
	b.WriteString("  sh verify.sh\n\n")
	b.WriteString("The signature, if present, can also be checked without this tool:\n")
	b.WriteString("  openssl pkeyutl -verify -pubin -inkey evidence/signature.sig.pub \\\n")
	b.WriteString("    -rawin -in evidence/signature.sig.manifest \\\n")
	b.WriteString("    -sigfile evidence/signature.sig.bin\n")
	return b.String()
}

const verifyScript = `#!/bin/sh
set -eu
cd "$(dirname "$0")"

if command -v sha256sum >/dev/null 2>&1; then
  sha256sum -c --quiet SHA256SUMS
else
  shasum -a 256 -c SHA256SUMS >/dev/null
fi
echo "digests ok"

if [ -f evidence/signature.sig.bin ]; then
  if command -v openssl >/dev/null 2>&1; then
    openssl pkeyutl -verify -pubin -inkey evidence/signature.sig.pub \
      -rawin -in evidence/signature.sig.manifest \
      -sigfile evidence/signature.sig.bin
  else
    echo "openssl not found; signature left unchecked"
  fi
else
  echo "unsigned run: chain verified by digests only"
fi
echo "bundle verified"
`
