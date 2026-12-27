# LAN API

For any program on the LAN, including other Claude sessions. Base address: `http://radio02:8000` (or `http://192.168.1.60:8000`). No login. Panel: open the base address in a browser.

Listening and streaming never disturb anyone. **Retuning a radio does**: receivers outside its new window go off air. So reserve it first.

## Raw IQ

An endless HTTP response. Stop by closing the connection.

```bash
# Everything the radio sees
curl -sN 'http://radio02:8000/api/iq?radio=airspy&format=cs16' | my_decoder

# Only a slice, from whichever radio covers it: 48 kS/s around 128.8 MHz
curl -sN 'http://radio02:8000/api/iq?freq=128.8e6&rate=48000&format=cf32' > slice.cf32
```

| Parameter | Meaning |
|---|---|
| `radio` | `airspy`, `hackrf`, `rtlsdr`, or a full id. Optional if `freq` is given |
| `freq` | Centre in Hz (`1090e6` works). Default: the radio's centre |
| `rate` | Samples/s, a multiple of 1000 with no prime factors above 5 once divided by 500. Default: the radio's full rate |
| `format` | `cs16` (default), `cs8`, `cu8`, `cf32`; interleaved I/Q, little-endian |

- Response headers give the truth: `X-Center-Freq`, `X-Sample-Rate`, `X-Format`, `X-Radio`.
- About 80% of a slice's rate is flat; the edges roll off.
- A client that reads too slowly loses samples; nobody else is affected. Full Airspy `cs16` needs 320 Mbit/s, full HackRF `cs8` about 280 Mbit/s, so prefer a slice.
- If the radio is retuned away from a slice, the stream pauses and closes after 30 s. A full-rate stream keeps going at the new frequency, so watch `/api/radios` or hold a reservation.

**rtl_tcp** works with GQRX, SDR++ and GNU Radio: Airspy on port 1234, HackRF 1235, RTL-SDR 1236. Each client tunes on its own inside the radio's window. Tuning outside it moves the radio. Gain commands are ignored.

## Tune a radio

```bash
curl -X POST http://radio02:8000/api/radios/airspy/reservation -d '{"who":"weather-sat","minutes":30}'
curl -X PATCH http://radio02:8000/api/radios/airspy -d '{"who":"weather-sat","freq":137500000,"rate":2500000}'
curl -X DELETE http://radio02:8000/api/radios/airspy/reservation   # when done
```

- While reserved, only the same `who` can retune; others get status 409. When it ends, the radio returns to its previous settings.
- `PATCH` accepts `enabled`, `freq`, `rate`, `gains` (`{"lna":8}`), `ppm`, `label`, `antenna`, `tcp_port`.
- `GET /api/radios` lists each radio's limits (`caps`), settings and health. `missing` above 0 means the USB bus is losing samples.
- There is no transmit function, and antenna power (bias tee) is always off.

## Receivers and audio

- `GET /api/receivers`: all channels with signal, noise, `open`, `last_heard`.
- `POST /api/receivers` `{"name":"Guard","freq":121500000,"mode":"am","squelch":6,"group":"Tower"}`; also `PUT` and `DELETE /api/receivers/{id}`. Modes: `am`, `nfm`, `wfm`. Add `"temp":true` for one that vanishes when nobody listens.
- `GET /api/audio.wav?rx=1,2` or `?group=Tower`: continuous 16 kHz WAV for VLC, ffmpeg or a transcriber.
- `WS /api/audio`: send `{"listen":[1,2]}`; receive a `uint32` receiver id plus 20 ms of 16-bit PCM, only while someone is speaking.

## Aircraft

- `GET /api/aircraft`: everything in range. Missing fields are unknown, not zero. Units: feet, knots, ft/min, nautical miles, degrees (`track` true, `heading` magnetic).
- `GET /api/aircraft/{hex}`: one aircraft with its whole `path`: `[unix seconds, lat, lon, altitude, ground speed]`.
- `phase`: `parked`, `taxi`, `takeoff`, `climb`, `departure`, `cruise`, `enroute`, `arrival`, `approach`, `landed`, `new`. `runway` is set when known.
- `GET /api/events?limit=&before=&q=`: take-offs, landings, go-arounds, emergencies. `inferred` means concluded from the path, not received directly.
- `GET /api/status`, `/api/area` (airport, runways, navaids), `/api/weather`.
- Beast format on TCP port 30005, for programs that expect readsb or dump1090.

## Transmissions

- `GET /api/transmissions?limit=&before=&q=`: who spoke when, on which channel, with `text` and linked `aircraft` if transcribed.
- `GET /api/transmissions/{id}/audio`: WAV, while `audio` is true (roughly the last 50 minutes of speech).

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
| `transmission` | when it ends, and again when its text arrives (same `id`) |
| `receiver` | a channel opens or closes |
| `receivers`, `radios` | 4 times a second, once a second |
| `status`, `weather`, `area`, `settings` | on change; `status` every 2 s |

`WS /api/radios/{id}/spectrum`: binary, about 15 per second. `uint32` centre in kHz, `uint32` rate, then one byte per bin (dBFS = value/2 - 140).

## Settings

`GET /api/settings`; `PATCH /api/settings/{station|adsb|weather|speech|assistant}` with only the fields to change. Applied at once. Keys can be set but are never returned.
