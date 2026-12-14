# Console and bundles

The CLI is for the people who run drills. The console and the bundle are for the people who do not: a manager, an auditor, the person in the post-incident review asking how long the last cutover actually took.

## Read-only console

```bash
# Local: no auth, loopback only
drrehearsal serve
# console  http://127.0.0.1:8088  (sqlite index, /Users/me/.drrehearsal/evidence)
# auth     open, loopback only

# Team: two roles, one token each. Keep them in a 0600 file, not in argv -
# arguments are visible in ps to every local user.
printf 'viewer %s\nauditor %s\n' "$(openssl rand -hex 16)" "$(openssl rand -hex 16)" \
  > ~/.drrehearsal/console-tokens && chmod 600 ~/.drrehearsal/console-tokens
drrehearsal serve --tokens-file ~/.drrehearsal/console-tokens
# auth     1 viewer, 1 auditor token(s)
# audit    ~/.drrehearsal/console-audit.jsonl
```

It listens on localhost by default. The index comes from the same `--store` the CLI uses, so pointing it at PostgreSQL gives the team's shared history without a second copy of the data.

Every page reads, but **what you may read depends on the role**:

| Path | Content | viewer | auditor |
| --- | --- | --- | --- |
| `/` | recent runs with status, RTO and passing steps | yes | yes |
| `/runs/<run-id>` | one run: metrics, per-step timing, approvers, evidence links | yes | yes |
| `/runs/<run-id>/report` | the single-file HTML report, same renderer as `report --html` | yes | yes |
| `/runs/<run-id>/verify` | re-hashes the chain in front of you, shows the signature if any | no | yes |
| `/runs/<run-id>/evidence/<file>` | the record as written (`*.json` / signature files) | no | yes |
| `/compare?a=<run>&b=<run>` | step-by-step comparison of two runs | yes | yes |
| `/logout` | clears the session cookie | yes | yes |
| `/healthz` | liveness, no token needed | yes | yes |

![A run in the console: approvers come from the evidence](/screenshots/console.png)

Read-only is the design, not an unfinished feature: anything that changes state belongs in the terminal, because that is where the evidence is written. No button in the console starts, approves or rolls back a drill, and POST gets a 405. Out-of-band approvers, key fingerprints and the `via` field are read from the evidence `meta` and shown in the step table, so losing the index does not lose them.

The signature page puts the chain check and the signature on one screen, auditor only:

![Chain and signature](/screenshots/console-verify.png)

The comparison page embeds the exact output of `drrehearsal diff`, which makes it something you can send as a link:

![Comparing two runs](/screenshots/console-compare.png)

## Authentication, roles and the access log

- **Without tokens, only loopback is accepted.** `--addr 0.0.0.0:8088` exits with an error instead of quietly publishing the evidence directory to the LAN.
- **Tokens are issued per role.** `viewer` reads runs, reports and diffs; `auditor` additionally reads chain checks and raw records. A token must be at least 16 characters, and the same token cannot carry two roles. Prefer `--tokens-file` (one `role token` line, file mode 0600) over `--token`, because argv is visible in `ps`; keep `--token` for a quick local test.
- **One exchange, then no token in the URL.** Opening `/?token=…` sets an `HttpOnly`, `SameSite=Strict` session cookie, removes `token` from the URL and redirects. After that the token does not appear in the address bar, a screenshot or a `Referer`.
- **Every request is audited.** With `--audit`, or the default `~/.drrehearsal/console-audit.jsonl`, one JSON line per request carries time, role, method, path, remote address and status. 401 and 403 are recorded too:

```json
{"time":"2026-12-14T08:32:39Z","role":"viewer","method":"GET","path":"/runs/20261214-162120-c961/verify","remote":"127.0.0.1:58383","status":403}
```

::: warning A token is a bearer secret, and the console speaks plain HTTP
Whoever reads the token can read with that role. For remote access put a TLS proxy in front, or bind Tailscale/WireGuard; do not paste tokenized links into a public ticket or a screenshot.
:::

## Compliance bundles

A run's evidence is a directory, and directories are awkward to hand over: one file missed while copying, an extra level when zipping, a rename in transit. `export` turns it into one zip:

```bash
drrehearsal export 20261214-153535-567d
# bundle   20261214-153535-567d-bundle.zip
#          3 records, head 6031b4e71d74…
#          signed by Wen
```

Inside:

| File | Content |
| --- | --- |
| `README.txt` | identity of the run, its verdict, how to verify |
| `report.txt` / `report.html` | the same report a human reads |
| `evidence/*.json` | the original records, chain intact |
| `evidence/signature.sig*` | signature, signed bytes, raw signature, public key (when signed) |
| `SHA256SUMS` | a digest per file |
| `manifest.json` | machine-readable list: run metadata, record count, head, digests, signer |
| `verify.sh` | one command that checks digests and signature |

The recipient does not need `drrehearsal`:

```bash
unzip 20261214-153535-567d-bundle.zip -d drill && cd drill
sh verify.sh
# digests ok
# Signature Verified Successfully
# bundle verified
```

`verify.sh` uses `sh`, `sha256sum` (falling back to `shasum` on macOS) and `openssl` — all shipped with the operating system.

::: tip A bad signature never leaves the building
If the chain no longer matches what the signature covers, `export` fails instead of writing the zip. A bundle with a signature that cannot be verified is more dangerous than one clearly marked unsigned.
:::

What the bundle proves: **these records are byte-identical to what was signed, and this chain is the one the signature covers.** It does not prove the drill was well designed — that is the job of the spec and the assertions, and the report shows both.

## Where it fits

- Change tickets: attach the `*-bundle.zip`; the reviewer unzips and runs `verify.sh`, which beats a screenshot.
- Post-incident review: put both run ids into `/compare` and send the link.
- Audits: record count, head, signer and timestamp in `manifest.json` are the fields that go into an evidence inventory.
