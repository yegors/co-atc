<div align="center">

# co-atc

**An air traffic station in one program.**<br>
Plug in software-defined radios, open a browser, and watch, hear and read the airspace around your airport.

[![Go 1.23+](https://img.shields.io/badge/Go-1.23%2B-00ADD8?logo=go&logoColor=white)](go.mod)
[![Platform: Linux](https://img.shields.io/badge/platform-Linux-333?logo=linux&logoColor=white)](#requirements)
[![License: MIT](https://img.shields.io/badge/license-MIT-4fe08a)](LICENSE)

[Features](#features) · [Quick start](#quick-start) · [Hardware](#hardware) · [API](docs/radio_api.md) · [Contributing](CONTRIBUTING.md)

<img src="docs/images/airspace.webp" alt="Radar scope around Toronto Pearson with aircraft, tracks and data blocks, and cockpit instruments for a selected Airbus A330 on approach">

</div>

co-atc drives the radios itself, decodes aircraft positions, voice and data link messages, works out what every flight is doing, and serves it all as a live web interface and an open API.

- **One binary.** No readsb, rtl_airband, SoapySDR, ffmpeg, database server or web server to install.
- **Real signals, not a feed.** Everything on the screen can come from your own antennas. Internet sources are optional extras.
- **One radio, many jobs.** A single HackRF receives the whole airband: 129 voice channels and aircraft data link at the same time.

> [!WARNING]
> co-atc has no login. Run it on a network you trust, and never expose it to the internet. See [SECURITY.md](SECURITY.md).

## Features

### A controller's scope

Tracks coloured by altitude, data blocks, flight phases, runways in use, take-offs, landings and go-arounds, all worked out from what your antenna receives. Select an aircraft for instruments, vertical profile, nearby traffic and its radio calls. Conflict warnings, predicted paths and a ruler are built in.

The **sequence** lists who is on final, how far behind the one ahead, and who comes next. The **log** reads like a chat: every speaker's turn is an entry of its own, with replay and optional transcription, and says whether it was the controller or which aircraft. Whoever transmits right now is marked on the map.

![Satellite map with the arrival sequence on the right and the transcribed radio log of the arrivals channels](docs/images/sequence.webp)

<table>
<tr>
<td width="50%"><img src="docs/images/replay.webp" alt="Replay bar under a map with rain radar and airport weather"><br><b>Replay</b> any moment of the last 7 days, at up to 60 times the speed. Rain radar, airspace and airport weather are layers.</td>
<td width="50%"><img src="docs/images/winds.webp" alt="Table of winds aloft by altitude, measured by aircraft"><br><b>Winds aloft</b>, measured by the aircraft themselves, from the ground to 42,000 ft.</td>
</tr>
<tr>
<td><img src="docs/images/airport.webp" alt="Satellite picture of the airport with two aircraft on final approach and a list of movements"><br><b>Movements:</b> every take-off and landing with its runway. Maps: dark, light, satellite, FAA VFR and IFR charts.</td>
<td><img src="docs/images/phone.webp" alt="The scope, an aircraft and the radio page on a phone"><br><b>On a phone</b> too: the same scope, instruments and radios.</td>
</tr>
</table>

### A receiver for the whole spectrum

The bar on top shows where every radio is, from 1.8 MHz to 6 GHz. Pick a radio to get its spectrum, waterfall and controls. AM, narrow and wide FM, USB, LSB and CW, with automatic squelch and noise reduction. FM stations show their name, song and multiplex; VOR and ILS beacons are identified and measured.

![Waterfall of the FM broadcast band with a station playing, its RDS text and spectra](docs/images/spectrum.webp)

### Every airband channel at once

One row per channel, with a timeline of who spoke when. Each colour is one transmitter, told apart by its tiny frequency error. Listen to any number of channels together, each with its own volume and solo. Radios given the job *Airband* place themselves to cover the most channels, and when several hear the same call, their signals are added up in phase.

![Airband console: spectrum of the whole airband, and a timeline of transmissions per channel](docs/images/airband.webp)

### Aircraft data link, with its meaning

VDL mode 2 and ACARS: position reports, controller messages (CPDLC), arrival estimates, weather requests, engine and maintenance reports. Known formats are translated, guesses are marked as guesses, and the raw text is always beside them.

![List of decoded position reports, with one opened to show waypoints, wind, temperature and raw text](docs/images/datalink.webp)

### ADS-B down to the last bit

The live 1090 MHz feed with decoded values, reception per aircraft, and any message opened into its pulses, bits and fields.

![Live Mode S messages, with one message shown as pulses, bits and named fields](docs/images/adsb.webp)

### Satellites

With an L-band antenna on a cheap dongle: controller messages, weather and airline texts sent to aircraft over the oceans through Inmarsat, safety broadcasts to ships, Iridium satellites passing overhead, and how strongly GPS arrives. co-atc finds the signals by itself, shows what it can read with its checksums, and lists the rest as not identified.

### An API for your own projects

Several programs can share each radio, along with the interface.

```bash
# 48 kS/s of raw samples around 128.8 MHz, from whichever radio covers it
curl -sN 'http://localhost:8000/api/iq?freq=128.8e6&rate=48000&format=cf32' > slice.cf32

curl -s http://localhost:8000/api/aircraft      # everything in range
curl -s http://localhost:8000/api/winds         # wind profile
```

Raw IQ carries exact start times and reports every known gap. There are also recordings, audio, spectrum, events and 24 hours of raw messages, plus **rtl_tcp** for GQRX, SDR++ and GNU Radio, and **Beast** output for programs that expect readsb or dump1090. Full reference: [docs/radio_api.md](docs/radio_api.md).

### Optional AI

- **Transcription** through OpenAI, or any server with a compatible API, including one on your own machine. Only speech is sent.
- **Assistant:** ask about the traffic by text or voice.

Both need a key that you supply. Without one, nothing is sent and everything else works.

## Quick start

### Requirements

- Linux. co-atc talks to the kernel's USB interface directly.
- [Go](https://go.dev/dl/) 1.23 or later, to build.
- At least one [supported radio](#hardware). Without one, aircraft can come from the internet: **Setup → Aircraft reception**.

### Build and run

```bash
git clone https://github.com/yegors/co-atc.git
cd co-atc
go build -o bin/co-atc ./cmd/co-atc

# let users of the plugdev group use the radios (once; then unplug and replug them)
sudo cp deploy/99-co-atc.rules /etc/udev/rules.d/ && sudo udevadm control --reload

./bin/co-atc
```

Open <http://localhost:8000>, then:

1. **Setup:** enter the ICAO code of your airport, such as `CYYZ`.
2. **Radios:** turn on the radio with the 1090 MHz antenna and give it the job **ADS-B**. Aircraft appear within seconds.
3. **Radios:** give the others the job **Airband** and add your channels. They tune themselves.

Press <kbd>?</kbd> on the map for the keyboard shortcuts.

<details>
<summary><b>Command line options</b></summary>

| Option | Default | |
|---|---|---|
| `-listen` | `:8000` | web interface and API |
| `-listen-tls` | `:8443` | the same over HTTPS with a self-made certificate, which browsers require for the microphone |
| `-data` | `data` | directory for settings, history and recordings |
| `-debug` | off | more logging |

Everything else is set in the browser and applies at once.
</details>

<details>
<summary><b>Run as a service</b></summary>

[deploy/co-atc.service](deploy/co-atc.service) is a systemd unit. It expects the program in `/opt/co-atc` and a user `co-atc`:

```bash
sudo useradd --system --groups plugdev co-atc
sudo install -D bin/co-atc /opt/co-atc/co-atc
sudo cp deploy/co-atc.service /etc/systemd/system/
sudo systemctl enable --now co-atc
```
</details>

<details>
<summary><b>What is stored</b></summary>

| What | Where | How long |
|---|---|---|
| Settings, including API keys | `data/co-atc.db` | until changed |
| Tracks, events, data link messages | `data/history.db` | 7 days |
| Raw 1090 MHz messages | `data/messages` | 24 hours, 0.2 to 0.5 GB |
| Raw IQ recordings, only on request | `data/recordings` | until deleted |

Received voice stays in memory, about the last 50 minutes of speech, and is never written to disk.
</details>

## Hardware

| Radio | Good for | Status |
|---|---|---|
| **HackRF One** | the whole airband and data link at once, 20 MHz wide | in daily use |
| **Airspy R2** | airband with better sensitivity, 10 MHz wide | in daily use |
| **RTL-SDR** (R820T, R860) | ADS-B, or a part of the airband | in daily use for ADS-B |
| **RTL-SDR Blog V4** (R828D) | the same, and shortwave | works at VHF; shortwave is untested |

Start with one RTL-SDR and a 1090 MHz antenna for aircraft, and add a second radio for voice. Use as many as you like. A few hard-won tips:

- Give a HackRF at 20 MS/s its own USB controller. Sharing one with another radio costs samples; co-atc counts and shows the losses.
- An FM band-stop filter helps wherever broadcast stations are strong.
- With four radios and 130 channels, expect a load of about two processor cores.

co-atc only receives. It contains no code to transmit, and antenna power (bias tee) is off unless you turn it on for a radio.

## How it works

```mermaid
flowchart LR
  subgraph Radios
    R1[RTL-SDR]
    R2[HackRF]
    R3[Airspy]
  end
  R1 & R2 & R3 --> D["USB drivers<br>and channelizer"]
  D --> V["Voice<br>AM, FM, SSB"]
  D --> A["ADS-B<br>Mode S"]
  D --> L["Data link<br>VDL2, ACARS"]
  V & A & L --> C["Live picture<br>phases, runways, log"]
  C --> H[("History<br>7 days")]
  C --> W["Web interface<br>and API"]
  D -- raw IQ --> W
```

Everything is written in Go, and the interface is plain JavaScript on canvas without a build step. All decoders were written for this project; [CREDITS.md](CREDITS.md) names the projects, papers and data that made them possible. The design, its measurements and what is still missing are in [docs/overhaul_plan.md](docs/overhaul_plan.md).

## Contributing

Reports from other airports, countries and radios are especially useful: most testing so far was at one airport. [CONTRIBUTING.md](CONTRIBUTING.md) explains how to build, test and send changes, and which details to leave out so that you do not publish where your antenna is.

```bash
go vet ./... && go test ./...
```

## Before you rely on it

co-atc is for enthusiasts, learning and experiments. It is **not** certified for anything: never use it for navigation, separation or any other safety purpose. Rules on receiving, recording and sharing radio communications differ between countries; check yours.

## License

[MIT](LICENSE). Built-in data and online sources have their own terms, listed in [CREDITS.md](CREDITS.md).
