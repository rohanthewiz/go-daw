package tutorial

import (
	"strings"
	"testing"
)

// TestMidiParsing pins the scientific-pitch → MIDI mapping. C4 = 60 is the
// anchor the whole UI (piano base, lessons) is built around.
func TestMidiParsing(t *testing.T) {
	cases := map[string]int{
		"C4":  60,
		"C#4": 61,
		"A4":  69, // 440 Hz reference
		"C5":  72,
		"E5":  76,
		"F#3": 54,
		"C0":  12,
	}
	for name, want := range cases {
		if got := midi(name); got != want {
			t.Errorf("midi(%q) = %d, want %d", name, got, want)
		}
	}
}

// TestCatalogInvariants checks what the client assumes about every built-in
// lesson: after it shifts the keyboard base down to the C at or below the
// lesson's lowest note, every note of the lesson must land on one of the 25
// visible keys — otherwise guide rings would point off-screen.
func TestCatalogInvariants(t *testing.T) {
	for _, l := range Lessons() {
		if l.Name == "" || l.Desc == "" || len(l.Steps) == 0 {
			t.Fatalf("lesson %q: missing name, desc, or steps", l.Name)
		}

		low := 128
		for _, s := range l.Steps {
			if len(s.Notes) == 0 || s.Label == "" || s.Beats <= 0 {
				t.Fatalf("lesson %q: step %+v missing notes, label, or duration", l.Name, s)
			}
			for _, n := range s.Notes {
				if n < low {
					low = n
				}
			}
		}

		base := low / 12 * 12 // client's fitBase: C at or below the lowest note
		for _, s := range l.Steps {
			for _, n := range s.Notes {
				if n < base || n > base+24 {
					t.Errorf("lesson %q: note %d outside visible window %d..%d",
						l.Name, n, base, base+24)
				}
			}
		}
	}
}

// TestStepLengthsInBeats pins the beat unit the client multiplies by the
// metronome's beat interval (N-058): a plain melody token is one beat, a
// held one ("C4-") two. If these drift, the Listen demo stops landing on
// the clicks its count-in just played.
func TestStepLengthsInBeats(t *testing.T) {
	got := melody("C4 E4- G4")
	want := []float64{1, 2, 1}
	if len(got) != len(want) {
		t.Fatalf("melody produced %d steps, want %d", len(got), len(want))
	}
	for i, s := range got {
		if s.Beats != want[i] {
			t.Errorf("step %d (%s): %v beats, want %v", i, s.Label, s.Beats, want[i])
		}
	}

	// Every built-in step is a whole number of beats, so with the metronome
	// playing along each step change falls on a click.
	for _, l := range Lessons() {
		for i, s := range l.Steps {
			if s.Beats != float64(int(s.Beats)) {
				t.Errorf("lesson %q step %d: %v beats is not a whole beat", l.Name, i, s.Beats)
			}
		}
	}
}

// TestFindAndSlug (N-013): a lesson take is named lesson-<slug>-<stamp>, so
// every catalog lesson must resolve by name and have a slug that is a valid
// recorder prefix once "lesson-" is added (1..64 bytes of [a-z0-9-], see
// record.StartNamed), distinct from every other lesson's so two lessons'
// takes never share a name.
func TestFindAndSlug(t *testing.T) {
	seen := map[string]string{}
	for _, l := range Lessons() {
		got, found := Find(l.Name)
		if !found || got.Name != l.Name {
			t.Errorf("Find(%q) = %q, %v", l.Name, got.Name, found)
		}
		slug := l.Slug()
		prefix := "lesson-" + slug
		if len(prefix) > 64 || slug == "" || slug[0] == '-' || slug[len(slug)-1] == '-' {
			t.Errorf("lesson %q: slug %q unusable as a take prefix", l.Name, slug)
		}
		for _, c := range slug {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				t.Errorf("lesson %q: slug %q has %q", l.Name, slug, c)
			}
		}
		if other, dup := seen[slug]; dup {
			t.Errorf("lessons %q and %q share slug %q", other, l.Name, slug)
		}
		seen[slug] = l.Name
	}

	if _, found := Find("../../etc/passwd"); found {
		t.Error("Find matched a name not in the catalog")
	}

	cases := map[string]string{
		"3 · Mary Had a Little Lamb": "3-mary-had-a-little-lamb",
		"7 · Pop Progression":        "7-pop-progression",
		"  Ünïcode -- only?? ":       "n-code-only",
		"···":                        "lesson",
	}
	for name, want := range cases {
		if got := (Lesson{Name: name}).Slug(); got != want {
			t.Errorf("Slug(%q) = %q, want %q", name, got, want)
		}
	}
	// Cut to maxSlugLen (48) right after a word: the dash that would end
	// the slug is trimmed too.
	long := (Lesson{Name: strings.Repeat("a", 47) + " bbbb"}).Slug()
	if want := strings.Repeat("a", 47); long != want {
		t.Errorf("long slug = %q, want %q", long, want)
	}
}
