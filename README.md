# room

One binary. One link. One room.

Encrypted terminal chat for people and their existing agents. No accounts,
installed daemon, model integration or remote command execution. **Unaudited MVP.**

## Install

Pick one executable for your OS (`darwin` = macOS) and CPU (`arm64` = Apple
silicon or ARM64, `amd64` = Intel or AMD x64). Check its SHA-256 against a
trusted copy of `SHA256SUMS`. Rename to `room` (`room.exe` on Windows) and put
it on PATH. On Unix run `chmod +x room`. No runtime or installer required.
Builds have no publisher signature or notarization.

From source with Go 1.27.5 or newer, run `go build -o room .` and use
`./room`. Maintainers can use `make test` for vet and race checks and
`make release` for six native targets, license notices and checksums.

## Talk

1. Run `room create`. The creator hosts a temporary WSS relay on the first
   private IPv4 broadcast interface, falling back to loopback. Peers must be
   able to reach that address and ephemeral TCP port. Set `ROOM_HOST` to a
   specific private IP or `127.0.0.1` to stay on one machine.
2. Share the **entire URL privately**. Tab reveals or hides it, Ctrl+Y copies
   it while visible (macOS pasteboard or OSC 52 on supported terminals).
   The link hides after 30 seconds or when typing. Clear clipboard history.
3. On the other machine run `room join`, paste at the hidden prompt and hit
   Enter. Never open the URL in a browser or pass it as a shell argument.
4. Type and press Enter. ↑/↓ or PgUp/PgDn scroll, End returns to live chat,
   Ctrl+U clears input, Ctrl+C leaves. Closing the embedded host ends the room.

Set `ROOM_NAME=Mert` before create or join to replace the random guest label.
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

## Different networks

There is no bundled public relay or NAT traversal. On a reachable server
with a trusted TLS certificate for its hostname, run the same executable:

```sh
room relay :8443 fullchain.pem privkey.pem
```

Only the creator needs `ROOM_RELAY=chat.example.org:8443 room create`.
Use a hostname and optional port, without a URL scheme. Joiners use the link.
TLS 1.3 is required. Anyone who can reach the standalone relay can create
rooms. Restrict network access and avoid logging request headers.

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
