// ui_server serves the real web UI and control API without opening an audio
// device, for screenshots and scripted browser checks.
//
// The app itself can't be launched quietly: main starts the device, so a
// fresh launch plays channel 1's test oscillator through the speakers and
// asks for (or opens) the microphone. Everything the UI needs, though, lives
// in the console built by audio.NewEngine, and device init only happens in
// Engine.Start. So this harness wires the same pieces main does and simply
// never calls Start:
//
//	main.go                         ui_server
//	───────                         ─────────
//	store.Open(cfg.DBPath)          store.Open(<scratch db>)   fresh every run
//	module.Register/LoadPlugins     same
//	audio.NewEngine(cfg)            same
//	default channel sources         same (minus "live": no capture device)
//	eng.Start()                     ── skipped ──
//	web.Start(cfg, eng, st)         same
//
// Consequences worth knowing when reading a screenshot:
//   - meters stay at zero (no callback runs to publish levels), so the meter
//     SSE stream still flows, just with silence;
//   - notes, params, scenes and settings all work: they only touch atomics,
//     rings and the store, which nobody drains, which is fine for a check;
//   - REC starts and stops normally but the take stays empty: the recorder
//     is fed by the callback. Takes go to the scratch dir, not recordings/.
//     Metronome clicks are accepted and silent for the same reason, and
//     CLICK lights but never flashes: the beat clock counts in the callback.
//
// Usage (from the repo root, so plugins/ and soundbanks/ resolve):
//
//	go run ./arch_test_scripts/ui_server [-addr 127.0.0.1:8123] [-db path]
//
// Any config.Load flag works too (-channels, -sr, ...). arch_test_scripts/
// ui_shot/shot.sh starts this, drives headless Chrome at it, and stops it.
package main

import (
	"flag"
	"os"
	"path/filepath"
	"strings"

	"github.com/rohanthewiz/go-daw/audio"
	"github.com/rohanthewiz/go-daw/config"
	"github.com/rohanthewiz/go-daw/mixer"
	"github.com/rohanthewiz/go-daw/module"
	"github.com/rohanthewiz/go-daw/module/builtin"
	"github.com/rohanthewiz/go-daw/store"
	"github.com/rohanthewiz/go-daw/web"
	"github.com/rohanthewiz/logger"
)

func main() {
	// Declared before config.Load, which calls flag.Parse on the default
	// FlagSet, so these parse alongside its own flags.
	dbPath := flag.String("db", "", "scene store path (default: a fresh file in a temp dir, removed on exit)")

	cfg, err := config.Load()
	if err != nil {
		logger.LogErr(err, "msg", "loading configuration")
		os.Exit(1)
	}

	// config.json binds 127.0.0.1:8000, the address a real instance is
	// likely using (and a user may override it to :8000, wider than a test
	// harness needs). Use loopback on a side port unless -addr was given
	// explicitly.
	addrGiven := false
	flag.Visit(func(f *flag.Flag) { addrGiven = addrGiven || f.Name == "addr" })
	if !addrGiven {
		cfg.HTTPAddr = "127.0.0.1:8123"
	}

	// A fresh store per run keeps shots deterministic: no saved settings
	// (piano octave, metronome BPM, tour-seen version) or scenes leak in from
	// whatever the real godaw.db holds.
	if *dbPath == "" {
		dir, err := os.MkdirTemp("", "godaw-ui-")
		if err != nil {
			logger.LogErr(err, "msg", "creating scratch dir")
			os.Exit(1)
		}
		defer os.RemoveAll(dir)
		*dbPath = filepath.Join(dir, "ui.db")
	}
	cfg.DBPath = *dbPath
	// Empty takes from a scripted REC press belong with the scratch store,
	// not in the user's recordings folder.
	cfg.RecordingsDir = filepath.Join(filepath.Dir(*dbPath), "recordings")

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		logger.LogErr(err, "msg", "opening scene store")
		os.Exit(1)
	}
	defer st.Close()

	module.Register("tremolo", builtin.NewTremolo)
	module.Register("delay", builtin.NewDelay)
	module.LoadPlugins(cfg.PluginsDir)

	eng := audio.NewEngine(cfg)
	setDefaultSources(eng.Console, cfg.SoundbanksDir)

	logger.Info("ui_server: audio device NOT opened (UI only)", "addr", cfg.HTTPAddr, "db", cfg.DBPath)
	if err := web.Start(cfg, eng, st); err != nil {
		logger.LogErr(err, "msg", "web server exited")
		os.Exit(1)
	}
}

// setDefaultSources mirrors main's startup sources so the strips look as they
// do in the real app (osc on 1, synth "Piano" on 3, a SoundFont on 4 when a
// bank exists). Channel 2's "live" source is left out: it needs a capture
// device. Kept as a copy rather than shared with main because main is
// wiring-only by design and these defaults are the app's, not a library's.
func setDefaultSources(con *mixer.Console, banksDir string) {
	if len(con.Channels) >= 1 {
		if err := con.SetChannelSource(con.Channels[0], mixer.SourceState{Type: "osc", FreqHz: 220, LevelDB: -24}); err != nil {
			logger.LogErr(err)
		}
	}
	if len(con.Channels) >= 3 {
		if err := con.SetChannelSource(con.Channels[2], mixer.SourceState{Type: "synth"}); err == nil {
			con.Channels[2].SetName("Piano")
		}
	}
	if len(con.Channels) >= 4 {
		if bank := firstBank(banksDir); bank != "" {
			if err := con.SetChannelSource(con.Channels[3], mixer.SourceState{Type: "sfont", Path: bank}); err == nil {
				con.Channels[3].SetName("SF Piano")
			}
		}
	}
}

// firstBank follows main.defaultSoundbank's preference: GeneralUser GS when
// present, otherwise the first .sf2, otherwise "".
func firstBank(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	first := ""
	for _, e := range entries {
		if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".sf2") {
			continue
		}
		if strings.HasPrefix(strings.ToLower(e.Name()), "generaluser") {
			return filepath.Join(dir, e.Name())
		}
		if first == "" {
			first = filepath.Join(dir, e.Name())
		}
	}
	return first
}
