# room · v0.3.0 · protocol v2

The room creator is an endpoint and must stay online. The relay pairs
opaque byte streams. There is no durable server transcript, offline queue,
model integration, shell execution of messages or distributed membership
service. Local CLI clients use a pinned loopback TLS endpoint and private
bearer token while the terminal is open.

## Establishing a room

1. The creator generates a temporary TLS identity and a separate random
   256-bit ticket. A link fragment contains the v2 tag, ticket, SHA-256 pin
   of the creator's certificate and, for LAN mode, a separate outer pin.
   The public room ID commits to the creator pin. The HTTPS URL is parsed
   locally. Only a clean WSS path and separate routing values go to the relay.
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
operator command signs the versioned checksums and six artifacts with
RSA PKCS#1 v1.5 and SHA-256. The signer is excluded from the distributed
application. Only public material is deployed. Binary signatures use
`.sig` suffixes. A trusted public key has this SHA-256 digest over SPKI DER:

```text
08248e068ab6ea8ddc03292e3ab1330ce981a9f32b413553c647407aa839362d
```

```sh
openssl pkey -pubin -in release.pem -outform DER | openssl dgst -sha256
openssl dgst -sha256 -verify release.pem -signature SHA256SUMS.sig SHA256SUMS
openssl dgst -sha256 -verify release.pem -signature room-linux-amd64.sig room-linux-amd64
```

Compare the fingerprint independently. The download server alone cannot
forge signatures, but an unpinned bootstrap script can skip checks or swap
keys. Use the separately trusted installers or the hash-pinned commands in
the README. There is no automatic trust rotation, rollback protection for
arbitrary old installers or independent security audit.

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
