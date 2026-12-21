package record

import (
	"encoding/binary"
	"math"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/rohanthewiz/serr"
)

// NoteLog captures what was played on one channel during a lesson take
// (N-013), and writes it as a Standard MIDI File beside the take's WAV:
//
//	applyNote / applyPedal ──► NoteLog.Note / Pedal ──► []logEvent (µs since start)
//	                                                         │ take stops
//	                                                         ▼
//	                       lesson-<slug>-<stamp>.wav  +  lesson-<slug>-<stamp>.mid
//
// The WAV is the existing master-bus bounce. The .mid is the same pass as
// notes: it can be loaded on a MIDI-player channel (recordings/ is a MIDI
// root as well as a WAV one), played through any instrument, or opened in
// a DAW.
//
// Events are stamped with the server's receipt time, the moment the synth
// got them, not the browser's key time. That keeps the .mid in step with
// the WAV, which holds what the synth played at receipt; over loopback the
// two clocks differ by well under a millisecond anyway.
//
// NoteLog is control plane only. The note handlers call it, never the audio
// callback, so a mutex is fine here.
type NoteLog struct {
	info  SMFInfo
	start time.Time

	mu      sync.Mutex
	events  []logEvent
	notes   int // note-ons kept
	dropped int // events refused once maxLogEvents was reached
}

// SMFInfo describes the file a NoteLog writes: what to call the track, the
// tempo and meter the pass was counted in at, and where its notes play.
type SMFInfo struct {
	Name    string  // track name (meta FF 03); the lesson's name
	BPM     float64 // metronome clicks per minute
	Beats   int     // clicks per bar: 2, 3, 4 (n/4) or 6 (6/8, a click per eighth)
	Channel int     // MIDI channel 0..15; 9 is GM percussion
	Program int     // program change at tick 0; < 0 sends none
}

// smfDivision is ticks per quarter note. 480 is the usual DAW default and
// resolves under a millisecond at every tempo the metronome allows (at 300
// BPM a tick is 0.42 ms), so rounding to ticks never moves a note audibly.
const smfDivision = 480

// maxLogEvents bounds one take's capture. A lesson pass is around a hundred
// events; this is about an hour of brisk playing with the pedal (~14
// events/s). Past it, the take keeps recording audio and the log counts
// what it could not keep (Dropped), so a take left running all night
// cannot grow the server's memory without limit.
const maxLogEvents = 50_000

type logKind uint8

const (
	logNoteOn logKind = iota
	logNoteOff
	logPedal
)

// logEvent is one captured event. For logPedal, down is note != 0.
type logEvent struct {
	at   time.Duration
	kind logKind
	note uint8
	vel  uint8
}

// NewNoteLog starts a capture now; event times count from this moment.
func NewNoteLog(info SMFInfo) *NoteLog {
	return &NoteLog{info: info, start: time.Now()}
}

// Note logs a key event. vel is the 0..1 velocity the synth received;
// ignored for a release.
func (l *NoteLog) Note(note int, vel float64, on bool) {
	if note < 0 || note > 127 {
		return
	}
	ev := logEvent{kind: logNoteOff, note: uint8(note)}
	if on {
		ev.kind = logNoteOn
		ev.vel = midiVelocity(vel)
	}
	l.add(ev)
}

// Pedal logs a sustain-pedal (CC64) change.
func (l *NoteLog) Pedal(down bool) {
	ev := logEvent{kind: logPedal}
	if down {
		ev.note = 1
	}
	l.add(ev)
}

// add stamps ev under the lock, so the log is in time order as appended.
// Stamping before taking the lock would let two tabs' events land in the
// slice out of order; encode sorts anyway, but there is no reason to rely
// on it.
func (l *NoteLog) add(ev logEvent) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.events) >= maxLogEvents {
		l.dropped++
		return
	}
	ev.at = time.Since(l.start)
	l.events = append(l.events, ev)
	if ev.kind == logNoteOn {
		l.notes++
	}
}

// Notes is how many note-ons the log holds. Zero means nothing was played,
// which the take handler uses to throw away an empty pass.
func (l *NoteLog) Notes() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.notes
}

// Dropped is how many events arrived after the log was full.
func (l *NoteLog) Dropped() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.dropped
}

// WriteFile writes the log as a format-0 SMF ending at end (the take's
// length, so the .mid and the WAV run equally long). The file must not
// exist: like the recorder's WAVs it is created with O_EXCL, so a take can
// never overwrite a file someone put there.
func (l *NoteLog) WriteFile(path string, end time.Duration) error {
	l.mu.Lock()
	evs := slices.Clone(l.events)
	l.mu.Unlock()

	data := encodeSMF(l.info, evs, end)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return serr.Wrap(err, "path", path)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(path) // a truncated .mid would only fail to load later
		return serr.Wrap(err, "path", path)
	}
	if err := f.Close(); err != nil {
		return serr.Wrap(err, "path", path)
	}
	return nil
}

// midiVelocity maps the synth's 0..1 velocity to MIDI's 1..127. Zero is
// not a MIDI velocity for a note-on (it means note-off), so the softest
// touch that still sounded is written as 1. NaN also lands on 1, since a
// NaN compares false with everything.
func midiVelocity(v float64) uint8 {
	if !(v > 0) {
		return 1
	}
	if v >= 1 {
		return 127
	}
	return uint8(max(1, math.Round(v*127)))
}

// encodeSMF builds a format-0 Standard MIDI File, one track:
//
//	MThd  len=6  format=0  tracks=1  division=480
//	MTrk  len=N
//	  0  FF 03 <name>              track name (the lesson)
//	  0  FF 51 03 tt tt tt         tempo, µs per quarter note
//	  0  FF 58 04 nn dd cc 08      time signature
//	  0  Cn pp                     program (when one is known)
//	  Δ  9n / 8n / Bn 40 …         the pass, delta-timed in ticks
//	  Δ  8n … / Bn 40 00           notes and pedal still down at the end, lifted
//	  Δ  FF 2F 00                  end of track, at the take's end
//
// The metronome's click is the beat: in n/4 a click is a quarter note, in
// 6/8 an eighth, so the file's bars line up with the bars the player was
// counted in at, and a DAW draws the pass on its own grid. The take starts
// when the lesson arms, which with Count-in on is the end of the count-in
// bar, so tick 0 sits on (about) a downbeat.
func encodeSMF(info SMFInfo, evs []logEvent, end time.Duration) []byte {
	num, den := info.Beats, 4
	if num < 1 || num > 32 {
		num = 4
	}
	if num == 6 {
		den = 8 // the meter select offers 6 as 6/8
	}
	bpm := info.BPM
	if !(bpm > 0) || math.IsInf(bpm, 0) {
		bpm = 120
	}
	// µs per quarter = µs per click × clicks per quarter (den/4): one in
	// n/4, two in 6/8, where a click is an eighth. The tempo meta holds 24
	// bits (up to 16.7 s per quarter); 30 BPM in 6/8, the slowest the
	// metronome allows, is 4 s.
	tempo := uint32(min(math.Round(60e6/bpm*float64(den)/4), 0xFFFFFF))
	// Ticks use the rounded tempo, the one a player will read back, so an
	// event plays back at the time it was played to within the rounding of
	// its own tick rather than drifting by the tempo's rounding over a take.
	ticks := func(at time.Duration) uint64 {
		if at <= 0 {
			return 0
		}
		us := float64(at) / float64(time.Microsecond)
		return uint64(math.Round(us / float64(tempo) * smfDivision))
	}

	var trk []byte
	var last uint64
	put := func(tick uint64, b ...byte) {
		trk = appendVLQ(trk, tick-last)
		last = tick
		trk = append(trk, b...)
	}

	if name := info.Name; name != "" {
		if len(name) > 127 {
			name = name[:127]
		}
		put(0, 0xFF, 0x03, byte(len(name)))
		trk = append(trk, name...)
	}
	put(0, 0xFF, 0x51, 3, byte(tempo>>16), byte(tempo>>8), byte(tempo))
	// cc: MIDI clocks per metronome click (24 per quarter); bb: 32nds per
	// quarter, always 8.
	denPow := byte(2)
	if den == 8 {
		denPow = 3
	}
	put(0, 0xFF, 0x58, 4, byte(num), denPow, byte(24*4/den), 8)

	ch := byte(info.Channel & 0x0F)
	if info.Program >= 0 && info.Program <= 127 {
		put(0, 0xC0|ch, byte(info.Program))
	}

	// Stable sort: two events in the same microsecond keep their played
	// order, which matters for a fast repeat (off then on).
	slices.SortStableFunc(evs, func(a, b logEvent) int {
		switch {
		case a.at < b.at:
			return -1
		case a.at > b.at:
			return 1
		}
		return 0
	})

	// held and pedal track what is down, so the file never says "release"
	// for something it never pressed (a key already held when the take
	// began) and so anything still down at the end is lifted there: a .mid
	// that ends with a stuck note rings forever in some players.
	var held [128]bool
	pedal := false
	for _, e := range evs {
		t := ticks(e.at)
		switch e.kind {
		case logNoteOn:
			held[e.note] = true
			put(t, 0x90|ch, e.note, e.vel)
		case logNoteOff:
			if !held[e.note] {
				continue
			}
			held[e.note] = false
			put(t, 0x80|ch, e.note, 64)
		case logPedal:
			down := e.note != 0
			if down == pedal {
				continue
			}
			pedal = down
			v := byte(0)
			if down {
				v = 127
			}
			put(t, 0xB0|ch, 64, v)
		}
	}

	endTick := max(ticks(end), last)
	for n, down := range held {
		if down {
			put(endTick, 0x80|ch, byte(n), 64)
		}
	}
	if pedal {
		put(endTick, 0xB0|ch, 64, 0)
	}
	put(endTick, 0xFF, 0x2F, 0)

	out := make([]byte, 0, 22+len(trk))
	out = append(out, "MThd"...)
	out = binary.BigEndian.AppendUint32(out, 6)
	out = binary.BigEndian.AppendUint16(out, 0) // format 0: one multi-channel track
	out = binary.BigEndian.AppendUint16(out, 1) // one track
	out = binary.BigEndian.AppendUint16(out, smfDivision)
	out = append(out, "MTrk"...)
	out = binary.BigEndian.AppendUint32(out, uint32(len(trk)))
	return append(out, trk...)
}

// appendVLQ appends v as a MIDI variable-length quantity: 7 bits per byte,
// most significant group first, the high bit set on every byte but the
// last. 0 → 00, 127 → 7F, 128 → 81 00, 0x0FFFFFFF → FF FF FF 7F.
func appendVLQ(b []byte, v uint64) []byte {
	var tmp [10]byte
	i := len(tmp) - 1
	tmp[i] = byte(v & 0x7F)
	for v >>= 7; v > 0; v >>= 7 {
		i--
		tmp[i] = byte(v&0x7F) | 0x80
	}
	return append(b, tmp[i:]...)
}
