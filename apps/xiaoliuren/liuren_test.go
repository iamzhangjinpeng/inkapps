package main

import "testing"

func hexKeys(t *testing.T, positions []int) []string {
	t.Helper()
	out := make([]string, len(positions))
	for i, p := range positions {
		if p < 0 || p >= len(Hexagrams) {
			t.Fatalf("落宫下标越界: %d", p)
		}
		out[i] = Hexagrams[p].Key
	}
	return out
}

func TestStepsFor(t *testing.T) {
	cases := map[int]int{
		1:    0,
		2:    1,
		6:    5,
		7:    0,
		12:   5,
		13:   0,
		1000: 3,
	}
	for in, want := range cases {
		got, err := StepsFor(in)
		if err != nil {
			t.Fatalf("StepsFor(%d) unexpected err: %v", in, err)
		}
		if got != want {
			t.Errorf("StepsFor(%d) = %d, want %d", in, got, want)
		}
	}
	for _, bad := range []int{0, -1, -7} {
		if _, err := StepsFor(bad); err == nil {
			t.Errorf("StepsFor(%d) expected error", bad)
		}
	}
}

func TestHexagramFor(t *testing.T) {
	want := []string{"大安", "留连", "速喜", "赤口", "小吉", "空亡", "大安"}
	for i, w := range want {
		h, err := HexagramFor(i + 1)
		if err != nil {
			t.Fatalf("HexagramFor(%d) err: %v", i+1, err)
		}
		if h.Key != w {
			t.Errorf("HexagramFor(%d) = %s, want %s", i+1, h.Key, w)
		}
	}
}

func TestDivine(t *testing.T) {
	cases := []struct {
		in   []int
		want []string
	}{
		{[]int{3, 5, 8}, []string{"速喜", "大安", "留连"}},
		{[]int{2, 3, 5}, []string{"留连", "赤口", "留连"}},
		{[]int{1, 1, 1}, []string{"大安", "大安", "大安"}},
		{[]int{7, 15, 6}, []string{"大安", "速喜", "留连"}},
	}
	for _, c := range cases {
		got, err := Divine(c.in)
		if err != nil {
			t.Fatalf("Divine(%v) err: %v", c.in, err)
		}
		keys := hexKeys(t, got)
		for i := range c.want {
			if keys[i] != c.want[i] {
				t.Errorf("Divine(%v) = %v, want %v", c.in, keys, c.want)
				break
			}
		}
	}

	got, _ := Divine([]int{12, 30, 12})
	want := []int{5, 4, 3}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("Divine([12 30 12]) = %v, want %v", got, want)
			break
		}
	}

	if _, err := Divine([]int{1, 0, 1}); err == nil {
		t.Error("Divine([1 0 1]) expected error")
	}
}

// 参考实现：完全按「数到几就走几步」逐格模拟，不用任何取模公式。
func literalCount(start, count int) int {
	pos := start
	for i := 1; i < count; i++ {
		pos = (pos + 1) % NumHexagrams
	}
	return pos
}

func TestDivineMatchesLiteralCounting(t *testing.T) {
	for month := 1; month <= 12; month++ {
		for day := 1; day <= 30; day++ {
			for hour := 1; hour <= 12; hour++ {
				got, err := Divine([]int{month, day, hour})
				if err != nil {
					t.Fatal(err)
				}
				mp := literalCount(0, month)
				dp := literalCount(mp, day)
				hp := literalCount(dp, hour)
				if got[0] != mp || got[1] != dp || got[2] != hp {
					t.Fatalf("Divine([%d %d %d]) = %v, want [%d %d %d]", month, day, hour, got, mp, dp, hp)
				}
			}
		}
	}
}

func TestHourPositionFormula(t *testing.T) {
	for _, v := range [][3]int{{1, 1, 1}, {3, 5, 7}, {12, 30, 12}, {6, 18, 9}, {7, 1, 12}} {
		got, err := Divine([]int{v[0], v[1], v[2]})
		if err != nil {
			t.Fatal(err)
		}
		if got[2] != (v[0]+v[1]+v[2]-3)%6 {
			t.Errorf("inputs %v: hour pos %d", v, got[2])
		}
	}
}

func TestIsValidInput(t *testing.T) {
	if !IsValidInput(1) || !IsValidInput(MaxInput) {
		t.Error("1..1000 should be valid")
	}
	for _, bad := range []int{0, MaxInput + 1, -1} {
		if IsValidInput(bad) {
			t.Errorf("IsValidInput(%d) should be false", bad)
		}
	}
}

func TestStepsForUpperBound(t *testing.T) {
	if _, err := StepsFor(1001); err == nil {
		t.Error("StepsFor(1001) should fail")
	}
	if _, err := HexagramFor(0); err == nil {
		t.Error("HexagramFor(0) should fail")
	}
}
