// 农历换算，对应 cyber_taoist 的 src/core/lunar.js。
//
// 原项目跑在浏览器里，用 Intl 的中国历法直接换算；Kindle 上的原生 Go 程序没有
// ICU，因此这里内置一张 1900–2100 年的农历压缩表。表数据由 Node.js 的
// Intl.DateTimeFormat('zh-Hans-u-ca-chinese') 逐日生成，并与 ICU 对 1900-01-31
// 至 2100-12-31 共 73384 天逐日校验一致。
package main

import (
	"errors"
	"fmt"
	"time"
)

// ShichenNames 十二时辰名，索引 = 时辰序号 - 1。
var ShichenNames = [12]string{
	"子", "丑", "寅", "卯", "辰", "巳", "午", "未", "申", "酉", "戌", "亥",
}

// LunarResult 阳历时间换算出的农历数字，供小六壬起卦使用。
type LunarResult struct {
	Year    int
	Month   int // 1~12，闰月按本月计算
	Day     int // 1~30
	Shichen int // 1~12，23 点起为子时
	Leap    bool
}

const (
	lunarBaseYear = 1900
	lunarMinYear  = 1900
	lunarMaxYear  = 2100
)

// lunarBaseDate 对应公历 1900-01-31（农历 1900 年正月初一）；lunarMaxDate 为支持的最后一个公历日。
var (
	lunarBaseDate = time.Date(lunarBaseYear, 1, 31, 0, 0, 0, 0, time.UTC)
	lunarMaxDate  = time.Date(lunarMaxYear, 12, 31, 0, 0, 0, 0, time.UTC)
)

// lunarYearInfo 每年的农历编码：
//   - bit 0..3  闰月月份（0 表示无闰月）
//   - bit 4..15 第 1~12 月是否为大月（30 天），bit(4+i-1) 对应第 i 月
//   - bit 16    闰月是否为大月（30 天）
var lunarYearInfo = [201]uint32{
	0x0bd28, 0x07520, 0x0ea50, 0x0b2a5, 0x064b0, 0x0a9b0, 0x1aa64, 0x056a0, 0x0b590, 0x0baa2,
	0x07520, 0x0da56, 0x0b250, 0x0a4b0, 0x1a4b5, 0x02ad0, 0x056b0, 0x15b13, 0x0da90, 0x1e927,
	0x0e920, 0x0d250, 0x1d0d6, 0x0a560, 0x02b60, 0x1ad54, 0x06d40, 0x0ea90, 0x0f4a2, 0x0e920,
	0x06a66, 0x052b0, 0x0a570, 0x19565, 0x0b5a0, 0x06d40, 0x17613, 0x07490, 0x1b137, 0x0a930,
	0x052b0, 0x151b6, 0x0aad0, 0x056a0, 0x1da54, 0x0ba40, 0x0b490, 0x0d4b2, 0x0a950, 0x0aad7,
	0x05360, 0x0aad0, 0x1aca5, 0x0db20, 0x0da40, 0x1ea13, 0x0d4a0, 0x05958, 0x0a970, 0x05560,
	0x05756, 0x0ad50, 0x06d20, 0x07554, 0x0ea50, 0x064a0, 0x064f3, 0x0a9b0, 0x0ada7, 0x056a0,
	0x0b690, 0x0bb25, 0x0b520, 0x0b250, 0x0b2b4, 0x0a4b0, 0x0aab8, 0x02ad0, 0x056d0, 0x15a96,
	0x0da90, 0x0d920, 0x0e954, 0x0d250, 0x0e4da, 0x0a560, 0x02b60, 0x12b57, 0x06d50, 0x0ea90,
	0x0f525, 0x0e920, 0x0d260, 0x052e3, 0x0a570, 0x0ad68, 0x035a0, 0x06d50, 0x07695, 0x07490,
	0x06930, 0x0a9b4, 0x052b0, 0x0a5b0, 0x0aae2, 0x056a0, 0x0dd57, 0x0ba40, 0x0b490, 0x0d535,
	0x0a950, 0x052d0, 0x053d4, 0x0ab50, 0x0baa9, 0x05d20, 0x0da50, 0x1e8a6, 0x0e4a0, 0x0c950,
	0x0a9e4, 0x05560, 0x0ab50, 0x0ada2, 0x06d20, 0x07656, 0x0f250, 0x064a0, 0x06575, 0x04ab0,
	0x055b0, 0x056e3, 0x0b690, 0x0f52b, 0x0b520, 0x0b250, 0x1d0b6, 0x0a4b0, 0x04ab0, 0x02bb5,
	0x05ad0, 0x0b6a0, 0x0daa2, 0x0d920, 0x0ea57, 0x0d250, 0x0a550, 0x1a4d5, 0x04b60, 0x05b50,
	0x16d23, 0x0ec90, 0x0f928, 0x0e920, 0x0d260, 0x15166, 0x0a570, 0x04d60, 0x13654, 0x07550,
	0x07490, 0x074b3, 0x06930, 0x0aab7, 0x052b0, 0x0a5b0, 0x0aba5, 0x056a0, 0x0b650, 0x0baa4,
	0x0b490, 0x0d958, 0x0a950, 0x052d0, 0x056d6, 0x0ab50, 0x05aa0, 0x05d54, 0x0da50, 0x0d4a0,
	0x0e4d3, 0x0c960, 0x0cce7, 0x05560, 0x0ab50, 0x1ad25, 0x06d20, 0x0ea50, 0x072a4, 0x068b0,
	0x06978, 0x04ab0, 0x055b0, 0x15566, 0x0b6a0, 0x07520, 0x0b954, 0x0b450, 0x0a8b0, 0x0a4f2,
	0x04ab0,
}

// lunarYearDays 返回某个农历年的总天数（354~384 天）。
func lunarYearDays(info uint32) int {
	days := 0
	for i := 1; i <= 12; i++ {
		if info&(1<<uint(4+i-1)) != 0 {
			days += 30
		} else {
			days += 29
		}
	}
	if info&0xF != 0 {
		if info&(1<<16) != 0 {
			days += 30
		} else {
			days += 29
		}
	}
	return days
}

// HourToShichen 0~23 点 → 1~12 时辰（23 点起为子时）。
func HourToShichen(hour int) int {
	return ((hour+1)/2)%12 + 1
}

// LunarMonthLabel 农历月份的中文写法（正月、冬月、腊月）。
func LunarMonthLabel(month int) string {
	names := [13]string{"", "正月", "二月", "三月", "四月", "五月", "六月",
		"七月", "八月", "九月", "十月", "冬月", "腊月"}
	if month < 1 || month > 12 {
		return ""
	}
	return names[month]
}

// LunarMonthText 带闰月前缀的农历月份写法，例如「冬月」「闰二月」。
func LunarMonthText(lr LunarResult) string {
	label := LunarMonthLabel(lr.Month)
	if label == "" {
		return ""
	}
	if lr.Leap {
		return "闰" + label
	}
	return label
}

// LunarFromDate 阳历时间 → 农历数字（按本地时区的年月日时分）。
// 支持 1900-01-31 至 2100-12-31（含）。
func LunarFromDate(date time.Time) (LunarResult, error) {
	if date.IsZero() {
		return LunarResult{}, errors.New("时间无效")
	}
	y, m, d := date.Date()
	// 用 UTC 天序号计算整日差，避免夏令时/时区偏移干扰。
	dayStart := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	offset := int(dayStart.Sub(lunarBaseDate) / (24 * time.Hour))
	if offset < 0 || dayStart.After(lunarMaxDate) {
		return LunarResult{}, fmt.Errorf("农历仅支持 1900-01-31 至 2100-12-31（当前 %04d-%02d-%02d）", y, m, d)
	}

	idx := 0
	for idx < len(lunarYearInfo) && offset >= lunarYearDays(lunarYearInfo[idx]) {
		offset -= lunarYearDays(lunarYearInfo[idx])
		idx++
	}
	if idx >= len(lunarYearInfo) {
		return LunarResult{}, fmt.Errorf("农历换算超出支持范围（%d 年）", y)
	}

	info := lunarYearInfo[idx]
	leapMonth := int(info & 0xF)
	type lunarMonth struct {
		month int
		leap  bool
		days  int
	}
	months := make([]lunarMonth, 0, 13)
	for i := 1; i <= 12; i++ {
		days := 29
		if info&(1<<uint(4+i-1)) != 0 {
			days = 30
		}
		months = append(months, lunarMonth{month: i, days: days})
		if leapMonth == i {
			leapDays := 29
			if info&(1<<16) != 0 {
				leapDays = 30
			}
			months = append(months, lunarMonth{month: i, leap: true, days: leapDays})
		}
	}

	for _, mo := range months {
		if offset < mo.days {
			return LunarResult{
				Year:    lunarBaseYear + idx,
				Month:   mo.month,
				Day:     offset + 1,
				Shichen: HourToShichen(date.Hour()),
				Leap:    mo.leap,
			}, nil
		}
		offset -= mo.days
	}
	return LunarResult{}, errors.New("农历换算失败")
}
