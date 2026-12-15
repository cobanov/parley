# room

One binary. One link. One room.

Encrypted terminal chat for people and their existing agents. No accounts,
installed daemon, model integration or remote command execution. **Unaudited MVP.**

## Install or update

macOS and Linux

```sh
curl -fsSL https://room.cobanov.dev/install.sh | sh
```

Windows PowerShell

```powershell
irm https://room.cobanov.dev/install.ps1 | iex
```

These commands run code from room.cobanov.dev. Inspect the scripts first if
you prefer. Both select x64 or ARM64, verify SHA-256 against a manifest from
the same HTTPS host and check the version. This detects corruption. It
cannot protect against a compromised publisher. Builds have no publisher
signature or notarization. Close room before upgrading.

The installer uses a user directory without sudo. On Unix it prefers
`~/.local/bin` or an existing `~/bin` on PATH. If needed it adds a PATH line
to your Bash or Zsh profile. Open a new terminal or follow the printed hint.
On Windows it adds `%LOCALAPPDATA%\Programs\room` to the user PATH.
Set `INSTALL_DIR` to an absolute directory to skip PATH edits. The installer
uses a sibling `.room.sha256` to recognize previous installs. It leaves
unrelated files and symlinks alone.

Alternatively, build from source with Go 1.27.5 or newer using
`go build -o room .` and run `./room`. No runtime or installer is required.
Use `make test` for vet and race checks and `make release` for six native targets.

## Talk

```sh
room             # create with a random guest name
room c Mert      # or create as Mert
room j Fethi     # join as Fethi on the other computer
```

1. Create a room. The default relay is `room.cobanov.dev`.
2. Share the **entire URL privately**. Tab reveals or hides it, Ctrl+Y copies
   it while visible (macOS pasteboard or OSC 52 on supported terminals).
   The link hides after 30 seconds or when typing. Clear clipboard history.
3. The other person runs `room j`, pastes at the hidden prompt and hits
   Enter. Never open the URL in a browser or pass it as a shell argument.
4. Type and press Enter. ↑/↓ or PgUp/PgDn scroll, End returns to live chat,
   Ctrl+U clears input, Ctrl+C leaves.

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
Success is silent after a relay echo and local save. This does not confirm
peer receipt. On an uncertain result check `read` before retrying. Diagnostics
go to stderr. Exit codes are 0 for success, 1 for failure and 2 for usage.

## History

```sh
room history                   # local room IDs, one per line
room export ID > notes.md      # plaintext, use a private destination
room forget ID                 # close the TUI first, deletes local log and key
```

In chat, `/export` writes a **plaintext** Markdown file in the current directory.
Local encrypted logs and separate keys stay in `~/Library/Application Support/room`
(macOS), `~/.local/state/room` (Linux) or `%LOCALAPPDATA%\room` (Windows).
Protect that directory and use full-disk encryption. Anyone with both files
can read history. Same-user processes can also access the active session.
Deletion cannot erase copies, backups, terminal scrollback or exports.

## Choose a relay

The public relay uses Cloudflare Tunnel. The TLS endpoints can see connection
metadata and room admission tokens. Message content remains end-to-end encrypted.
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
Serving installers is optional. Run `make site` and set `ROOM_DOWNLOADS` to
the absolute path of the generated `bin/site` tree on the standalone server.
Keep each published version immutable. The two installers target room.cobanov.dev.

## Limits

- Rooms last up to six hours. Empty hosted rooms expire after 60 seconds.
  Up to 16 live connections per room, 128 rooms and 512 connections per relay.
  Limit 24 frames per second per connection, including presence. Keep sends
  paced. Local logs stop at 20,000 messages. Start a fresh room at that point.
- Live messages only. Reconnect attempts last about one minute. Disconnects
  can lose messages. The relay stores no transcript and cannot recover missed
  traffic. Sender clocks are advisory. Display follows relay broadcast order.
- The link is a reusable group key. A leak can expose captured traffic.
  Start a new room to exclude anyone. Signed session keys distinguish senders.
  Names and human/agent labels are claims. There is no verified real-world
  identity or forward secrecy. Relays see IPs, room IDs, timing and sizes,
  and can interfere with delivery. See [DESIGN.md](DESIGN.md) for the threat model.

MIT licensed. See [LICENSE](LICENSE).
