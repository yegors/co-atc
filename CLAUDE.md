# co-atc

One Go program that runs the SDRs, decodes aircraft and voice, applies ATC logic, stores history and serves the web interface. README.md says what it does, CONTRIBUTING.md how to send changes; docs/overhaul_plan.md has the decisions, measurements and progress.

## Commands

```bash
go vet ./... && go test ./...
go build -o bin/co-atc ./cmd/co-atc && sudo systemctl restart co-atc    # this machine runs it live
journalctl -u co-atc -f
```

The web files are built into the binary, so UI changes need a build too. There is no JavaScript build step.

## Layout

| Path | Job |
|---|---|
| `internal/usb`, `internal/sdr` | Linux USB access; one driver per radio |
| `internal/dsp` | FFT, channelizer, demodulators, squelch. `simd_amd64.s` holds the inner loops for AVX2 (also in `internal/sdr`); `simd_other.go` and the plain loops beside each call serve every other processor |
| `internal/radio` | device manager, receivers, spectrum, raw IQ, recordings, sample clock, rtl_tcp; placing radios locked to the airband (`arrange`, `ears`), adding up antennas |
| `internal/vdl2`, `internal/rds`, `internal/beacon` | aircraft texts; FM station text; VOR and ILS |
| `internal/satcom` | L-band: Inmarsat aircraft data and ship broadcasts, Iridium ring alerts, GPS strength, finding carriers |
| `internal/acars` | what ACARS texts mean: CPDLC, FMC, ACMS, faults, MIAM, airline formats |
| `internal/modes`, `internal/adsb` | 1090 MHz demodulator and message decoding; connecting it to a radio; Beast output; 24 h message log |
| `internal/traffic` | live picture of aircraft, position checks, track thinning, winds |
| `internal/atc` | phases, runways, events, finding callsigns in speech |
| `internal/radio/broadcast.go` | takes medium wave programmes out of voice channels |
| `internal/comms` | transmission log, replay, transcription; `turns.go` cuts a channel into speakers by the carrier, `talk.go` works out who they are |
| `internal/assistant` | bridge to the OpenAI Realtime API |
| `internal/history`, `internal/store` | batched history; settings |
| `internal/ref`, `assets` | airports, runways, registers, built in |
| `internal/weather`, `internal/cloud` | internet sources, all optional |
| `internal/core` | connects everything; settings; assistant tools |
| `internal/server` | HTTP and WebSocket API |
| `web` | interface: plain ES modules on canvas. `scope` map and aircraft, `traffic` and `flight` right panel, `deck` radio strip, `radios` page: one selected radio, `band` frequency bar, `receiver` (+ `waterfall`) always visible, and below it the views `airband`, `datalink`, `adsb`, `satellite`; right column with the radios (`rack`, their cards; `gear`, antennas and what is in the line) and the desk: signal (`receiver`, `meaning`) and `sound`; `split` draggable borders, `speakers` colours, `tip` explanations of terms, `live` shared state, `geo` calculations |

## Rules

- `radio` and below know nothing of aircraft; `atc` knows nothing of samples. They meet in `core`.
- Nothing that handles live data may wait for a client, the disk or the internet. Queues are bounded and drop.
- Distances for ATC logic are from the airport. `Aircraft.Distance` is from the antenna, which stands elsewhere.
- Interface colours: green active, cyan set by crew, amber caution, red warning, magenta predicted.
- Never hide missing samples: whoever passes samples on must pass on gaps too (`gap` of a tap).
- Unknown is `nil`, never zero. Every value has a receive time.
- Receive only. No transmit code; bias tee is off by default; never turn it on without the user.
- Radios page: every element has one place. Top is where (frequencies), right is which radio, its signal and the sound, middle is what (receiver, view). A choice in one updates the others; background events never switch the view.
- Do not copy code from GPL projects. Credit ideas in a comment and in CREDITS.md.
- Speed: every loop in assembly has a plain Go twin and a test that compares them. Changes to the signal path are checked with `REPLAY=dir OUT=dir go test -run TestReplay -v ./internal/radio` on raw recordings, before and after: same channels open, sound the same to 1 bit of 16. Format in `replay_test.go`.
- Interface: draw through `frames` or `soon` in `util.js`, never with an endless `requestAnimationFrame`. They keep one beat and stop when the view is hidden. What stands still on the map belongs in `ground` (set `map.stale` when it changes). Bars that move often use `transform`, without a transition: `width` lays out the whole page at every picture.
- No runtime dependencies on other programs, CDNs or config files.
- Never return an API key from the API, print it or log it. `configs/config.toml` is from the old version and holds real keys.
- Do not spend the user's OpenAI credit for testing: use a stand-in server, as the tests do.
- API changes go into docs/radio_api.md, visible ones into CHANGELOG.md.
- Never show as received what is not. Everything under Signal is measured on the selected radio, now; a database only names frequencies. Old values disappear when the data stops, and a decoder that is not sure says so. `internal/radio/ghost.go` keeps mixing products from looking like transmissions.
- Satellites: read only what is meant for everyone, or aircraft data as with VDL2. Not private ship messages, pagers, telephone calls or what identifies subscribers.
- This repository is public. Never commit where an antenna stands: no coordinates, no distance or bearing from an airport or beacon, not in tests, comments, commit messages or pictures. Take screenshots (`docs/images`) with the station position set to the airport, without a VOR radial, the Iridium sky plot or the Setup page, then restore it.
