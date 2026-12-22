package ui

import "testing"

// A bad keyword counted by zero is good news, not a red row.
func TestVerdictColoursZeroCountedKeywords(t *testing.T) {
	s := testStyle(true)
	c := s.th.Colors
	cases := []struct {
		value string
		red   bool
	}{
		{"profile plugin copies in step (5 profiles: 86 same, 0 drift, 0 missing-copy, 21 orphan)", false},
		{"0 missing-copy", false},
		{"no errors", false},
		{"1 missing-copy", true},
		{"missing", true},
		{"0 drift, 2 missing", true},
		{"0 missing, 3 missing", true},
		{"10 missing", true},
		{"x0 missing", true},
		{"2.0 missing", true},
		{"build error", true},
		{"0 error", false},
		{"disabled, NOT updated", true}, // text alone still triggers; rows needing calm carry a verdict
	}
	for _, tc := range cases {
		dot, val := s.verdictColours(Row{Key: "k", Value: tc.value})
		if got := dot == c.Err && val == c.Err; got != tc.red {
			t.Errorf("%q: red=%v, want %v (dot %q val %q)", tc.value, got, tc.red, dot, val)
		}
	}
	// an explicit verdict is never overridden by keywords
	good := VerdictGood
	if dot, val := s.verdictColours(Row{Key: "Plugins", Value: "up to date; x: disabled, not updated", Verdict: &good}); dot != c.OK || val != "" {
		t.Errorf("explicit Good verdict: dot %q val %q", dot, val)
	}
}
