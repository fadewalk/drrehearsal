// Package web serves a read-only console over the run index.
//
// Read-only is the design constraint, not a limitation to remove later: the
// console is where a manager or an auditor looks at what happened. Anything
// that can mutate a run belongs in the CLI, where it leaves a record.
package web

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fadewalk/drrehearsal/internal/diff"
	"github.com/fadewalk/drrehearsal/internal/evidence"
	"github.com/fadewalk/drrehearsal/internal/report"
	"github.com/fadewalk/drrehearsal/internal/signature"
	"github.com/fadewalk/drrehearsal/internal/store"
)

// Server holds what the pages need. No state changes here.
type Server struct {
	Store        *store.Store
	EvidenceRoot string
	Version      string
	// Tokens maps a bearer token to a role: "viewer" sees runs, reports and
	// diffs; "auditor" also sees chain checks and raw evidence. Empty means
	// open mode, which is only allowed on loopback by the CLI.
	Tokens map[string]string
	// AuditPath receives one JSON line per request when authentication is on.
	AuditPath string

	auditMu sync.Mutex
}

type ctxKey int

const roleKey ctxKey = iota

func roleOf(r *http.Request) string {
	if v, ok := r.Context().Value(roleKey).(string); ok {
		return v
	}
	return ""
}

var (
	runIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{3,63}$`)
	// Evidence files are records (*.json) and the detached signature.
	evidencePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*\.(json|sig)$`)
)

// Handler returns the whole console.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintln(w, "ok")
	})
	mux.HandleFunc("/compare", s.compare)
	mux.HandleFunc("/runs/", s.run)
	mux.HandleFunc("/", s.index)
	return s.guard(mux)
}

// guard rejects writes, authenticates readers, enforces the role split and
// writes an audit line. Read-only stays the rule: the only state it changes is
// a session cookie.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "this console is read-only", http.StatusMethodNotAllowed)
			return
		}
		rec := &recorder{ResponseWriter: w, status: http.StatusOK}
		role := "open"
		defer func() {
			if s.AuditPath != "" && r.URL.Path != "/healthz" {
				s.audit(role, r, rec.status)
			}
		}()

		if r.URL.Path == "/healthz" {
			next.ServeHTTP(rec, r)
			return
		}
		if r.URL.Path == "/logout" {
			http.SetCookie(rec, &http.Cookie{Name: "dr_session", Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
			http.Redirect(rec, r, "/", http.StatusFound)
			return
		}

		var ok bool
		role, ok = s.authenticate(rec, r)
		if !ok {
			if rec.status == 0 || rec.status == http.StatusOK {
				rec.status = http.StatusUnauthorized
			}
			return
		}
		if !allowed(role, r.URL.Path) {
			http.Error(rec, "this page needs the auditor role", http.StatusForbidden)
			rec.status = http.StatusForbidden
			return
		}

		rec.Header().Set("X-Content-Type-Options", "nosniff")
		rec.Header().Set("Cache-Control", "no-store")
		rec.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(rec, r.WithContext(context.WithValue(r.Context(), roleKey, role)))
	})
}

// authenticate accepts a bearer token, a session cookie or ?token= once.
// A query token is exchanged for a cookie and removed from the URL, so it
// stops appearing in screenshots and shell history after the first click.
func (s *Server) authenticate(w http.ResponseWriter, r *http.Request) (string, bool) {
	if len(s.Tokens) == 0 {
		return "open", true
	}
	presented := ""
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		presented = strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
	} else if c, err := r.Cookie("dr_session"); err == nil {
		presented = c.Value
	} else if q := r.URL.Query().Get("token"); q != "" {
		presented = q
	}
	role, ok := s.roleFor(presented)
	if !ok {
		w.Header().Set("WWW-Authenticate", `Bearer realm="drrehearsal console"`)
		http.Error(w, "console requires a token: open /?token=… once, or send Authorization: Bearer …", http.StatusUnauthorized)
		return "", false
	}
	if q := r.URL.Query().Get("token"); q != "" {
		http.SetCookie(w, &http.Cookie{
			Name: "dr_session", Value: presented, Path: "/",
			MaxAge: 12 * 3600, HttpOnly: true, SameSite: http.SameSiteStrictMode,
		})
		u := *r.URL
		query := u.Query()
		query.Del("token")
		u.RawQuery = query.Encode()
		http.Redirect(w, r, u.String(), http.StatusFound)
		return "", false
	}
	return role, true
}

func (s *Server) roleFor(token string) (string, bool) {
	if token == "" {
		return "", false
	}
	for want, role := range s.Tokens {
		if subtle.ConstantTimeCompare([]byte(want), []byte(token)) == 1 {
			return role, true
		}
	}
	return "", false
}

// allowed is the whole RBAC model: everyone authenticated can read runs,
// reports and diffs; chain checks and raw evidence need the auditor role.
func allowed(role, path string) bool {
	if role == "open" || role == "auditor" {
		return true
	}
	if role != "viewer" {
		return false
	}
	if strings.HasPrefix(path, "/runs/") &&
		(strings.HasSuffix(path, "/verify") || strings.Contains(path, "/evidence/")) {
		return false
	}
	return true
}

func (s *Server) audit(role string, r *http.Request, status int) {
	line, err := json.Marshal(struct {
		Time   string `json:"time"`
		Role   string `json:"role"`
		Method string `json:"method"`
		Path   string `json:"path"`
		Remote string `json:"remote"`
		Status int    `json:"status"`
	}{
		Time:   time.Now().UTC().Format(time.RFC3339),
		Role:   role,
		Method: r.Method,
		Path:   r.URL.Path,
		Remote: r.RemoteAddr,
		Status: status,
	})
	if err != nil {
		return
	}
	s.auditMu.Lock()
	defer s.auditMu.Unlock()
	f, err := os.OpenFile(s.AuditPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(line, '\n'))
}

// recorder remembers the status a handler wrote, for the audit line.
type recorder struct {
	http.ResponseWriter
	status int
}

func (r *recorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 500 {
			limit = n
		}
	}
	runs, err := s.Store.ListRuns(limit)
	if err != nil {
		s.fail(w, err)
		return
	}
	data := struct {
		Runs    []store.Run
		Version string
		Role    string
	}{runs, s.Version, roleOf(r)}
	s.render(w, "index", data)
}

func (s *Server) run(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/runs/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || !runIDPattern.MatchString(parts[0]) {
		http.NotFound(w, r)
		return
	}
	id := parts[0]

	if len(parts) == 1 || (len(parts) == 2 && parts[1] == "") {
		s.runPage(w, r, id)
		return
	}

	switch parts[1] {
	case "report":
		s.runReport(w, id)
	case "verify":
		s.runVerify(w, r, id)
	case "evidence":
		if len(parts) != 3 {
			http.NotFound(w, r)
			return
		}
		s.runEvidence(w, id, parts[2])
	default:
		http.NotFound(w, r)
	}
}

type approvalRow struct {
	By  string
	Key string
	Via string
}

type runView struct {
	Run       store.Run
	Steps     []store.Step
	Approvals map[string][]approvalRow
	Version   string
	Elapsed   string
	Role      string
}

func (s *Server) load(id string) (runView, error) {
	run, err := s.Store.GetRun(id)
	if err != nil {
		return runView{}, err
	}
	steps, err := s.Store.GetSteps(id)
	if err != nil {
		return runView{}, err
	}
	elapsed := ""
	if !run.FinishedAt.IsZero() {
		elapsed = duration(run.FinishedAt.Sub(run.StartedAt))
	}
	return runView{Run: run, Steps: steps, Version: s.Version, Elapsed: elapsed}, nil
}

func (s *Server) runPage(w http.ResponseWriter, r *http.Request, id string) {
	v, err := s.load(id)
	if err != nil {
		http.Error(w, fmt.Sprintf("run %s not found", id), http.StatusNotFound)
		return
	}
	v.Role = roleOf(r)
	v.Approvals = s.approvalRows(v.Steps)
	s.render(w, "run", v)
}

func (s *Server) runReport(w http.ResponseWriter, id string) {
	run, err := s.Store.GetRun(id)
	if err != nil {
		http.Error(w, fmt.Sprintf("run %s not found", id), http.StatusNotFound)
		return
	}
	steps, err := s.Store.GetSteps(id)
	if err != nil {
		s.fail(w, err)
		return
	}
	segs, _ := s.Store.GetSegments(id)
	meta, _ := s.Store.GetRunMeta(id)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := report.WriteHTML(w, report.FromStore(run, steps, report.Extra{Segments: segs, Meta: meta})); err != nil {
		s.fail(w, err)
	}
}

// approvalRows reads the meta of each step's evidence record. Approvals are
// part of the evidence, not the index, so the index cannot lose them.
func (s *Server) approvalRows(steps []store.Step) map[string][]approvalRow {
	out := map[string][]approvalRow{}
	for _, st := range steps {
		if st.EvidencePath == "" {
			continue
		}
		raw, err := os.ReadFile(st.EvidencePath)
		if err != nil {
			continue
		}
		var rec evidence.Record
		if err := json.Unmarshal(raw, &rec); err != nil {
			continue
		}
		n, _ := strconv.Atoi(rec.Meta["approvals"])
		for i := 1; i <= n; i++ {
			out[st.StepID] = append(out[st.StepID], approvalRow{
				By:  rec.Meta[fmt.Sprintf("approval.%d.by", i)],
				Key: rec.Meta[fmt.Sprintf("approval.%d.key", i)],
				Via: rec.Meta[fmt.Sprintf("approval.%d.via", i)],
			})
		}
	}
	return out
}

type verifyView struct {
	RunID      string
	ChainOK    bool
	ChainError string
	Signature  *signature.File
	SelfOK     bool
	SigError   string
	Version    string
	Role       string
}

func (s *Server) runVerify(w http.ResponseWriter, r *http.Request, id string) {
	v := verifyView{RunID: id, Version: s.Version, Role: roleOf(r)}
	dir := filepath.Join(s.EvidenceRoot, id)
	if err := evidence.Verify(dir); err != nil {
		v.ChainError = err.Error()
	} else {
		v.ChainOK = true
	}
	if f, err := signature.Read(dir); err == nil {
		v.Signature = &f
		if _, err := signature.Check(dir, f, nil); err != nil {
			v.SigError = err.Error()
		} else {
			v.SelfOK = true
		}
	}
	s.render(w, "verify", v)
}

func (s *Server) runEvidence(w http.ResponseWriter, id, name string) {
	if !evidencePattern.MatchString(name) || strings.Contains(name, "..") {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	path := filepath.Join(s.EvidenceRoot, id, name)
	raw, err := os.ReadFile(path)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if strings.HasSuffix(name, ".json") {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf("inline; filename=%q", name))
	_, _ = w.Write(raw)
}

type compareView struct {
	Runs    []store.Run
	A       string
	B       string
	Diff    string
	Err     string
	Version string
	Role    string
}

func (s *Server) compare(w http.ResponseWriter, r *http.Request) {
	runs, err := s.Store.ListRuns(200)
	if err != nil {
		s.fail(w, err)
		return
	}
	v := compareView{Runs: runs, Version: s.Version, Role: roleOf(r)}
	q := r.URL.Query()
	v.A, v.B = q.Get("a"), q.Get("b")
	if v.A != "" && v.B != "" {
		if !runIDPattern.MatchString(v.A) || !runIDPattern.MatchString(v.B) {
			v.Err = "run ids look wrong"
		} else if a, err := s.Store.GetRun(v.A); err != nil {
			v.Err = fmt.Sprintf("run %s: %v", v.A, err)
		} else if b, err := s.Store.GetRun(v.B); err != nil {
			v.Err = fmt.Sprintf("run %s: %v", v.B, err)
		} else {
			aSteps, err := s.Store.GetSteps(v.A)
			if err != nil {
				v.Err = err.Error()
			} else if bSteps, err := s.Store.GetSteps(v.B); err != nil {
				v.Err = err.Error()
			} else {
				var buf bytes.Buffer
				if err := diff.WriteText(&buf, diff.Compare(a, b, aSteps, bSteps)); err != nil {
					v.Err = err.Error()
				} else {
					v.Diff = buf.String()
				}
			}
		}
	}
	s.render(w, "compare", v)
}

func (s *Server) render(w http.ResponseWriter, name string, data any) {
	t, ok := templates[name]
	if !ok {
		http.Error(w, "template missing", http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, name, data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(buf.Bytes())
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	http.Error(w, err.Error(), http.StatusInternalServerError)
}

// duration prints a duration the way the terminal report does.
func duration(d time.Duration) string {
	if d <= 0 {
		return "-"
	}
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	if d < time.Minute {
		return strings.TrimSuffix(fmt.Sprintf("%.2f", d.Seconds()), "0") + "s"
	}
	return d.Round(100 * time.Millisecond).String()
}

// since is used by templates to print relative timestamps.
func since(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}
