package ui

import (
	"encoding/json"
	"os"
	"testing"
)

// testBank mirrors the source package's convention: exercise the real bank
// where it exists, skip where it doesn't, so a machine without downloaded
// soundbanks still runs a green suite.
func testBank(t *testing.T) string {
	t.Helper()
	const bank = "../../soundbanks/GeneralUser-GS.sf2"
	if _, err := os.Stat(bank); err != nil {
		t.Skipf("no test bank at %s; skipping bank-backed kit tests", bank)
	}
	return bank
}

// TestDrumKitOptionsFallback covers the two paths that must never yield an
// empty dropdown: no bank selected at all, and a path that can't be parsed.
func TestDrumKitOptionsFallback(t *testing.T) {
	for _, path := range []string{"", "/nonexistent/bank.sf2"} {
		kits := drumKitOptions(path, 0)
		if len(kits) != len(gmDrumKits) {
			t.Errorf("drumKitOptions(%q) = %d entries, want the %d-entry GS fallback",
				path, len(kits), len(gmDrumKits))
		}
	}
}

// TestDrumKitOptionsFromBank verifies the listing comes from the bank itself,
// not the GS table — for GeneralUser-GS the two genuinely differ (it names kit
// 25 "808/909" and adds a kit at 127).
func TestDrumKitOptionsFromBank(t *testing.T) {
	kits := drumKitOptions(testBank(t), 0)
	if len(kits) == 0 {
		t.Fatal("expected kits from the bank")
	}
	sameAsGS := len(kits) == len(gmDrumKits)
	if sameAsGS {
		for i := range kits {
			if kits[i] != gmDrumKits[i] {
				sameAsGS = false
				break
			}
		}
	}
	if sameAsGS {
		t.Error("kit list is identical to the GS fallback; bank presets were not read")
	}
	if kits[0].Prog != 0 {
		t.Errorf("first kit prog = %d, want 0", kits[0].Prog)
	}
}

// TestDrumKitOptionsPlaceholder pins the bank-switch case: a kit the new bank
// lacks still appears (in program order) so the select can keep showing the
// server's real state instead of snapping to another kit.
func TestDrumKitOptionsPlaceholder(t *testing.T) {
	const missing = 30 // between GS 25 and 32; no bank in the repo defines it
	kits := drumKitOptions(testBank(t), missing)

	idx := -1
	for i, k := range kits {
		if k.Prog == missing {
			idx = i
			break
		}
	}
	if idx < 0 {
		t.Fatalf("placeholder for kit %d missing from the list", missing)
	}
	if idx > 0 && kits[idx-1].Prog >= missing {
		t.Errorf("placeholder out of order: %d precedes %d", kits[idx-1].Prog, missing)
	}
	if idx < len(kits)-1 && kits[idx+1].Prog <= missing {
		t.Errorf("placeholder out of order: %d follows %d", kits[idx+1].Prog, missing)
	}

	// A kit the bank does define must not be duplicated by the placeholder path.
	present := drumKitOptions(testBank(t), 0)
	count := 0
	for _, k := range present {
		if k.Prog == 0 {
			count++
		}
	}
	if count != 1 {
		t.Errorf("kit 0 appears %d times, want 1", count)
	}
}

// TestProgramOptions (N-020): without a bank the dropdown is the GM table;
// with one it lists the bank's own bank-0 presets under the bank's names;
// either way the current program is always present.
func TestProgramOptions(t *testing.T) {
	for _, path := range []string{"", "/nonexistent/bank.sf2"} {
		if got := programOptions(path, 0); len(got) != 128 || got[40].Name != gmPrograms[40] {
			t.Errorf("programOptions(%q): %d entries, want the 128-entry GM table", path, len(got))
		}
	}

	opts := programOptions(testBank(t), 0)
	if len(opts) == 0 || opts[0].Prog != 0 {
		t.Fatalf("bank listing starts %v, want program 0 first", opts[:min(1, len(opts))])
	}
	differs := false
	for _, o := range opts {
		if o.Prog < 128 && o.Name != gmPrograms[o.Prog] {
			differs = true
			break
		}
	}
	if !differs {
		t.Error("every name matches the GM table; the bank's preset names were not used")
	}
	for i := 1; i < len(opts); i++ {
		if opts[i].Prog <= opts[i-1].Prog {
			t.Fatalf("not in program order at %d: %d after %d", i, opts[i].Prog, opts[i-1].Prog)
		}
	}
	t.Logf("GeneralUser bank 0: %d presets, e.g. %q", len(opts), opts[0].Name)
}

// TestWithCurrent: a program a bank lacks still shows (in program order) as
// its own entry, so the select keeps showing the server's real state instead
// of snapping to another instrument or kit. Pinned without a bank because
// the banks on hand fill every bank-0 program.
func TestWithCurrent(t *testing.T) {
	opts := []drumKitOption{{0, "a"}, {8, "b"}, {16, "c"}}
	got := withCurrent(opts, 10, "missing")
	want := []drumKitOption{{0, "a"}, {8, "b"}, {10, "missing"}, {16, "c"}}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	if got := withCurrent(opts, 8, "missing"); len(got) != 3 {
		t.Fatalf("present program duplicated: %v", got)
	}
	if got := withCurrent(opts, 99, "missing"); got[3].Prog != 99 {
		t.Fatalf("past-the-end placeholder not last: %v", got)
	}
}

// TestDrumNotes (N-018): the key map covers the whole GM percussion range
// (35-81) without gaps, every label is short enough for a key, and the JSON
// app.js reads is keyed by MIDI note.
func TestDrumNotes(t *testing.T) {
	for n := 35; n <= 81; n++ {
		if gmDrumNotes[n] == "" {
			t.Errorf("GM percussion note %d has no label", n)
		}
	}
	for n, name := range gmDrumNotes {
		if len([]rune(name)) > 11 {
			t.Errorf("note %d label %q is too long for a key", n, name)
		}
	}
	var decoded map[string]string
	if err := json.Unmarshal([]byte(drumNamesJSON()), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["36"] != "Kick" || decoded["42"] != "HH Closed" || len(decoded) != len(gmDrumNotes) {
		t.Fatalf("drumNamesJSON round trip: 36=%q 42=%q (%d entries)", decoded["36"], decoded["42"], len(decoded))
	}
}
