package web

import (
	"html/template"
	"path/filepath"
	"time"
)

// templates are parsed per page: the shared layout plus one "content" block.
var templates = map[string]*template.Template{}

func init() {
	pages := map[string]string{
		"index":   pageIndex,
		"run":     pageRun,
		"verify":  pageVerify,
		"compare": pageCompare,
	}
	for name, body := range pages {
		templates[name] = template.Must(template.New(name).Funcs(funcMap()).Parse(layout + body))
	}
}

func funcMap() template.FuncMap {
	return template.FuncMap{
		"since": since,
		"durMs": func(ms int64) string {
			if ms < 0 {
				return "not measured"
			}
			return duration(time.Duration(ms) * time.Millisecond)
		},
		"statusClass": statusClass,
		"base":        filepath.Base,
		"phase":       phaseLabel,
		"short": func(s string) string {
			if len(s) <= 24 {
				return s
			}
			return s[:24] + "…"
		},
	}
}

func statusClass(s string) string {
	switch s {
	case "passed":
		return "ok"
	case "failed", "error", "aborted":
		return "bad"
	case "rolled-back":
		return "warn"
	case "running":
		return "live"
	default:
		return "mute"
	}
}

func phaseLabel(p string) string {
	if p == "" {
		return "-"
	}
	return p
}

// layout is shared by every page. It is deliberately paper-coloured: this is
// a console for reading, and the reports it links to are paper too.
const layout = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>drrehearsal · console</title>
<style>
:root{
 --paper:#fbfaf8; --ink:#15120f; --muted:#6f655a; --line:#e7e0d4; --card:#ffffff;
 --orange:#ea580c; --green:#0f7b45; --red:#b42318; --amber:#b45309;
}
*{box-sizing:border-box}
body{margin:0;background:var(--paper);color:var(--ink);
 font-family:-apple-system,BlinkMacSystemFont,"SF Pro Text","Segoe UI",Roboto,
 "Helvetica Neue",Arial,"PingFang SC","Hiragino Sans GB",sans-serif;
 font-size:15px;line-height:1.55;
 -webkit-font-smoothing:antialiased}
a{color:inherit}
.bar{display:flex;align-items:center;gap:28px;padding:14px 28px;
 border-top:2px solid var(--orange);
 border-bottom:1px solid var(--line);background:var(--paper);position:sticky;top:0;z-index:2}
.brand{display:flex;align-items:baseline;gap:8px;text-decoration:none;font-weight:650;letter-spacing:-.02em}
.brand b{color:var(--orange);font-weight:750}
.brand span{font-weight:400;color:var(--muted);font-size:13px}
.bar nav{display:flex;gap:18px;font-size:14px}
.bar nav a{text-decoration:none;color:var(--muted)}
.bar nav a:hover{color:var(--ink)}
.bar .who{color:var(--accent);font-size:12.5px;letter-spacing:.03em}
main{max-width:1040px;margin:0 auto;padding:34px 28px 70px}
h1{font-size:26px;letter-spacing:-.02em;margin:0 0 6px;font-weight:650}
h2{font-size:16px;margin:34px 0 10px;font-weight:600}
.sub{color:var(--muted);margin:0 0 26px;font-size:14px}
.mono{font-family:"SF Mono",ui-monospace,Menlo,Consolas,monospace;font-size:12.5px;
 letter-spacing:-.01em}
table{width:100%;border-collapse:collapse;font-size:14px}
th{text-align:left;font-weight:600;color:var(--muted);font-size:12px;
 text-transform:uppercase;letter-spacing:.06em;padding:8px 10px;border-bottom:1px solid var(--line)}
td{padding:10px;border-bottom:1px solid var(--line);vertical-align:top}
tr:hover td{background:var(--card)}
.st{display:inline-block;padding:2px 8px;border-radius:999px;font-size:12px;
 font-weight:600;border:1px solid transparent;white-space:nowrap}
.st.ok{color:var(--green);background:#e9f5ee;border-color:#cfeadb}
.st.bad{color:var(--red);background:#fdecea;border-color:#f7cfc9}
.st.warn{color:var(--amber);background:#fdf1df;border-color:#f3ddb8}
.st.live{color:#0b57d0;background:#eaf1fd;border-color:#cfe0fb}
.st.mute{color:var(--muted);background:#f2efe9;border-color:#e2dcd2}
.empty{padding:44px;text-align:center;color:var(--muted);border:1px dashed var(--line);border-radius:12px}
.grid{display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:12px;margin:18px 0 8px}
.cell{background:var(--card);border:1px solid var(--line);border-radius:12px;padding:12px 14px}
.cell .k{font-size:11px;letter-spacing:.08em;text-transform:uppercase;color:var(--muted)}
.cell .v{font-size:19px;font-weight:600;margin-top:2px;letter-spacing:-.01em}
.cell .v.small{font-size:14px;font-weight:500}
.actions{display:flex;gap:10px;flex-wrap:wrap;margin:18px 0 4px}
.btn{display:inline-block;padding:8px 14px;border:1px solid var(--line);border-radius:9px;
 background:var(--card);text-decoration:none;font-size:13px;font-weight:600}
.btn:hover{border-color:#d8cfbf}
.btn.primary{background:var(--ink);color:#fff;border-color:var(--ink)}
.btn.primary:hover{background:#2a241e}
pre{background:#15120f;color:#f4efe7;padding:16px 18px;border-radius:12px;overflow:auto;
 font-family:"SF Mono",ui-monospace,Menlo,Consolas,monospace;
 font-size:12.5px;line-height:1.55}
.crumb{font-size:13px;color:var(--muted);margin-bottom:14px}
.crumb a{text-decoration:none}
.note{font-size:13px;color:var(--muted);margin-top:10px}
.warnbox{background:#fdf1df;border:1px solid #f3ddb8;color:#6b4a13;border-radius:10px;padding:12px 14px;font-size:14px}
.okbox{background:#e9f5ee;border:1px solid #cfeadb;color:#14522f;border-radius:10px;padding:12px 14px;font-size:14px}
form.pick{display:flex;gap:12px;align-items:end;flex-wrap:wrap;margin:10px 0 22px}
label{font-size:12px;color:var(--muted);display:block;margin-bottom:4px;letter-spacing:.04em}
select{min-width:260px;padding:9px 10px;border:1px solid var(--line);border-radius:9px;background:var(--card);
 font-family:"SF Mono",Menlo,Consolas,monospace;font-size:12.5px;color:var(--ink)}
footer{max-width:1040px;margin:0 auto;padding:0 28px 40px;color:var(--muted);font-size:12px}
@media(max-width:760px){.grid{grid-template-columns:repeat(2,1fr)}.bar{padding:12px 16px}main{padding:24px 16px}}
</style>
</head>
<body>
<header class="bar">
  <a class="brand" href="/"><b>●</b> drrehearsal <span>console</span></a>
  <nav><a href="/">Runs</a><a href="/compare">Compare</a>{{if and .Role (ne .Role "open")}}<span class="who">{{.Role}}</span><a href="/logout">Sign out</a>{{end}}</nav>
</header>
<main>{{template "content" .}}</main>
<footer>Read-only. Evidence and signatures are served as they were written.</footer>
</body>
</html>`

const pageIndex = `{{define "content"}}
<h1>Runs</h1>
<p class="sub">Every drill in this index, newest first. Read-only: nothing here can start or change a run.</p>
{{if .Runs}}
<table>
<thead><tr><th>Run</th><th>Drill</th><th>Status</th><th>RTO</th><th>Steps</th><th>When</th></tr></thead>
<tbody>
{{range .Runs}}
<tr>
 <td class="mono"><a href="/runs/{{.ID}}">{{.ID}}</a></td>
 <td>{{if .DrillTitle}}{{.DrillTitle}}{{else}}{{.DrillName}}{{end}}<div class="note mono">{{.DrillName}}</div></td>
 <td><span class="st {{statusClass .Status}}">{{.Status}}</span></td>
 <td class="mono">{{if lt .RTOMs 0}}-{{else}}{{durMs .RTOMs}}{{end}}</td>
 <td class="mono">{{.Passed}}/{{.Total}}</td>
 <td class="mono">{{since .StartedAt}}</td>
</tr>
{{end}}
</tbody>
</table>
{{else}}
<div class="empty">No runs yet.<div class="note">drrehearsal run drills/hello.yaml</div></div>
{{end}}
{{end}}`

const pageRun = `{{define "content"}}
<div class="crumb"><a href="/">Runs</a> / {{.Run.ID}}</div>
<h1>{{if .Run.DrillTitle}}{{.Run.DrillTitle}}{{else}}{{.Run.DrillName}}{{end}}</h1>
<p class="sub mono">{{.Run.DrillName}} · {{.Run.ID}}</p>

<div class="grid">
 <div class="cell"><div class="k">Status</div><div class="v"><span class="st {{statusClass .Run.Status}}">{{.Run.Status}}</span></div></div>
 <div class="cell"><div class="k">RTO</div><div class="v">{{if lt .Run.RTOMs 0}}<span class="small">not measured</span>{{else}}{{durMs .Run.RTOMs}}{{end}}</div></div>
 <div class="cell"><div class="k">Steps passed</div><div class="v">{{.Run.Passed}}<span style="color:var(--muted);font-weight:400">/{{.Run.Total}}</span></div></div>
 <div class="cell"><div class="k">Elapsed</div><div class="v small">{{if .Elapsed}}{{.Elapsed}}{{else}}-{{end}}</div></div>
</div>

<div class="actions">
 <a class="btn primary" href="/runs/{{.Run.ID}}/report">Open HTML report</a>
 <a class="btn" href="/runs/{{.Run.ID}}/verify">Check chain</a>
 <a class="btn" href="/compare?a={{.Run.ID}}">Compare with…</a>
</div>

<h2>Steps</h2>
<table>
<thead><tr><th>Step</th><th>Phase</th><th>Target</th><th>Status</th><th>Approvals</th><th>Time</th><th>Evidence</th></tr></thead>
<tbody>
{{range .Steps}}
<tr>
 <td class="mono">{{.StepID}}{{if .Error}}<div class="note" style="color:var(--red)">{{.Error}}</div>{{end}}</td>
 <td class="mono">{{phase .Phase}}</td>
 <td class="mono">{{.Target}}</td>
 <td><span class="st {{statusClass .Status}}">{{.Status}}</span></td>
 <td class="small">{{with index $.Approvals .StepID}}{{range .}}<div>{{.By}}{{if .Key}} <span class="mono" style="color:var(--muted)">{{short .Key}}</span>{{end}}</div>{{end}}{{else}}-{{end}}</td>
 <td class="mono">{{durMs .DurationMs}}</td>
 <td class="mono">{{if .EvidencePath}}<a href="/runs/{{$.Run.ID}}/evidence/{{base .EvidencePath}}">record</a>{{else}}-{{end}}</td>
</tr>
{{end}}
</tbody>
</table>
<p class="note">Evidence: <span class="mono">{{.Run.EvidenceDir}}</span></p>
{{end}}`

const pageVerify = `{{define "content"}}
<div class="crumb"><a href="/">Runs</a> / <a href="/runs/{{.RunID}}">{{.RunID}}</a> / verify</div>
<h1>Chain and signature</h1>
{{if .ChainOK}}
<div class="okbox">Evidence chain intact: every record re-hashes to what it claims.</div>
{{else}}
<div class="warnbox">Chain check failed: {{.ChainError}}</div>
{{end}}

{{if .Signature}}
<h2>Signature</h2>
<table>
<tbody>
<tr><td>Signer</td><td class="mono">{{.Signature.Signer}}</td></tr>
<tr><td>Signed at</td><td class="mono">{{.Signature.SignedAt.Format "2006-01-02 15:04:05 UTC"}}</td></tr>
<tr><td>Records</td><td class="mono">{{.Signature.Records}}</td></tr>
<tr><td>Head</td><td class="mono">{{short .Signature.Head}}</td></tr>
<tr><td>Algorithm</td><td class="mono">{{.Signature.Algorithm}}</td></tr>
</tbody>
</table>
{{if .SelfOK}}
<p class="note">Self-consistent. To check identity, run <span class="mono">drrehearsal verify {{.RunID}} --pub key.pub</span> with a key you trust.</p>
{{else}}
<div class="warnbox">Signature does not cover this chain: {{.SigError}}</div>
{{end}}
{{else}}
<p class="note">No signature yet. <span class="mono">drrehearsal sign {{.RunID}}</span></p>
{{end}}
{{end}}`

const pageCompare = `{{define "content"}}
<h1>Compare</h1>
<p class="sub">Two runs, step by step. The same comparison as <span class="mono">drrehearsal diff</span>.</p>
<form class="pick" method="get" action="/compare">
 <div><label for="a">Run A (baseline)</label>
  <select id="a" name="a">{{range .Runs}}<option value="{{.ID}}" {{if eq $.A .ID}}selected{{end}}>{{.ID}} · {{.DrillName}}</option>{{end}}</select></div>
 <div><label for="b">Run B (current)</label>
  <select id="b" name="b">{{range .Runs}}<option value="{{.ID}}" {{if eq $.B .ID}}selected{{end}}>{{.ID}} · {{.DrillName}}</option>{{end}}</select></div>
 <button class="btn primary" type="submit">Compare</button>
</form>
{{if .Err}}<div class="warnbox">{{.Err}}</div>{{end}}
{{if .Diff}}<pre>{{.Diff}}</pre>{{end}}
{{end}}`
