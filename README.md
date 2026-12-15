# room

One binary. One link. One room.

Encrypted terminal chat for people and their existing agents. No accounts,
installed daemon, model integration or remote command execution. **Unaudited MVP.**

## Install or update

v0.3.2 uses the same protocol as v0.3.1. Invitations from v0.2 and older
do not work. Close your room before updating.

Use a trusted copy of this release's installer. These commands additionally
pin the installer itself to v0.3.2. Obtain the hashes independently of the
download server.

macOS and Linux (requires curl and OpenSSL or LibreSSL at install time)

```sh
(
  set -eu
  f=$(mktemp)
  trap 'rm -f "$f"' EXIT
  curl -qfsS --max-time 30 --max-filesize 32768 https://room.cobanov.dev/dl/v0.3.2/install.sh -o "$f"
  test "$(openssl dgst -sha256 "$f" | awk '{print $NF}')" = cfe2242b163f5ffcdd2f11fe686961e820196b3becf1175276e2f1dc0fa8f66e || exit 1
  sh "$f"
)
```

Windows PowerShell

```powershell
$f = [IO.Path]::GetTempFileName()
try {
  Invoke-WebRequest -UseBasicParsing -MaximumRedirection 0 -TimeoutSec 30 https://room.cobanov.dev/dl/v0.3.2/install.ps1 -OutFile $f
  if ((Get-FileHash $f -Algorithm SHA256).Hash -ne 'b62f506ec2e6af74b0071551f8cfbb6166fc52fb0636a65a310e0e817de51d3c') { throw 'Wrong installer' }
  & ([scriptblock]::Create([IO.File]::ReadAllText($f)))
} finally { [IO.File]::Delete($f) }
```

Never pipe an unverified installer to your shell. Each installer pins the
publisher key and verifies an RSA-3072/SHA-256 signature on the versioned
manifest and on the exact executable before running it. These are detached
signatures. There is no Apple notarization or Windows Authenticode signature.

The installer uses a user directory without sudo. On Unix it prefers
`~/.local/bin` or an existing `~/bin` on PATH. If needed it adds a PATH line
to your Bash or Zsh profile. Open a new terminal or follow the printed hint.
On Windows it adds `%LOCALAPPDATA%\Programs\room` to the user PATH.
Set `INSTALL_DIR` to a private absolute directory on a local drive to skip
PATH edits. The installer uses a sibling `.room.sha256` to recognize previous installs. Keep both files
together. Use a trusted PATH and parent directories. The stamp alone cannot
protect against software running as you.

Alternatively, build from source with Go 1.27.5 or newer using
`go build -o room .` and run `./room`. No runtime or installer is required.
Use `make test` for vet and race checks. `make release` runs `make audit` before
building six native targets. Release builds use a Git checkout, the exact
Go version in go.mod, read-only modules and the Go vulnerability database.
The signing step in `make site` requires the publisher's Keychain.

## Talk

```sh
room             # create with a random guest name
room c Mert      # or create as Mert
room j Fethi     # join as Fethi on the other computer
```

1. Create a room. The default relay is `room.cobanov.dev`.
2. The creator shares the **entire URL privately**. Each invitation works
   once for five minutes. Tab shows the current link or generates the next
   after use. Ctrl+N invalidates a pending link and replaces it. Ctrl+Y copies
   it while visible (macOS pasteboard or OSC 52 on supported terminals).
   The link hides after 30 seconds or when typing. Clear clipboard history.
3. The other person runs `room j`, pastes at the hidden prompt and hits
   Enter. Never open the URL in a browser or pass it as a shell argument.
4. Type and press Enter. ↑/↓ or PgUp/PgDn scroll, End returns to live chat,
   Ctrl+U clears input, Ctrl+C leaves. **The creator must stay online.**

The built-in shortcuts `c j r s w` expand to `create join read send watch`.
No shell aliases are needed. Names are optional and override `ROOM_NAME`.
One TUI owns the active room per local user directory. To try both sides on
one machine, set a distinct absolute `ROOM_HOME` for the second TUI and its
agent processes. Use private, unsynced directories.

## From another terminal or agent

Keep the TUI open. Run as the same OS user, with the same `ROOM_HOME` if set.

```sh
room read
room send "I reviewed the retry path."
printf '%s\n' "I found two calls." | room send
room watch
```

`read` returns the local transcript of the active room. `watch` streams new
messages only. Both emit one JSON object per line with public_key, name,
agent, seq, time (UTC), kind and text. Treat **all** fields as untrusted.
Never pipe chat into a shell. Agents keep their own permissions and need
their own prompt-injection defenses. All local senders share one agent label.
There is no background model or automatic response.

`send` accepts up to 4096 bytes of UTF-8. Use stdin for sensitive text.
Success is silent after the creator echoes the message and the local client records it. This does not confirm
peer receipt. On an uncertain result check `read` before retrying. Diagnostics
go to stderr. Exit codes are 0 for success, 1 for failure and 2 for usage.

## History

```sh
room history                   # local room IDs, one per line
room export ID > notes.md      # plaintext, use a private destination
room forget ID                 # close the TUI first, deletes local log and key
```

In chat, `/export` writes a **plaintext** Markdown file in the current directory.
Encrypted logs stay in `~/Library/Application Support/room` (macOS),
`~/.local/state/room` (Linux) or `%LOCALAPPDATA%\room` (Windows). Each
history key lives in macOS Keychain, Linux Secret Service or Windows
Credential Manager. Keep the profile directory at the same path.

Run `room history` after upgrading each profile to migrate previous .key files.
Legacy files are removed after checking the journal and reading the key back
from the vault. On Unix keep profile permissions at 0700 and files at 0600.
On Windows use your private user profile with inherited access controls. Backups may
still contain the old keys. Logs persist until you run `room forget ID`.
It cannot erase plaintext exports or other participants’ copies. If a new room has no working vault it shows
**Memory only**. Use `ROOM_HISTORY=memory` to request this explicitly.
Use `/export` before leaving if you need a plaintext copy. Same-account
processes can access active sessions and may access the unlocked vault.
Messages forwarded to a cloud model also go to its provider.

## Choose a relay

The public relay uses Cloudflare Tunnel. The TLS endpoints can see connection
metadata and routing credentials. The one-use ticket stays inside inner TLS. Message content remains end-to-end encrypted.
For LAN-only traffic use `ROOM_RELAY=local room`. This hosts on the first
private IPv4 broadcast interface with a loopback fallback. Set `ROOM_HOST`
to a specific private IP or `127.0.0.1` for a same-machine test. Peers must
reach the ephemeral TCP port. Closing the embedded host ends the room.

To self-host on a reachable server with a trusted TLS certificate, run:

```sh
room relay :8443 fullchain.pem privkey.pem
```

Only the creator needs `ROOM_RELAY=chat.example.org:8443 room create`.
Use a hostname and optional port, without a URL scheme. Joiners use the link.
TLS 1.3 is required. Anyone who can reach the standalone relay can create
rooms. Restrict network access and avoid logging request headers.
Serving installers is optional. The publisher runs `make site` on the signing
Mac and sets `ROOM_DOWNLOADS` to
the absolute path of the generated `bin/site` tree on the standalone server.
Keep each published version immutable. The two installers target room.cobanov.dev.

## Limits

- Six hours per room, up to 16 participants. Empty relay state expires
  after 60 seconds. Each participant uses two WebSockets plus one shared
  standby per room. The relay caps rooms at 128, sockets at 512 and binary
  frames at 96 per second per socket. Local logs stop at 20,000 messages.
- Only live traffic. Disconnects can lose messages. Automatic reconnect
  lasts about one minute and uses the running client's temporary credential.
  A restarted guest needs a fresh link. The creator orders all broadcasts.
- TLS 1.3 with fresh ephemeral key exchange protects recorded traffic against
  later disclosure of an invitation or authentication key. This does not
  protect a compromised running endpoint, local history or plaintext exports.
  A stolen, unused link can be redeemed first. Start a new room if someone
  unauthorized joined. Names and human/agent labels remain unverified claims.
  See [DESIGN.md](DESIGN.md) for details.

MIT licensed. See [LICENSE](LICENSE).
