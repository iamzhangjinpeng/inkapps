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
	if got := LunarMonthText(LunarResult{Month: 11}); got != "冬月" {
		t.Errorf("LunarMonthText(11) = %q", got)
	}
	if got := LunarMonthText(LunarResult{Month: 2, Leap: true}); got != "闰二月" {
		t.Errorf("LunarMonthText(leap 2) = %q", got)
	}
	if got := LunarMonthText(LunarResult{Month: 0}); got != "" {
		t.Errorf("LunarMonthText(0) = %q", got)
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

func lunarYearDaysFromMonths(info uint32) int {
	leapMonth := int(info & 0xF)
	total := 0
	for i := 1; i <= 12; i++ {
		if info&(1<<uint(4+i-1)) != 0 {
			total += 30
		} else {
			total += 29
		}
		if leapMonth == i {
			if info&(1<<16) != 0 {
				total += 30
			} else {
				total += 29
			}
		}
	}
	return total
}

func TestLunarYearTableIntegrity(t *testing.T) {
	if len(lunarYearInfo) != lunarMaxYear-lunarMinYear+1 {
		t.Fatalf("table has %d years, want %d", len(lunarYearInfo), lunarMaxYear-lunarMinYear+1)
	}
	for i, info := range lunarYearInfo {
		leapMonth := int(info & 0xF)
		if leapMonth > 12 {
			t.Errorf("year %d: invalid leap month %d", lunarMinYear+i, leapMonth)
		}
		monthsDays := lunarYearDaysFromMonths(info)
		if got := lunarYearDays(info); got != monthsDays {
			t.Errorf("year %d: lunarYearDays=%d, months sum=%d", lunarMinYear+i, got, monthsDays)
		}
		if monthsDays < 353 || monthsDays > 385 {
			t.Errorf("year %d: implausible year length %d", lunarMinYear+i, monthsDays)
		}
	}
	// 1900-01-31 至 2100-12-31 共 73384 天；前 200 个农历年结束于 2100-02-09。
	wantRangeDays := int(lunarMaxDate.Sub(lunarBaseDate)/(24*time.Hour)) + 1
	if wantRangeDays != 73384 {
		t.Fatalf("supported range = %d days, want 73384", wantRangeDays)
	}
	first200 := 0
	for _, info := range lunarYearInfo[:200] {
		first200 += lunarYearDays(info)
	}
	if first200 != 73058 {
		t.Fatalf("first 200 lunar years = %d days, want 73058", first200)
	}
	start2100 := time.Date(1900, 1, 31, 0, 0, 0, 0, time.UTC).AddDate(0, 0, first200)
	if y, m, d := start2100.Date(); y != 2100 || m != 2 || d != 9 {
		t.Fatalf("lunar year 2100 starts at %04d-%02d-%02d, want 2100-02-09", y, m, d)
	}
	if rem := wantRangeDays - first200; lunarYearDays(lunarYearInfo[200]) < rem {
		t.Fatalf("lunar year 2100 has %d days, need at least %d", lunarYearDays(lunarYearInfo[200]), rem)
	}
}

// 逐日遍历完整支持区间，检查每天都能换算且月/日连续无断裂。
func TestLunarCoversWholeRange(t *testing.T) {
	var prev LunarResult
	hasPrev := false
	// 用 UTC 正午逐日步进，避开部分时区历史夏令时切换时本地零点不存在的问题。
	start := time.Date(1900, 1, 31, 12, 0, 0, 0, time.UTC)
	end := time.Date(2100, 12, 31, 12, 0, 0, 0, time.UTC)
	count := 0
	for day := start; !day.After(end); day = day.AddDate(0, 0, 1) {
		lr, err := LunarFromDate(day)
		if err != nil {
			t.Fatalf("%s: %v", day.Format("2006-01-02"), err)
		}
		if lr.Month < 1 || lr.Month > 12 || lr.Day < 1 || lr.Day > 30 || lr.Shichen < 1 || lr.Shichen > 12 {
			t.Fatalf("%s: invalid lunar result %+v", day.Format("2006-01-02"), lr)
		}
		if hasPrev {
			sameMonth := lr.Year == prev.Year && lr.Leap == prev.Leap && lr.Month == prev.Month
			if sameMonth {
				if lr.Day != prev.Day+1 {
					t.Fatalf("%s: lunar day jumped from %d to %d within month", day.Format("2006-01-02"), prev.Day, lr.Day)
				}
			} else if lr.Day != 1 {
				t.Fatalf("%s: lunar month/year changed but day=%d", day.Format("2006-01-02"), lr.Day)
			}
		}
		prev = lr
		hasPrev = true
		count++
	}
	if count != 73384 {
		t.Fatalf("walked %d days, want 73384", count)
	}
	if prev.Year != 2100 || prev.Month != 12 || prev.Day != 1 || prev.Leap {
		t.Fatalf("2100-12-31 lunar = %+v, want 2100-12-01 non-leap", prev)
	}
}
