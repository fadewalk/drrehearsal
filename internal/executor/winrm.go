package executor

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"strconv"
	"time"
	"unicode/utf16"

	winrm "github.com/masterzen/winrm"

	"github.com/fadewalk/drrehearsal/internal/spec"
)

// WinRM runs a PowerShell script on a Windows host.
//
// Windows is the one platform SSH cannot reach out of the box, and in
// enterprise disaster recovery it is usually the platform that matters most:
// the domain controllers, the SQL Server witness, the IIS front end, the file
// share the business actually uses.
//
// The step's `run` is a PowerShell script, not a cmd.exe command. PowerShell
// is the only shell on Windows where a multi-line step with error handling is
// readable, and it is present on every supported Windows Server.
type WinRM struct{}

// Name implements Executor.
func (WinRM) Name() string { return "winrm" }

// Execute implements Executor.
func (WinRM) Execute(ctx context.Context, target spec.Target, step spec.Step) (Result, error) {
	start := time.Now()

	port := winrmPort(target)

	var caCert []byte
	if target.CACertFile != "" {
		raw, err := os.ReadFile(expandHome(target.CACertFile))
		if err != nil {
			return Result{Duration: time.Since(start)}, fmt.Errorf("read caCertFile: %w", err)
		}
		caCert = raw
	}

	endpoint := winrm.NewEndpoint(
		target.Host, port, target.HTTPS, target.InsecureSkipTLSVerify,
		caCert, nil, nil, 10*time.Second,
	)

	client, err := winrm.NewClient(endpoint, target.User, target.Password)
	if err != nil {
		return Result{Duration: time.Since(start)}, fmt.Errorf("winrm client: %w", err)
	}

	var stdout, stderr bytes.Buffer
	code, err := client.RunWithContext(ctx, powershell(step.Run), &stdout, &stderr)

	res := Result{
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
		ExitCode: code,
		Duration: time.Since(start),
		Meta: map[string]string{
			"shell": "powershell",
			"port":  strconv.Itoa(port),
		},
	}
	if err != nil {
		if ctx.Err() != nil {
			return res, fmt.Errorf("winrm step timed out after %s", res.Duration.Round(time.Millisecond))
		}
		return res, fmt.Errorf("winrm: %w", err)
	}
	return res, nil
}

// winrmPort picks the conventional listener when the drill does not say.
// 5985 is plain HTTP, 5986 is TLS; guessing the wrong one produces a
// timeout that looks like a firewall problem.
func winrmPort(t spec.Target) int {
	if t.Port != 0 {
		return t.Port
	}
	if t.HTTPS {
		return 5986
	}
	return 5985
}

// powershell wraps a script in a base64 UTF-16LE -EncodedCommand invocation.
//
// This is not decoration. Passing a script on the command line means passing
// it through cmd.exe, WinRM's own quoting, and PowerShell's parser, and every
// multi-line script eventually loses that fight. -EncodedCommand takes the
// quoting out of the picture entirely: whatever the YAML contains arrives at
// PowerShell byte for byte, including quotes, newlines and non-ASCII text.
func powershell(script string) string {
	units := utf16.Encode([]rune(script))
	buf := make([]byte, 0, len(units)*2)
	for _, u := range units {
		buf = append(buf, byte(u), byte(u>>8))
	}
	encoded := base64.StdEncoding.EncodeToString(buf)
	return "powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -EncodedCommand " + encoded
}

// encodeScript exposes the encoder for tests; the name says what it does.
func encodeScript(script string) string {
	return powershell(script)
}

func init() { Register(WinRM{}) }
