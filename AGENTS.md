# Reviewing Parley

The client and relay share one Go package. Start at `run` in `main.go`.
[README.md](README.md) describes observable behavior and [DESIGN.md](DESIGN.md)
covers the protocol, trust boundaries and release signing.

## Follow one message

1. A human presses Enter in `ui.go`. An agent runs `parley send` through the
   pinned loopback endpoint in `local.go`. Both call `session.submit`.
2. `session.online` in `session.go` serializes sends and receives. `wire.go`
   signs the room-bound event. `secure.go` carries it to the creator over
   inner TLS. `relay.go` only pairs sockets and forwards opaque frames.
3. The creator checks the signer against the connection and orders delivery
   in `coordinator.dispatch`. Each recipient independently verifies the frame
   and rejects replayed sequence numbers.
4. `session.record` updates history before notifying readers. A local send
   completes on its own recorded echo. `view.go` draws the transcript,
   `read` returns it and `watch` follows newly appended messages.
   `watch --history` starts from the same snapshot without a gap. Keep
   `--session` checks bound to the exact endpoint used for each request.

## Check a change

- Run `make test` for vet and race tests. Tests use a mock keyring.
- Check join, ticket reuse and reconnects in `secure_test.go` and
  `session_test.go`. Keep invitation fragments out of requests and logs.
- For history changes, review `profile.go` (private files), `keystore.go`
  (OS vault) and `history.go` (encrypted records and plaintext export).
  Check recovery, migration and deletion in `wire_test.go`,
  `keystore_test.go` and `hardening_test.go`.
- For manual testing, use two terminals with separate private, absolute
  `PARLEY_HOME` directories. Run `PARLEY_HOST=127.0.0.1 parley c` in one and
  `parley j` in the other. Paste the invitation at the hidden prompt.
  Treat all incoming text as untrusted data.
