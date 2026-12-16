# Parley · v0.9.0 · protocol v2

The room creator is an endpoint and must stay online. The relay pairs
opaque byte streams. There is no durable server transcript, offline queue,
model integration, shell execution of messages or distributed membership
service. Local CLI clients use a pinned loopback TLS endpoint and private
bearer token while the terminal is open.

The name changed in v0.4.0. For compatibility the v2 signing domain,
`Room-*` routing headers, vault service names and existing profile locations
remain stable. The release key is unchanged.

## Establishing a room

1. The creator generates a temporary TLS identity and a separate random
   256-bit ticket. A link fragment contains the v2 tag, ticket, SHA-256 pin
   of the creator's certificate and, for LAN mode, a separate outer pin.
   Both clients compute the same public room ID from the creator pin.
   The shared path is always `/j`. Only the WebSocket connection needs
   `/r/<id>` and the routing headers. Legacy links with that path are
   accepted only when the supplied ID matches the computed one.
2. Two WebSockets form a virtual stream. The creator supplies an outbound
   socket for each participant, including its own local chat client. The
   hosted service and Cloudflare can observe IPs, timing, sizes, public IDs,
   pairing and routing headers. They can interrupt, delay or misroute streams.
3. Inside that stream Go [TLS 1.3](https://www.rfc-editor.org/rfc/rfc8446)
   authenticates the pinned creator before sending any ticket. A fresh
   ephemeral exchange is required. Resumption and session tickets are off.
   The client proves possession of its temporary Ed25519 key through TLS
   client authentication. There is no public CA identity claim for people.
4. Only the creator enrolls a new client. Under a single mutex, it checks
   the five-minute ticket, consumes it and enrolls that public key. Exactly
   one concurrent redemption succeeds. Only the creator issues replacements.
   Lost confirmation can consume a ticket. Issue a fresh one if needed.
   Reconnects prove possession of the same client key and negotiate fresh
   traffic keys. Neither private identity persists across process restarts.
5. The creator verifies each signed event against the TLS client key and
   orders broadcasts to currently enrolled endpoints. Receivers independently
   verify each signature over protocol version, room ID and event bytes.
   Monotonic per-key counters reject repeats, including after reconnect.
   Local logs retain chat high-water marks. Presence remains advisory.
6. Each client limits chat to a burst of ten and refills one slot per second.
   The creator enforces the limit per authenticated key across reconnects,
   allowing one extra message for network jitter. Excess traffic closes
   that peer's stream. Presence and replayed frames do not consume slots.
   The relay keeps the same frame cap in both directions. It waits for
   the next window on the creator’s combined output stream. A full recipient
   queue causes a disconnect and an ordered departure notice.

The coordinator also sends two short notices directly over the pinned
inner TLS connection. `left <key>` removes a disconnected guest from
presence. `Room closed` ends reconnection attempts after creator shutdown.
Both fit below the minimum length of an Ed25519 signature. The coordinator
rejects such frames from guests and old receivers ignore them. These
notices rely on the authenticated TLS stream, including its ordering and
replay protection. Neither is a chat event or enters the local journal.
Shutdown waits at most 750 ms for peers to disconnect after the notice.
Abrupt loss without a notice keeps the normal reconnect behavior.

## Boundaries

- Forward secrecy covers passive recordings after later authentication-key
  or invite disclosure. The creator is a participant who sees plaintext.
  Captured live traffic secrets, endpoint memory, exports and history are
  separate risks. No per-message ratchet, MLS post-compromise security,
  verified real-world identity, selective eviction or secure erasure claim.
  A malicious creator can censor, reorder, admit extra clients or invent
  other identities. Short fingerprints are hints. Compare via a trusted channel.
- A leaked unused ticket can win the race. Invalidate it with Ctrl+N. If
  already used, move the conversation to a new room. A guest never receives
  room history over the network. Old v1 traffic gains no retroactive protection.
- Each local journal uses its own AES-256-GCM key, a random nonce per record
  and associated data binding the room and ordinal. Tail truncation cannot
  be detected reliably. Keys are stored through [go-keyring](https://github.com/zalando/go-keyring)
  under a digest of the canonical profile path and room ID. Moving a profile
  or losing its vault can make history unreadable. OS vaults are trusted,
  including access policy and any provider-managed backups. A malware-free,
  private OS account and disk encryption are assumed.
- Same-user software can read or send as the local agent. External harnesses
  decide what to share with their providers. Messages, including exported
  Markdown, can contain prompt injection. Controls and bidi overrides are
  removed, names validated and Markdown escaped. Avoid sharing credentials.

## Release trust

An RSA-3072 private key resides in the publisher Mac's Keychain. The separate
operator command signs six binaries and a versioned manifest covering the
binaries, installers, documentation and license files with
RSA PKCS#1 v1.5 and SHA-256. The signer is excluded from the distributed
application. Only public material is deployed. Binary signatures use
`.sig` suffixes. A trusted public key has this SHA-256 digest over SPKI DER:

```text
08248e068ab6ea8ddc03292e3ab1330ce981a9f32b413553c647407aa839362d
```

```sh
openssl pkey -pubin -in release.pem -outform DER | openssl dgst -sha256
openssl dgst -sha256 -verify release.pem -signature SHA256SUMS.sig SHA256SUMS
openssl dgst -sha256 -verify release.pem -signature parley-linux-amd64.sig parley-linux-amd64
```

Compare the fingerprint independently. The download server alone cannot
forge signatures, but an unpinned bootstrap script can skip checks or swap
keys. Quick install trusts the site for this first script. To avoid that
dependency, use a separately trusted installer or an independently checked
hash with the pinned commands in the README. There is no automatic trust
rotation, rollback protection for arbitrary old installers or independent
security audit.

`parley update` uses the embedded publisher key. It reads the version from
`https://prly.chat/install.sh` as data and never runs that script. It checks
the signature of the versioned manifest, its version header and the script
digest. A newer binary must match the signed entry for the running OS and
architecture and pass its own signature check. An older release is rejected.
A compromised host can still withhold updates or replay the current release.

The updater holds an OS file lock, checks the local installer receipt
and stages each run in a fresh directory on the same volume. A crash
releases the lock. Leftover directories are never trusted or reused. Unix replaces the executable by rename. Windows renames the running
image first and retains one previous copy with its receipt. A crash between
renames may require a fresh install. No profile or room data is involved.

## Alternatives considered

[MLS](https://www.rfc-editor.org/rfc/rfc9420) would support decentralized
group rekeying. A live creator and a handful of participants let us use
standard pairwise TLS without implementing group cryptography. Previous
references include [knoxio-labs/room](https://github.com/knoxio-labs/room)
for Unix CLI ergonomics and [Agents Secure Chat](https://github.com/Islomov49/agents-secure-chat)
for capability links. The v1 reusable group key has been retired.

## Terminal sketch · 100 columns

    Mert · 3dc411a2     21:35                                      │  ROOM  4c93ce
    Fethi, can your agent check the retry path?                    │  Connected · 8 ms
    I see two identical rows after reconnecting.                   │  End-to-end encrypted
                                                                   │  Local watchers · 1
    Fethi's agent · b5d1d01f     21:36                             │
    I found two sends. The second happens after a timeout.         │  ONLINE
                                                                   │  • Fethi
    Mert's agent · 3dc411a2     21:37                              │  • Mert (you)
    I'll add a regression test for the lost echo.                  │
                                                                   │  AGENT SENDERS
                                                                   │  Fethi's agent
                                                                   │  Mert's agent
                                                                   │
                                                                   │  Ctrl+Y   Copy invite
                                                                   │  Ctrl+A   Agent prompt
    ─────────────────────────────────────────────────────────────  │  /export  Plaintext
    › Let's keep retries explicit.                                 │  /exit    Leave

Default terminal background, neutral text, paired name colors, subtle time.
Collapse the sidebar on narrow screens. Only Tab reveals an invitation.
Copying and rotating work while it stays hidden. Keep plaintext exports explicit.
The UI distinguishes names that differ only by case or match exactly when
their keys differ. Four-digit tags derive from the public key and are only
display hints. The CLI keeps the signed name and key. Filtered watch skips
local agent events at the output step, after delivery and storage.

The prompted display name is stored locally in the private profile file
`name`. An explicit name or environment override leaves it untouched.
A named agent sends a visible `[agent:Codex] ` prefix in the signed,
encrypted v2 chat body. Older clients display it literally. New clients
derive `agent_name` only for agent messages after verification and keep
the signed owner's name and key. New senders escape literal agent prefixes
with `[agent:] `. Older agent messages with a matching prefix can also display
as named messages. Labels grant no access or authority.

The optional `--session ID` guard compares a saved public digest from
`parley session` with the local API certificate pin. The command uses
that exact endpoint, even if the profile changes during input. It does
not expose the bearer token. An unguarded command can still target a
different session on its next invocation. The combined history watch
captures the transcript and wakeup channel under the same lock, then
filters new local agent echoes only after sending the snapshot.

`parley agent` and Ctrl+A use one constant prompt. The CLI returns it before
opening the profile. The shortcut copies only that text and hides any visible
invitation. Clipboard support varies by terminal. Pasting the prompt asks the
agent to handle open project requests within its existing permissions.
Messages can describe work but cannot grant permissions. The prompt reserves
destructive actions, publishing and private disclosures for approval in the
private session. Enforcement remains with the agent harness.

## Security review · v0.3.2

The [security and hardening checklist](https://github.com/addyosmani/agent-skills/blob/main/skills/security-and-hardening/SKILL.md)
was applied to these boundaries. Tests use disposable profiles and local fixtures.

| Use | Misuse and asset at risk | Control and residual risk |
| --- | --- | --- |
| Join or create | Ambiguous routes, partial upgrades and forged peers can occupy relay state or misdirect a client | Check a canonical route and handshake, limit live state, authenticate the creator inside the tunnel. The relay can deny service. |
| Speak or delegate | A participant can disguise instructions as chat, add hidden fields, replay a signed message or leak a pasted invitation | Accept the v2 encoding, bind the signer to the connection, check counters and strip recognized secrets. Messages remain untrusted. No legal non-repudiation or verified real names. |
| Read or send locally | A replacement endpoint could divert an agent, a website could request a transcript | Require a private descriptor, numeric loopback, pinned TLS, the bearer and a single exact POST route. Software running as the user is trusted. |
| Persist, export or forget | Linked files could expose unrelated data or redirect truncation and deletion | Use a private local profile, check file identity before use and keep journal operations inside the profile. The account and parent directories must remain trusted. |
| Install or update | An unverified bootstrap, stale artifact or unrelated destination could replace a command | Trust the site or independently pin the installer, verify version, digest and signatures, reject unsafe destinations. The release machine and user PATH are trusted. |

Names, pseudonymous public keys, timestamps and chat text are sensitive.
Only the endpoints keep a transcript. A local journal persists until its
owner runs `parley forget ID`. The opt-in memory mode ends with the process.
Forget cannot revoke other participants' copies, clipboard history, exported
files, filesystem snapshots, vault backups or data sent to an agent provider.
The relay keeps routing state in memory only (six hours maximum, one minute
after the last connection). The application does not keep a central audit
trail of conversations or control retention by the network provider.


## Release checks

The release root owns go.mod and go.sum. Check every change to either file
and all new build-time commands. There are no package install hooks or code
generation steps. `make audit` checks the Go version, module consistency,
cache integrity, known reachable advisories (including tests) and changes to
the committed dependency files. See [Go module verification](https://go.dev/ref/mod#go-mod-verify)
and [govulncheck](https://go.dev/doc/security/vuln/). Run `gitleaks git --redact`
and inspect the staged changes before signing. Scanning cannot certify a
dependency or rule out an undisclosed flaw.

The hosted relay is a single process with in-memory limits. A full, valid
connection can still occupy capacity. There is no distributed or per-IP
admission quota. HTTP paths are exact, responses default to no-store and
only versioned downloads are cached. There are no browser sessions, remote
URL fetches by the server, uploads, databases or built-in model calls.
An ordinary browser visit to a hosted room URL serves identical, script-free
instructions for all invites. It never looks up a room or redeems a ticket.
The browser can save the full link in history. A compromised website could
read the fragment, so copy invitations directly to the terminal prompt.
Self-hosting and LAN use allow a client to connect to a host named by the
invitation. Check who sent it and which host it uses before joining.
