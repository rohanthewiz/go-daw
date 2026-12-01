package source

import (
	"bytes"
	"os"
	"testing"

	"github.com/sinshu/go-meltysynth/meltysynth"
)

// smfFile assembles a Standard MIDI File from track payloads (each without
// its MTrk header), at 480 ticks per quarter.
func smfFile(format uint16, tracks ...[]byte) []byte {
	out := []byte{'M', 'T', 'h', 'd', 0, 0, 0, 6, 0, byte(format), 0, byte(len(tracks)), 0x01, 0xE0}
	for _, tr := range tracks {
		n := len(tr)
		out = append(out, 'M', 'T', 'r', 'k', byte(n>>24), byte(n>>16), byte(n>>8), byte(n))
		out = append(out, tr...)
	}
	return out
}

// TestParseSMF (N-017) pins the parser on a hand-assembled format-1 file:
// two tracks merged by tick (track 0 first on a tie), a tempo change from
// 120 to 60 BPM timing everything after it, running status across a sysex
// and a text meta event, and the length running to the last End of Track.
func TestParseSMF(t *testing.T) {
	tempoTrack := []byte{
		0x00, 0xFF, 0x58, 0x04, 4, 2, 24, 8, // time signature: skipped
		0x83, 0x60, 0xFF, 0x51, 0x03, 0x0F, 0x42, 0x40, // tick 480: tempo 1,000,000 µs/q (60 BPM)
		0x00, 0xFF, 0x2F, 0x00, // end of track at 480
	}
	music := []byte{
		0x00, 0xC0, 40, // tick 0: program 40
		0x00, 0xB0, 7, 100, // tick 0: CC7 = 100
		0x00, 10, 64, // running status: CC10 = 64
		0x00, 0xF0, 0x02, 0x7E, 0xF7, // sysex: skipped, running status kept
		0x00, 0xFF, 0x01, 0x02, 'h', 'i', // text meta: skipped
		0x00, 11, 90, // running status still 0xB0: CC11 = 90
		0x00, 0x90, 60, 100, // tick 0: note on
		0x87, 0x40, 60, 0, // tick 960 (running status 0x90): note on vel 0
		0x83, 0x60, 0xFF, 0x2F, 0x00, // end of track at tick 1440
	}
	sg, err := parseSMF(smfFile(1, tempoTrack, music), 48000)
	if err != nil {
		t.Fatal(err)
	}
	want := []songEvent{
		{0, 0xC0, 40, 0},
		{0, 0xB0, 7, 100},
		{0, 0xB0, 10, 64},
		{0, 0xB0, 11, 90},
		{0, 0x90, 60, 100},
		// 480 ticks at 120 BPM (0.5 s) + 480 at 60 BPM (1 s) = 1.5 s
		{72000, 0x90, 60, 0},
	}
	if len(sg.events) != len(want) {
		t.Fatalf("events = %+v, want %+v", sg.events, want)
	}
	for i := range want {
		if sg.events[i] != want[i] {
			t.Errorf("event %d = %+v, want %+v", i, sg.events[i], want[i])
		}
	}
	// Last End of Track at tick 1440: 1.5 s + 480 ticks at 60 BPM = 2.5 s.
	if sg.length != 120000 {
		t.Errorf("length = %d frames, want 120000 (2.5 s)", sg.length)
	}

	for name, bad := range map[string][]byte{
		"not a midi file": []byte("RIFF....WAVEfmt "),
		"format 2":        smfFile(2, music),
		"truncated event": smfFile(0, []byte{0x00, 0x90, 60}),
		"orphan data":     smfFile(0, []byte{0x00, 60, 100}),
	} {
		if _, err := parseSMF(bad, 48000); err == nil {
			t.Errorf("%s: parsed without error", name)
		}
	}
}

// TestParseSMFMatchesMeltysynthLength: on the repo's demo song and the test
// song, the parser's length agrees with meltysynth's own reader (the only
// timeline figure it exports), so songs time the same as before N-017.
func TestParseSMFMatchesMeltysynthLength(t *testing.T) {
	paths := []string{writeTestMidi(t)}
	if _, err := os.Stat("../../midifiles/demo.mid"); err == nil {
		paths = append(paths, "../../midifiles/demo.mid")
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		mf, err := meltysynth.NewMidiFile(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		sg, err := parseSMF(data, 48000)
		if err != nil {
			t.Fatal(err)
		}
		want := uint64(mf.GetLength().Seconds() * 48000)
		if d := int64(sg.length) - int64(want); d < -1 || d > 1 {
			t.Errorf("%s: length %d frames, meltysynth %d", path, sg.length, want)
		}
		ons, offs := 0, 0
		for _, e := range sg.events {
			switch {
			case e.status&0xF0 == 0x90 && e.d2 > 0:
				ons++
			case e.status&0xF0 == 0x80 || e.status&0xF0 == 0x90:
				offs++
			}
		}
		if ons == 0 || ons != offs {
			t.Errorf("%s: %d note-ons, %d note-offs", path, ons, offs)
		}
	}
}

// recSink records what a sequencer sends.
type recSink struct{ msgs [][4]int32 }

func (r *recSink) ProcessMidiMessage(ch, cmd, d1, d2 int32) {
	r.msgs = append(r.msgs, [4]int32{ch, cmd, d1, d2})
}

// TestChase (N-017): a seek replays every program, controller and bend
// message before the target, never a note, and resumes at the first message
// at or after it.
func TestChase(t *testing.T) {
	sg := &song{events: []songEvent{
		{0, 0xC2, 40, 0},      // program 40 on channel 3
		{0, 0xB2, 7, 100},     // volume
		{0, 0x92, 60, 100},    // note on: not chased
		{24000, 0x82, 60, 0},  // note off: not chased
		{48000, 0xE2, 0, 80},  // pitch bend
		{48000, 0x92, 64, 90}, // note on at 1 s: not chased
		{57600, 0xC2, 41, 0},  // program 41 at 1.2 s: after the target
	}, length: 96000}
	var sink recSink
	next, pos := sg.chase(&sink, 52800) // 1.1 s
	want := [][4]int32{{2, 0xC0, 40, 0}, {2, 0xB0, 7, 100}, {2, 0xE0, 0, 80}}
	if len(sink.msgs) != len(want) {
		t.Fatalf("chased %v, want %v", sink.msgs, want)
	}
	for i := range want {
		if sink.msgs[i] != want[i] {
			t.Fatalf("chased %v, want %v", sink.msgs, want)
		}
	}
	if next != 6 || pos != 52800 {
		t.Fatalf("resume at index %d frame %d, want 6 and 52800", next, pos)
	}
}

// TestMidiPlayerSeek (N-017): a seek while playing moves the song position
// (block-aligned) and playback continues from there; a seek while stopped
// parks the playhead (paused) so Play starts from it; seeks are clamped.
func TestMidiPlayerSeek(t *testing.T) {
	p := testMidiPlayer(t)
	l, r := make([]float32, 256), make([]float32, 256)

	p.Play()
	p.Read(l, r)
	p.Seek(0.3)
	p.Read(l, r)
	if pos := p.PosSeconds(); pos < 0.3-0.002 || pos > 0.3+256.0/48000+0.002 {
		t.Fatalf("after Seek(0.3) and one block: pos %.4f", pos)
	}
	if p.PlayState() != "playing" {
		t.Fatalf("seek while playing: state %q", p.PlayState())
	}

	p.Stop()
	p.Read(l, r)
	p.Seek(0.2)
	p.Read(l, r)
	if p.PlayState() != "paused" {
		t.Fatalf("seek while stopped: state %q, want paused (playhead parked)", p.PlayState())
	}
	if pos := p.PosSeconds(); pos < 0.2-0.002 || pos > 0.2+0.002 {
		t.Fatalf("parked at %.4f, want 0.2", pos)
	}
	p.Play()
	p.Read(l, r)
	if pos := p.PosSeconds(); pos < 0.2 {
		t.Fatalf("Play after a parked seek restarted from %.4f, want from 0.2", pos)
	}

	p.Seek(99)
	p.Read(l, r)
	if pos := p.PosSeconds(); pos != p.LengthSeconds() {
		t.Fatalf("Seek past the end: pos %.4f, want the length %.4f", pos, p.LengthSeconds())
	}
}

// TestSequencerMatchesMeltysynth renders the demo song through the player's
// sequencer and through meltysynth's MidiFileSequencer (same bank, same
// synth settings) and requires the same samples, which proves the parser
// and sequencer send meltysynth's messages, in its order, in its blocks.
//
// One deliberate difference has to be taken out first. meltysynth advances
// its clock by a truncated 1,333,333 ns per 64-frame block, so a message due
// exactly on a block boundary goes out one block late there (at 0.5 s in the
// demo song: block 375 starts at 499,999,875 ns by its clock). This
// sequencer counts frames and sends it on time. The test retimes a copy of
// the song onto meltysynth's clock (first block whose truncated start time
// reaches the message), and then the two must agree sample for sample.
func TestSequencerMatchesMeltysynth(t *testing.T) {
	const path = "../../midifiles/demo.mid"
	if _, err := os.Stat(path); err != nil {
		t.Skip("no demo song")
	}
	bank := testBank(t)
	p, err := NewMidiPlayer(bank, path, 48000, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Retime onto meltysynth's block clock. A message's time in ns is
	// at·1e9/48000 (exact for the boundary cases; parse rounding is far
	// below a block otherwise).
	const blockNs = 1333333 // time.Duration(1e9 * 64 / 48000), truncated
	retimed := *p.song
	retimed.events = append([]songEvent(nil), p.song.events...)
	moved := 0
	for i, e := range retimed.events {
		ns := e.at * 1e9 / 48000
		k := (ns + blockNs - 1) / blockNs // first block with k·blockNs >= ns
		ours := (e.at + 63) / 64 * 64     // the block start this sequencer sends it at
		if k*64 != ours {
			moved++
		}
		retimed.events[i].at = k * 64
	}
	p.song = &retimed

	sf, _ := loadBank(bank)
	ref, _ := meltysynth.NewSynthesizer(sf, meltysynth.NewSynthesizerSettings(48000))
	data, _ := os.ReadFile(path)
	mf, _ := meltysynth.NewMidiFile(bytes.NewReader(data))
	seq := meltysynth.NewMidiFileSequencer(ref)
	seq.Play(mf, false)
	p.Play()

	l, r := make([]float32, 256), make([]float32, 256)
	rl, rr := make([]float32, 256), make([]float32, 256)
	for frame := 0; frame < int(p.LengthSeconds()*48000); frame += 256 {
		p.Read(l, r)
		seq.Render(rl, rr)
		for i := range l {
			if l[i] != rl[i] || r[i] != rr[i] {
				t.Fatalf("frame %d: %g/%g, meltysynth %g/%g (%d messages retimed)", frame+i, l[i], r[i], rl[i], rr[i], moved)
			}
		}
	}
	t.Logf("sample-exact over %.1f s; %d of %d messages go out a block later in meltysynth (truncated clock)", p.LengthSeconds(), moved, len(p.song.events))
}
