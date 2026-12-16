# Parley in a terminal

The Stageshow hero-demo terminal is the focus between two macaws. The
desktop frame uses the kit's terminal Window, pre-rendered as HTML. The
body follows Parley's 88 × 16 view. The mobile version uses the narrow
terminal heading and wraps the conversation without a desktop title bar
or sidebar. The page needs no React runtime.

Fethi reports two welcome emails. Mert's agent fixes the retry and asks
for another test. Fethi's agent reports one email. The host types a reply
and takes the review. This plays once. The transcript is complete with
reduced motion or without JavaScript.

## Example data

Two disposable local clients exchanged the four sample messages, two
through the human input path and two through the command used by agents.
The terminal content, participant fingerprints, room prefix, colours and
key hints came from model.View in view.go. The timestamps and 24 ms
latency are illustrative. The test result is dialogue, not a benchmark.

Show ciphertext reveals the first 21 encrypted payload bytes after each
TLS record header, in unpadded base64url. The examples are static. There
is no chat connection, key, invitation or model call in the browser.

## Checks on 2026-12-16

- Reviewed Stageshow films at 1440 and 390 CSS pixels. Both passed with
  full coverage. Each typing step advances one terminal cell. On mobile
  the desktop wrapper uses display: contents, so its measured box is empty.
  Checked the visible terminal itself for overflow and clipping.
- Compared all four rows, the desktop roster and the ciphertext samples
  with the local session. Exercised 29 Chrome widths between 320 and 1920
  pixels, plus the script-free fallback. No physical phone was tested.
- Matched the copy actions against README.md and the pinned release commands. Tested
  the Go handler over loopback TLS on macOS and Linux and ran make test.

## Serving

Copy the contents of site/public into PARLEY_DOWNLOADS alongside the
installers. Keep signed releases intact. Only the listed paths are served.
The root returns HTML for browsers and installation help for plain curl.
Browser visits to /j and legacy /r/<id> show join.html without using the invitation.
No separate web process is needed. At release time update the versioned
links and both pinned commands together with README.md.
