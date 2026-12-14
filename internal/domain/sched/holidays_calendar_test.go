package sched

import "testing"

func TestCNYearCalendar2026(t *testing.T) {
	h, m := CNYearCalendar(2026)
	has := func(list []int, v int) bool {
		for _, x := range list {
			if x == v {
				return true
			}
		}
		return false
	}
	for _, d := range []int{20260101, 20260217, 20260405, 20260501, 20260619, 20260925, 20261001} {
		if !has(h, d) {
			t.Fatalf("expected %d to be a statutory holiday", d)
		}
	}
	for _, d := range []int{20260104, 20260214, 20261010} {
		if !has(m, d) {
			t.Fatalf("expected %d to be a makeup workday", d)
		}
	}
	if h2, m2 := CNYearCalendar(2101); len(h2) != 0 || len(m2) != 0 {
		t.Fatalf("expected empty calendar outside supported range")
	}
}
