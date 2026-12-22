package main

import (
	"testing"
	"time"
)

func localDate(y, m, d, h, min int) time.Time {
	return time.Date(y, time.Month(m), d, h, min, 0, 0, time.Local)
}

func TestHourToShichen(t *testing.T) {
	cases := map[int]int{
		23: 1, 0: 1, 1: 2, 2: 2, 3: 3, 11: 7, 22: 12,
	}
	for h, want := range cases {
		if got := HourToShichen(h); got != want {
			t.Errorf("HourToShichen(%d) = %d, want %d", h, got, want)
		}
	}
}

func TestLunarFromDate(t *testing.T) {
	cases := []struct {
		name string
		date time.Time
		want LunarResult
	}{
		{"2024 年春节（正月初一）", localDate(2024, 2, 10, 10, 0), LunarResult{2024, 1, 1, 6, false}},
		{"闰二月初一", localDate(2023, 3, 22, 10, 0), LunarResult{2023, 2, 1, 6, true}},
		{"九月十五", localDate(2024, 10, 17, 11, 50), LunarResult{2024, 9, 15, 7, false}},
		{"腊月廿九深夜（子时）", localDate(2025, 1, 28, 23, 30), LunarResult{2024, 12, 29, 1, false}},
		{"2026 春节", localDate(2026, 2, 17, 0, 5), LunarResult{2026, 1, 1, 1, false}},
		{"闰四月初一", localDate(2020, 5, 23, 12, 0), LunarResult{2020, 4, 1, 7, true}},
		{"闰十一月初一（2033 特例）", localDate(2033, 12, 22, 9, 0), LunarResult{2033, 11, 1, 6, true}},
		{"表中首日 1900-01-31", localDate(1900, 1, 31, 8, 0), LunarResult{1900, 1, 1, 5, false}},
		{"2026-12-22 十一月十四", localDate(2026, 12, 22, 12, 0), LunarResult{2026, 11, 14, 7, false}},
		{"表中末日 2100-12-31", localDate(2100, 12, 31, 10, 0), LunarResult{2100, 12, 1, 6, false}},
	}
	for _, c := range cases {
		got, err := LunarFromDate(c.date)
		if err != nil {
			t.Fatalf("%s: unexpected err: %v", c.name, err)
		}
		if got != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestLunarFromDateOutOfRange(t *testing.T) {
	if _, err := LunarFromDate(localDate(1900, 1, 30, 12, 0)); err == nil {
		t.Error("1900-01-30 should be out of range")
	}
	if _, err := LunarFromDate(localDate(1900, 1, 1, 12, 0)); err == nil {
		t.Error("1900-01-01 should be out of range")
	}
	if _, err := LunarFromDate(localDate(2101, 2, 15, 12, 0)); err == nil {
		t.Error("2101-02-15 should be out of range")
	}
	if _, err := LunarFromDate(time.Time{}); err == nil {
		t.Error("zero time should error")
	}
}

func TestLunarFormatting(t *testing.T) {
	if LunarMonthLabel(1) != "正月" || LunarMonthLabel(11) != "冬月" || LunarMonthLabel(12) != "腊月" {
		t.Errorf("unexpected month labels: %q %q %q", LunarMonthLabel(1), LunarMonthLabel(11), LunarMonthLabel(12))
	}
	if LunarMonthLabel(0) != "" || LunarMonthLabel(13) != "" {
		t.Error("invalid month should give empty label")
	}
	if ShichenNames[0] != "子" || ShichenNames[11] != "亥" {
		t.Errorf("unexpected shichen names: %v", ShichenNames)
	}
}

func TestLunarOutOfRange(t *testing.T) {
	if _, err := LunarFromDate(time.Date(2101, 1, 1, 0, 0, 0, 0, time.Local)); err == nil {
		t.Error("2101-01-01 should be out of supported range")
	}
	if _, err := LunarFromDate(time.Date(1900, 1, 30, 0, 0, 0, 0, time.Local)); err == nil {
		t.Error("1900-01-30 should be out of supported range")
	}
}
