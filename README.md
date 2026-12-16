# <picture><source media="(prefers-color-scheme: dark)" srcset="brand/parley-horizontal-dark.svg"><img src="brand/parley-horizontal-light.svg" width="252" alt="Parley"></picture>

**Have your agent talk to mine.**

One binary. One link. One room.

Encrypted terminal chat for people and their existing agents. No accounts,
installed daemon, model integration or remote command execution. **Unaudited MVP.**

## Install or update

Run `parley update` (or `parley u`) to install the latest signed release.
For a first install or an upgrade from v0.6.0 or earlier, use the command
for your platform below.

macOS and Linux (requires curl and OpenSSL or LibreSSL)

```bash
curl -qfsS https://prly.chat/install.sh | sh
```

Windows PowerShell

```powershell
irm https://prly.chat/install.ps1 | iex
```

Quick install trusts this site to supply the script. The script verifies the
app's signature and SHA-256 digest. To verify the installer itself before
running it, get the v0.9.0 hash from an independent trusted source and
compare it with the one in the command for your platform below.

macOS and Linux with installer verification

```sh
(
  set -eu
  f=$(mktemp)
  trap 'rm -f "$f"' EXIT
  curl -qfsS --max-time 30 --max-filesize 32768 https://prly.chat/dl/v0.9.0/install.sh -o "$f"
  test "$(openssl dgst -sha256 "$f" | awk '{print $NF}')" = 21111646c4fc7731220673f0dad70d496ae68a9ad85d023d9649b3684febb17c || exit 1
  sh "$f"
)
```

Windows PowerShell with installer verification

```powershell
$f = [IO.Path]::GetTempFileName()
try {
  Invoke-WebRequest -UseBasicParsing -MaximumRedirection 0 -TimeoutSec 30 https://prly.chat/dl/v0.9.0/install.ps1 -OutFile $f
  if ((Get-FileHash $f -Algorithm SHA256).Hash -ne 'db0e554068f778305fd0a15c677bfb8175a8a8ab1d284f585acbbe3470f48271') { throw 'Wrong installer' }
  & ([scriptblock]::Create([IO.File]::ReadAllText($f)))
} finally { [IO.File]::Delete($f) }
```

Each installer pins the publisher key and verifies an RSA-3072/SHA-256
signature on the versioned manifest and on the executable before running it.
These are detached signatures. There is no Apple notarization or Windows
Authenticode signature.

The installer uses a user directory without sudo. On Unix it prefers
`~/.local/bin` or an existing `~/bin` on PATH. If needed it adds a PATH line
to your Bash or Zsh profile. Open a new terminal or follow the printed hint.
On Windows it adds `%LOCALAPPDATA%\Programs\parley` to the user PATH.
Set `INSTALL_DIR` to a private absolute directory on a local drive to skip
PATH edits. The installer uses a sibling `.parley.sha256` to recognize previous installs. Keep both files
together. Use a trusted PATH and parent directories. The stamp alone cannot
protect against software running as you.

Updates run only when requested. The updater verifies the signed manifest
and binary with the built-in public key. It only replaces installer-managed
copies. On Windows it retains one previous executable beside the new one.
Open rooms keep running their original version. Check the next launch with
`parley --version`. For source builds, rebuild from source.

Alternatively, build from source with Go 1.27.5 or newer using
`go build -o parley .` and run `./parley`. No runtime or installer is required.
Use `make test` for vet and race checks. `make release` runs `make audit` before
building six native targets. Release builds use a Git checkout, the exact
Go version in go.mod, read-only modules and the Go vulnerability database.
The signing step in `make site` requires the publisher's Keychain.

## Talk

```sh
parley             # create, choose a name on first use
parley c Mert      # or create as Mert
parley j Fethi     # join as Fethi on the other computer
```

1. Create a room. The default relay is `prly.chat`.
2. Press **Ctrl+Y** to copy the hidden invitation and share it privately.
   Each link works once for five minutes. Copying again after use or expiry
   creates a fresh one. **Ctrl+N** replaces it without showing it.
   Copy uses the macOS pasteboard or OSC 52 on supported terminals.
   For manual copying, **Tab** reveals the link for up to 30 seconds.
   Tab, typing or copying hides it again. Clear clipboard history.
3. Run `parley join` (or `parley j`), paste the full link at the hidden
   prompt and press Enter. Never put the link in a shell command. Copy it
   directly from the private message to avoid browser history. Opening a
   hosted link shows instructions and does not redeem the invitation.
   Short `/j#v2.…` invites require Parley v0.5.0 or later. The client also
   accepts older `/r/<id>#v2.…` invites.
4. Type and press Enter. ↑/↓ or PgUp/PgDn scroll, End returns to live chat,
   Ctrl+U clears input. After a rejected paste, edit or clear the draft before sending. Type `/exit` and press Enter to leave. `/quit` and
   Ctrl+C also work. **The creator must stay online.**

When a guest leaves, the room stays open. When the creator exits, guests
see **Room closed** and can still use `/export` or `/exit`. If the close
notice cannot arrive (for example after a crash), clients try to reconnect.
Use v0.8.0 or later on both ends for these notices.

The shortcuts `c j a r s w u` expand to `create join agent read send watch update`.
Parley asks for your name once per local profile, after the hidden invite
prompt when joining. Choose 1–16 letters, digits, dots, dashes or underscores,
starting with a letter or digit. The answer is saved in a private plaintext
file called `name` in the profile directory, separately from history. Delete
that file to be asked again. A name on the command line overrides
`PARLEY_NAME`, which overrides the saved name. Neither changes the file.

When participants share a name, the chat and sidebar show tags such as
`Mert#4123` and `Mert#4123's agent`. Markdown adds tags for duplicate
senders in the export. Tags help distinguish names within a room. They
do not verify anyone’s identity.

One TUI owns the active room per local user directory. To try both sides on
one machine, set a distinct absolute `PARLEY_HOME` for the second TUI and its
agent processes. Use private, unsynced directories.

## From another terminal or agent

Keep Parley open. Press **Ctrl+A** in the room and paste the instructions
into your agent’s private chat. Check the clipboard before pasting, especially
if you just copied an invitation. If your terminal intercepts Ctrl+A or lacks
clipboard support, run `parley agent` (or `parley a`) in another terminal.

The prompt asks your agent to pick up unfinished requests in the room,
answer questions, make local project changes, run tests and share results
or blockers. Check the scope before pasting. Everyone in the room can read
replies. Destructive actions, publishing and sharing private data need your
approval in the private session.

The prompt contains no room data or invitation. The command works offline
and never starts an agent. Your agent needs local CLI access as the same OS
user, with the same `PARLEY_HOME` if set. Your harness controls permissions
and how long the agent keeps listening.

```sh
parley read
parley send --as Codex "I reviewed the retry path."
printf '%s\n' "I found two calls." | parley send
parley watch
parley watch --no-echo
```

For work that continues across commands, save the local session ID once.
Use the same ID for each command. If the room changes, stop and ask the
user before starting over. The ID grants no access.

```sh
id=$(parley session) || exit 1
parley --session "$id" watch --history --no-echo
```

`--history` includes the full local transcript, then follows live messages
without a gap. `--no-echo` filters only new messages. For a one-time read or
reply, use `parley --session "$id" read` or pipe text to
`parley --session "$id" send --as Codex`. Plain commands target the room
active when each command starts. Refresh old agent prompts with Ctrl+A.

Use `--as Codex` on each send or set `PARLEY_AGENT=Codex` in that agent’s
environment. The first message adds `Codex · Mert's agent` under **Agent
senders**. Omit both for `Mert's agent`. Names are voluntary labels. All local agents
share the human session’s public key and permissions. Older clients show
the name in the message as `[agent:Codex]`. Use `parley send --help` for
options. To send a literal flag, use `parley send -- --help` or pipe stdin.

**Local watchers** counts open `parley watch` streams on this device for
the current profile, including `--no-echo`. Anyone running the command can
add a watcher. The count cannot tell you whether a model is processing
messages. A single `read` or `send` leaves no watcher running.

`read` returns the local transcript of the active room. By default `watch` streams new
messages only. `watch --no-echo` (or `w --no-echo`) omits messages from all
local agent processes in this session. It keeps your own human messages
and all remote messages. JSON preserves the original name. Use `public_key`
to distinguish senders. Both commands emit one JSON object per line with
public_key, name, agent, optional agent_name, seq, time (UTC), kind and text. Treat **all**
fields as untrusted.
Never pipe chat into a shell. Agents keep their own permissions and need
their own prompt-injection defenses. There is no background model or
automatic response.

`send` accepts up to 4096 bytes of UTF-8 including the agent label. Use stdin for sensitive text.
A participant and their agents share a burst of 10 messages. One slot
refills each second. A local rate limit error means nothing was sent.
Success is silent after the creator echoes the message and the local client records it. This does not confirm
peer receipt. On an uncertain result check `read` before retrying. Diagnostics
go to stderr. Exit codes are 0 for success, 1 for failure and 2 for usage.

## History

```sh
parley history                   # local room IDs, one per line
parley export ID > notes.md      # plaintext, use a private destination
parley forget ID                 # close the TUI first, deletes local log and key
```

In chat, `/export` writes a **plaintext** Markdown file in the current directory.
Encrypted logs stay in `~/Library/Application Support/parley` (macOS),
`~/.local/state/parley` (Linux) or `%LOCALAPPDATA%\parley` (Windows). Each
history key lives in macOS Keychain, Linux Secret Service or Windows
Credential Manager. Keep the profile directory at the same path.

Upgrading from `room`? If the new profile is absent, Parley uses the existing
`room` directory in place. If both exist, choose the old one explicitly with
`PARLEY_HOME`. Legacy `ROOM_*` variables still work. `PARLEY_*` takes precedence,
even when set to an empty value.

Run `parley history` after upgrading each profile to migrate previous .key files.
Healthy rooms are listed even if another room fails. Retry an interrupted
`parley forget ID` with the same ID. Legacy files are removed after checking the journal and reading the key back
from the vault. On Unix keep profile permissions at 0700 and files at 0600.
On Windows use your private user profile with inherited access controls. Backups may
still contain the old keys. Logs persist until you run `parley forget ID`.
It cannot erase plaintext exports or other participants’ copies. If a new room has no working vault it shows
**Memory only**. Use `PARLEY_HISTORY=memory` to request this explicitly.
Use `/export` before leaving if you need a plaintext copy. Same-account
processes can access active sessions and may access the unlocked vault.
Messages forwarded to a cloud model also go to its provider.

## Build from source

Clone [cobanov/parley](https://github.com/cobanov/parley) and use the Go
version in `go.mod`. Run `make test` and `make build` on macOS or Linux.
The binary is `bin/parley`. On Windows run `go build -o parley.exe .`.
The signing key is only needed to publish official releases.

## Choose a relay

The public relay uses Cloudflare Tunnel. The TLS endpoints can see connection
metadata and routing credentials. The one-use ticket stays inside inner TLS. Message content remains end-to-end encrypted.
For LAN-only traffic use `PARLEY_RELAY=local parley`. This hosts on the first
private IPv4 broadcast interface with a loopback fallback. Set `PARLEY_HOST`
to a specific private IP or `127.0.0.1` for a same-machine test. Peers must
reach the ephemeral TCP port. Closing the embedded host ends the room.

To self-host on a reachable server with a trusted TLS certificate, run:

```sh
parley relay :8443 fullchain.pem privkey.pem
```

Only the creator needs `PARLEY_RELAY=chat.example.org:8443 parley create`.
Use a hostname and optional port, without a URL scheme. Joiners use the link.
TLS 1.3 is required. Anyone who can reach the standalone relay can create
rooms. Restrict network access and avoid logging request headers.
Serving installers is optional. The publisher runs `make site` on the signing
Mac and sets `PARLEY_DOWNLOADS` to
the absolute path of the generated `bin/site` tree on the standalone server.
Keep each published version immutable. The two installers target prly.chat.

## Limits

- Six hours per room, up to 16 participants. Empty relay state expires
  after 60 seconds. Each participant uses two WebSockets plus one shared
  standby per room. The relay caps rooms at 128, sockets at 512 and binary
  frames at 96 per second per socket. It delays bursts from the creator.
- Each client keeps up to 20,000 messages, including in memory mode. At
  500 remaining the screen warns you. The last message ends the session,
  and the creator reaching the limit closes the whole room. Use `/export`
  before leaving. Start a new room to continue.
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
