package source

import (
	"encoding/binary"
	"math/bits"
	"sort"
	"strconv"

	"github.com/rohanthewiz/serr"
)

// Standard MIDI File parsing for the song player's own sequencer (N-017).
//
// meltysynth parses .mid files and sequences them, but its MidiFile keeps
// the message list and timeline unexported, and its MidiFileSequencer has
// no seek and latches the loop flag at Play. A seek bar needs "which
// message is at 1:23?" and a chase of the controller state up to there, so
// the player now parses the file itself and sequences it (midiplayer.go);
// meltysynth still does all of the synthesis.
//
// What is parsed, following meltysynth's reader so songs time the same:
//   - format 0 and 1 (format 2, independent sequences, is refused);
//   - metrical time division (ticks per quarter); SMPTE division is refused;
//   - channel messages with running status (0xC0/0xD0 carry one data byte);
//   - meta 0x51 tempo (µs per quarter, from track 0 or any other) and 0x2F
//     end of track; other meta events and sysex (0xF0/0xF7) are skipped;
//   - tracks merged by tick, ties kept in track order, ticks converted to
//     time through the tempo map, starting at 120 BPM.
//
// Unlike meltysynth, a meta or sysex event does not overwrite the running
// status (meltysynth stored 0xFF/0xF0 as the last status, which would read
// a following running-status byte as a three-byte message). The spec says
// those events cancel running status; keeping the last channel status
// instead accepts the files that rely on it and changes nothing for the
// ones that don't.

// songEvent is one channel message, due at an engine frame.
type songEvent struct {
	at     uint64 // frame (at the engine rate) the message is due
	status uint8  // command | channel
	d1, d2 uint8
}

// song is a parsed file: channel messages in time order, and the length to
// the last event (End of Track included, as meltysynth's GetLength).
type song struct {
	events []songEvent
	length uint64 // frames
}

// smfEvent is one parsed event before merging: a channel message, a tempo
// change (tempo > 0), or an end of track (eot).
type smfEvent struct {
	tick   uint64
	track  int
	status uint8
	d1, d2 uint8
	tempo  uint32 // µs per quarter, for a tempo change
	eot    bool
}

// parseSMF parses a whole .mid file into a song timed at sampleRate.
func parseSMF(data []byte, sampleRate float64) (*song, error) {
	if len(data) < 14 || string(data[0:4]) != "MThd" || binary.BigEndian.Uint32(data[4:8]) != 6 {
		return nil, serr.New("not a Standard MIDI File (no MThd header)")
	}
	format := binary.BigEndian.Uint16(data[8:10])
	tracks := int(binary.BigEndian.Uint16(data[10:12]))
	division := binary.BigEndian.Uint16(data[12:14])
	if format > 1 {
		return nil, serr.New("MIDI file format not supported (only 0 and 1)", "format", strconv.Itoa(int(format)))
	}
	if division&0x8000 != 0 || division == 0 {
		return nil, serr.New("MIDI file uses SMPTE or zero time division, which is not supported")
	}

	var all []smfEvent
	pos := 14
	for t := 0; t < tracks; t++ {
		if pos+8 > len(data) || string(data[pos:pos+4]) != "MTrk" {
			return nil, serr.New("MIDI track chunk missing", "track", strconv.Itoa(t))
		}
		size := int(binary.BigEndian.Uint32(data[pos+4 : pos+8]))
		start := pos + 8
		end := start + size
		if end > len(data) {
			end = len(data) // truncated file: read what is there, as players do
		}
		evs, err := parseTrack(data[start:end], t)
		if err != nil {
			return nil, serr.Wrap(err, "track", strconv.Itoa(t))
		}
		all = append(all, evs...)
		pos = start + size
	}

	// Merge by tick; ties keep track order, then file order within a track
	// (the stable sort over track-ordered input gives both).
	sort.SliceStable(all, func(i, j int) bool { return all[i].tick < all[j].tick })

	// Ticks to time through the tempo map. A tempo change applies from its
	// own tick on, so each delta is timed at the tempo before the event.
	//
	// Exact integer arithmetic, not a running float of seconds: elapsed
	// time is kept as Σ ticks·(µs per quarter), and an event's frame is
	// ⌊that · rate / (division · 10⁶)⌋ through a 128-bit product. Summing
	// float seconds put the demo song's 1.5 s downbeat at 1.4999999 s,
	// frame 71999 instead of 72000.
	s := &song{}
	usPerQuarter := uint64(500000) // 120 BPM until told otherwise
	var lastTick, tickUs uint64
	den := uint64(division) * 1_000_000
	toFrame := func(tickUs uint64) uint64 {
		hi, lo := bits.Mul64(tickUs, uint64(sampleRate))
		if hi >= den { // beyond any real song; fall back to floating point
			return uint64(float64(tickUs) * sampleRate / float64(den))
		}
		q, _ := bits.Div64(hi, lo, den)
		return q
	}
	for _, e := range all {
		tickUs += (e.tick - lastTick) * usPerQuarter
		lastTick = e.tick
		frame := toFrame(tickUs)
		switch {
		case e.tempo > 0:
			usPerQuarter = uint64(e.tempo)
		case e.eot:
			// timing only: it sets the length below
		default:
			s.events = append(s.events, songEvent{at: frame, status: e.status, d1: e.d1, d2: e.d2})
		}
		if frame > s.length {
			s.length = frame
		}
	}
	return s, nil
}

// parseTrack reads one MTrk payload into events stamped with absolute ticks.
func parseTrack(b []byte, track int) ([]smfEvent, error) {
	var (
		out     []smfEvent
		tick    uint64
		running uint8 // last channel status, for running status
		i       int
	)
	varlen := func() (uint64, error) {
		var v uint64
		for n := 0; n < 4; n++ {
			if i >= len(b) {
				return 0, serr.New("MIDI track ends inside a variable-length number")
			}
			c := b[i]
			i++
			v = v<<7 | uint64(c&0x7F)
			if c&0x80 == 0 {
				return v, nil
			}
		}
		return 0, serr.New("MIDI variable-length number longer than 4 bytes")
	}
	need := func(n int) error {
		if i+n > len(b) {
			return serr.New("MIDI track ends inside an event")
		}
		return nil
	}

	for i < len(b) {
		delta, err := varlen()
		if err != nil {
			return nil, err
		}
		tick += delta
		if err := need(1); err != nil {
			return nil, err
		}
		status := b[i]
		if status&0x80 == 0 {
			// Running status: this byte is data for the last channel status.
			if running == 0 {
				return nil, serr.New("MIDI data byte with no running status")
			}
			status = running
		} else {
			i++
		}

		switch {
		case status == 0xFF: // meta event
			if err := need(1); err != nil {
				return nil, err
			}
			kind := b[i]
			i++
			n, err := varlen()
			if err != nil {
				return nil, err
			}
			if err := need(int(n)); err != nil {
				return nil, err
			}
			switch {
			case kind == 0x51 && n == 3:
				tempo := uint32(b[i])<<16 | uint32(b[i+1])<<8 | uint32(b[i+2])
				if tempo > 0 {
					out = append(out, smfEvent{tick: tick, track: track, tempo: tempo})
				}
			case kind == 0x2F:
				out = append(out, smfEvent{tick: tick, track: track, eot: true})
				return out, nil // nothing after End of Track is part of the track
			}
			i += int(n)
		case status == 0xF0 || status == 0xF7: // sysex: skipped
			n, err := varlen()
			if err != nil {
				return nil, err
			}
			if err := need(int(n)); err != nil {
				return nil, err
			}
			i += int(n)
		case status >= 0x80 && status < 0xF0: // channel message
			running = status
			cmd := status & 0xF0
			e := smfEvent{tick: tick, track: track, status: status}
			if cmd == 0xC0 || cmd == 0xD0 {
				if err := need(1); err != nil {
					return nil, err
				}
				e.d1 = b[i]
				i++
			} else {
				if err := need(2); err != nil {
					return nil, err
				}
				e.d1, e.d2 = b[i], b[i+1]
				i += 2
			}
			out = append(out, e)
		default:
			// 0xF1-0xFE system common/real-time bytes don't belong in a file.
			return nil, serr.New("unexpected MIDI status byte in file", "status", strconv.Itoa(int(status)))
		}
	}
	return out, nil // no End of Track: keep what was read
}
