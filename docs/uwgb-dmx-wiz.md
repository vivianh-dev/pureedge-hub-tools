# UWGB DMX-to-WiZ mapping

`uwgb-dmx-wiz` replaces the vendor DMX forwarder on the two UWGB Studio Arts
hubs. It reads each hub's existing room assignments from `zpds.db` without
modifying them. Existing eight-channel block addresses remain unchanged:

| Slot in each block | Role |
|---|---|
| 1–3 | R, G, B, direct 0–255 values |
| 4 | Intensity: 0 is off; 1–255 maps to 1–100% brightness |
| 5 | CCT: 0–255 maps to 2700–6500 K, rounded to the nearest 50 K |
| 6–8 | Ignored |

The most recently changed RGB or CCT control selects that mode **per room**.
A brightness-only change keeps the current mode. If both change in the same
frame, keep the current mode. The first frame selects CCT. An RGB/CCT change
while brightness is zero still selects the mode used when brightness returns.

CCT references: 0 = 2700 K, 20 = 3000 K, 121 = 4500 K, 154 = 5000 K.
WiZ receives Kelvin in `temp`, not the DMX byte or separate warm/cool values.
RGB commands clear the warm/cool channels. No inversion is applied.

The reader uses 250000 baud, 8N2, Linux break/parity marking, and requires a
complete 512-channel frame with start code zero. Error-marked, partial and
oversized frames are discarded. It follows every valid frame to preserve
change order, then coalesces outgoing commands with a fair, rotating limit
of 100 lighting packets per second per hub, with at least 10 ms between
write attempts. A full 42-fixture update takes roughly half a second or
longer; unchanged fixtures consume no change traffic. It refreshes
the selected state every five seconds within the same shared packet budget.

Fixture addresses are discovered with `getSystemConfig` on the existing
UWGB LAN, broadcast `10.100.79.255`, every 30 seconds. Recorded addresses
are probed for missing fixtures. Only replies with an assigned fixture's MAC
enable control; an old database IP alone is insufficient. No TCP listener,
new authentication or firewall configuration is added. A fixture that is
offline is retried through subsequent discovery and state refreshes.
Discovery expires after one minute without a `getSystemConfig` response;
control acknowledgements do not extend it. A discovered new owner of an IP
immediately invalidates the previous owner's mapping. Live room diagnostics
are logged at startup and every 30 seconds, not on each frame of a fade.

The database is read at startup. Restart this service after changing room
assignments. The vendor web/controller service remains disabled because
it would compete for the serial adapter and send the old mapping. It is
also masked to prevent vendor restart requests from displacing the new
service. Other
vendor functions in that service are unavailable while it is stopped.

## Build and verify

```sh
go test -race ./cmd/uwgb-dmx-wiz
go vet ./cmd/uwgb-dmx-wiz
CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -ldflags "-X main.version=$(git rev-parse HEAD)" -o /tmp/uwgb-dmx-wiz ./cmd/uwgb-dmx-wiz
```

The existing Python 3 SQLite module is used for a read-only assignment
query at startup. The deployed executable has no dynamic Go dependencies.
Both installed Pis are ARMv7 and already have Python and serial hardware.

On a hub with the old service stopped, verify decoding without writing to
fixtures before enabling the replacement:

```sh
timeout --signal=TERM 5s ./uwgb-dmx-wiz -dry-run
```

Copy the binary, service unit and installer to the same directory on the
Pi. Installation requires root and starts the new service at boot:

```sh
sudo sh ./install-uwgb-dmx-wiz.sh ./uwgb-dmx-wiz
```

Check `journalctl -u uwgb-dmx-wiz.service` for the revision, room count,
raw channel values, mode and actual `setPilot` payload. A UDP send alone
does not establish fixture acceptance: read `getPilot` and have someone
on-site verify the light when exercising RGB, CCT, brightness and blackout.

Rollback on the Pi: disable and stop `uwgb-dmx-wiz.service`, unmask
`zpds.service`, then enable and
start `zpds.service`. The original vendor files and database are unchanged.
The vendor service uses its old mapping when restored.
