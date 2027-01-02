# LAN API

For any program on the local network. Base address: `http://localhost:8000`, or the name or address of the computer that runs co-atc. No login: see [SECURITY.md](../SECURITY.md). Panel: open the base address in a browser.

Listening and streaming never disturb anyone. **Retuning a radio does**: receivers outside its new window go off air. So reserve it first.

## Raw IQ

An endless HTTP response. Stop by closing the connection.

```bash
# Everything the radio sees
curl -sN 'http://localhost:8000/api/iq?radio=airspy&format=cs16' | my_decoder

# Only a slice, from whichever radio covers it: 48 kS/s around 128.8 MHz
curl -sN 'http://localhost:8000/api/iq?freq=128.8e6&rate=48000&format=cf32' > slice.cf32
```

| Parameter | Meaning |
|---|---|
| `radio` | `airspy`, `hackrf`, `rtlsdr`, or a full id, which is required if there are several of a kind (such as `rtlsdr-1090`; `/api/radios` lists them). Optional if `freq` is given |
| `freq` | Centre in Hz (`1090e6` works). Default: the radio's centre |
| `rate` | Samples/s, a multiple of 1000 with no prime factors above 5 once divided by 500. Default: the radio's full rate |
| `format` | `cs16` (default), `cs8`, `cu8`, `cf32`; interleaved I/Q, little-endian |
| `seconds` | End after this much signal (counted in samples). Default: never |
| `strict` | `1`: end at the first missing sample |
| `scale` | Multiply samples by this, or `auto`. Default 1 |

- Response headers give the truth: `X-Center-Freq`, `X-Sample-Rate`, `X-Format`, `X-Radio`, `X-Scale`, `X-Start-Time`, `X-Start-Accuracy`.
- **8-bit slices of quiet signals need `scale=auto`.** A narrow slice holds little of the radio's power, often less than one step of `cu8` or `cs8`: every byte is then 128 or 0. `auto` looks at the signal for 50 ms and picks a power of two that lifts the noise to a few steps, with about 30 dB of room above. Divide by `X-Scale` to compare levels. `cs16` and `cf32` do not need it.

### Missing samples

A sample goes missing when the client is too slow, when this computer is too busy, or when the radio skips it, which radios do without telling. The last kind is found by comparing the number of samples with the clock. Losses under 0.5 ms cannot be told from delays.

- **`strict=1`** ends the stream there. With `seconds`, the length is announced in `Content-Length`, so an early end is an error in any client (curl: exit code 18), and a complete file has no known loss. The last piece arrives 1.5 s late, because the check needs that long.
- Without `Content-Length`, trailers follow the data (curl shows them with `-D-`): `X-End` (why it ended), `X-Samples`, `X-Good-Samples` (before the first gap), `X-Lost-Samples`.
- A skip inside the radio is noticed 1 to 1.5 s later. In an endless strict stream, keep only `X-Good-Samples`; that count errs up to 0.25 s on the early side.
- `/api/radios` counts `lost_samples` (this computer) and `skipped_samples` (the radio) in `health`.

### Time

`X-Start-Time` is the UTC time at which the first sample was at the antenna. Sample n was taken n / `X-Sample-Rate` seconds later. The filter delay of slices is accounted for.

- `X-Start-Accuracy` is the worst case in seconds against UTC: the kernel's own bound for the computer's clock, plus 2 ms for USB. It grows to about 1 s between updates from the time server. The real error is usually far smaller: 3 to 9 ms against five time servers on 2026-12-26. `unknown` means the clock is not synchronised.
- Between streams from this machine the clock error cancels. The same aircraft messages through the Airspy and the RTL-SDR agreed within 0.45 ms.
- Over long streams the radio's own clock drifts: 20 ppm is 1.2 ms per minute.

### Notes

- About 80% of a slice's rate is flat; the edges roll off.
- A radio receives across its whole sample rate: 10 MS/s is 10 MHz. Toward the edges its filters weaken signals, and strong ones from just outside may appear mirrored. `caps.usable` is the clean share in the middle; co-atc prefers it when it has a choice.
- A client that reads too slowly loses samples; nobody else is affected. Full Airspy `cs16` needs 320 Mbit/s, full HackRF `cs8` about 280 Mbit/s, so prefer a slice.
- If the radio is retuned away from a slice, the stream pauses and closes after 30 s. A full-rate stream keeps going at the new frequency, so watch `/api/radios` or hold a reservation.

**rtl_tcp** works with GQRX, SDR++ and GNU Radio: each radio can have a port of its own, `tcp_port` in `/api/radios`; 0 is off. Each client tunes on its own inside the radio's window. Tuning outside it moves the radio. Gain commands are ignored.

## Recordings on this machine

For anything the network is too slow for. Files stay until deleted.

```bash
curl -X POST http://localhost:8000/api/recordings -d '{"radio":"airspy","seconds":60,"strict":true}'
curl http://localhost:8000/api/recordings                      # all, with space used
curl -OJ http://localhost:8000/api/recordings/ID/data          # samples; -C - resumes
curl http://localhost:8000/api/recordings/ID > ID.json         # description
curl -X POST http://localhost:8000/api/recordings/ID/stop      # end early, keep
curl -X DELETE http://localhost:8000/api/recordings/ID         # stops it if running
```

- The request takes the parameters of `/api/iq` as JSON; `seconds` is required.
- The description, also saved as `ID.json` beside the samples in `data/recordings`, holds start time and accuracy, centre, rate, format, scale, gains, ppm, antenna and what is in its line, lost samples, each gap with its place and cause, and changes to the radio's tuning or gain meanwhile.
- `state`: `recording`, `complete`, `stopped`, `gap` (strict; the file ends before the gap), `interrupted` (co-atc was killed), `failed`.
- A recording that would not fit is refused. The limit for all is 50 GB, `max_gb` under `/api/settings/recordings`; 10 GB of disk always stay free. A full Airspy window is 2.4 GB per minute.
- Reserve the radio if nobody may retune it meanwhile.

## Tune a radio

```bash
curl -X POST http://localhost:8000/api/radios/airspy/reservation -d '{"who":"weather-sat","minutes":30}'
curl -X PATCH http://localhost:8000/api/radios/airspy -d '{"who":"weather-sat","freq":137500000,"rate":2500000}'
curl -X DELETE http://localhost:8000/api/radios/airspy/reservation -d '{"who":"weather-sat"}'   # when done; or ?who=
```

- While reserved, only the same `who` can retune or release it; others get status 409. When it ends, the radio returns to its previous settings.
- `PATCH` accepts `enabled`, `freq`, `rate`, `gains` (`{"lna":8}`), `ppm`, `label`, `antenna`, `chain`, `notes`, `bias_tee`, `tcp_port`, and `vfo`: `{freq, mode, width, squelch, step}`, the dial the web console remembers for this radio. Setting `vfo` changes nothing on the radio itself.
- `auto`: true means locked to the airband. co-atc then chooses the frequency so that all locked radios together cover the most channels. Setting `freq` unlocks the radio, unless `"auto":true` is in the same request; it then stays where it is put, also after a restart, until `{"auto":true}`. A reserved radio is never moved.
- `stay`: with `auto`, holds a locked radio on its frequency; co-atc places the other locked radios around it. To choose the frequency: `{"freq":127525000,"auto":true,"stay":true}`. Unlocking ends it.
- `health.broadcasts` lists medium wave stations that overload the amplifier: `khz`, `copies` (dB, the copies of a carrier relative to it), `removed` (their sound is taken out of AM channels before decoding; `/api/iq` and recordings are never altered).
- On overload co-atc lowers the gain of any radio that is neither reserved nor receiving 1090 MHz (`health.gain_cut`, in percent).
- `GET /api/radios` lists each radio's limits (`caps`), settings and health. `missing` above 0 means the USB bus is losing samples. `overruns` is the HackRF's own count, per second, of moments its buffer was full because USB was too slow; each costs 16 samples or more. `caps.alone_rate` is the highest rate that works while other devices share the USB bus.
- `bias_tee`: true puts a direct voltage on the antenna connector, for an amplifier fed through its cable. **Ask the owner first**: it can harm equipment that shorts the line or cannot take it. It is off unless somebody turned it on, is remembered over a restart, and is off while the radio is off. A changed value under a reservation ends with it.
- `antenna` and `chain` (a list, from the antenna to the radio) say what a radio is connected to, by names from `GET /api/gear`: `{name, kind, tag, low, high}`. `kind` is `antenna`, `block` (a filter that stops its range), `pass` (one that lets only its range through), `amp`, `passamp`, `split`, `pad` or `other`. `tag` is a short label. `low` and `high` are in hertz and left out if unknown. All of it was entered by hand, not measured. `PUT /api/gear/{name}` with such an object adds or changes one; with another `name` inside it is renamed and stays where it is connected. `DELETE /api/gear/{name}` removes it, also from the radios.
- `notes` is free text. `model` is what co-atc recognized, `label` the name people gave.
- `DELETE /api/radios/{id}` forgets a radio with its settings, only while it is not plugged in (`connected` is false). It returns as a new one if it is plugged in again.
- There is no transmit function.

## Receivers and audio

- `GET /api/receivers`: all channels with signal, noise, `open`, `last_heard`.
- `POST /api/receivers` `{"name":"Guard","freq":121500000,"mode":"am","squelch":-1,"group":"Tower"}`; also `PUT` and `DELETE /api/receivers/{id}`. Modes: `am`, `nfm`, `wfm`, `usb`, `lsb`, `cw`. `width` is the filter in hertz, 0 for the usual one. `squelch` is in dB above noise; 0 is always open, −1 automatic (recommended for `am`). `clean` is the noise reduction: `off`, `light`, `normal`, `strong`. `radio` ties it to one radio; without it, `am` channels use all radios that hear them, listed in `antennas` with `snr` and `share`. `minor` marks a channel that is heard whenever a radio happens to cover it, but does not pull radios towards it. `nolog` keeps broadcasts that never pause, such as ATIS, out of the log and replay. Add `"temp":true` for one that vanishes when nobody listens.
- `GET /api/audio.wav?rx=1,2` or `?group=Tower`: continuous 16 kHz WAV for VLC, ffmpeg or a transcriber.
- `WS /api/audio`: send `{"listen":[1,2]}`; receive a `uint32` receiver id plus 20 ms of 16-bit PCM, only while someone is speaking. 320 samples (16 kHz), or 960 (48 kHz) in mode `wfm`: rate = samples × 50.

## Aircraft

- `GET /api/aircraft`: everything in range. Missing fields are unknown, not zero. Units: feet, knots, ft/min, nautical miles, degrees (`track` true, `heading` magnetic).
- `GET /api/aircraft/{hex}`: one aircraft with its whole `path`: `[unix seconds, lat, lon, altitude, ground speed]`, and its `phases` so far: `{at, phase, runway}`. `distance` and `bearing` are from the antenna, not the airport.
- `age` in both: seconds since each value was received, by field name; `position` is `lat` and `lon`. Values disappear after 60 s. Position, callsign, squawk and version stay while the aircraft is listed, so check their age. The live WebSocket sends no ages.
- `link`: how the position came. `adsb`; `tisb` or `adsr`, repeated by a ground station; `mode_s`, no position sent; `mlat` or `internet`, only from the internet source. A `hex` starting with `~` is not a real aircraft address.
- `nic`, `nac_p`, `sil`: position integrity, accuracy and integrity level as transmitted. `version`: 0, 1 or 2 of the ADS-B standard; absent until heard, and `nic` is then worked out as for version 0.
- `wind`: `{dir, kt, temp_c, at}`, direction true, measured by this aircraft: track, ground speed, heading and true airspeed received within 5 s of each other, in straight flight. Temperature from Mach and true airspeed, from Mach 0.4 up.
- `GET /api/winds?minutes=30&nm=100`: `aircraft` with a current wind, and `levels`, the profile by pressure altitude (1,000 ft layers, 2,000 ft above 10,000): `dir`, `kt`, `temp_c`, `samples`, `aircraft`, `age_s` of the newest, `spread_kt`, and `dropped` samples that disagreed. One sample per aircraft every 20 s, kept for 2 hours.
- `phase`: `parked`, `taxi`, `takeoff`, `climb`, `departure`, `cruise`, `enroute`, `arrival`, `approach`, `landed`, `new`. `runway` is set when known.
- `GET /api/events?limit=&before=&q=`: take-offs, landings, go-arounds, emergencies. `inferred` means concluded from the path, not received directly.
- `GET /api/status`, `/api/area` (airport, runways, navaids), `/api/weather`, `/api/weather/nearby` (other airports' reports, with position and flight category).
- `/api/area`, navaids: `outages`, from notices: `{notam, part, from, to, estimated, permanent, active, text}`. `part` matters: a VOR-DME with its VOR out may still have its DME. Only notices filed under the home airport are read, so no entry does not prove that a beacon works. `notams_at` says when they were read; without it nothing is known.
- Beast format on TCP port 30005, for programs that expect readsb or dump1090.

### Messages of the last 24 hours

Every message as received, including those of aircraft not shown.

```bash
curl -o encounter.beast 'http://localhost:8000/api/messages?from=2026-12-26T23:10:00Z&to=2026-12-26T23:20:00Z&hex=c08497'
curl 'http://localhost:8000/api/messages?format=jsonl'         # last 10 minutes: at, hex, signal (dBFS), data
```

- Beast has no field for a date. By default its 48-bit time is the UTC time of day as Radarcape receivers send it: upper 18 bits seconds since midnight, lower 30 bits nanoseconds. With `clock=12mhz` it is the usual 12 MHz counter, 0 at `X-Start-Time`.
- The level byte is the amplitude, 255 = full scale. `jsonl` has the finer value, in half dB.
- An export that fails half way breaks the connection rather than looking complete.

## Transmissions

- `GET /api/transmissions?limit=&before=&q=`: who spoke when, on which channel, with `text` and linked `aircraft` if transcribed. `offset` is how far the carrier was off, in hertz: about constant for one transmitter, 0 if unknown. `shape` is the loudness every 0.1 s, base64 bytes. Each entry is one speaker's turn, also when the answer follows at once:
  - `tx`: number of the transmitter on that channel, told apart by its offset. `radio`: which radio received it.
  - `role`: `atc` or `aircraft`, once it is known. `from`, `from_name`: the aircraft that spoke. `to`, `to_name`: the aircraft a controller spoke to (ICAO address and callsign).
  - `how` the aircraft is known: `said` (named in this transmission), `number` (only the flight number was understood, and it fits one aircraft in range), `carrier` (same transmitter as when it gave its callsign), `order` (it was called just before, or is answered). Only the first is certain.
  - `same`: `id` of the transmission on another channel that carried the same words, for channels that are linked.
- `GET /api/transmissions/{id}/audio`: WAV, while `audio` is true (roughly the last 50 minutes of speech).

## Aircraft texts (VDL mode 2 and Inmarsat)

- `link` in the request: `vhf` or `sat` for one way of reception, nothing for both. Entries that came through a satellite have `"link":"sat"`; they have no `length` and `fixed`, are always from ground to aircraft, and `from.id` is the number of the ground station.
- `GET /api/datalink?hex=&limit=&before=&q=&link=`: `{enabled, channels, list}`, newest first, kept for 7 days. `before` takes an `id`, `q` searches the text. Each entry is one transmission: `freq`, `radio`, `snr`, `offset`, `length` (ms), `fixed` (repaired bytes), `symbols` (i, q pairs, 100 = 1.0, up to 300 symbols; not kept over a restart), and `texts` with `title`, `text`, `hex`, `reg`, `flight`, `down` (true: from aircraft to ground), `label`.
- `meaning`: what an ACARS message says. `kind` (`atc`, `position`, `movement`, `weather`, `performance`, `maintenance`, `link`, `company`, `private`), `title`, `summary`, `system`, `facts` (`{name, value, guess}`; `guess` marks fields of unpublished formats, worked out by comparison), `lat`, `lon`, and `open`, the text after decompression.
- Long messages come in blocks. Entries of one message share `group`; the newest has all of the text so far in `full`, and `missing` if a block was lost. `repeat` marks a retransmission.
- Channels are only read while a radio covers 136.65 to 136.975 MHz. Radios locked to the airband do that when they can.

## Satellites

`GET /api/satellite`: what arrives between 1525 and 1627 MHz. co-atc reads whatever service lies in the window of a radio; it never moves one for this. Useful centres at 2.4 MS/s: 1545.7 MHz (aircraft data), 1537.8 (ships), 1626.27 (Iridium), 1575.42 (GPS). Lists stay after a radio left, so look at the times. All but `notices` start empty when co-atc starts.

- `services`: `{kind, radio, since}`, what is being received now: `inmarsat`, `iridium`, `navigation`.
- `carriers`: steady Inmarsat signals now: `freq`, `width`, `snr` (strongest 500 Hz over the noise, dB), `state` (`testing`, `reading`, `lost`, `unknown`), `kind` (`aero`, `ships`, empty if nobody could read it), `baud`, `good` and `bad` checksums, `station`, `texts`. `?symbols=<freq>` adds `symbols` of that one: i, q pairs, 80 = 1.0.
- `aircraft`: those that ground stations talk to: `hex`, `reg`, `type`, `station`, `freq`, `what`, `first`, `last`, `count`, `texts`, `text_at`. Their texts are in `/api/datalink?link=sat`. The aircraft's own transmissions cannot be heard from the ground.
- `notices`: safety broadcasts to ships, newest first, the last 300: `priority`, `service`, `area`, `text`, `whole` (false: parts are missing or still to come). Only whole ones survive a restart. Private messages are not read.
- `iridium`: satellites of the last 30 minutes, from their ring alerts: `number`, `beam`, `snr`, `shift` (Hz), `pos` (where it said it was: `lat`, `lon`, `altitude` in km, and `az`, `el` seen from the antenna), `ground` (middle of the last beam), `track`. `alerts` and `bursts` count what was read and what was noticed.
- `sky`: navigation satellites in the last look, `sky_at`: `prn`, `system` (`GPS`, `SBAS`), `cn0` (dB-Hz), `doppler` (Hz, with the radio's clock error). A look takes 80 ms of signal about every ten seconds.

## Live 1090 MHz messages

`WS /api/messages/live?hex=` sends `{"list":[…]}` four times a second, every Mode S message, oldest first: `id`, `t` (Unix ms), `hex`, `df`, `tc`, `topic`, `v` (decoded values), `rssi` (dBFS), `fix` (repaired bits), `data` (hex), and `lat`, `lon` if it gave a position.

Send `{"open":id}` for one message in detail: `{"detail":{…}}` adds `wave` (strength at 2.4 million values a second, base64 bytes, starting `lead` values before the message) and `parts`: `from`, `bits`, `group`, `name`, `value`, `plain`. The last 16,384 messages can be opened.

## Signals taken apart

`WS /api/decode?kind=…` sends JSON:

| `kind` | Parameters | Sends |
|---|---|---|
| `fm` | `freq` | four times a second: `pi`, `call`, `name`, `text`, `genre`, `stereo`, `mpx` (spectrum of the multiplex, 0 to 80 kHz) |
| `beacon` | `freq` | four times a second: `kind` (`vor`, `ils`), `radial`, `ddm`, `ident`, `ident_age` (seconds), `signal`. No `radial` until it is certain, no `ident` until it was heard twice |
| `level` | `freq`, `radio`, `mode`, `width`, `squelch` | ten times a second: `carrier`, `snr`, `need` (what opens the squelch), `signal`, `noise`, `offset`, `ghost` |

Everything here is measured; nothing comes from a database. `radio=` limits `fm` and `beacon` to one radio; without it, any that covers the frequency is used. Reserve and tune one first if none does.

**Copies.** Strong medium wave stations can mix with airband signals in the first amplifier. Every strong carrier then has weaker copies some hundred kHz to 2 MHz away, on other channels. co-atc recognizes them, does not open the squelch for them, and sets `ghost` in a receiver's status to the frequency of the original.

## History

Kept for 7 days.

- `GET /api/history/tracks?from=&to=&hex=`: tracks by aircraft. Times as unix seconds or RFC 3339; default the last 10 minutes, at most 24 hours per request.
- `GET /api/history/flights?q=&limit=`: visits by callsign, registration, type or address.

## Live events

`WS /api/live` sends JSON `{"type":…, "data":…}`. It starts with a snapshot of everything, and sends a new one if you fell behind.

| Type | When |
|---|---|
| `aircraft` | `{full, changed:[…], gone:[hex…]}`; new positions within 0.1 s. `full` replaces all |
| `event`, `runways` | as they happen |
| `transmission` | when it ends, and again when its text arrives or more is known about who spoke (same `id`) |
| `receiver` | a channel opens or closes |
| `voices` | 10 times a second while anyone speaks: `id`, `loud`, `snr`, `offset`, `antennas`, `since` (when this speaker began), and as far as known `tx`, `role`, `from`, `from_name`, `how` as above |
| `datalink` | an aircraft text was received |
| `receivers`, `radios` | once a second, and `receivers` at once when a channel is added, changed or removed |
| `gear` | the list of equipment was changed |
| `status`, `weather`, `area`, `settings` | on change; `status` every 2 s |

`WS /api/radios/{id}/spectrum`: binary, little-endian, 20 per second. `float64` lowest and highest frequency shown, centre and rate of the radio; `uint32` n; n bins (up to 2048) of the part shown; 512 bins of the whole window. A bin is one byte: dBFS = value/2 - 140. Send `{"lo":118e6,"hi":119e6}` to zoom, zeros for everything. With `?bins=0` n is 0 and only the 512 bins of the whole window come. The finest bin is 500 Hz; for more, take `/api/iq` at a low rate.

## Settings

`GET /api/settings`; `PATCH /api/settings/{station|adsb|datalink|weather|speech|assistant}` with only the fields to change. Applied at once. Keys can be set but are never returned.
