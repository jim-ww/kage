# Local test STUN/TURN server

A throwaway coturn instance for exercising calls' ICE against a real
STUN/TURN server. `devtest/prosody` offers it to its accounts over XEP-0215
(External Service Discovery, Prosody's `mod_turn_external`), the way a real
XMPP server offers its own, with time-limited credentials made from the
secret the two share (`kagesecret`).

```sh
nix run .#turn-dev   # from the repo root: runs coturn in the foreground (Ctrl-C to stop)
```

or, equivalently:

```sh
nix develop          # provides turnserver
./devtest/turn/serve.sh   # runs coturn in the foreground (Ctrl-C to stop)
```

Listens on `127.0.0.1:3478` (STUN and TURN, UDP and TCP, no TLS/DTLS),
relay ports `49160-49200`.

`xmpp/extdisco_live_test.go` checks Prosody lists it with credentials (needs
only `devtest/prosody` up). Making a call through it needs real networking:
some sandboxes block `AF_NETLINK`, so pion can't do ICE there at all (see
`call/loopback_test.go`'s `skipIfNoNetwork`).
