package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/yegors/co-atc/internal/store"
)

const kindSettings = "settings"

// Settings are all choices that are not about a radio or a receiver.
type Settings struct {
	Station    Station    `json:"station"`
	ADSB       ADSB       `json:"adsb"`
	Weather    Weather    `json:"weather"`
	Speech     Speech     `json:"speech"`
	Assistant  Assistant  `json:"assistant"`
	Recordings Recordings `json:"recordings"`
	Datalink   Datalink   `json:"datalink"`
}

// Datalink is the reading of text messages between aircraft and ground.
type Datalink struct {
	Enabled bool `json:"enabled"`
}

// Recordings limits raw recordings made on this machine.
type Recordings struct {
	MaxGB float64 `json:"max_gb"` // all together
}

type Station struct {
	Airport string   `json:"airport"`
	Lat     *float64 `json:"lat"` // antenna position; empty = the airport's
	Lon     *float64 `json:"lon"`
}

type ADSB struct {
	Radio     string `json:"radio"`      // empty = any radio tuned to 1090 MHz
	BeastPort int    `json:"beast_port"` // 0 = off; applied at start
	Internet  bool   `json:"internet"`   // use a public network while no radio receives 1090 MHz
}

type Weather struct {
	Enabled bool `json:"enabled"`
}

// Speech configures transcription.
type Speech struct {
	Enabled  bool   `json:"enabled"`
	URL      string `json:"url"`
	Model    string `json:"model"`
	Language string `json:"language"`
	Prompt   string `json:"prompt"`
	Secret
}

// Assistant configures the voice assistant. It uses the key of Speech.
type Assistant struct {
	Enabled bool   `json:"enabled"`
	Model   string `json:"model"`
	Voice   string `json:"voice"`
}

// Secret is accepted but never returned.
type Secret struct {
	Key    string `json:"key,omitempty"`
	HasKey bool   `json:"has_key"`
}

func defaults() Settings {
	return Settings{
		ADSB:    ADSB{BeastPort: 30005},
		Weather: Weather{Enabled: true},
		Speech: Speech{URL: "https://api.openai.com/v1", Model: "gpt-4o-transcribe", Language: "en",
			Prompt: "Air traffic control radio. Transcribe exactly what is said, with standard phraseology. Write [unclear] for words that cannot be made out."},
		Assistant:  Assistant{Model: "gpt-realtime", Voice: "ash"},
		Recordings: Recordings{MaxGB: 50},
		Datalink:   Datalink{Enabled: true},
	}
}

func (s *Settings) section(name string) any {
	switch name {
	case "station":
		return &s.Station
	case "adsb":
		return &s.ADSB
	case "weather":
		return &s.Weather
	case "speech":
		return &s.Speech
	case "assistant":
		return &s.Assistant
	case "recordings":
		return &s.Recordings
	case "datalink":
		return &s.Datalink
	}
	return nil
}

var sections = []string{"station", "adsb", "weather", "speech", "assistant", "recordings", "datalink"}

func (a *App) loadSettings() error {
	a.settings = defaults()
	for _, name := range sections {
		if err := a.store.Get(kindSettings, name, a.settings.section(name)); err != nil && !errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("settings %s: %w", name, err)
		}
	}
	return nil
}

// Settings returns the current settings without secrets.
func (a *App) Settings() Settings {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.settings
	s.Speech.HasKey = s.Speech.Key != ""
	s.Speech.Key = ""
	return s
}

// Change merges a partial JSON document into one section, then applies it.
func (a *App) Change(name string, patch []byte) (Settings, error) {
	a.mu.Lock()
	next := a.settings
	part := next.section(name)
	if part == nil {
		a.mu.Unlock()
		return Settings{}, fmt.Errorf("no settings called %q", name)
	}
	d := json.NewDecoder(strings.NewReader(string(patch)))
	d.DisallowUnknownFields()
	err := d.Decode(part)
	if err == nil {
		err = next.check()
	}
	if err != nil {
		a.mu.Unlock()
		return Settings{}, fmt.Errorf("invalid settings: %w", err)
	}
	a.mu.Unlock()
	if name == "station" {
		if err := a.useStation(next.Station); err != nil {
			return Settings{}, err
		}
	}
	a.mu.Lock()
	next.Speech.HasKey = false
	err = a.store.Put(kindSettings, name, part)
	if err == nil {
		a.settings = next
		a.speechError = ""
	}
	a.mu.Unlock()
	if err != nil {
		return Settings{}, err
	}
	s := a.Settings()
	a.Publish("settings", s)
	return s, nil
}

func (s *Settings) check() error {
	s.Station.Airport = strings.ToUpper(strings.TrimSpace(s.Station.Airport))
	if (s.Station.Lat == nil) != (s.Station.Lon == nil) {
		return errors.New("give both lat and lon, or neither")
	}
	if s.Station.Lat != nil && (*s.Station.Lat < -90 || *s.Station.Lat > 90 || *s.Station.Lon < -180 || *s.Station.Lon > 180) {
		return errors.New("lat or lon is out of range")
	}
	if s.ADSB.BeastPort < 0 || s.ADSB.BeastPort > 65535 {
		return errors.New("beast_port must be 0-65535")
	}
	if !(s.Recordings.MaxGB >= 0 && s.Recordings.MaxGB < 1e6) {
		return errors.New("max_gb must be 0 or more")
	}
	if u, err := url.Parse(s.Speech.URL); err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("url must start with http:// or https://")
	}
	return nil
}

var oldKey = regexp.MustCompile(`(?m)^\s*openai_api_key\s*=\s*"([^"]+)"`)

// oldConfig is where versions before the database kept their settings.
func (a *App) oldConfig() string { return filepath.Join(a.dir, "..", "configs", "config.toml") }

// ImportKey copies the API key from the old configuration file.
func (a *App) ImportKey() (Settings, error) {
	raw, err := os.ReadFile(a.oldConfig())
	if err != nil {
		return Settings{}, errors.New("there is no old configuration file")
	}
	m := oldKey.FindSubmatch(raw)
	if m == nil {
		return Settings{}, errors.New("the old configuration file has no API key")
	}
	patch, _ := json.Marshal(map[string]string{"key": string(m[1])})
	return a.Change("speech", patch)
}
