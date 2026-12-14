package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/fadewalk/drrehearsal/internal/web"
)

func newServeCmd(g *globalOptions) *cobra.Command {
	var (
		addr       string
		tokens     []string
		tokensFile string
		audit      string
	)
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Serve a read-only web console over the run index",
		Long: `Serve the run index as a small website: runs, steps, the HTML report,
chain verification and run comparison.

Read-only by design. Starting or approving a drill stays in the terminal, where
the evidence is written; the console is where someone else reads it.

Without --token the console is open, and only a loopback address is accepted.
For a shared machine, give each reader a token. Keep them in a 0600 file so
they do not show up in the process list:

  printf 'viewer %s\nauditor %s\n' "$(openssl rand -hex 16)" "$(openssl rand -hex 16)" \
    > ~/.drrehearsal/console-tokens && chmod 600 ~/.drrehearsal/console-tokens
  drrehearsal serve --tokens-file ~/.drrehearsal/console-tokens

A viewer sees runs, steps, reports and diffs. An auditor additionally sees chain
checks and raw evidence records. Every request is appended to the audit log.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			raw := tokens
			if tokensFile != "" {
				extra, err := loadTokenFile(tokensFile)
				if err != nil {
					return err
				}
				raw = append(raw, extra...)
			}
			roles, err := parseTokens(raw)
			if err != nil {
				return err
			}
			if len(roles) == 0 && !loopback(addr) {
				return fmt.Errorf("refusing to serve an unauthenticated console on %s; bind to 127.0.0.1 or pass --token", addr)
			}
			if len(roles) > 0 && audit == "" {
				audit = defaultAuditPath()
			}
			if audit != "" {
				if dir := filepath.Dir(audit); dir != "" && dir != "." {
					if err := os.MkdirAll(dir, 0o700); err != nil {
						return fmt.Errorf("audit log %s: %w", audit, err)
					}
				}
			}

			st, err := openStore(g)
			if err != nil {
				return err
			}
			defer st.Close()

			srv := &http.Server{
				Addr: addr,
				Handler: (&web.Server{
					Store:        st,
					EvidenceRoot: g.evidenceDir,
					Version:      Version,
					Tokens:       roles,
					AuditPath:    audit,
				}).Handler(),
				ReadHeaderTimeout: 10 * time.Second,
			}

			ln, err := net.Listen("tcp", addr)
			if err != nil {
				return fmt.Errorf("listen on %s: %w", addr, err)
			}
			fmt.Printf("console  http://%s  (%s index, %s)\n", ln.Addr(), st.Backend(), g.evidenceDir)
			if len(roles) == 0 {
				fmt.Println("auth     open, loopback only; pass --token role:token to require one")
			} else {
				viewers, auditors := 0, 0
				for _, role := range roles {
					if role == "viewer" {
						viewers++
					} else {
						auditors++
					}
				}
				fmt.Printf("auth     %d viewer, %d auditor token(s)\n", viewers, auditors)
				fmt.Printf("audit    %s\n", audit)
			}
			fmt.Println("read-only; Ctrl-C to stop")

			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()

			errc := make(chan error, 1)
			go func() { errc <- srv.Serve(ln) }()
			select {
			case err := <-errc:
				if err != nil && !errors.Is(err, http.ErrServerClosed) {
					return err
				}
			case <-ctx.Done():
				shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = srv.Shutdown(shutdown)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&addr, "addr", "127.0.0.1:8088", "listen address")
	cmd.Flags().StringArrayVar(&tokens, "token", nil, "role:token, repeatable (roles: viewer, auditor; token at least 16 chars)")
	cmd.Flags().StringVar(&tokensFile, "tokens-file", "", "file of \"role token\" lines, 0600; keeps tokens out of the process list")
	cmd.Flags().StringVar(&audit, "audit", "", "append one JSON line per request here (default ~/.drrehearsal/console-audit.jsonl when tokens are set)")
	return cmd
}

// parseTokens turns "role:token" into a token→role map. Tokens are compared
// byte for byte, so a short one is a liability, not a convenience.
func parseTokens(raw []string) (map[string]string, error) {
	out := map[string]string{}
	for _, item := range raw {
		role, token, ok := strings.Cut(item, ":")
		if !ok || token == "" {
			return nil, fmt.Errorf("--token %q: expected role:token", item)
		}
		if role != "viewer" && role != "auditor" {
			return nil, fmt.Errorf("--token %q: unknown role %q (use viewer or auditor)", item, role)
		}
		if len(token) < 16 {
			return nil, fmt.Errorf("--token %s: token must be at least 16 characters", role)
		}
		if prev, dup := out[token]; dup {
			return nil, fmt.Errorf("the same token is used for %s and %s", prev, role)
		}
		out[token] = role
	}
	return out, nil
}

// loadTokenFile reads "role token" lines. A file is better than flags for a
// long-lived process: arguments are visible in ps to every local user.
func loadTokenFile(path string) ([]string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s is readable by other users (mode %04o); run chmod 600 %s", path, info.Mode().Perm(), path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []string
	for i, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			return nil, fmt.Errorf("%s:%d: expected \"role token\"", path, i+1)
		}
		out = append(out, fields[0]+":"+fields[1])
	}
	return out, nil
}

func loopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	switch host {
	case "127.0.0.1", "localhost", "::1":
		return true
	}
	return false
}

func defaultAuditPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".drrehearsal", "console-audit.jsonl")
}
