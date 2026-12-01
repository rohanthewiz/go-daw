package source

import (
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/rohanthewiz/go-daw/dsp"
	"github.com/rohanthewiz/serr"
	"github.com/sinshu/go-meltysynth/meltysynth"
)

// MidiPlayer plays a Standard MIDI File (.mid) through a SoundFont bank. It is
// the "tape deck" sibling of SFSynth: same bank cache, same event-ring
// discipline, but instead of live note events the audio thread walks a
// pre-parsed song and feeds its messages to the synthesizer.
//
//	control plane (HTTP)                            audio thread (Read)
//	Play/Pause/Stop/Seek/SetFX --mu--> ring[] --atomics--> drain -> sequence -> synth.Render
//
// Both heavyweight inputs (the bank parse and the .mid parse) happen at
// construction on the control plane; a file or bank change therefore rebuilds
// the source, exactly like a WAV path or sfont bank change.
//
// The sequencer is this package's own (N-017), over parseSMF's message list;
// it used to be meltysynth's MidiFileSequencer, which hides its message index
// and latches the loop flag at Play. Owning it buys:
//   - Seek: jump to any position, chasing program, controller and pitch-bend
//     state up to it so instruments, volumes and pedals are right there;
//   - Loop that applies mid-song: the flag is read when the song reaches its
//     end, not latched at Play;
//   - a position that is the song position (no folding of a running frame
//     count back into the length).
//
// Timing matches meltysynth's: messages are dispatched at the start of each
// synthesizer block (64 frames, ~1.3 ms at 48 kHz) once their time has come.
// Positions are kept on block boundaries, so the synth's internal blocks and
// the sequencer's stay aligned after a seek.
const (
	midiRingSize = 16 // transport commands are rare; a small ring is plenty
	midiRingMask = midiRingSize - 1

	// Ring events: the command in the low byte, a payload above it (only
	// seek has one: the target frame). Every real event is nonzero.
	midiEvPlay  = 1
	midiEvPause = 2
	midiEvStop  = 3
	midiEvFXOff = 4 // bank reverb/chorus off (N-015, see SFSynth.SetFX)
	midiEvFXOn  = 5
	midiEvSeek  = 6 // payload: target frame (N-017)

	// midiTailSeconds is how long past the last MIDI event the player keeps
	// rendering before auto-stopping (non-loop mode). Two seconds covers
	// typical release/reverb tails so the ending never gets clipped.
	midiTailSeconds = 2
)

const (
	midiStateStopped = 0
	midiStatePlaying = 1
	midiStatePaused  = 2
)

// midiSink is what the sequencer drives: meltysynth's Synthesizer, or a
// recorder in tests.
type midiSink interface {
	ProcessMidiMessage(channel, command, data1, data2 int32)
}

type MidiPlayer struct {
	LevelDB *dsp.ParamCell // output trim in dBFS, applied after Render

	// Event ring — same discipline as SFSynth: producers serialize on mu,
	// the audio thread drains with atomics only.
	mu   sync.Mutex
	ring [midiRingSize]atomic.Uint64
	head atomic.Uint64
	tail atomic.Uint64

	// synth is audio-thread-owned after construction; song is immutable.
	synth *meltysynth.Synthesizer
	song  *song

	// Sequencer state, audio-thread-owned: next is the index of the next
	// message to send, pos the song position in frames (always a multiple
	// of the synth block when a block starts).
	next int
	pos  uint64

	// loop is read by the audio thread each time the song reaches its end,
	// so a toggle applies to the running song (N-017).
	loop atomic.Bool

	// fxOff mirrors the requested bank reverb/chorus state, inverted so the
	// zero value is the default (on). Display state; see SetFX.
	fxOff atomic.Bool

	// state/posFrames are UI mirrors written exclusively by the audio thread
	// (single-writer, so plain Load/Store need no CAS). posFrames is the
	// song position; past the end (the tail) it keeps counting, and
	// PosSeconds clamps it to the length.
	state     atomic.Int32
	posFrames atomic.Uint64

	lengthFrames uint64  // song length in engine frames
	tailFrames   uint64  // extra frames rendered before auto-stop
	lengthSec    float64 // cached for the UI; avoids recomputing per broadcast
	sampleRate   float64
	blockFrames  uint64 // the synthesizer's block size (64)

	bankPath string // .sf2 backing the playback, for scene capture and UI
	midiPath string // .mid being played, for scene capture and UI
}

// NewMidiPlayer parses the .mid at midiPath and prepares playback through the
// bank at bankPath (shared through the same process-wide bank cache SFSynth
// uses, so a channel playing a file and a channel playing live notes off the
// same bank cost one copy of the sample data). The player starts stopped —
// scene recall must never surprise-blast a song.
func NewMidiPlayer(bankPath, midiPath string, sampleRate, levelDB float64) (*MidiPlayer, error) {
	sf, err := loadBank(bankPath)
	if err != nil {
		return nil, serr.Wrap(err)
	}

	data, err := os.ReadFile(midiPath)
	if err != nil {
		return nil, serr.Wrap(err, "path", midiPath)
	}
	sg, err := parseSMF(data, sampleRate)
	if err != nil {
		return nil, serr.Wrap(err, "msg", "parsing MIDI file", "path", midiPath)
	}

	settings := meltysynth.NewSynthesizerSettings(int32(sampleRate))
	synth, err := meltysynth.NewSynthesizer(sf, settings)
	if err != nil {
		return nil, serr.Wrap(err, "msg", "creating SoundFont synthesizer", "bank", bankPath)
	}

	return &MidiPlayer{
		LevelDB:      dsp.NewParam(levelDB),
		synth:        synth,
		song:         sg,
		lengthFrames: sg.length,
		tailFrames:   uint64(midiTailSeconds * sampleRate),
		lengthSec:    float64(sg.length) / sampleRate,
		sampleRate:   sampleRate,
		blockFrames:  uint64(synth.BlockSize),
		bankPath:     bankPath,
		midiPath:     midiPath,
	}, nil
}

// Play starts the song from the top, or resumes it if paused (or from where
// a seek left the playhead). Control plane.
func (p *MidiPlayer) Play() { p.push(midiEvPlay) }

// Pause halts the song clock, letting sounding notes ring out naturally.
// Control plane. A subsequent Play resumes from the pause point.
func (p *MidiPlayer) Pause() { p.push(midiEvPause) }

// Stop resets the song to the top and silences the synthesizer. Control plane.
func (p *MidiPlayer) Stop() { p.push(midiEvStop) }

// Seek moves the playhead to sec seconds into the song (clamped to its
// length), live (N-017). Playing, it continues from there; paused or
// stopped, it parks there (paused) so Play starts from the new spot.
// Control plane.
func (p *MidiPlayer) Seek(sec float64) {
	if !(sec > 0) { // NaN and negatives seek to the top
		sec = 0
	}
	frame := uint64(sec * p.sampleRate)
	if frame > p.lengthFrames {
		frame = p.lengthFrames
	}
	p.push(midiEvSeek | frame<<8)
}

// SetLoop selects whether the song restarts when it ends. Control plane.
// Applies to the running song: the flag is read when the song reaches its
// end (N-017; it used to be latched at Play).
func (p *MidiPlayer) SetLoop(on bool) { p.loop.Store(on) }

// Loop reports the requested loop mode (for snapshots/UI).
func (p *MidiPlayer) Loop() bool { return p.loop.Load() }

// SetFX turns the bank's built-in reverb and chorus on or off, live
// (N-015). Same reasoning and mechanism as SFSynth.SetFX: song files set
// CC91/93 sends expecting them, and they double with the strip's reverb.
func (p *MidiPlayer) SetFX(on bool) {
	p.fxOff.Store(!on)
	if on {
		p.push(midiEvFXOn)
	} else {
		p.push(midiEvFXOff)
	}
}

// FX reports the requested reverb/chorus state (for snapshots/UI).
func (p *MidiPlayer) FX() bool { return !p.fxOff.Load() }

// PlayState reports the transport state for the UI: "stopped", "playing",
// or "paused".
func (p *MidiPlayer) PlayState() string {
	switch p.state.Load() {
	case midiStatePlaying:
		return "playing"
	case midiStatePaused:
		return "paused"
	default:
		return "stopped"
	}
}

// LengthSeconds reports the song duration.
func (p *MidiPlayer) LengthSeconds() float64 { return p.lengthSec }

// PosSeconds reports the current song position; during the tail after the
// last event it parks at the length.
func (p *MidiPlayer) PosSeconds() float64 {
	pos := p.posFrames.Load()
	if pos > p.lengthFrames {
		pos = p.lengthFrames
	}
	return float64(pos) / p.sampleRate
}

// BankPath reports the .sf2 backing playback (for scene capture).
func (p *MidiPlayer) BankPath() string { return p.bankPath }

// MidiPath reports the .mid being played (for scene capture).
func (p *MidiPlayer) MidiPath() string { return p.midiPath }

func (p *MidiPlayer) push(ev uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	t := p.tail.Load()
	if t-p.head.Load() >= midiRingSize {
		return // full ring: drop rather than stall the control plane
	}
	p.ring[t&midiRingMask].Store(ev)
	p.tail.Store(t + 1) // publish after the slot is written
}

// drainEvents applies queued transport commands. Audio thread.
func (p *MidiPlayer) drainEvents() {
	h := p.head.Load()
	t := p.tail.Load()
	for ; h < t; h++ {
		ev := p.ring[h&midiRingMask].Load()
		switch ev & 0xFF {
		case midiEvPlay:
			if p.state.Load() == midiStatePaused {
				// Resume: the song position and message index survived the
				// pause (or were set by a seek), so rendering continues
				// exactly there. Note-offs for keys released during the
				// pause arrive as no-ops — harmless.
				p.state.Store(midiStatePlaying)
			} else {
				p.rewind()
				p.state.Store(midiStatePlaying)
			}
		case midiEvPause:
			if p.state.Load() == midiStatePlaying {
				// Release (not kill) sounding notes so the pause sounds like
				// lifting hands off the keys, not yanking the power cord.
				p.synth.NoteOffAll(false)
				p.state.Store(midiStatePaused)
			}
		case midiEvStop:
			p.rewind() // resets the synth: immediate silence, song to the top
			p.state.Store(midiStateStopped)
		case midiEvFXOff, midiEvFXOn:
			p.synth.EnableReverbAndChorus = ev&0xFF == midiEvFXOn
		case midiEvSeek:
			p.seekTo(ev >> 8)
			if p.state.Load() == midiStateStopped {
				// A seek while stopped parks the playhead; Play then
				// resumes from it rather than restarting from the top.
				p.state.Store(midiStatePaused)
			}
		}
	}
	p.head.Store(h)
}

// rewind puts the song at the top with a reset synthesizer, as meltysynth's
// sequencer did on Play. Audio thread. Reset is alloc-free (it clears the
// voice pool and per-channel state in place).
func (p *MidiPlayer) rewind() {
	p.synth.Reset()
	p.next = 0
	p.pos = 0
	p.posFrames.Store(0)
}

// seekTo moves the song to frame (rounded down to a synth block, keeping the
// sequencer's blocks aligned with the synthesizer's) and chases the state
// the song would have built up by then. Audio thread.
//
// Chasing: the synth is reset (sounding notes stop, as on any seek), then
// every message before the target except notes is replayed: program and
// bank changes, controllers (volume, pan, expression, sustain, RPNs),
// pitch bend and pressure. Without it a seek past the song's opening
// program changes would play everything on piano at default volume. Notes
// already sounding at the target are not restruck: a seek lands between
// strikes, the way scrubbing a tape does.
func (p *MidiPlayer) seekTo(frame uint64) {
	p.synth.Reset()
	p.next, p.pos = p.song.chase(p.synth, frame-frame%p.blockFrames)
	p.posFrames.Store(p.pos)
}

// chase replays to sink every non-note message due before frame and returns
// the index of the first message at or after it, with frame. Separate from
// seekTo so tests can record what a seek sends.
func (s *song) chase(sink midiSink, frame uint64) (next int, pos uint64) {
	i := 0
	for ; i < len(s.events) && s.events[i].at < frame; i++ {
		e := s.events[i]
		if cmd := e.status & 0xF0; cmd == 0x80 || cmd == 0x90 {
			continue
		}
		sink.ProcessMidiMessage(int32(e.status&0x0F), int32(e.status&0xF0), int32(e.d1), int32(e.d2))
	}
	return i, frame
}

// dispatch sends every message due by the current position. Audio thread.
func (p *MidiPlayer) dispatch(sink midiSink) {
	ev := p.song.events
	for p.next < len(ev) && ev[p.next].at <= p.pos {
		e := ev[p.next]
		sink.ProcessMidiMessage(int32(e.status&0x0F), int32(e.status&0xF0), int32(e.d1), int32(e.d2))
		p.next++
	}
}

// Read renders one block. Audio thread — dispatching walks the pre-parsed
// song and the synthesizer render is allocation- and lock-free.
func (p *MidiPlayer) Read(l, r []float32) int {
	p.drainEvents()

	switch p.state.Load() {
	case midiStatePlaying:
		p.renderSong(l, r)
		// Auto-stop once the song plus a tail window has rendered (non-loop):
		// without this the transport would show "playing" forever over silence.
		if p.pos > p.lengthFrames+p.tailFrames {
			p.rewind()
			p.state.Store(midiStateStopped)
		}
	case midiStatePaused:
		// Render the synth directly (song clock frozen) so release and
		// reverb tails finish decaying instead of freezing mid-ring.
		p.synth.Render(l, r)
	default:
		return 0 // stopped: engine zero-fills, no render cost
	}

	amp := float32(dsp.DBToLin(p.LevelDB.Get()))
	for i := range l {
		l[i] *= amp
		r[i] *= amp
	}
	return len(l)
}

// renderSong renders len(l) frames of the playing song in synth-block steps:
// at each block start, messages now due go to the synth, and once the last
// message has gone out and the song has reached its end, it loops (if Loop
// is on now) back to the top, releasing held notes as meltysynth did.
func (p *MidiPlayer) renderSong(l, r []float32) {
	n := uint64(len(l))
	var done uint64
	for done < n {
		if p.pos%p.blockFrames == 0 {
			if p.next >= len(p.song.events) && p.pos >= p.lengthFrames && p.loop.Load() {
				p.synth.NoteOffAll(false)
				p.next, p.pos = 0, 0
			}
			p.dispatch(p.synth)
		}
		k := min(p.blockFrames-p.pos%p.blockFrames, n-done)
		p.synth.Render(l[done:done+k], r[done:done+k])
		p.pos += k
		done += k
	}
	p.posFrames.Store(p.pos)
}

func (p *MidiPlayer) Name() string { return "midi:" + filepath.Base(p.midiPath) }
