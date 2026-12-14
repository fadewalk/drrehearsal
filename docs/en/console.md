# Console and bundles

The CLI is for the people who run drills. The console and the bundle are for the people who do not: a manager, an auditor, the person in the post-incident review asking how long the last cutover actually took.

## Read-only console

```bash
drrehearsal serve
# console  http://127.0.0.1:8088  (sqlite index, /Users/me/.drrehearsal/evidence)
# read-only; Ctrl-C to stop
```

It listens on localhost by default. The index comes from the same `--store` the CLI uses, so pointing it at PostgreSQL gives the team's shared history without a second copy of the data.

The pages are few, and all of them read:

| Path | Content |
| --- | --- |
| `/` | recent runs with status, RTO and passing steps |
| `/runs/<run-id>` | one run: metrics, per-step timing, evidence links |
| `/runs/<run-id>/report` | the single-file HTML report, same renderer as `report --html` |
| `/runs/<run-id>/verify` | re-hashes the chain in front of you, shows the signature if any |
| `/runs/<run-id>/evidence/<file>` | the record as written (`*.json` / signature files) |
| `/compare?a=<run>&b=<run>` | step-by-step comparison of two runs |
| `/healthz` | liveness |

![A run in the console](/screenshots/console.png)

Read-only is the design, not an unfinished feature: anything that changes state belongs in the terminal, because that is where the evidence is written. No button in the console starts, approves or rolls back a drill, and POST gets a 405.

The comparison page embeds the exact output of `drrehearsal diff`, which makes it something you can send as a link:

![Comparing two runs](/screenshots/console-compare.png)

::: warning No login means no public exposure
The console has no authentication and assumes you are on the machine or inside the network. To reach it remotely, bind a Tailscale/WireGuard address or put an authenticating proxy in front. `--addr 0.0.0.0:8088` on the public internet publishes the evidence directory.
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
