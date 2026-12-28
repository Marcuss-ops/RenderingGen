package overlay

import "testing"

func TestParseASSCuesRejectsMalformedDialogue(t *testing.T) {
	raw := []byte("Dialogue: 0,0:00:00.00,0:00:01.00,Default,,0,0,0\n")
	if _, err := parseASSCues(raw, 30, 1); err == nil {
		t.Fatal("malformed Dialogue row must be rejected, not skipped")
	}
}

func TestParseASSCuesRejectsMoreThanTwoLines(t *testing.T) {
	raw := []byte("Dialogue: 0,0:00:00.00,0:00:01.00,Default,,0,0,0,,uno\\Ndue\\Ntre\n")
	if _, err := parseASSCues(raw, 30, 1); err == nil {
		t.Fatal("a three-line cue must be rejected by the two-line contract")
	}
}

func TestParseASSCuesRejectsOverlappingCues(t *testing.T) {
	raw := []byte("Dialogue: 0,0:00:00.00,0:00:02.00,Default,,0,0,0,,prima\n" +
		"Dialogue: 0,0:00:01.00,0:00:03.00,Default,,0,0,0,,seconda\n")
	if _, err := parseASSCues(raw, 30, 1); err == nil {
		t.Fatal("two cues active in the same frame must be rejected")
	}
}

func TestParseASSCuesRejectsZeroLengthCue(t *testing.T) {
	raw := []byte("Dialogue: 0,0:00:01.00,0:00:01.00,Default,,0,0,0,,vuoto\n")
	if _, err := parseASSCues(raw, 30, 1); err == nil {
		t.Fatal("zero-length cue must be rejected, not silently dropped")
	}
}

func TestParseASSCuesAcceptsValidTwoLineSequentialCues(t *testing.T) {
	raw := []byte("Dialogue: 0,0:00:00.50,0:00:02.00,Default,,0,0,0,,Prima\\Nseconda\n" +
		"Dialogue: 0,0:00:03.00,0:00:04.00,Default,,0,0,0,,Dopo\n")
	cues, err := parseASSCues(raw, 30, 1)
	if err != nil {
		t.Fatalf("valid sequential cues rejected: %v", err)
	}
	if len(cues) != 2 {
		t.Fatalf("expected 2 cues, got %d", len(cues))
	}
	if cues[0].Text != "Prima\nseconda" {
		t.Fatalf("unexpected first cue text: %q", cues[0].Text)
	}
}
