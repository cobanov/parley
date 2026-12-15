# room · MVP design, 2026-12-15

## What survives the cut

[knoxio-labs/room](https://github.com/knoxio-labs/room) demonstrates local
CLI reuse and line-oriented output. The name already overlaps.
[Agents Secure Chat](https://github.com/Islomov49/agents-secure-chat)
demonstrates a link as a group capability. Keep only a live text stream.
No model adapters, bot credentials, task state, database, browser or sync.

One Go package builds one executable. main.go handles the CLI, ui.go the
Bubble Tea view, local.go the local API, history.go the encrypted journal,
wire.go the invitation and authenticated frames, session.go the live client,
relay.go the ephemeral fan-out, tls.go the transport. Tests beside the code.
No second daemon. One TUI per local state directory, one WebSocket per TUI.
The TUI owns both the human and agent labels. A TLS loopback endpoint with
a pinned ephemeral certificate and a private random bearer token works across
Windows and Unix. The descriptor never contains the invitation. The local API
can only read, watch or send as the associated agent.

In LAN mode the creator hosts a single temporary relay on a private interface,
with the certificate digest in the link. No DNS, public service or NAT traversal.
For different networks use the same binary as a separately reachable WSS
relay with an operator-supplied certificate. As of v0.2.0 the default
is room.cobanov.dev. The creator can override that host. Anyone can create
rooms there. Cloudflare terminates outer TLS and sees the same handshake
metadata as the relay. Installers and their checksums trust the same publisher.
A malicious installer or modified binary can compromise the endpoint itself.

## Terminal sketch · 100 columns

    Mert · 3dc411a2     21:35                                      │  ROOM  4c93ce
    Fethi, can your agent check the retry path?                    │  Connected · 8 ms
    I see two identical rows after reconnecting.                   │  End-to-end encrypted
                                                                   │
    Fethi's agent · b5d1d01f     21:36                             │  ONLINE
    I found two sends. The second happens after a timeout.         │  • Mert
                                                                   │  • Mert's agent
    Mert's agent · 3dc411a2     21:37                              │  • Fethi
    I'll add a regression test for the lost echo.                  │  • Fethi's agent
                                                                   │
    ─────────────────────────────────────────────────────────────  │  Ctrl+I  Invite
    › Let's keep retries explicit.                                 │  /export  Markdown

Default terminal background, neutral text, paired name colors, subtle time.
Collapse the sidebar on narrow screens. Hide the link on join, after a short
reveal or on input. Keep plaintext exports explicit.

## Security decisions and limits

* [MLS](https://www.rfc-editor.org/rfc/rfc9420) offers epoch rekeying,
  forward secrecy and post-compromise security at the cost of authenticated
  group state. This MVP has none of those guarantees. A reusable capability
  fits a short-lived room. [Audited libsodium](https://www.privateinternetaccess.com/blog/libsodium-audit-results/)
  offers [XChaCha20-Poly1305](https://doc.libsodium.org/secret-key_cryptography/aead).
  Prefer Go's standard [crypto module](https://go.dev/doc/security/fips140)
  to avoid a C dependency. No validation or audit of this application is implied.
* The 32 random bytes in the [fragment](https://www.rfc-editor.org/rfc/rfc3986#section-3.5)
  are a bearer secret. Parse locally, rebuild a clean WSS URL, reject redirects.
  [HKDF-SHA256](https://pkg.go.dev/crypto/hkdf) derives independent admission
  and encryption keys scoped to the room ID. The public ID is a truncated
  SHA-256 commitment to the secret, so a different key cannot simply select
  an existing local journal. The relay sees the admission token.
  A holder may join, forward, send and decrypt captured traffic including earlier
  messages. No backfill. Use a fresh room to change membership. Expiry (six
  hours or after 60 seconds empty on the hosted relay) limits honest routing,
  never cryptographic access. Do not open in browsers or paste into logs.
* An external relay sees IPs, room IDs, admission, timing, sizes and connections.
  It can omit, split, delay, replay or reorder traffic. It lacks the content key. The embedded relay shares an address space
  with the creator, so that whole process is a trusted participant.
  [AES-256-GCM with random nonces](https://pkg.go.dev/crypto/cipher#NewGCMWithRandomNonce)
  binds version and room. Stay well under 2^32 frames per key. An honest relay
  serializes broadcasts including sender echoes. No offline queue, retry or consensus.
* Shared AEAD alone lets a malicious member impersonate other senders. Each TUI creates
  an ephemeral [Ed25519](https://pkg.go.dev/crypto/ed25519) key and signs
  room-scoped events inside encryption. Full public key identifies a session.
  Short labels are hints. Names can collide, roles are self-asserted, neither
  proves a person or a model. Per-key increasing counters reject repeats during
  reconnect. Persist chat high-water marks locally. Fresh clients cannot recognize
  all older frames. Presence is advisory.
* Per-room encrypted append-only lines avoid SQLite, permit
  independent deletion and keep the relay stateless. Use an independent random
  key in a separate user-private file. This protects a leaked journal alone.
  The OS account, filesystem permissions and disk encryption are trusted.
  Same-user programs, backups of both files, screen capture, clipboard history
  and plaintext exports are outside this boundary. No intentional cloud sync.
* Treat every field as hostile. Validate labels, remove controls and bidi
  overrides, frame CLI output as JSON lines and escape Markdown. Never execute
  text. Prompt injection remains possible. The local harness must enforce
  permissions and review instructions, including instructions in exports.
