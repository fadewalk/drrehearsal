# Signatures, approvals and auditability

The chain proves no record was edited. It leaves two questions open: **is this chain the one that existed when the drill finished**, and **who decided to run it**. Signing answers the first, two-person approval answers the second.

## Where the chain stops

`drrehearsal verify` re-hashes every record. Editing one is caught, because the next record carries its hash.

It cannot see a **truncated** chain: delete the last two records and the rest still verifies. That is not a bug in the implementation; it is the boundary of any hash chain that only checks itself.

A signature closes it by signing `(record count, chain head, drill identity)` rather than a single record. Drop a record and the count changes; swap one and the head changes. Either way the signature stops matching.

## Create a key

```bash
drrehearsal keygen
# private key  ~/.drrehearsal/drrehearsal.key  (0600)
# public key   ~/.drrehearsal/drrehearsal.key.pub
# fingerprint  3f6a91c2d0b84e17
```

Ed25519, PKCS#8 PEM. The private key lives in the home directory with mode 0600 and never travels with the repository: one key per machine that runs drills, not one per project.

The public key is meant to be given away: paste it into a ticket, put it in the runbook, print it. Identity is checked with the 16-character fingerprint, which survives being read over a phone.

## Sign a run

```bash
drrehearsal sign 20261214-153535-567d --signer Wen
# signed  …/evidence/20261214-153535-567d/signature.sig
#         3 records, head 6031b4e71d74…
#         by Wen at 2026-12-14 15:35:35 CST
```

`sign` verifies the chain first and **refuses to sign a broken one**. Stamping a tampered chain turns tampering into an anchored fact, which is worse than no signature at all.

Four files appear next to the records:

| File | Purpose |
| --- | --- |
| `signature.sig` | the signature file (manifest + public key + signature), read by `verify` |
| `signature.sig.manifest` | the exact bytes that were signed |
| `signature.sig.bin` | the raw signature |
| `signature.sig.pub` | the public key, PEM |

The last three exist so the check does not require this tool.

## Verify

```bash
drrehearsal verify 20261214-153535-567d
# ok  evidence chain intact  …/20261214-153535-567d
# signature present  Wen  3 records  head 6031b4e71d74…
#                    self-consistent, not anchored: pass --pub <key.pub> to verify identity
```

With a trust anchor:

```bash
drrehearsal verify 20261214-153535-567d --pub ~/.drrehearsal/drrehearsal.key.pub
# signature verified  Wen  3 records  head 6031b4e71d74…  (3f6a91c2d0b84e17)
```

The distinction is deliberate. Without `--pub` the embedded key is used, which proves the file is consistent with itself — anyone can generate a key pair and re-sign a forged chain, so that is not identity. Only a key you already hold can make that call.

Or without the binary:

```bash
openssl pkeyutl -verify -pubin -inkey signature.sig.pub \
  -rawin -in signature.sig.manifest -sigfile signature.sig.bin
# Signature Verified Successfully
```

`openssl` passing means the bytes and the signature match. Whether that key belongs to the person you think it does depends on where you got `signature.sig.pub`.

## What the signature covers

Covered:

- record count and chain head (truncation, appending and replacement all break it)
- the drill name and `runId`
- signer label and signing time

Not covered:

- the run index (`runs` / `steps`); it is a catalogue, the facts are in the evidence
- anything outside the evidence directory
- the truthfulness of the signer label. `--signer` is a label, not authentication; the public key does that job

::: tip Publish the key before you need it
A signature is worth what the verifier knows about the key. Generating the key on the day of the drill and sending the public key in the same message proves nothing. Put the fingerprint in the runbook ahead of time.
:::

## Two-person approval

A high-risk step can require more than one sign-off:

```yaml
- id: promote-standby
  phase: switch
  risk: high
  approval: true
  requiredApprovals: 2
  run: promote --to standby
```

`approval: true` means one person; `requiredApprovals: 2` means two **distinct** names. The terminal asks one at a time:

```text
? Approval 1/2 for promote-standby — your name: alice
? alice approves promote-standby? [y/N]: y
  [switch] promote-standby   approved by alice (1/2)
? Approval 2/2 for promote-standby — your name: bob
? bob approves promote-standby? [y/N]: y
  [switch] promote-standby   approved by bob (2/2)
```

The same name twice is refused:

```text
error  approval 2/2: "alice" already approved this step; approvers must be distinct
```

Sign-offs go into the evidence, not just the scrollback. `meta` in `000-promote-standby.json` ends up as:

```json
{
  "approvals": "2",
  "approval.1.by": "alice",
  "approval.1.at": "2026-12-14T07:35:35Z",
  "approval.2.by": "bob",
  "approval.2.at": "2026-12-14T07:35:35Z"
}
```

`--approver alice,bob` pre-fills the names. `--yes` skips every gate, for CI and dry runs; skipped gates carry no `approvals` field, so it is visible afterwards.

::: warning Names at a terminal are convenience
On one terminal, one person can type two names. This prevents **accidents** and **one person deciding alone**; it does not prevent collusion. To prevent collusion the signature has to happen on someone else's machine - which is the next section.
:::

## Out-of-band approvals: tickets, signatures, trust list

v0.5 moves the sign-off off the run machine. Four steps, each leaving something another person can check independently:

```bash
# 1. The requester opens a ticket for one gate (no private key needed)
drrehearsal approve request examples/07-two-person-approval.yaml \
  --step promote-standby --by Wen --out ticket.json

# 2. Each approver signs the same ticket on their own machine
drrehearsal approve sign ticket.json --key ~/.drrehearsal/alice.key \
  --name alice --out alice.json
drrehearsal approve sign ticket.json --key ~/.drrehearsal/bob.key \
  --name bob --out bob.json

# 3. The change board registers names and key fingerprints (not on the run machine)
#    alice 9c32d45fe808e0a5
#    bob   5eaed20836f69457

# 4. The run machine only verifies; it prompts for nothing
drrehearsal run examples/07-two-person-approval.yaml \
  --approval alice.json --approval bob.json --trust approvers.txt
```

A ticket holds no secrets, so it can travel over chat or a change ticket:

```json
{
  "version": "drrehearsal.dev/approval-ticket/v1",
  "drill": "two-person-rule",
  "specDigest": "5249f5bed146… (SHA-256 of the whole YAML file)",
  "step": "promote-standby",
  "stepName": "Promote standby",
  "requestedBy": "Wen",
  "requestedAt": "2026-12-14T08:21:12Z",
  "expiresAt": "2026-12-15T08:21:12Z",
  "nonce": "…"
}
```

An approval file is `ticket + approver + time + public key + Ed25519 signature`. Before the run starts, `LoadSet` checks the signature, the ticket version, **the drill file's SHA-256**, the expiry, that the name is on the trust list, that the fingerprint matches, and that one step did not get signed twice. One failure stops the whole run before anything is touched:

```text
error: alice.json: key 9c32d45fe808e0a5 does not match the fingerprint registered for "alice" (0000000000000000)
error: alice.json: approval: ticket is for drill 5249f5bed146…, not the file being run
error: signed approvals do not cover this drill: promote-standby needs 2, has 1
```

The evidence record gains two fields per approval:

```json
{
  "approvals": "2",
  "approval.1.by": "alice",
  "approval.1.at": "2026-12-14T08:21:16Z",
  "approval.1.key": "9c32d45fe808e0a5",
  "approval.1.via": "ticket",
  "approval.2.by": "bob",
  "approval.2.key": "5eaed20836f69457",
  "approval.2.via": "ticket"
}
```

`approve verify` checks the pile before the change window opens, so a missing signature costs a minute instead of a window:

```bash
drrehearsal approve verify --drill examples/07-two-person-approval.yaml \
  --trust approvers.txt alice.json bob.json
# ok  promote-standby  2/2  alice, bob
```

### What it proves

- The signature was made by a specific private key over the whole ticket
- The ticket is bound to a **byte-for-byte** copy of the drill file; editing a comment invalidates it
- The signature was made before the expiry
- The key's fingerprint is mapped to that name by the trust list

### What it does not prove

- **Who can edit the trust list.** If the operator can edit `approvers.txt`, they can register their own key under any name. The list has to be maintained outside the run machine, or delivered read-only; the tool cannot decide who owns a local file's write permission.
- **The human behind the name.** The list is a name-to-fingerprint mapping, not SSO. Which person holds that key is the board's responsibility when it registers it.
- **Not single-use.** A ticket can authorize several runs of the same file until it expires; the tool keeps no global use registry. Shrink the TTL, or treat the ticket as authorization for a change window rather than for one execution.
- **The offline clock.** Expiry is judged by the run machine's local time. A wrong clock means a wrong window.

`--yes` and `--approval` are mutually exclusive: auto-approve means skipping gates, which cannot be combined with "I brought signatures". This does not add an OIDC or OTP service; that needs an identity provider and network, and belongs to an optional v0.6 approval service. What ships now works air-gapped: tickets and signatures are ordinary JSON, and a USB stick is enough to carry them.

## Cross-tool proof: in-toto attestation export

The signature and evidence chain above are drrehearsal's own format. To let a
verifier that knows nothing about this tool decide whether a drill ran and what
it found, use `export --format in-toto`:

```bash
drrehearsal export <run-id> --format in-toto --out attestation.json
drrehearsal export <run-id> --format in-toto --key ~/.drrehearsal/drrehearsal.key --out attestation.dsse.json
drrehearsal verify-attestation attestation.dsse.json --pub ~/.drrehearsal/drrehearsal.key.pub
```

The output is an in-toto Statement v1:

- `subject`: `drrehearsal-run/<run-id>`, with the evidence chain head as its
  sha256 digest (which commits to every record before it)
- `predicateType`: `https://drrehearsal.dev/attestation/v1`
- `predicate`: run id, drill name, status, start/finish times, RTO/RPO, step
  count, chain head and record count, evidence signature info, confidence,
  assumptions and compliance mappings

With `--key` the statement is wrapped in a DSSE envelope (`payloadType:
application/vnd.in-toto+json`, Ed25519 over the PAE, `keyid` is the public key
fingerprint) that any tool reading in-toto Statements / DSSE can consume. With
`--key` omitted it is an unsigned statement. `verify-attestation` requires
`--pub` for an envelope: a key id is a label, only a verified signature counts.

Like every signature here, this proof has a boundary: it proves the evidence
chain digest was signed by a particular key, not that the steps really happened
on the target systems — that takes the chain, target-side logs and review together.

## The whole sequence

```bash
drrehearsal run drills/mysql-failover.yaml     # run; sign-offs go into evidence
drrehearsal verify <run-id>                    # check the chain
drrehearsal sign <run-id> --signer Wen         # stamp it
drrehearsal export <run-id>                    # pack it into one deliverable
drrehearsal export <run-id> --format in-toto --key ~/.drrehearsal/drrehearsal.key  # cross-tool attestation
```

The bundle carries the public key, signature, manifest and `verify.sh`, so the recipient needs no `drrehearsal` at all. See [Console and bundles](/en/console).
