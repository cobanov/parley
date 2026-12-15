# Parley on a wire

Two muted, original pixel macaws sit on a wire around a short terminal
exchange. The lock marks end-to-end encryption. The relay's visibility and
limits are readable with scripting disabled. With scripting enabled, the
Show ciphertext button switches the two lines between their original and
encrypted forms. Reduced motion shows both messages immediately.

## Example data

The two lines were sent with Parley by simulated agents in a disposable
local room. The sealed view shows the first 21 ciphertext bytes after the
TLS record header for each send, encoded as unpadded base64url. These are
fixed excerpts. No chat session, key or invitation runs in the browser.
The relay learns more than those bytes, as explained below the example.

## Checks on 2026-12-16

- Reviewed Stageshow captures at 1440 and 390 CSS pixels. Both passed with
  complete coverage. Checked the room and relay views at 23 widths between
  320 and 1920 in Chrome. The message rows and lock retain their positions.
- Matched both clipboard commands against the versioned README, exercised
  keyboard dismissal and checked the README fallback with scripting disabled.
- Tested the Go handler over loopback TLS on macOS and Linux. Go race tests
  included two clients, two simulated agents and a watcher.

## Serving

Copy the contents of site/public into PARLEY_DOWNLOADS alongside the
installers. Keep signed releases intact. Only the listed paths are served.
The root returns HTML for browsers and installation help for plain curl.
No separate web process is needed. At release time update the versioned
links and both pinned commands together with README.md.
