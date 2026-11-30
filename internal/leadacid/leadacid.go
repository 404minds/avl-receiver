// Package leadacid turns a vehicle battery voltage into a state-of-charge percentage.
package leadacid

// chart is the published 12 V flooded lead-acid state-of-charge table (open-circuit volts at rest):
// mV at 0 %, 10 %, … 100 %.
var chart = [11]int{11360, 11510, 11660, 11810, 11960, 12100, 12240, 12370, 12500, 12620, 12730}

// Percent maps a vehicle supply voltage in mV to 0–100 % by linear interpolation on the chart.
// Above 18 V the vehicle is taken as a 24 V system and the reading halved. 0 (not reported) gives 0.
// The chart holds for a rested battery: with the engine running the alternator lifts the reading
// past 12.73 V, so a running vehicle shows 100 %.
// ponytail: system voltage guessed from the reading; a 24 V battery drained below 18 V reads as a
// full 12 V one. Store the system voltage per vehicle if that case ever matters.
func Percent(mv int) int32 {
	if mv > 18000 {
		mv /= 2
	}
	if mv <= chart[0] {
		return 0
	}
	for i := 1; i < len(chart); i++ {
		if mv < chart[i] {
			return int32((i-1)*10 + (mv-chart[i-1])*10/(chart[i]-chart[i-1]))
		}
	}
	return 100
}
