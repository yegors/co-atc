# co-atc overhaul plan

Started 2026-12-26, revision 2. The rewrite is in use; section 11 has the progress, the measurements and what is still missing.

## 1. Decisions

| Topic | Decision |
|---|---|
| Licence | MIT. All radio code is our own. Other projects are read for techniques and pitfalls, never copied, and credited in comments |
| Legacy | None carried over: no old API, config file, stream ports or database format |
| Radios | Any radio can be tuned to anything it supports, from the UI or API |
| Audio | co-atc plays whatever is tuned. No configured stream URLs |
| Settings | One store in the database, edited in the UI |
| Access | Open on the LAN. LAN security is out of scope |
| History | 7 days, with far fewer disk writes |
| Raw IQ | Any LAN program can stream samples from any radio, whole window or a slice |
| Development | This machine is the dev instance. New versions run in place; outages are fine |
| Cloud ADS-B and audio | Supported for people without radios, as a secondary mode |

## 2. Architecture

One Go program, one service, one database, one web UI built in.

```
 SOURCES                  RADIO                         CORE                 ATC
 RTL-SDR ┐            ┌ ADS-B decoder ──────┐     ┌ live state ┐     ┌ phases, runways, alerts
 HackRF  ├ device ────┼ voice receivers ────┼────▶│ event bus  │────▶│ transcription
 Airspy  ┘ manager    └ spectrum, recorder ─┘     └─────┬──────┘     └ voice assistant
 recording file ▲                                       │
                └──── settings store ◀──── UI/API ◀─────┴────▶ history (batched)
 cloud / network feeds (secondary) ─────────────────────▲
```

Rules that keep it clean:

- `radio` knows nothing about aircraft phases, AI or the UI. `atc` knows nothing about USB or samples. They meet only at the event bus.
- Live data never waits for the database, a browser or the internet.
- Every consumer has its own bounded queue. A slow one loses old data and never delays others.
- Every value has a receive time and a source. "Unknown" is never stored as zero.

*Change from revision 1:* I proposed two services. One is simpler and suits shared settings and tight integration. The cost is that restarting co-atc pauses reception for a few seconds.

### Packages

| Package | Job |
|---|---|
| `usb`, `sdr/{rtlsdr,hackrf,airspy,file}` | Linux USB access and one driver per radio. No C libraries, no transmit code |
| `dsp` | FFT, channelizer, filters, AM/FM detection, squelch, gain control |
| `radio` | Device manager, receivers, spectrum, recorder |
| `modes` | ADS-B demodulation, message and position decoding |
| `core` | Live state, event bus, settings |
| `history` | Batched storage and retention |
| `atc` | Flight phases, runways, prediction, alerts, clearances |
| `speech`, `assistant` | Transcription and voice chat |
| `cloud` | Optional internet sources |
| `api`, `web` | LAN API and UI |

From today's code, flight-phase rules, runway tracking, reference data, weather, the map modules and the visual design are worth porting. Each is reviewed and tested on the way in.

## 3. Radio stack

### Tuning any radio

The key idea: **a receiver is separate from a radio.**

- A **receiver** is something you want to hear or decode: "132.8 AM, Arrivals" or "ADS-B".
- A **radio** covers a window of spectrum at a time: about 2.4 MHz (RTL-SDR), 10 MHz (Airspy), 18 MHz (HackRF).
- The device manager assigns each receiver to a radio whose window contains it. Any number can share one radio.

What happens when you tune:

| Action | Result |
|---|---|
| Frequency is inside a radio's current window | Plays at once; nothing else changes |
| Frequency is outside every window | Choose a radio, or let co-atc use an idle one |
| That radio is doing a job | It retunes, and the UI shows which receivers went off air |
| Finished | One click restores the saved profile; an automatic return timer is optional |

Profiles save a complete setup, such as "Pearson normal" or "Airspy on airband". If a radio disappears, its receivers move to another radio where frequency range and window allow.

The software will not restrict tuning, but the hardware does. The antennas and the FM filter and amplifier on the HackRF favour particular bands, so the UI shows each radio's antenna chain as a note.

### Voice

- FFT channelizer, about 8 kHz filter per channel, AM detection, automatic gain and noise-based squelch. Narrow FM as an option when tuning around.
- In simulation a proper filter gives 8-13 dB better audio than `rtl_airband` at its current settings, which uses only 46% of the samples. Not yet confirmed on air.
- Every receiver stays separate, with its own audio, meters and squelch state. "Tower" is a group of receivers, not a fixed mix.
- Transcription gets only speech, labelled with the exact frequency and start time.

### ADS-B

- Demodulator at 2.4 MS/s for the RTL-SDR and higher rates for the Airspy, with error repair and position decoding.
- The hardest part of the project: `readsb` has years of tuning behind it.

### Control panel

- **Radios:** tune, rate, gains, profile, antenna note, USB health, dropped samples, clipping.
- **Spectrum and waterfall:** any radio. Click to listen, drag to retune, save as a receiver.
- **Receivers:** signal, noise and squelch meters, last heard, volume, squelch, group.
- **ADS-B:** message rate, signal levels, range by direction, message inspector.
- **Debugging:** record and replay samples, sweep a band, compare gain settings, history charts.

Bias tee is available but off by default and asks first, because it puts voltage on the antenna line.

## 4. Settings store

- All settings live in the database: station, radios, profiles, receivers, groups, squelch, transcription, AI, map, cloud sources.
- Changes are validated and applied live, without a restart. Previous values are kept so a change can be undone.
- First start: detect radios, ask for the airport, and suggest receivers from the airport frequency data already in the repo.
- Export and import as one file for backup. API keys are never returned by the API and are left out of exports.
- `config.toml` goes away. A one-time import brings over the current settings.
- Only the listen address, data folder and log level stay as command-line options.

## 5. Disk writes

**251 GB/day is write traffic, not stored history.** The file held 247 MB after about an hour. Each aircraft gets its own transaction every second, touching a roughly 60-column row with its raw JSON plus seven indexes, and SQLite rewrites whole 4 KB pages in its log and then again in the database.

I replayed 32 minutes of real traffic (about 81,000 rows, 147 aircraft) through different designs:

| Design | Written per day | Size for 7 days |
|---|---|---|
| Today's | 218 GB | 38 GB |
| Same data, one transaction per second | 115 GB | 38 GB |
| **Track points only when needed, written every 10 s** | **0.8 GB** | **0.13 GB** |
| Same, written every 60 s | 0.2 GB | 0.13 GB |

- **A point is kept** when the aircraft is more than 50 m or 100 ft from where its last kept point predicts, or after 30 s.
- **Accuracy:** the stored track is within 14 m of the received positions in the median and 109 m at the 99th percentile. The worst single case was 594 m.
- **32% of position rows today are old positions stamped as new.** The new design drops them.
- **Recommendation: every 10 s**, so a crash loses at most about 10 s of history. This is about 280 times less writing than the replay of today's design.
- The full-rate track of each current aircraft stays in memory, so the live map loses nothing.
- Phase changes, transcripts, clearances and per-minute reception statistics are stored too. They are small but not in the figures above, so the target is **under 2 GB/day**.
- One database. Expired rows are deleted hourly in small steps, replacing the daily files whose cleanup leaves large leftovers.

These are daily rates scaled from evening traffic. The measurement counts bytes sent to files, not the SSD's internal wear.

## 6. LAN API

| Need | Interface | Latency target, inside co-atc |
|---|---|---|
| Live aircraft, receivers, transcripts, alerts, health | WebSocket `/api/live`: subscribe by topic; snapshot, then changes | under 50 ms |
| State, history, settings, tuning | REST `/api/...`, described with OpenAPI | n/a |
| Audio of any receiver or group | WebSocket PCM; HTTP WAV for VLC and scripts | under 100 ms, plus the player's buffer |
| Spectrum | Binary WebSocket, 10-20 frames/s | under 150 ms |
| Samples from part of a radio's window | Binary WebSocket | best effort |
| ADS-B for other tools | Beast on TCP 30005 | under 20 ms |
| Metrics | Prometheus `/metrics` | n/a |

- Today ADS-B waits on two unsynchronised one-second loops: about 1 s on average.
- Audio is PCM: 32 kB/s per open receiver at 16 kHz, and nothing during silence.
- `zerochan` will need a small update; it uses today's aircraft and weather endpoints.

## 7. Cloud mode (secondary)

- Aircraft from an internet ADS-B service or a networked receiver; audio from an internet stream the user supplies.
- Off by default. Used when there is no local radio for that job, or when switched on explicitly.
- Always labelled in the UI, and never merged silently with local data.
- Implemented as adapters onto the same event bus. No radio or ATC code has special cases for it, and panel features that need a radio are hidden.
- Slower updates and gaps are accepted. Providers' terms and limits apply.

## 8. Dependencies after the overhaul

| Removed | Kept |
|---|---|
| `readsb`, `rtl_airband`, SRT, SoapySDR, librtlsdr, libhackrf, libairspy, `tar1090`, `graphs1090`, `lighttpd`, ffmpeg, all CDN assets, `config.toml` | A few Go libraries compiled in (SQLite, WebSocket). OpenAI, weather and map tiles, all optional at startup |

### Credits

- Each file that uses an idea from elsewhere says so in a comment: project, link, what we learned, and that the code is our own. `CREDITS.md` collects them.
- GPL projects (`readsb`, `rtl_airband`, `librtlsdr`, `stream1090`): study behaviour and techniques, then write our own version from notes and public specifications. No line-by-line translation.
- `libhackrf` and `libairspy` are BSD-style and [GopherTrunk](https://github.com/MattCheramie/GopherTrunk) is Apache-2.0, so they are easier references. Same no-copy rule.

## 9. Build order

New versions run in place on this machine, so each step can be tried at once.

| Phase | Work | Done when |
|---|---|---|
| **1. Core** | Settings, event bus, live state, history, live API, networked ADS-B input | Fed from today's `readsb`, it tracks the same aircraft; under 2 GB/day; a stalled client delays nobody |
| **2. Radios** | USB layer, three drivers, device manager, recorder, spectrum, control panel | Airspy runs 24 h without loss; every radio can be tuned; unplugging recovers |
| **3. Voice** | Channelizer, squelch, receivers, live audio, transcription | On the same recordings, no missed transmissions and audio at least as good as `rtl_airband` |
| **4. ADS-B** | Demodulator and decoder | On the same recordings, at least 98% of `readsb`'s messages and positions, and no more bad positions |
| **5. ATC and UI** | Port phases, alerts, assistant, map; rebuild the frontend with no CDNs | Everything you use today works |
| **6. Switch** | Turn the old services off but leave them installed | 7 days live without faults, then remove them |
| **7. Cloud mode** | Internet aircraft and audio sources | co-atc is useful with no radio attached |

- **Testing:** recordings give old and new programs identical input. Interrupting reception to make them is fine.
- **Tests come with the code.** Today there are two test files in total.
- **Known bugs become tests:** a missing altitude treated as ground, squawk changes not shown, forecasts wrong through north, transcription dying after a gap, frozen data shown as live, clearance alerts never appearing.

**Time.** I would guess 250,000-400,000 tokens of code and tests, or about 30-50 minutes of pure writing for me. Testing, debugging and rework come on top and will probably exceed that. The 24-hour and 7-day live runs and your reviews set the calendar.

## 10. Risks

| Risk | Response |
|---|---|
| ADS-B reception worse than `readsb` | Phase 4 test. Until it passes, `readsb` can feed the networked input |
| Go drops samples under load | An unoptimized test handled 18 MS/s and 16 channels on 69% of one core of 16. Reuse buffers; verify with 24 h runs |
| Unproven USB drivers | Airspy first, as the spare. Drivers sit behind one interface |
| 1090 dongle dropouts, full USB bus 1 | Software reports and recovers. The hardware cause is still unproven |
| Simulated audio gain smaller on air | Compared on recordings in phase 3 |

Sources: [readsb](https://github.com/wiedehopf/readsb), [stream1090](https://github.com/mgrone/stream1090), [rs1090](https://github.com/xoolive/rs1090), [GopherTrunk](https://github.com/MattCheramie/GopherTrunk), [OpenAI pricing](https://developers.openai.com/api/docs/pricing).

## 11. Progress

**2026-12-26: radio stack running** (phase 2, and most of 3)

- Own USB layer and drivers for all three radios, no C. Measured: Airspy 10.00 MS/s, HackRF 18.00 MS/s alone, RTL-SDR 2.39 MS/s in a short test; no samples lost in the computer.
- Channelizer, AM/FM receivers, squelch, carrier tracking, spectrum, control panel, settings store, raw IQ over HTTP and rtl_tcp, reservations. API: `docs/radio_api.md`.
- 16 airband channels plus the Airspy at full rate use about 0.8 of one core in total.

Learned on the way:

- The HackRF silently loses 1.2% of samples at 18 MS/s when the 1090 dongle shares its USB bus. 17.28 MS/s looked clean (it was not, see 2026-12-27). Such losses are now measured and shown.
- The HackRF's clock is about 22.5 ppm off, 3 kHz at airband. That is corrected per radio, and each AM transmission is tracked.

**2026-12-26, later: whole system running, old program removed from the branch**

- **ADS-B:** on a 50 s recording, 15,148 messages against `readsb`'s 15,160, and 3% more of the DF17 position and identity messages. Positions, altitudes and codes agree aircraft by aircraft.
- **Added:** live picture, phases, runways in use, events, history, transmission log with replay, transcription, assistant, weather, internet fallback for aircraft, HTTPS, new interface with its own map renderer.
- **Services** `readsb`, `tar1090`, `graphs1090`, `rtl-airband` are off and disabled, still installed.
- The CARTO map used before now demands an API key, so the map uses OpenFreeMap.

**Not carried over from the old version:** simulated aircraft; AI extraction of clearances and the alerts built on it (it was switched off in the settings).

**2026-12-26, night: interface redone after review**

- **Airspace** is a controller's scope again: charts and weather layers, navaids, airports, data blocks, phase filters and keys of the old version, plus sequence, instruments, conflict warnings, measuring, winds aloft and replay.
- **Radios** is a receiver console. Each radio keeps its own dial, mode, filter, squelch and step. New modes: USB, LSB, CW; FM broadcast in 48 kHz.
- **Fixed:** the ATC logic measured from the antenna instead of the airport, so many take-offs were missed; landings concluded and then seen were told twice.

**2026-12-27: requests from the True Horizon project**

- IQ streams that admit their gaps, with start times; recordings; 24 h of raw messages; ages and quality of aircraft values; navaid outages; winds aloft.
- **Measured:** blocks from all three radios arrive within 0.3 ms of a steady clock, which gives start times to about 0.5 ms relative, and reveals samples the HackRF skips at 18 and 20 MS/s. At 17.28 none showed up in this measurement, which turned out to be wrong: see the next entry.
- **HackRF gain**, against LNA 40 / VGA 34: 10 and 20 dB less gives the same signal-to-noise on steady signals within 1 dB; 30 dB less costs about 1 dB.
- **Not seen on the air here:** TIS-B and ADS-R; those are covered by tests only.

**2026-12-27, later: better reception, decoded signals, new radio room**

- **The HackRF was losing samples unnoticed** above 16.4 MS/s, 16 or 32 at a time. First blamed on its firmware; the firmware's own overrun counter showed the cause to be USB: it shares bus 1 with the 1090 dongle. Measured on 2026-12-27:

  | | 16.384 MS/s | 18 MS/s | 20 MS/s |
  |---|---|---|---|
  | With the 1090 dongle on the same bus | clean | loses samples | loses 11%, 2,100 overruns/s, a steady carrier 43 instead of 72 dB above its noise |
  | HackRF alone | clean | clean | loses 0.4%, 350 overruns/s |

  Both rates are offered, with a warning. The overrun counter is shown under Status. Clock correction is 24.1 ppm, measured against the Airspy.
- **Voice:** AM detection locked to the carrier, both antennas added in phase, automatic squelch, noise reduction and levelling. Seen live: 19.6 and 22.5 dB on single antennas, 24.0 dB together.
- **Airband lock** (was called autopilot) places radios where they are most useful together, learns per channel which one hears better, and turns the gain down on overload. Tuning by hand or a reservation overrides it.
- **Decoded:** aircraft texts (VDL mode 2, 14 channels; 19 of the 20 transmissions in the test recording), FM station names and songs (RDS, six stations), bit-by-bit explanations of Mode S messages.
- **Beacons (VOR, ILS)** are read correctly in synthetic tests. For real beacons see the last entry.
- **Speakers** are told apart by how far their transmitter is off frequency. That is a strong hint, not proof of identity.
- **Interface:** Radios is one ribbon of the spectrum with a view for each kind of signal. Exploring borrows a radio by reservation and returns it.

**Not done:** runs of 24 hours and 7 days; recovery from unplugging a radio; comparison with `rtl_airband` on the same recording; the assistant against the real OpenAI service; internet audio streams; Prometheus metrics and an OpenAPI description.

**2026-12-27, Radios page rebuilt after feedback:**

- Standard names instead of explanations; those are only in tooltips. One continuous spectrum from 1 MHz to 6 GHz instead of named places.
- Radios are *locked to the airband* or *unlocked*. Unlocking asks first; an unlocked radio stays where it is tuned. The borrow-and-return scheme of the page is gone; reservations remain for programs.
- Fixed rows and heights: nothing moves when somebody starts or stops speaking.
- Fixed: a finished transmission kept showing as live; the receiver's sound played on, unlisted, after leaving the page and while everything was muted; a playing VFO kept a locked radio off the airband; radios moved back and forth for small gains.
- ACARS messages are read for their meaning (`internal/acars`), joined from blocks and kept for 7 days.

**2026-12-27, night: Radios page redesigned, every channel around Toronto**

- **Layout:** frequency bar on top, radios on the right, receiver in the middle and one view below. One radio is always selected; band buttons, windows, radio list, tabs and dial all follow it. Tried with five simulated radios.
- **One set of controls:** on a saved channel the receiver edits and monitors that channel, elsewhere the VFO. The sound follows the dial.
- **Jobs** replace the padlock: Airband, ADS-B, Free. If no free radio reaches a frequency, a dialog lists the radios and what each would give up.
- **Channels:** 16 became 130, from published lists compared with a passive scan. New ones are `minor`: they do not move radios, are not transcribed, and ATIS is not logged.
- **Processor:** channels of one radio are spread over several cores in groups of 24. With 117 channels the HackRF's thread went from 75% to 56% of a core.
- **HackRF:** 18 and 20 MS/s are offered, see the USB measurements above. A new sample rate no longer takes a radio off the airband.
- **Signal and sound:** the Signal tab is gone. Meter, channel and audio spectra, RDS, VOR and ADS-B figures sit in the right column above the sound, which shows who speaks, a level trace of the output, a list of everything monitored with volume, solo and hold, and a master mute that keeps them.
- **Monitoring:** jumping to another channel, band or radio never stops what is heard; only tuning (steps, seek, the spectrum) takes the sound along. Unsaved frequencies also play on while the map is open.
- **USB:** each radio now has its own USB controller. There the HackRF is clean at 20 MS/s (no overruns in 20 s and 55 s runs, load 0.73) and covers 129 of the 130 channels alone. The 1090 dongle failed on a USB-C hub and works directly on the computer.
- **One radio for the whole airband:** at 20 MS/s the HackRF loses only about 2 dB 9.45 MHz off centre, so 95% of its window is used now (was 93%). At 127.63 MHz it holds 129 of 130 channels and all of VDL2. Only data channels that carry texts here (136.650, 136.800, 136.975) count when radios are placed; before, 14 mostly silent ones could push out Tower South.
- **VOR/ILS:** two weak VORs and no localizer on either antenna, so no radio is kept there.

**2026-12-27, late: RTL-SDR Blog V4 and a real VOR**

- **RTL-SDR Blog V4:** works at VHF. Shortwave through its converter is not tried yet.
- **VOR:** a real beacon, weakly heard, now gives a bearing within a few degrees of the true one. The two sides of its reference tone disagreed by 12 degrees, so they are read apart. If a second bearing fits nearly as well, a reflection is likely and none is shown.
- **Several antennas** help against reflections: each has its own false bearings, but they share the true one. Not built in yet.
- **Documentation** rewritten for the public, with files for contributors and a udev rule.
