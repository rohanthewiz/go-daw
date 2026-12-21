package mixer

import (
	"path/filepath"
	"strings"

	"github.com/rohanthewiz/serr"
)

// SourceDirs confines file-backed sources to the folders the UI offers
// (N-039). Source requests carry a filesystem path. Without this check,
// anything that can POST to the console (or recall a scene that names a
// path) could make the process open any readable file: a multi-GB file
// as a WAV, a device node, or a probe for which files exist.
//
// The UI only ever offers files from these folders (dropdowns built from a
// directory scan), so restricting to them costs nothing in normal use.
//
// Containment is lexical: Abs+Clean, then Rel, so "soundbanks/../x" fails
// but a symlink placed inside an allowed folder is followed. That is the
// intended trust line. Only someone with write access to these folders can
// plant a link, and nothing remote can write into them: the recorder picks
// its own timestamped file names.
type SourceDirs struct {
	Wav   []string // WAV playback roots: samples, then recordings (bounces play back)
	Banks string   // .sf2 SoundFont banks (the sfont source and the midi player's bank)
	Midi  []string // .mid / .midi roots: songs, then recordings (a lesson take's .mid, N-013)
}

// checkSource rejects a SourceState whose file paths fall outside the
// allowed folders. A nil receiver allows everything. Tests and the
// arch_test_scripts harnesses build a bare Console that way, while the
// app's Console comes from audio.NewEngine, which always sets Dirs. Empty
// paths are let through so SetChannelSource keeps its own, more specific
// "requires a bank path" errors.
func (d *SourceDirs) checkSource(ss SourceState) error {
	if d == nil {
		return nil
	}
	switch ss.Type {
	case "wav":
		return allowPath(ss.Path, d.Wav)
	case "sfont":
		return allowPath(ss.Path, []string{d.Banks})
	case "midi":
		if err := allowPath(ss.Path, d.Midi); err != nil {
			return err
		}
		return allowPath(ss.Bank, []string{d.Banks})
	}
	return nil // osc, synth, live, none: no file involved
}

// allowPath returns nil when path is empty or names something strictly
// inside one of roots (at any depth). The error lists the roots: the person
// who sees it is at the console and needs to know where to put the file.
func allowPath(path string, roots []string) error {
	if path == "" {
		return nil
	}
	for _, root := range roots {
		if within(root, path) {
			return nil
		}
	}
	return serr.New("file is outside the allowed folders", "path", path, "allowed", strings.Join(roots, ", "))
}

// within reports whether path lies strictly inside dir. Both sides go
// through filepath.Abs (which cleans), so relative config dirs ("soundbanks")
// and the relative paths the UI sends ("soundbanks/x.sf2") compare in the
// same frame (the process working directory) and ".." segments are resolved
// before the comparison, not after.
//
//	dir  = /app/soundbanks
//	path = /app/soundbanks/GM.sf2        -> rel "GM.sf2"        -> inside
//	path = /app/soundbanks/../godaw.db   -> rel "../godaw.db"   -> outside
//	path = /app/soundbanks               -> rel "."             -> outside (the folder itself)
//	path = /app/soundbanks/..x.sf2       -> rel "..x.sf2"       -> inside (a name, not a parent hop)
//
// An empty dir never matches: an unset folder allows nothing rather than
// silently becoming the working directory.
func within(dir, path string) bool {
	if dir == "" {
		return false
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(absDir, absPath)
	if err != nil {
		return false
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return !filepath.IsAbs(rel) // Windows: different volumes yield an absolute rel
}
