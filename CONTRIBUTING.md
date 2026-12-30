# Contributing

Bug reports, reception reports and code are all welcome.

## Before you post: protect your location

Your antenna is probably where you live. These give it away:

- the antenna position under **Setup**
- `distance` and `bearing` of aircraft in the API, which are measured from the antenna
- a VOR **radial**, above all together with a distance
- the database `data/co-atc.db`, which also holds API keys, and descriptions of recordings

For screenshots, first set the antenna position under **Setup** to your airport's, and restore it afterwards. The scope itself is centred on the airport.

## Report a problem

Open an [issue](https://github.com/yegors/co-atc/issues) with the radio, the Linux version, what you expected and what happened. Useful extras:

- the log: `journalctl -u co-atc --since -10min`, or the output with `-debug`
- `health` of the radio from `/api/radios`, which shows lost samples and overload
- for a decoder, a short recording (see [the API](docs/radio_api.md)) or the raw message

Security problems: see [SECURITY.md](SECURITY.md).

## Set up

You need Linux and Go 1.23 or later. No radio is needed for the tests.

```bash
go vet ./... && go test ./...
go build -o bin/co-atc ./cmd/co-atc && ./bin/co-atc -data /tmp/co-atc
```

The web files are built into the program, so a change in `web/` needs a new build. There is no JavaScript build step.

```bash
go run ./cmd/sdrtest -id airspy -freq 98          # try one radio; turn it off in co-atc first
go run ./cmd/modestest -aircraft recording.cu8    # decode a 2.4 MS/s recording at 1090 MHz
./scripts/download_assets.sh                      # refresh airports, aircraft and airlines
```

[CLAUDE.md](CLAUDE.md) maps the packages and lists the design rules, for people as well as for coding agents.

## Rules that matter most

- **Receive only.** No transmit code, and bias tee is off unless the user turns it on.
- **No copied code from GPL projects.** Learn from them, write your own, and credit the idea in a comment and in [CREDITS.md](CREDITS.md).
- **Never hide missing samples or unknown values.** Gaps are passed on; unknown is `nil`, not zero.
- **Live data waits for nobody:** no client, disk or network may hold it up.
- **No new runtime dependencies** on other programs or CDNs.
- **Tests must not cost money.** Use a stand-in server instead of a paid API.

## Send a change

1. For anything large, open an issue first so that we can agree on the direction.
2. Branch from `main`. One topic per pull request.
3. Add a test for a decoder or logic change. Run `gofmt`, `go vet` and `go test`.
4. Update [docs/radio_api.md](docs/radio_api.md) if the API changed, and [CHANGELOG.md](CHANGELOG.md) if users will notice.
5. For interface changes, add a screenshot. Mind your location.

By contributing you agree that your work is released under the [MIT license](LICENSE). Please follow the [code of conduct](CODE_OF_CONDUCT.md).
