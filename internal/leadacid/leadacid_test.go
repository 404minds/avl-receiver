package leadacid

import (
	"math"
	"testing"
)

func TestPercent(t *testing.T) {
	cases := []struct {
		mv   int
		want int32
	}{
		{0, 0}, {57, 0}, {11360, 0}, // not reported / not on vehicle power / chart floor
		{11510, 10}, {11810, 30}, {12100, 50}, {12370, 70}, {12620, 90}, {12730, 100}, // chart points
		{12567, 85}, {11416, 3}, {14357, 100}, {28087, 100}, // the examples sent to the client
		{12372, 70}, {14051, 100}, {12194, 56}, // GV200 fixtures
		{24200, 50}, {22720, 0}, {25460, 100}, // 24 V: chart doubled
		{16306, 100}, {65535, 100},
	}
	for _, c := range cases {
		if got := Percent(c.mv); got != c.want {
			t.Errorf("Percent(%d) = %d, want %d", c.mv, got, c.want)
		}
	}
}

func TestPercentBounds(t *testing.T) {
	// 18 V splits 12 V from 24 V systems: a 12 V system past it (regulator fault) reads as a flat
	// 24 V one, and a 24 V one drained below it as a full 12 V one. Locked here so a change is deliberate.
	for mv, want := range map[int]int32{18000: 100, 18001: 0, -1: 0, math.MinInt: 0, math.MaxInt: 100} {
		if got := Percent(mv); got != want {
			t.Errorf("Percent(%d) = %d, want %d", mv, got, want)
		}
	}
	// every uint16 reading (Teltonika IO 66): 0–100 and never falling as the voltage rises within a system
	prev := int32(0)
	for mv := 0; mv <= 65535; mv++ {
		if mv == 18001 {
			prev = 0
		}
		p := Percent(mv)
		if p < prev || p > 100 {
			t.Fatalf("Percent(%d) = %d after %d", mv, p, prev)
		}
		prev = p
	}
}

func FuzzPercent(f *testing.F) {
	for _, mv := range []int{0, 11360, 12567, 18000, 18001, 28087, -1} {
		f.Add(mv)
	}
	f.Fuzz(func(t *testing.T, mv int) {
		if p := Percent(mv); p < 0 || p > 100 {
			t.Fatalf("Percent(%d) = %d", mv, p)
		}
	})
}
