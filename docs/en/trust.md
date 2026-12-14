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

::: warning What it stops, and what it does not
On one terminal, one person can type two names. This prevents **accidents** and **one person deciding alone**; it does not prevent collusion. Real separation of duties needs an out-of-band identity (an approval system, OTP, SSO). That is the v0.5 approval service, not something a command line can honestly fake.
:::

## The whole sequence

```bash
drrehearsal run drills/mysql-failover.yaml     # run; sign-offs go into evidence
drrehearsal verify <run-id>                    # check the chain
drrehearsal sign <run-id> --signer Wen         # stamp it
drrehearsal export <run-id>                    # pack it into one deliverable
```

The bundle carries the public key, signature, manifest and `verify.sh`, so the recipient needs no `drrehearsal` at all. See [Console and bundles](/en/console).
