package executor

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/fadewalk/drrehearsal/internal/spec"
)

// SSH runs a command on a remote host.
//
// This single primitive covers the bulk of real disaster recovery work:
// stopping a database, flipping a read-only flag, reloading a load balancer,
// checking a replication position, running a storage vendor CLI.
type SSH struct{}

// Name implements Executor.
func (SSH) Name() string { return "ssh" }

// Execute implements Executor.
func (SSH) Execute(ctx context.Context, target spec.Target, step spec.Step) (Result, error) {
	start := time.Now()

	auth, err := sshAuth(target)
	if err != nil {
		return Result{Duration: time.Since(start)}, err
	}

	port := target.Port
	if port == 0 {
		port = 22
	}

	cfg := &ssh.ClientConfig{
		User: target.User,
		Auth: auth,
		// TODO(v0.2): support known_hosts verification. Until then the
		// transport is encrypted but not authenticated, which is acceptable
		// for lab and staging drills and documented as a limitation.
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         10 * time.Second,
	}

	addr := net.JoinHostPort(target.Host, strconv.Itoa(port))
	dialer := net.Dialer{Timeout: 10 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return Result{Duration: time.Since(start)}, fmt.Errorf("ssh dial %s: %w", addr, err)
	}
	sshConn, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	if err != nil {
		_ = conn.Close()
		return Result{Duration: time.Since(start)}, fmt.Errorf("ssh handshake: %w", err)
	}
	client := ssh.NewClient(sshConn, chans, reqs)
	defer client.Close()

	session, err := client.NewSession()
	if err != nil {
		return Result{Duration: time.Since(start)}, fmt.Errorf("ssh session: %w", err)
	}
	defer session.Close()

	var stdout, stderr bytes.Buffer
	session.Stdout = &stdout
	session.Stderr = &stderr

	done := make(chan error, 1)
	go func() { done <- session.Run(step.Run) }()

	select {
	case <-ctx.Done():
		_ = session.Signal(ssh.SIGTERM)
		_ = session.Close()
		return Result{
			Stdout:   stdout.String(),
			Stderr:   stderr.String(),
			Duration: time.Since(start),
		}, errors.New("step timed out")
	case err = <-done:
	}

	res := Result{
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
		Duration: time.Since(start),
	}
	if err != nil {
		var exitErr *ssh.ExitError
		if errors.As(err, &exitErr) {
			res.ExitCode = exitErr.ExitStatus()
			return res, nil
		}
		// Some servers close the channel without sending an exit status.
		// The command itself did run, so treat it as success.
		var missing *ssh.ExitMissingError
		if errors.As(err, &missing) {
			res.ExitCode = 0
			return res, nil
		}
		return res, err
	}
	return res, nil
}

func sshAuth(target spec.Target) ([]ssh.AuthMethod, error) {
	var methods []ssh.AuthMethod
	if target.PrivateKeyFile != "" {
		path := expandHome(target.PrivateKeyFile)
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read private key: %w", err)
		}
		signer, err := ssh.ParsePrivateKey(raw)
		if err != nil {
			// A passphrase protected key is a legitimate setup; ask once.
			pass, perr := readPassword("passphrase for " + path + ": ")
			if perr != nil {
				return nil, fmt.Errorf("parse private key: %w", err)
			}
			signer, err = ssh.ParsePrivateKeyWithPassphrase(raw, []byte(pass))
			if err != nil {
				return nil, fmt.Errorf("parse private key: %w", err)
			}
		}
		methods = append(methods, ssh.PublicKeys(signer))
	}
	if target.Password != "" {
		methods = append(methods, ssh.Password(target.Password))
	}
	if len(methods) == 0 {
		return nil, errors.New("ssh target needs password or privateKeyFile")
	}
	return methods, nil
}

func expandHome(path string) string {
	if strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return home + path[1:]
		}
	}
	return path
}

// Confirm asks a yes/no question on the terminal.
func Confirm(prompt string) (bool, error) {
	fmt.Fprintf(os.Stderr, "\n? %s [y/N]: ", prompt)
	reader := bufio.NewReader(os.Stdin)
	line, err := reader.ReadString('\n')
	if err != nil {
		return false, fmt.Errorf("read confirmation: %w", err)
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true, nil
	default:
		return false, nil
	}
}

func readPassword(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	reader := bufio.NewReader(os.Stdin)
	line, err := reader.ReadString('\n')
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func init() { Register(SSH{}) }
