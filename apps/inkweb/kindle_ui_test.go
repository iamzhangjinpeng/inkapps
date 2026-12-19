package main

import "testing"

func TestSavedCorePattern(t *testing.T) {
	cases := []struct {
		name string
		live string
		want string
	}{
		{name: "normal stock value", live: "|/usr/bin/stackdump\n", want: "|/usr/bin/stackdump"},
		{name: "kernel default", live: "core\n", want: "core"},
		{name: "empty", live: "", want: ""},
		{name: "blank", live: " \n", want: ""},
		// Leftover sentinel from an abnormal exit must not be recorded as the original,
		// otherwise restoring it would disable core dumps for the rest of the boot.
		{name: "our sentinel falls back to kernel default", live: "|/bin/true\n", want: "core"},
	}
	for _, tc := range cases {
		if got := savedCorePattern(tc.live); got != tc.want {
			t.Errorf("%s: savedCorePattern(%q) = %q, want %q", tc.name, tc.live, got, tc.want)
		}
	}
}
