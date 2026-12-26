# Callback response URLs

In OCPI the sender of a command or charging-profile request chooses the
`response_url` the receiver posts the asynchronous result to, so the URL can
carry an identifier that links the result to the request.

For v2.2.1 and v2.3.0 the sender-side callback routes (the Commands result and
the ChargingProfiles callback) are served on the fixed route and also on a
wildcard tail:

- `POST <commands>` and `POST <commands>/{callback_tail...}`
- `POST <chargingprofiles>/response` and
  `POST <chargingprofiles>/response/{callback_tail...}`

The handler reads the tail with `core.CallbackTail(ctx)` (empty for the bare
route). Build the URL to send with `CommandResponseURL(commandsBase, command,
id)` or `ChargingProfileResponseURL(chargingprofilesBase, id)`, available in
both `v221` and `v230`. An identifier containing `/` cannot be told from a
separator, so avoid it.

## Upgrading: the wildcard tail route is new

The wildcard routes are registered by `RegisterCommandsSender` and
`RegisterChargingprofilesSender` (and so by `RegisterMSP`). An application that
already registered its own equivalent wildcard pattern on the same mux, as a
workaround, now gets a duplicate-pattern panic at start-up. Remove the
workaround and use `core.CallbackTail` instead. The handler interfaces and the
bare routes are unchanged.
