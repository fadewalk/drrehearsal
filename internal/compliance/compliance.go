// Package compliance maps one drill run onto the testing expectations of
// common resilience frameworks: EU DORA, UK FCA operational resilience and
// NIST CSF 2.0 Recover.
//
// The mapping is an indicator, not a legal opinion. Every requirement is a
// paraphrase, and every verdict is derived only from what the run itself can
// prove: the steps it took, the RTO it measured, the metadata it recorded,
// the signature on its evidence and whether the same drill passed again since.
// A framework's full obligation usually spans more than one run; the report
// says so where that matters.
package compliance

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/fadewalk/drrehearsal/internal/report"
	"github.com/fadewalk/drrehearsal/internal/text"
)

// Verdicts a requirement can get.
const (
	Evidenced = "evidenced"
	Partial   = "partial"
	Missing   = "missing"
)

// Result is one graded requirement.
type Result struct {
	ID          string
	Requirement string
	Status      string
	Detail      string
}

// Facts is what the evaluation can rely on beyond the report itself.
type Facts struct {
	// SignedBy is the signer of the evidence chain, empty when unsigned.
	SignedBy string
	// RetestedAt and RetestRunID identify a later passing run of the same
	// drill, which is what "remediation was re-tested" looks like.
	RetestedAt  *time.Time
	RetestRunID string
}

// Profile is one framework mapping.
type Profile struct {
	ID     string
	Name   string
	Source string
	Note   string
	Check  func(r report.Report, f Facts) []Result
}

// Get returns a built-in profile by id.
func Get(id string) (Profile, bool) {
	for _, p := range Profiles() {
		if p.ID == id {
			return p, true
		}
	}
	return Profile{}, false
}

// Profiles returns the built-in profiles in display order.
func Profiles() []Profile {
	return []Profile{dora(), fca(), nist()}
}

// WriteText renders the profile header and the graded requirements.
func WriteText(w io.Writer, p Profile, r report.Report, f Facts) error {
	fmt.Fprintf(w, "\n%s\n", strings.Repeat("─", 78))
	fmt.Fprintf(w, "framework  %s\n", p.Name)
	fmt.Fprintf(w, "source     %s\n", p.Source)
	fmt.Fprintf(w, "run        %s  drill %s  status %s\n", r.RunID, r.DrillName, r.Status)
	if len(r.Compliance) > 0 {
		var declared []string
		for _, c := range r.Compliance {
			if c.Level != "" {
				declared = append(declared, c.Framework+" "+c.Level)
			} else {
				declared = append(declared, c.Framework)
			}
		}
		fmt.Fprintf(w, "declared   %s\n", strings.Join(declared, ", "))
	}
	fmt.Fprintf(w, "note       %s\n\n", p.Note)

	fmt.Fprintf(w, "%s %s %s\n", text.Pad("REQUIREMENT", 58), text.Pad("STATUS", 10), "EVIDENCE")
	for _, res := range p.Check(r, f) {
		fmt.Fprintf(w, "%s %s %s\n",
			text.Pad(text.Truncate(res.Requirement, 58), 58),
			text.Pad(res.Status, 10),
			res.Detail)
	}
	fmt.Fprintf(w, "%s\n", strings.Repeat("─", 78))
	return nil
}

func stepCounts(r report.Report, phase string) (total, passed int) {
	for _, s := range r.Steps {
		if s.Phase != phase {
			continue
		}
		total++
		if s.Status == "passed" {
			passed++
		}
	}
	return total, passed
}

func objectiveMet(r report.Report) (bool, bool) {
	// returns (evaluated, met)
	if r.RTOObjective <= 0 {
		return false, false
	}
	if r.Status != "passed" || r.RTO <= 0 || r.RTO > r.RTOObjective {
		return true, false
	}
	if r.RPOObjective > 0 && r.RPO > r.RPOObjective {
		return true, false
	}
	return true, true
}

func fmtDur(d time.Duration) string {
	if d <= 0 {
		return "0s"
	}
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	if d >= time.Minute {
		return fmt.Sprintf("%.1fm", d.Minutes())
	}
	return fmt.Sprintf("%.1fs", d.Seconds())
}

// dora maps EU DORA Art. 24-25 digital operational resilience testing.
func dora() Profile {
	return Profile{
		ID:     "dora",
		Name:   "EU DORA — Regulation (EU) 2022/2554, digital operational resilience testing",
		Source: "https://eur-lex.europa.eu/summary/EN/4653041",
		Note:   "Indicator mapping from one run; not legal advice. TLPT (Art. 26-27) is a separate threat-led exercise outside a single run's evidence.",
		Check: func(r report.Report, f Facts) []Result {
			var out []Result
			swTotal, swPassed := stepCounts(r, "switch")
			vTotal, vPassed := stepCounts(r, "verify")

			// Art. 25(4): scenario-based tests of critical ICT systems.
			res := Result{ID: "DORA-25.4-scenario", Requirement: "Art. 25(4) scenario-based test performed"}
			switch {
			case swTotal > 0 && vTotal > 0 && r.Status == "passed":
				res.Status = Evidenced
				res.Detail = fmt.Sprintf("%d switch + %d verify steps passed (RTO %s)", swPassed, vPassed, fmtDur(r.RTO))
			case swTotal > 0 && vTotal > 0:
				res.Status = Partial
				res.Detail = fmt.Sprintf("steps ran but the run ended %s", r.Status)
			default:
				res.Status = Missing
				res.Detail = "no switch + verify steps recorded"
			}
			out = append(out, res)

			// Art. 25(4): results documented and retained.
			res = Result{ID: "DORA-25.4-recorded", Requirement: "Art. 25(4) test results documented and retained"}
			if len(r.Steps) > 0 && r.RunID != "" {
				res.Status = Evidenced
				res.Detail = fmt.Sprintf("%d step records in the evidence chain", len(r.Steps))
			} else {
				res.Status = Missing
				res.Detail = "no step records"
			}
			out = append(out, res)

			// Art. 25(5) / governance: evidence integrity.
			res = Result{ID: "DORA-25.5-integrity", Requirement: "Test evidence integrity anchored (signed)"}
			if f.SignedBy != "" {
				res.Status = Evidenced
				res.Detail = "evidence chain signed by " + f.SignedBy
			} else {
				res.Status = Partial
				res.Detail = "chain is hash-linked but unsigned; run `drrehearsal sign`"
			}
			out = append(out, res)

			// Recover within the declared objective.
			res = Result{ID: "DORA-25.4-rto", Requirement: "Recovery completed within declared impact tolerance"}
			if evaluated, met := objectiveMet(r); !evaluated {
				res.Status = Missing
				res.Detail = "no rto objective recorded with the run"
			} else if met {
				res.Status = Evidenced
				res.Detail = fmt.Sprintf("RTO %s ≤ target %s", fmtDur(r.RTO), fmtDur(r.RTOObjective))
			} else {
				res.Status = Partial
				res.Detail = fmt.Sprintf("RTO %s vs target %s (status %s)", fmtDur(r.RTO), fmtDur(r.RTOObjective), r.Status)
			}
			out = append(out, res)
			return out
		},
	}
}

// fca maps UK FCA/PRA operational resilience (PS21/3) expectations for
// important business services.
func fca() Profile {
	return Profile{
		ID:     "fca",
		Name:   "UK FCA/PRA operational resilience — PS21/3",
		Source: "https://www.fca.org.uk/publications/good-and-poor-practice/operational-resilience-demonstrating-resilience-practice",
		Note:   "Indicator mapping from one run; not legal advice. Impact tolerances are reviewed at the important-business-service level.",
		Check: func(r report.Report, f Facts) []Result {
			var out []Result
			swTotal, _ := stepCounts(r, "switch")
			vTotal, _ := stepCounts(r, "verify")

			res := Result{ID: "FCA-scenario", Requirement: "Severe but plausible scenario tested"}
			if swTotal > 0 && vTotal > 0 && r.Status == "passed" {
				res.Status = Evidenced
				res.Detail = fmt.Sprintf("drill %q passed its scenario steps", r.DrillName)
			} else if swTotal > 0 {
				res.Status = Partial
				res.Detail = fmt.Sprintf("scenario ran but ended %s", r.Status)
			} else {
				res.Status = Missing
				res.Detail = "no switch steps recorded"
			}
			out = append(out, res)

			res = Result{ID: "FCA-tolerance", Requirement: "Impact tolerance defined for the service"}
			if r.RTOObjective > 0 {
				res.Status = Evidenced
				res.Detail = "RTO target " + fmtDur(r.RTOObjective)
				if r.RPOObjective > 0 {
					res.Detail += ", RPO target " + fmtDur(r.RPOObjective)
				}
			} else {
				res.Status = Missing
				res.Detail = "no rto objective recorded"
			}
			out = append(out, res)

			res = Result{ID: "FCA-within", Requirement: "Test stayed within impact tolerance"}
			if evaluated, met := objectiveMet(r); !evaluated {
				res.Status = Missing
				res.Detail = "no objective to compare against"
			} else if met {
				res.Status = Evidenced
				res.Detail = fmt.Sprintf("RTO %s ≤ target %s", fmtDur(r.RTO), fmtDur(r.RTOObjective))
			} else {
				res.Status = Partial
				res.Detail = fmt.Sprintf("RTO %s vs target %s (status %s)", fmtDur(r.RTO), fmtDur(r.RTOObjective), r.Status)
			}
			out = append(out, res)

			res = Result{ID: "FCA-confidence", Requirement: "Confidence rating recorded with the result"}
			if r.Confidence != "" {
				res.Status = Evidenced
				res.Detail = "confidence: " + r.Confidence
			} else {
				res.Status = Missing
				res.Detail = "set metadata.confidence: high | medium | low"
			}
			out = append(out, res)

			res = Result{ID: "FCA-assumptions", Requirement: "Assumptions and method documented"}
			if len(r.Assumptions) > 0 {
				res.Status = Evidenced
				res.Detail = fmt.Sprintf("%d assumption(s) recorded", len(r.Assumptions))
			} else {
				res.Status = Partial
				res.Detail = "no metadata.assumptions recorded"
			}
			out = append(out, res)

			res = Result{ID: "FCA-retest", Requirement: "Remediation re-tested after findings"}
			if f.RetestedAt != nil {
				res.Status = Evidenced
				res.Detail = fmt.Sprintf("later passing run %s on %s", f.RetestRunID, f.RetestedAt.Format("2006-01-02"))
			} else {
				res.Status = Partial
				res.Detail = "no later passing run of this drill on record"
			}
			out = append(out, res)
			return out
		},
	}
}

// nist maps NIST CSF 2.0's Recover function.
func nist() Profile {
	return Profile{
		ID:     "nist-csf",
		Name:   "NIST Cybersecurity Framework 2.0 — Recover (RC)",
		Source: "https://www.nist.gov/cyberframework",
		Note:   "Indicator mapping from one run; not a CSF assessment.",
		Check: func(r report.Report, f Facts) []Result {
			var out []Result
			swTotal, _ := stepCounts(r, "switch")
			vTotal, vPassed := stepCounts(r, "verify")

			res := Result{ID: "RC.RP-01", Requirement: "RC.RP-01 Recovery plan portion executed"}
			if swTotal > 0 && r.Status == "passed" {
				res.Status = Evidenced
				res.Detail = fmt.Sprintf("%d switch step(s) completed", swTotal)
			} else if swTotal > 0 {
				res.Status = Partial
				res.Detail = "switch ran but the run ended " + r.Status
			} else {
				res.Status = Missing
				res.Detail = "no switch steps recorded"
			}
			out = append(out, res)

			res = Result{ID: "RC.RP-03", Requirement: "RC.RP-03 Recovery actions verified"}
			if vTotal > 0 && vPassed == vTotal && r.Status == "passed" {
				res.Status = Evidenced
				res.Detail = fmt.Sprintf("%d/%d verify steps passed", vPassed, vTotal)
			} else if vTotal > 0 {
				res.Status = Partial
				res.Detail = fmt.Sprintf("%d/%d verify steps passed", vPassed, vTotal)
			} else {
				res.Status = Missing
				res.Detail = "no verify steps recorded"
			}
			out = append(out, res)

			res = Result{ID: "RC.RP-04", Requirement: "RC.RP-04 Recovery validated against objectives"}
			if evaluated, met := objectiveMet(r); !evaluated {
				res.Status = Missing
				res.Detail = "no rto objective recorded"
			} else if met {
				res.Status = Evidenced
				res.Detail = fmt.Sprintf("RTO %s ≤ target %s", fmtDur(r.RTO), fmtDur(r.RTOObjective))
			} else {
				res.Status = Partial
				res.Detail = fmt.Sprintf("RTO %s vs target %s", fmtDur(r.RTO), fmtDur(r.RTOObjective))
			}
			out = append(out, res)

			res = Result{ID: "RC.IM-02", Requirement: "RC.IM-02 Improvements incorporated (re-tested)"}
			if f.RetestedAt != nil {
				res.Status = Evidenced
				res.Detail = fmt.Sprintf("later passing run %s on %s", f.RetestRunID, f.RetestedAt.Format("2006-01-02"))
			} else {
				res.Status = Partial
				res.Detail = "no later passing run of this drill on record"
			}
			out = append(out, res)
			return out
		},
	}
}
