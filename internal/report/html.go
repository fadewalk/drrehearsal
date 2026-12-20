package report

// htmlSource is a single-file report: no CDN, no fonts to fetch, no JS.
// It must render identically on an air-gapped laptop and inside a ticket.
const htmlSource = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Rehearsal {{.RunID}} — {{.Title}}</title>
<style>
  :root {
    --bg: #ffffff; --fg: #1a1d21; --muted: #6b7280; --line: #e5e7eb;
    --card: #fafafa; --ok: #0f7b4f; --ok-bg: #e8f5ee;
    --bad: #b42318; --bad-bg: #fdecea; --warn: #8a5a00; --warn-bg: #fdf6e3;
    --skip: #6b7280; --skip-bg: #f3f4f6;
  }
  @media (prefers-color-scheme: dark) {
    :root {
      --bg: #0f1115; --fg: #e6e8eb; --muted: #9ca3af; --line: #262b33;
      --card: #151920; --ok: #4ade80; --ok-bg: #10281c;
      --bad: #f87171; --bad-bg: #2a1517; --warn: #fbbf24; --warn-bg: #2a2312;
      --skip: #9ca3af; --skip-bg: #1c2129;
    }
  }
  * { box-sizing: border-box; }
  body {
    margin: 0; padding: 48px 24px; background: var(--bg); color: var(--fg);
    font: 14px/1.6 -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC",
          "Hiragino Sans GB", "Microsoft YaHei", sans-serif;
  }
  .wrap { max-width: 960px; margin: 0 auto; }
  .eyebrow { font-size: 12px; letter-spacing: .12em; text-transform: uppercase; color: var(--muted); }
  h1 { font-size: 22px; font-weight: 600; margin: 8px 0 4px; }
  .sub { color: var(--muted); font-size: 13px; }
  .status {
    display: inline-block; margin-top: 14px; padding: 3px 10px; border-radius: 999px;
    font-size: 12px; font-weight: 600; letter-spacing: .04em; text-transform: uppercase;
  }
  .metrics { display: grid; grid-template-columns: repeat(3, 1fr); gap: 12px; margin: 28px 0; }
  .metric { background: var(--card); border: 1px solid var(--line); border-radius: 10px; padding: 14px 16px; }
  .metric .label { font-size: 11px; letter-spacing: .1em; text-transform: uppercase; color: var(--muted); }
  .metric .value { font-size: 22px; font-weight: 600; margin-top: 4px; font-variant-numeric: tabular-nums; }
  .metric .target { font-size: 12px; color: var(--muted); }
  .breakdown { margin: 0 0 24px; }
  .breakdown h2, .summary-meta h2 { font-size: 11px; letter-spacing: .1em; text-transform: uppercase; color: var(--muted); margin: 0 0 10px; font-weight: 600; }
  .seg { display: grid; grid-template-columns: 90px 1fr 130px; align-items: center; gap: 12px; margin: 6px 0; font-size: 13px; }
  .seg .bar { height: 8px; background: var(--line); border-radius: 4px; overflow: hidden; }
  .seg .bar span { display: block; height: 100%; background: var(--ok); border-radius: 4px; }
  .seg .num { text-align: right; color: var(--muted); font-variant-numeric: tabular-nums; }
  .summary-meta { background: var(--card); border: 1px solid var(--line); border-radius: 10px; padding: 14px 16px; margin: 0 0 24px; font-size: 13px; }
  .summary-meta p { margin: 0 0 6px; }
  .summary-meta p:last-child { margin-bottom: 0; }
  .summary-meta ul { margin: 4px 0 0; padding-left: 18px; }
  .summary-meta li { margin: 2px 0; }
  table { width: 100%; border-collapse: collapse; margin-top: 8px; }
  th {
    text-align: left; font-size: 11px; letter-spacing: .08em; text-transform: uppercase;
    color: var(--muted); font-weight: 600; padding: 10px 8px; border-bottom: 1px solid var(--line);
  }
  td { padding: 10px 8px; border-bottom: 1px solid var(--line); vertical-align: top; }
  td.num { font-variant-numeric: tabular-nums; white-space: nowrap; }
  .pill { padding: 2px 8px; border-radius: 999px; font-size: 11px; font-weight: 600; white-space: nowrap; }
  .ok { color: var(--ok); background: var(--ok-bg); }
  .bad { color: var(--bad); background: var(--bad-bg); }
  .err { color: var(--bad); background: var(--bad-bg); }
  .warn { color: var(--warn); background: var(--warn-bg); }
  .skip { color: var(--skip); background: var(--skip-bg); }
  .err-text { color: var(--bad); font-size: 12px; margin-top: 4px; }
  .phase { font-size: 11px; color: var(--muted); text-transform: uppercase; letter-spacing: .06em; }
  footer { margin-top: 40px; padding-top: 16px; border-top: 1px solid var(--line); color: var(--muted); font-size: 12px; }
  code { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; }
  @media print { body { padding: 0; } .metric, table { break-inside: avoid; } }
</style>
</head>
<body>
<div class="wrap">
  <div class="eyebrow">Disaster Recovery Drill Report</div>
  <h1>{{.Title}}</h1>
  <div class="sub">Run <code>{{.RunID}}</code> · {{time .StartedAt}} → {{time .FinishedAt}}</div>
  <span class="status pill {{status .Status}}">{{.Status}}</span>

  <div class="metrics">
  {{range .Metrics}}
    <div class="metric">
      <div class="label">{{.Label}}</div>
      <div class="value {{metricV .Verdict}}">{{.Measured}}</div>
      {{if .Target}}<div class="target">target {{.Target}}{{if .Verdict}} · {{.Verdict}}{{end}}</div>{{end}}
    </div>
  {{end}}
  </div>

  {{if .Segments}}
  <div class="breakdown">
    <h2>RTO breakdown</h2>
    {{range .Segments}}
    <div class="seg">
      <span>{{.Name}}</span>
      <span class="bar"><span style="width:{{pct .Duration $.SegmentsMax}}%"></span></span>
      <span class="num">{{segDur .Duration}}{{if .Target}} / {{segDur .Target}}{{end}}</span>
    </div>
    {{end}}
  </div>
  {{end}}

  {{if or .Confidence .Assumptions .Compliance}}
  <div class="summary-meta">
    <h2>Method &amp; confidence</h2>
    {{if .Confidence}}<p><strong>Confidence:</strong> <span class="pill {{if eq .Confidence "high"}}ok{{else if eq .Confidence "low"}}bad{{else}}warn{{end}}">{{.Confidence}}</span></p>{{end}}
    {{if .Compliance}}<p><strong>Mapped to:</strong>{{range .Compliance}} <span class="pill skip">{{.Framework}}{{if .Level}} {{.Level}}{{end}}</span>{{end}}</p>{{end}}
    {{if .Assumptions}}<p><strong>Assumptions</strong></p>
    <ul>{{range .Assumptions}}<li>{{.}}</li>{{end}}</ul>{{end}}
  </div>
  {{end}}

  <table>
    <thead>
      <tr><th style="width:32px">#</th><th>Step</th><th>Phase</th><th>Target</th><th>Status</th><th>Time</th></tr>
    </thead>
    <tbody>
    {{range $i, $s := .Steps}}
      <tr>
        <td class="num">{{inc $i}}</td>
        <td>{{$s.Name}}{{if $s.Error}}<div class="err-text">{{$s.Error}}</div>{{end}}</td>
        <td><span class="phase">{{$s.Phase}}</span></td>
        <td><code>{{$s.Target}}</code></td>
        <td><span class="pill {{status $s.Status}}">{{$s.Status}}</span></td>
        <td class="num">{{round $s.Duration}}</td>
      </tr>
    {{end}}
    </tbody>
  </table>

  {{if .Notifications}}
  <table style="margin-top:28px">
    <thead>
      <tr><th>Notification</th><th>Status</th><th>HTTP</th></tr>
    </thead>
    <tbody>
    {{range .Notifications}}
      <tr>
        <td>{{.Name}}{{if .Error}}<div class="err-text">{{.Error}}</div>{{end}}</td>
        <td><span class="pill {{notifyC .Status}}">{{.Status}}</span></td>
        <td class="num">{{if .HTTPStatus}}{{.HTTPStatus}}{{else}}-{{end}}</td>
      </tr>
    {{end}}
    </tbody>
  </table>
  {{end}}

  <footer>
    Evidence chain: <code>{{.EvidenceDir}}</code><br>
    Each step is an immutable record with a SHA-256 digest chained to the previous record.
    Verify with <code>drrehearsal verify {{.RunID}}</code>.
  </footer>
</div>
</body>
</html>
`
