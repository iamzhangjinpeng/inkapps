package screensaver

import "testing"

func TestMergeBlanketState(t *testing.T) {
	cases := []struct {
		name     string
		saved    string
		unloaded []string
		want     string
	}{
		{
			// Normal first start: nothing saved yet, capture live stock modules.
			name:     "fresh capture",
			saved:    "",
			unloaded: []string{"screensaver"},
			want:     "screensaver",
		},
		{
			// Crash recovery: daemon died after unloading, file still holds the record
			// while blanket no longer lists the stock modules. The record must survive.
			name:     "stale record preserved after crash",
			saved:    "screensaver",
			unloaded: nil,
			want:     "screensaver",
		},
		{
			name:     "stale multi-module record preserved",
			saved:    "screensaver ad_screensaver\n",
			unloaded: []string{"ad_screensaver"},
			want:     "screensaver ad_screensaver",
		},
		{
			name:     "previous none record replaced by fresh capture",
			saved:    "none",
			unloaded: []string{"screensaver", "ad_screensaver"},
			want:     "screensaver ad_screensaver",
		},
		{
			name:     "no stock renderer on either side",
			saved:    "",
			unloaded: nil,
			want:     "none",
		},
		{
			name:     "blank record treated as empty",
			saved:    "  \n",
			unloaded: []string{"screensaver"},
			want:     "screensaver",
		},
	}
	for _, tc := range cases {
		if got := mergeBlanketState(tc.saved, tc.unloaded); got != tc.want {
			t.Errorf("%s: mergeBlanketState(%q, %v) = %q, want %q", tc.name, tc.saved, tc.unloaded, got, tc.want)
		}
	}
}
