package main

import "testing"

func TestParseIntInRange(t *testing.T) {
	cases := []struct {
		raw     string
		want    int
		wantErr bool
	}{
		{"", 0, false},
		{" ", 0, false},
		{"0", 0, false},
		{"2", 2, false},
		{" 1 ", 1, false},
		{"3", 0, true},
		{"-1", 0, true},
		{"two", 0, true},
	}
	for _, c := range cases {
		got, err := parseIntInRange(c.raw, 0, 0, 2)
		if (err != nil) != c.wantErr || (!c.wantErr && got != c.want) {
			t.Errorf("parseIntInRange(%q) = %d, %v; want %d, err=%v", c.raw, got, err, c.want, c.wantErr)
		}
	}
}
