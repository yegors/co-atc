# Credits

All code here is our own. These projects were studied for how the hardware behaves and which techniques work; none of their code is included. Comments in the source say what was learned where.

| Project | License | What we learned |
|---|---|---|
| [readsb](https://github.com/wiedehopf/readsb) and dump1090 | GPL-3.0 | five sample phases at 2.4 MS/s; trusting addresses heard before |
| [stream1090](https://github.com/mgrone/stream1090) | GPL-3.0 | judging messages by parity rather than preamble shape |
| [RTLSDR-Airband](https://github.com/rtl-airband/RTLSDR-Airband) | GPL-2.0 | many channels from one FFT; squelch behaviour |
| [librtlsdr](https://gitea.osmocom.org/sdr/rtl-sdr) | GPL-2.0 | RTL2832U and R820T registers |
| [rtl-sdr-blog](https://github.com/rtlsdrblog/rtl-sdr-blog) | GPL-2.0 | how the RTL-SDR Blog V4 switches its inputs, converter and broadcast traps |
| [dumpvdl2](https://github.com/szpajder/dumpvdl2), [vdlm2dec](https://github.com/TLeconte/vdlm2dec) | GPL-3.0, GPL-2.0 | how VDL mode 2 bursts look on the air; layers of the messages |
| [libacars](https://github.com/szpajder/libacars) | MIT | which messages travel inside ACARS (ARINC 622, CPDLC, MIAM) and how they are framed |
| [JAERO](https://github.com/jontio/JAERO) | MIT | which Inmarsat channels carry aircraft data, and their unit types |
| [Scytale-C](https://bitbucket.org/scytalec/scytalec), [SatDump](https://github.com/SatDump/SatDump) | GPL-3.0 | packets of Inmarsat-C and how broadcasts are split |
| [iridium-toolkit](https://github.com/muccc/iridium-toolkit) | BSD-2-Clause | layout of the Iridium ring alert |
| [redsea](https://github.com/windytan/redsea) | MIT | handling of RDS block errors |
| [libhackrf](https://github.com/greatscottgadgets/hackrf), [libairspy](https://github.com/airspy/airspyone_host) | BSD-style | device commands |

**Specifications:** J. Sun, [The 1090 Megahertz Riddle](https://mode-s.org/1090mhz/); ICAO Annex 10 Volumes III and IV; IS-GPS-200; [Mapbox Vector Tile 2.1](https://github.com/mapbox/vector-tile-spec).

**Papers:** Y. Ephraim and D. Malah, speech enhancement by log-spectral amplitude (1985); R. Martin, noise estimation by minimum statistics (2001); I. Cohen, improved minima controlled recursive averaging (2003).

**Data built in:** aircraft register from [tar1090-db](https://github.com/wiedehopf/tar1090-db); airports, runways, frequencies and navaids from [OurAirports](https://ourairports.com/data/) (public domain); magnetic variation from the [World Magnetic Model 2025](https://www.ncei.noaa.gov/products/world-magnetic-model) (NOAA, public domain); airlines from [OpenFlights](https://openflights.org/data) (ODbL).

**Font:** [B612](https://github.com/polarsys/b612), made for Airbus cockpit displays (SIL Open Font License 1.1, `web/fonts/OFL.txt`).

**Online, all optional:** map by [OpenFreeMap](https://openfreemap.org) © [OpenMapTiles](https://www.openmaptiles.org/), data from [OpenStreetMap](https://www.openstreetmap.org/copyright); weather by [aviationweather.gov](https://aviationweather.gov); notices by [Windy](https://www.windy.com); aircraft by [adsb.lol](https://adsb.lol) (ODbL); charts by FAA Aeronautical Information Services; satellite pictures by Esri, Maxar and Earthstar Geographics; rain radar by [Iowa State University](https://mesonet.agron.iastate.edu) (NEXRAD) and Environment and Climate Change Canada; clouds by NOAA nowCOAST; airspace by [openAIP](https://www.openaip.net) through ADS-B Exchange.

**Libraries:** [gorilla/websocket](https://github.com/gorilla/websocket), [modernc.org/sqlite](https://gitlab.com/cznic/sqlite).
