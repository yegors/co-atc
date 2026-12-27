# co-atc

A self-contained station for watching and listening to the airspace around an airport. Plug in one or more software-defined radios, start one program, open a browser.

![Airspace view](docs/airspace.png)

- **Aircraft:** its own ADS-B and Mode S receiver, with tracks, flight phases, runways in use, take-offs, landings and go-arounds.
- **Radio:** any number of AM and FM channels at once from each radio, live in the browser. Every transmission is logged and can be replayed for as long as it stays in memory.
- **Transcription (optional):** through OpenAI or any compatible local server. Only speech is sent. Aircraft named in the text are linked to the map.
- **Assistant (optional):** ask about the traffic by text or voice.
- **Scope:** target table with phase filters, arrival sequence with spacing, cockpit instruments for the selected aircraft, predicted path, conflict warnings, measuring, winds measured by aircraft, and replay of the last 7 days. FAA charts, satellite, rain radar and airspace as layers. Press `?` for the keys.
- **Clear voices:** several radios that hear the same channel are added up in phase. Automatic squelch, noise reduction and levelling. Radios with the job Airband place themselves to cover the most channels; set one to Free to take it anywhere it can tune.
- **Airband console:** one row for each channel with signal, last call and a timeline of who spoke when, coloured by transmitter.
- **Datalink:** VDL mode 2 and ACARS with their meaning: controller messages (CPDLC), positions, flight progress, engine and maintenance reports, crew messages. Raw text always beside it.
- **ADS-B:** the raw 1090 MHz feed with decoded values, reception per aircraft, and any message opened down to its pulses and bits.
- **Radios page:** a frequency bar from 1.8 MHz to 6 GHz shows where every radio is. Pick a radio, and its spectrum, waterfall and controls fill the middle, with the matching view below: airband, datalink or ADS-B. The right column shows the signal (meter, spectra, RDS, VOR radial) and the sound: who is speaking, what is monitored, volume. Every border can be dragged.

![Airband](docs/radios.png)
![Raw 1090 MHz messages](docs/message.png)
![Datalink](docs/texts.png)

- **For other programs:** raw samples with exact start times and no hidden gaps, recordings, winds aloft, audio, spectrum, aircraft and events over the LAN, plus rtl_tcp and Beast. See [docs/radio_api.md](docs/radio_api.md).

It needs no other software: no readsb, rtl_airband, SoapySDR, ffmpeg or web server.

> **Only for a trusted local network.** There is no login. Do not expose it to the internet.

## Radios

| Radio | State |
|---|---|
| HackRF One, Airspy R2 | in daily use |
| RTL-SDR with R820T/R860 tuner | in daily use for ADS-B |
| RTL-SDR Blog V4 (R828D) | from 500 kHz, HF included; written from the maker's driver, not yet tried on the hardware |

Receive only: there is no code that transmits, and antenna power (bias tee) is always off. Linux only, because it talks to the kernel's USB interface directly.

## Run

Needs Go 1.23 or later to build.

```bash
go build -o bin/co-atc ./cmd/co-atc
./bin/co-atc                # http://localhost:8000, https on 8443
```

1. **Setup:** enter the airport's ICAO code.
2. **Radios:** turn on the radio with the 1090 MHz antenna and give it the job ADS-B. Aircraft appear within seconds.
3. **Radios:** give the others the job Airband and add channels. They tune themselves.

The user running it needs access to the USB devices, normally through a udev rule. [deploy/co-atc.service](deploy/co-atc.service) is an example systemd unit.

| Option | Default | |
|---|---|---|
| `-listen` | `:8000` | web and API |
| `-listen-tls` | `:8443` | the same over HTTPS with a self-made certificate; browsers require it for the microphone |
| `-data` | `data` | database directory |
| `-debug` | off | more logging |

Everything else is set in the browser and applies at once.

## Without a 1090 MHz radio

Under Setup, Aircraft reception, co-atc can use aircraft data from [adsb.lol](https://adsb.lol). It is slower, and is only used while no radio receives aircraft.

## Storage

Settings are in `data/co-atc.db`, history in `data/history.db`. History is kept for 7 days. Sound is never written to disk. Received 1090 MHz messages are kept for 24 hours in `data/messages` (0.2 to 0.5 GB). Raw recordings, made only on request, are in `data/recordings`.

## Development

```bash
go vet ./... && go test ./...
go run ./cmd/sdrtest -id airspy -freq 98          # test one radio (turn it off in co-atc first)
go run ./cmd/modestest -aircraft recording.cu8    # decode a 2.4 MS/s recording at 1090 MHz
./scripts/download_assets.sh                      # refresh the reference data
```

[CLAUDE.md](CLAUDE.md) explains how the code is organised. [CREDITS.md](CREDITS.md) lists the projects and data this builds on. MIT license.
