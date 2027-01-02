# Changelog

Notable changes for users. The format follows [Keep a Changelog](https://keepachangelog.com).

## Unreleased

A complete rewrite. co-atc now runs the radios itself and needs no other programs.

### Added

- Own drivers for RTL-SDR (including Blog V4), HackRF One, Airspy R2 and Airspy Mini, shared by the interface and any number of programs.
- Own decoders: ADS-B and Mode S, AM, FM, SSB and CW voice, VDL mode 2 and ACARS with their meaning, RDS, VOR and ILS.
- Radios receive and show their whole sample rate, 10 MHz at 10 MS/s. Automatic placing and choice of radio prefer the clean middle of a window.
- A radio locked to the airband can be held on one frequency (Hold); the others are placed around it.
- All airband channels at once, with a timeline, transmitters told apart, automatic placing of radios, and several antennas added up in phase.
- New interface: radar scope with arrival sequence, instruments, conflict warnings, replay, charts and weather layers; receiver with spectrum and waterfall; views for airband, data link and ADS-B. Works on phones.
- Radio conversations as a chat: the answer of a crew is separated from the call of the controller by the carrier, even without a pause, and transcribed on its own. The log says who spoke, and how that is known.
- The programme of a strong medium wave station that overloads the amplifier no longer sounds under every voice on the airband: co-atc finds the station and takes it out.
- A replay is heard alone: monitored channels are silent until it ends.
- Aircraft that are transmitting are marked on the map, in the list and in their details, while they speak.
- Winds aloft measured by aircraft.
- Satellites, with an L-band antenna: messages from ground stations to aircraft through Inmarsat, safety broadcasts to ships, Iridium satellites passing over, and how well GPS arrives. Signals nobody can read are listed as such.
- Radios that are gone can be removed from the list.
- Radios as cards that open and close on their own. Closed, they show name, model, frequency, range, antenna, what is in the line, and live spectrum, speech and level. Open, every setting at once, with a minute of health and room for notes.
- A list of equipment: antennas, filters, amplifiers and splitters with their frequency ranges. Each radio has a signal path made of it, and says so when it is tuned to where its antenna is poor or a filter blocks.
- LAN API: raw IQ with start times and known gaps, recordings, audio, spectrum, events, 24 hours of raw messages, rtl_tcp and Beast.
- Settings in the browser, applied at once.
- Antenna power (bias tee) for each radio, for an amplifier fed through its cable. Off by default.
- Copies of strong signals, made when medium wave stations mix with them in the first amplifier, are recognized and kept silent instead of being logged as transmissions on other channels.
- The Signal section shows only what the selected radio receives at this moment, measured by the code that opens the squelch.

### Changed

- Transcription works with any server that has an OpenAI-compatible API.
- Linux only.
- Much less work for the processor, on the computer with the radios and in the browser. Processors with AVX2 gain most.
- Live events: the list `receivers` comes once a second instead of four times, and at once when a channel is added, changed or removed. How loud open channels are comes ten times a second in `voices`, as before.

### Removed

- `config.toml`. Settings start fresh and are made in the browser.
- The old API (`/api/v1`) and the SRT audio ports.
- Audio from stream addresses, such as LiveATC, and aircraft data from tar1090 or OpenSky. adsb.lol is the internet source now.
- Simulated aircraft, and AI extraction of clearances.

The last version before the rewrite is commit [`e065800`](https://github.com/yegors/co-atc/tree/e065800).
