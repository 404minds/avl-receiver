package obdii2g

import "testing"

// Real Aquila lines (vialoop-fleet consumer/testdata/receiver_fixtures/aquila.txt):
// field 17 = 12 V vehicle battery mV, field 18 = the unit's own Li-ion cell mV.
func TestBatteryFields(t *testing.T) {
	cases := []struct {
		line          string
		vehicle, unit int32
	}{
		{"$$CLIENT_1NS,999928000000104,1,12.91,77.64,250729050450,A,19,0,155502,155,16,0.720000,0,0,0,16,12585,3919,0,21,1||*", 87, 76},
		{"$$CLIENT_1NS,999928000000104,121,12.91,77.64,250729050335,A,24,0,155502,155,14,0.870000,0,0,0,16,12585,3941,0,21,1||*", 87, 78},
		// unplugged / garbage / negative / overflowing battery fields read as no reading (0), never as the other battery
		{"$$CLIENT_1NS,999928000000104,1,12.91,77.64,250729050450,A,19,0,155502,155,16,0.720000,0,0,0,16,0,3919,0,21,1||*", 0, 76},
		{"$$CLIENT_1NS,999928000000104,1,12.91,77.64,250729050450,A,19,0,155502,155,16,0.720000,0,0,0,16,abc,xyz,0,21,1||*", 0, 0},
		{"$$CLIENT_1NS,999928000000104,1,12.91,77.64,250729050450,A,19,0,155502,155,16,0.720000,0,0,0,16,-12585,-3919,0,21,1||*", 0, 0},
		{"$$CLIENT_1NS,999928000000104,1,12.91,77.64,250729050450,A,19,0,155502,155,16,0.720000,0,0,0,16,99999999999,99999999999,0,21,1||*", 0, 0},
		{"$$CLIENT_1NS,999928000000104,1,12.91,77.64,250729050450,A,19,0,155502,155,16,0.720000,0,0,0,16,24200,4200,0,21,1||*", 50, 99}, // 24 V vehicle; the existing float32 Li-ion curve gives a full 4.20 V cell 99
	}
	for _, c := range cases {
		p, err := ParsePacket(c.line)
		if err != nil {
			t.Fatalf("ParsePacket: %v", err)
		}
		s, err := p.ToProtobuf()
		if err != nil {
			t.Fatalf("ToProtobuf: %v", err)
		}
		if s.BatteryLevel != c.vehicle || s.DeviceBatteryLevel != c.unit {
			t.Errorf("battery_level=%d device_battery_level=%d, want %d and %d", s.BatteryLevel, s.DeviceBatteryLevel, c.vehicle, c.unit)
		}
	}
}
