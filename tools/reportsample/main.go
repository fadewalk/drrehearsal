// Command reportsample renders a representative HTML report used for the
// project site and README screenshots. It never touches a target: the data is
// a frozen fixture, so the artifact is reproducible on any machine.
//
// Usage: go run ./tools/reportsample /tmp/report.html
package main

import (
	"fmt"
	"os"
	"time"

	"github.com/fadewalk/drrehearsal/internal/report"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: reportsample <out.html>")
		os.Exit(2)
	}

	cst := time.FixedZone("CST", 8*3600)
	start := time.Date(2026, 12, 13, 21, 40, 12, 0, cst)
	finished := start.Add(42*time.Second + 700*time.Millisecond)

	r := report.Report{
		RunID:        "20261213-214012-9f3c",
		DrillName:    "mysql-primary-failover",
		DrillTitle:   "MySQL 主库故障切换",
		Status:       "passed",
		StartedAt:    start,
		FinishedAt:   finished,
		RTO:          42*time.Second + 700*time.Millisecond,
		RTOObjective: 5 * time.Minute,
		RPO:          0,
		RPOObjective: 30 * time.Second,
		EvidenceDir:  "/var/lib/drrehearsal/evidence/20261213-214012-9f3c",
		Steps: []report.Step{
			{ID: "replication-caught-up", Name: "备库复制延迟在阈值内", Phase: "preflight", Target: "new-primary", Status: "passed", Duration: 1240 * time.Millisecond, ExitCode: 0},
			{ID: "fence-old-primary", Name: "隔离旧主库，杜绝脑裂", Phase: "switch", Target: "old-primary", Status: "passed", Duration: 12400 * time.Millisecond, ExitCode: 0},
			{ID: "promote-replica", Name: "提升备库为可写主库", Phase: "switch", Target: "new-primary", Status: "passed", Duration: 8120 * time.Millisecond, ExitCode: 0},
			{ID: "verify-writable", Name: "新主库可写", Phase: "verify", Target: "new-primary-sql", Status: "passed", Duration: 310 * time.Millisecond, ExitCode: 0},
			{ID: "verify-replication-pos", Name: "复制位点已追平", Phase: "verify", Target: "new-primary-sql", Status: "passed", Duration: 420 * time.Millisecond, ExitCode: 0},
			{ID: "measure-rpo", Name: "从复制状态读取 RPO", Phase: "verify", Target: "new-primary-sql", Status: "passed", Duration: 210 * time.Millisecond, ExitCode: 0},
		},
	}

	out, err := os.Create(os.Args[1])
	if err != nil {
		fmt.Fprintf(os.Stderr, "create: %v\n", err)
		os.Exit(1)
	}
	defer out.Close()

	if err := report.WriteHTML(out, r); err != nil {
		fmt.Fprintf(os.Stderr, "render: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("wrote", os.Args[1])
}
