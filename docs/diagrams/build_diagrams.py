#!/usr/bin/env python3
"""Build the architecture and lifecycle diagrams shipped with the docs site.

Requires graphviz (`dot`) on PATH. Outputs light/dark SVG pairs for both
locales into docs/public/, so the site never depends on a client-side renderer.

Usage: python3 docs/diagrams/build_diagrams.py
"""

from __future__ import annotations

import pathlib
import subprocess
import tempfile

HERE = pathlib.Path(__file__).resolve().parent
PUBLIC = HERE.parent / "public"

PALETTES = {
    "light": {
        "bg": "transparent",
        "text": "#1c1917",
        "muted": "#57534e",
        "line": "#a8a29e",
        "doc_bg": "#fff7ed",
        "doc_border": "#fdba74",
        "eng_bg": "#fff1e6",
        "eng_border": "#fb923c",
        "tr_bg": "#eff6ff",
        "tr_border": "#93c5fd",
        "tgt_bg": "#f8fafc",
        "tgt_border": "#cbd5e1",
        "ev_bg": "#f0fdf4",
        "ev_border": "#86efac",
        "accent": "#ea580c",
        "ok": "#15803d",
        "bad": "#b91c1c",
        "warn": "#b45309",
        "cluster_font": "#78716c",
    },
    "dark": {
        "bg": "transparent",
        "text": "#f5f5f4",
        "muted": "#a8a29e",
        "line": "#57534e",
        "doc_bg": "#2a1a10",
        "doc_border": "#9a3412",
        "eng_bg": "#2d1c11",
        "eng_border": "#c2410c",
        "tr_bg": "#111c2e",
        "tr_border": "#1e40af",
        "tgt_bg": "#1c1917",
        "tgt_border": "#44403c",
        "ev_bg": "#0f2418",
        "ev_border": "#166534",
        "accent": "#fb923c",
        "ok": "#4ade80",
        "bad": "#f87171",
        "warn": "#fbbf24",
        "cluster_font": "#78716c",
    },
}

FONT = "PingFang SC, Noto Sans SC, Helvetica Neue, Arial, sans-serif"
MONO = "JetBrains Mono, SFMono-Regular, Menlo, monospace"

TEXT = {
    "zh": {
        "doc_title": "剧本层 · 演练即代码",
        "doc_node": "Drill 文档（YAML，与代码一起进 Git）\\lmetadata · targets · objectives（RTO / RPO）\\lphases · steps · expect · measure · rollback\\l",
        "eng_title": "引擎层 · 单个 Go 二进制",
        "cli_node": "CLI\\lvalidate · plan · run · report · verify\\l",
        "engine_node": "引擎\\l顺序执行 · 每步超时 · 审批闸门\\l失败逆序回滚 · RTO / RPO 计时\\l每步落盘：JSON 证据链 + SQLite 索引\\l",
        "tr_title": "传输层 · 六个原语",
        "tgt_title": "目标系统（不写连接器）",
        "tgt_node": "Linux / Unix 主机 · MySQL · PostgreSQL · Oracle DG · GSLB\\lDNS · 云 API · Kubernetes · 存储阵列 · Ceph · 人工控制台\\l",
        "ev_title": "证据与状态",
        "ev_chain": "证据链（JSON）\\l每条记录带前一条的 SHA-256\\l",
        "ev_db": "SQLite 索引\\lruns / steps\\l",
        "ev_report": "HTML 报告\\l单文件 · 零外部资源\\l",
        "l_doc_eng": "解析 / 校验",
        "l_eng_tr": "调度",
        "l_tr_tgt": "执行真实变更",
        "l_eng_ev": "每一步落盘",
        "life_title": "一次演练的生命周期",
        "life_pre": "preflight\\l闸门：能不能开始\\l",
        "life_sw": "switch\\l真实变更\\l",
        "life_ver": "verify\\l证明目标达成\\l",
        "life_pass": "PASSED\\lRTO / RPO 出数\\l",
        "life_abort": "ABORTED\\l什么都没改，无需回滚\\l",
        "life_rb": "ROLLBACK\\l逆序撤销已尝试的步骤\\l",
        "life_rbed": "ROLLED BACK\\l原样保留现场证据\\l",
        "life_ctrlc": "Ctrl-C / 超时",
        "life_fail": "失败",
        "life_ok": "通过",
        "ev_step": "step-{n}.json\\l命令 · stdout / stderr · 退出码\\l耗时 · target · executor · risk\\l",
        "ev_hash": "SHA-256",
        "ev_verify": "drrehearsal verify <run>\\l逐条重算哈希\\l第一条对不上就报错\\l",
        "ev_html": "report.html\\l单文件 · 零外部资源\\l可直接归档或附变更单\\l",
        "ev_open": "一次演练 = 一个目录",
    },
    "en": {
        "doc_title": "Drill layer · drills as code",
        "doc_node": "Drill document (YAML, versioned with the code)\\lmetadata · targets · objectives (RTO / RPO)\\lphases · steps · expect · measure · rollback\\l",
        "eng_title": "Engine layer · one Go binary",
        "cli_node": "CLI\\lvalidate · plan · run · report · verify\\l",
        "engine_node": "Engine\\lordered execution · per-step timeout · approval gates\\lreverse rollback · RTO / RPO clock\\levery step persisted: JSON evidence chain + SQLite index\\l",
        "tr_title": "Transport layer · six primitives",
        "tgt_title": "Your systems (no connectors)",
        "tgt_node": "Linux / Unix hosts · MySQL · PostgreSQL · Oracle DG · GSLB\\lDNS · cloud APIs · Kubernetes · storage arrays · Ceph · consoles\\l",
        "ev_title": "Evidence and state",
        "ev_chain": "Evidence chain (JSON)\\leach record carries the previous SHA-256\\l",
        "ev_db": "SQLite index\\lruns / steps\\l",
        "ev_report": "HTML report\\lsingle file, zero external assets\\l",
        "l_doc_eng": "parse / validate",
        "l_eng_tr": "dispatch",
        "l_tr_tgt": "real change",
        "l_eng_ev": "record every step",
        "life_title": "Lifecycle of one drill run",
        "life_pre": "preflight\\lcan we even start?\\l",
        "life_sw": "switch\\lchange the world\\l",
        "life_ver": "verify\\lprove the objective\\l",
        "life_pass": "PASSED\\lRTO / RPO measured\\l",
        "life_abort": "ABORTED\\lnothing changed, nothing to undo\\l",
        "life_rb": "ROLLBACK\\lunwind attempted steps in reverse\\l",
        "life_rbed": "ROLLED BACK\\levidence of the attempt kept\\l",
        "life_ctrlc": "Ctrl-C / timeout",
        "life_fail": "fail",
        "life_ok": "pass",
        "ev_step": "step-{n}.json\\lcommand · stdout / stderr · exit code\\lduration · target · executor · risk\\l",
        "ev_hash": "SHA-256",
        "ev_verify": "drrehearsal verify <run>\\lre-hash the whole chain\\lfail at the first edited record\\l",
        "ev_html": "report.html\\lsingle file, no external assets\\lattach it to a change ticket\\l",
        "ev_open": "one directory per run",
    },
}


def architecture_dot(lang: str, mode: str) -> str:
    p = PALETTES[mode]
    t = TEXT[lang]
    return f"""digraph architecture {{
  graph [rankdir=TB, bgcolor="{p['bg']}", pad="0.22", nodesep="0.30", ranksep="0.46",
         fontname="{FONT}", fontsize=13, compound=true, newrank=true];
  node  [shape=box, style="rounded,filled", penwidth=1.3, fontname="{FONT}", fontsize=12,
         color="{p['line']}", fillcolor="{p['tgt_bg']}", fontcolor="{p['text']}",
         margin="0.18,0.12"];
  edge  [color="{p['line']}", penwidth=1.3, arrowsize=0.7, fontname="{FONT}", fontsize=10,
         fontcolor="{p['muted']}"];

  subgraph cluster_doc {{
    label=<<b>{t['doc_title']}</b>>; labeljust=l; fontsize=12; fontcolor="{p['cluster_font']}";
    style="rounded,dashed"; color="{p['doc_border']}"; penwidth=1.1;
    doc [label="{t['doc_node']}", fillcolor="{p['doc_bg']}", color="{p['doc_border']}", fontname="{MONO}", fontsize=11];
  }}

  subgraph cluster_engine {{
    label=<<b>{t['eng_title']}</b>>; labeljust=l; fontsize=12; fontcolor="{p['cluster_font']}";
    style="rounded,dashed"; color="{p['eng_border']}"; penwidth=1.1;
    ranksep=0.24;
    cli    [label="{t['cli_node']}", fillcolor="{p['eng_bg']}", color="{p['eng_border']}", fontname="{MONO}", fontsize=11];
    engine [label="{t['engine_node']}", fillcolor="{p['eng_bg']}", color="{p['eng_border']}", fontname="{MONO}", fontsize=11];
  }}

  subgraph cluster_tr {{
    label=<<b>{t['tr_title']}</b>>; labeljust=l; fontsize=12; fontcolor="{p['cluster_font']}";
    style="rounded,dashed"; color="{p['tr_border']}"; penwidth=1.1;
    node [fillcolor="{p['tr_bg']}", color="{p['tr_border']}", fontname="{MONO}", fontsize=11, width=0.80, height=0.40];
    tr_ssh    [label="ssh"];
    tr_winrm  [label="winrm"];
    tr_http   [label="http"];
    tr_sql    [label="sql"];
    tr_local  [label="local"];
    tr_manual [label="manual"];
    {{ rank=same; tr_ssh; tr_winrm; tr_http; tr_sql; tr_local; tr_manual; }}
  }}

  subgraph cluster_tgt {{
    label=<<b>{t['tgt_title']}</b>>; labeljust=l; fontsize=12; fontcolor="{p['cluster_font']}";
    style="rounded,dashed"; color="{p['tgt_border']}"; penwidth=1.1;
    tgt [label="{t['tgt_node']}", fillcolor="{p['tgt_bg']}", color="{p['tgt_border']}", fontname="{MONO}", fontsize=11];
  }}

  doc    -> cli    [label="{t['l_doc_eng']}"];
  cli    -> engine [style=invis];
  engine -> tr_ssh [label="{t['l_eng_tr']}", color="{p['accent']}", fontcolor="{p['accent']}"];
  tr_ssh -> tgt    [label="{t['l_tr_tgt']}"];
  tr_winrm -> tgt [style=invis];
  tr_http -> tgt [style=invis];
  tr_sql -> tgt [style=invis];
  tr_local -> tgt [style=invis];
  tr_manual -> tgt [style=invis];
}}
"""


def lifecycle_dot(lang: str, mode: str) -> str:
    p = PALETTES[mode]
    t = TEXT[lang]
    return f"""digraph lifecycle {{
  graph [rankdir=LR, bgcolor="{p['bg']}", pad="0.22", nodesep="0.34", ranksep="0.52",
         fontname="{FONT}", fontsize=13];
  node  [shape=box, style="rounded,filled", penwidth=1.4, fontname="{MONO}", fontsize=11,
         color="{p['line']}", fillcolor="{p['tgt_bg']}", fontcolor="{p['text']}", margin="0.18,0.12"];
  edge  [color="{p['line']}", penwidth=1.3, arrowsize=0.7, fontname="{FONT}", fontsize=10,
         fontcolor="{p['muted']}"];

  pre [label="{t['life_pre']}", color="{p['warn']}", fillcolor="{p['doc_bg']}"];
  sw  [label="{t['life_sw']}",  color="{p['accent']}", fillcolor="{p['eng_bg']}"];
  ver [label="{t['life_ver']}", color="{p['tr_border']}", fillcolor="{p['tr_bg']}"];
  ok  [label="{t['life_pass']}", color="{p['ok']}", fillcolor="{p['ev_bg']}", fontcolor="{p['ok']}"];
  ab  [label="{t['life_abort']}", color="{p['line']}", fillcolor="{p['tgt_bg']}"];
  rb  [label="{t['life_rb']}", color="{p['bad']}", fillcolor="{p['tgt_bg']}", fontcolor="{p['bad']}"];
  rbe [label="{t['life_rbed']}", color="{p['line']}", fillcolor="{p['tgt_bg']}"];

  pre -> sw  [label="{t['life_ok']}", color="{p['ok']}", fontcolor="{p['ok']}"];
  sw  -> ver [label="{t['life_ok']}", color="{p['ok']}", fontcolor="{p['ok']}"];
  ver -> ok  [label="{t['life_ok']}", color="{p['ok']}", fontcolor="{p['ok']}"];
  pre -> ab  [label="{t['life_fail']}", color="{p['bad']}", fontcolor="{p['bad']}", style=dashed];
  sw  -> rb  [label="{t['life_fail']}", color="{p['bad']}", fontcolor="{p['bad']}"];
  ver -> rb  [label="{t['life_fail']}", color="{p['bad']}", fontcolor="{p['bad']}"];
  sw  -> rb  [label="{t['life_ctrlc']}", color="{p['warn']}", fontcolor="{p['warn']}", style=dashed, constraint=false];
  rb  -> rbe [color="{p['bad']}"];
}}
"""


def evidence_dot(lang: str, mode: str) -> str:
    p = PALETTES[mode]
    t = TEXT[lang]
    step = t["ev_step"]
    return f"""digraph evidence {{
  graph [rankdir=TB, bgcolor="{p['bg']}", pad="0.22", nodesep="0.34", ranksep="0.42",
         fontname="{FONT}", fontsize=13];
  node  [shape=box, style="rounded,filled", penwidth=1.3, fontname="{MONO}", fontsize=11,
         color="{p['ev_border']}", fillcolor="{p['ev_bg']}", fontcolor="{p['text']}", margin="0.18,0.12"];
  edge  [color="{p['line']}", penwidth=1.3, arrowsize=0.7, fontname="{FONT}", fontsize=10,
         fontcolor="{p['muted']}"];

  s1 [label="{step.format(n='01')}"];
  s2 [label="{step.format(n='02')}"];
  s3 [label="{step.format(n='03')}"];
  {{ rank=same; s1; s2; s3; }}

  s1 -> s2 [label="{t['ev_hash']}"];
  s2 -> s3 [label="{t['ev_hash']}"];

  verify [label="{t['ev_verify']}", color="{p['accent']}", fillcolor="{p['eng_bg']}", fontsize=11];
  html   [label="{t['ev_html']}", shape=box, color="{p['tr_border']}", fillcolor="{p['tr_bg']}", fontsize=11];

  s1 -> verify [style=dashed, xlabel="{t['ev_open']}"];
  verify -> html;
  {{ rank=same; verify; html; }}
}}
"""


def render(dot_src: str, out: pathlib.Path) -> None:
    out.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile("w", suffix=".dot", delete=False, encoding="utf-8") as fh:
        fh.write(dot_src)
        tmp = fh.name
    subprocess.run(["dot", "-Tsvg", tmp, "-o", str(out)], check=True)
    pathlib.Path(tmp).unlink()


def main() -> None:
    for lang in ("zh", "en"):
        for mode in ("light", "dark"):
            render(architecture_dot(lang, mode), PUBLIC / f"architecture-{lang}-{mode}.svg")
            render(lifecycle_dot(lang, mode), PUBLIC / f"lifecycle-{lang}-{mode}.svg")
            render(evidence_dot(lang, mode), PUBLIC / f"evidence-{lang}-{mode}.svg")
    print("diagrams written to", PUBLIC)


if __name__ == "__main__":
    main()
