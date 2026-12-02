package fm1200

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"testing"

	"github.com/404minds/avl-receiver/internal/types"
	"github.com/stretchr/testify/assert"
)

func TestFM1200Login(t *testing.T) {
	buf, _ := hex.DecodeString("000F333536333037303433373231353739")
	randBytes := make([]byte, 100)
	rand.Read(randBytes)
	buf = append(buf, randBytes...) // append some random data to mimic some continuous data stream
	reader := bufio.NewReader(bytes.NewReader(buf))

	teltonika := FM1200Protocol{}

	expectedImei := "356307043721579"
	imei, bytesConsumed, _ := teltonika.peekImei(reader)
	assert.Equal(t, expectedImei, imei, "FM1200 peekImei failed")
	assert.Equal(t, 17, bytesConsumed, "Bytes consumed")

	newBuf, _ := reader.Peek(len(buf))
	assert.Equal(t, buf, newBuf, "FM1200 login should not consume any bytes")

	ack, bytesConsumed, err := teltonika.Login(reader)
	if assert.NoError(t, err, "FM1200 login failed") {
		assert.Equal(t, []byte{0x01}, ack, "FM1200 login failed")
		assert.Equal(t, 17, bytesConsumed, "Bytes consumed")
	}

	newBuf, _ = reader.Peek(len(buf))
	assert.Equal(t, buf, newBuf, "FM1200 login should not consume any bytes")
}

func TestDataPacketParsing(t *testing.T) {
	buf, _ := hex.DecodeString("00000000000000A608030000013FEB40E0B2000F0EC760209A6B000062000006000000170A010002000300B300B4004501F00150041503C80008B50012B6000A423024180000CD0386CE0001431057440000044600000112C700000000F10000601A4800000000014E00000000000000000000013F14A1D1CE000F0EB790209A778000AB010C0500000000000000000000013F1498A63A000F0EB790209A77800095010C0400000000000000000300003390")
	reader := bufio.NewReader(bytes.NewReader(buf))

	var writeBuffer bytes.Buffer
	writer := io.Writer(&writeBuffer)
	asyncStore := make(chan *types.DeviceStatus, 200)

	teltonika := FM1200Protocol{Imei: "something"}

	err := teltonika.ConsumeStream(reader, writer, chanStore{asyncStore})
	assert.ErrorIs(t, err, io.EOF)

	assert.Equal(t, []byte{0x00, 0x00, 0x00, 0x03}, writeBuffer.Bytes(), "Incorrect ack from consume data")

	assert.Len(t, asyncStore, 3, "Incorrect number of records sent to store")

	entry := <-asyncStore
	var firstRecord Record
	_ = json.Unmarshal(entry.GetTeltonikaPacket().GetRawData(), &firstRecord)

	assert.Equal(t, firstRecord.IMEI, "something", "Incorrect IMEI")
	assert.Equal(t, firstRecord.Record.Priority, uint8(0), "Incorrect priority")
	assert.Equal(t, firstRecord.Record.Timestamp, uint64(1374041465010), "Incorrect timestamp")
	assert.NotNil(t, firstRecord.Record.GPSElement, "Incorrect gps element")
	assert.NotNil(t, firstRecord.Record.IOElement, "Incorrect gps element")
	assert.Equal(t, firstRecord.Record.IOElement.EventID, uint8(0), "Incorrect event id")
	assert.Equal(t, firstRecord.Record.IOElement.NumProperties, uint8(23), "Incorrect number of IO elements")

	entry = <-asyncStore
	var secondRecord Record
	json.Unmarshal(entry.GetTeltonikaPacket().GetRawData(), &secondRecord)

	assert.Equal(t, secondRecord.IMEI, "something", "Incorrect IMEI")
	assert.Equal(t, secondRecord.Record.Priority, uint8(0), "Incorrect priority")
	assert.Equal(t, secondRecord.Record.Timestamp, uint64(1370440716750), "Incorrect timestamp")
	assert.NotNil(t, secondRecord.Record.GPSElement, "Incorrect gps element")
	assert.NotNil(t, secondRecord.Record.IOElement, "Incorrect gps element")
	assert.Equal(t, secondRecord.Record.IOElement.EventID, uint8(0), "Incorrect event id")
	assert.Equal(t, secondRecord.Record.IOElement.NumProperties, uint8(0), "Incorrect number of IO elements")

	entry = <-asyncStore
	var thirdRecord Record
	json.Unmarshal(entry.GetTeltonikaPacket().GetRawData(), &thirdRecord)

	assert.Equal(t, thirdRecord.IMEI, "something", "Incorrect IMEI")
	assert.Equal(t, thirdRecord.Record.Priority, uint8(0), "Incorrect priority")
	assert.Equal(t, thirdRecord.Record.Timestamp, uint64(1370440115770), "Incorrect timestamp")
	assert.NotNil(t, thirdRecord.Record.GPSElement, "Incorrect gps element")
	assert.NotNil(t, thirdRecord.Record.IOElement, "Incorrect gps element")
	assert.Equal(t, thirdRecord.Record.IOElement.EventID, uint8(0), "Incorrect event id")
	assert.Equal(t, thirdRecord.Record.IOElement.NumProperties, uint8(0), "Incorrect number of IO elements")
}

func TestGpsParsing(t *testing.T) {
	type testCase struct {
		Bytes    string
		Expected GpsElement
	}
	testCases := []testCase{
		{
			Bytes: "0F0EC760209A6B0000620000060000",
			Expected: GpsElement{
				Longitude:  25.2626784,
				Latitude:   54.6990848,
				Altitude:   98,
				Angle:      0,
				Satellites: 6,
				Speed:      0,
			},
		},
		{
			Bytes: "0F0EB790209A778000AB010C050000",
			Expected: GpsElement{
				Longitude:  25.2622736,
				Latitude:   54.6994048,
				Altitude:   171,
				Angle:      268,
				Satellites: 5,
				Speed:      0,
			},
		},
	}

	teltonika := FM1200Protocol{Imei: "something"}
	for _, testCase := range testCases {
		buf, _ := hex.DecodeString(testCase.Bytes)
		reader := bufio.NewReader(bytes.NewReader(buf))
		gpsElement, err := teltonika.parseGpsElement(reader)

		expected := testCase.Expected
		if assert.NoError(t, err, "FM1200 parseGpsElement failed") {
			assert.Equal(t, expected.Longitude, gpsElement.Longitude, "incorrect longitude")
			assert.Equal(t, expected.Latitude, gpsElement.Latitude, "incorrect latitude")
			assert.Equal(t, expected.Altitude, gpsElement.Altitude, "incorrect altitude")
			assert.Equal(t, expected.Angle, gpsElement.Angle, "incorrect angle")
			assert.Equal(t, expected.Satellites, gpsElement.Satellites, "incorrect satellites")
			assert.Equal(t, expected.Speed, gpsElement.Speed, "incorrect speed")
		}
	}
}

//func TestIOElementParsing(t *testing.T) {
//	type testCase struct {
//		Bytes    string
//		Expected IOElement
//	}
//
//	testCases := []testCase{
//		{
//			Bytes: "00170A010002000300B300B4004501F00150041503C80008B50012B6000A423024180000CD0386CE0001431057440000044600000112C700000000F10000601A4800000000014E0000000000000000",
//			Expected: IOElement{
//				EventID:       0,
//				NumProperties: 23,
//				Properties1B: map[IOProperty]uint8{
//					TIO_DigitalInput1:  0,
//					TIO_DigitalInput2:  0,
//					TIO_DigitalInput3:  0,
//					TIO_DigitalOutput1: 0,
//					TIO_DigitalOutput2: 0,
//					TIO_GPSPower:       1,
//					TIO_MovementSensor: 1,
//					TIO_WorkingMode:    4,
//					TIO_GSMSignal:      3,
//					TIO_SleepMode:      0,
//				},
//				Properties2B: map[IOProperty]uint16{
//					TIO_GPSPDOP:         18,
//					TIO_GPSHDOP:         10,
//					TIO_ExternalVoltage: 12324,
//					TIO_Speed:           0,
//					TIO_CellID:          902,
//					TIO_AreaCode:        1,
//					TIO_BatteryVoltage:  4183,
//					TIO_BatteryCurrent:  0,
//				},
//				Properties4B: map[IOProperty]uint32{
//					TIO_PCBTemperature:    274,
//					TIO_OdometerValue:     0,
//					TIO_GSMOperator:       24602,
//					TIO_DallasTemperature: 0,
//				},
//				Properties8B: map[IOProperty]uint64{
//					TIO_IButtonID: 0,
//				},
//			},
//		},
//		{
//			Bytes: "000000000000",
//			Expected: IOElement{
//				EventID:       0,
//				NumProperties: 0,
//				Properties1B:  map[IOProperty]uint8{},
//				Properties2B:  map[IOProperty]uint16{},
//				Properties4B:  map[IOProperty]uint32{},
//				Properties8B:  map[IOProperty]uint64{},
//			},
//		},
//	}
//
//	teltonika := FM1200Protocol{Imei: "something"}
//	for _, testCase := range testCases {
//		buf, _ := hex.DecodeString(testCase.Bytes)
//		reader := bufio.NewReader(bytes.NewReader(buf))
//
//		ioElement, err := teltonika.parseIOElements(reader)
//		if assert.NoError(t, err, "FM1200 parseIOElements failed") {
//			expected := testCase.Expected
//			assert.Equal(t, expected.EventID, ioElement.EventID, "incorrect event id")
//			assert.Equal(t, expected.NumProperties, ioElement.NumProperties, "incorrect num properties")
//			assert.Equal(t, expected.Properties1B, ioElement.Properties1B, "incorrect 1B properties")
//			assert.Equal(t, expected.Properties2B, ioElement.Properties2B, "incorrect 2B properties")
//			assert.Equal(t, expected.Properties4B, ioElement.Properties4B, "incorrect 4B properties")
//			assert.Equal(t, expected.Properties8B, ioElement.Properties8B, "incorrect 8B properties")
//		}
//	}
//}

//func Test1BIOElementParsing(t *testing.T) {
//	type testCase struct {
//		Bytes    string
//		Expected map[IOProperty]uint8
//	}
//
//	testCases := []testCase{
//		{
//			Bytes: "0A010002000300B300B4004501F00150041503C800",
//			Expected: map[IOProperty]uint8{
//				TIO_DigitalInput1:  0,
//				TIO_DigitalInput2:  0,
//				TIO_DigitalInput3:  0,
//				TIO_DigitalOutput1: 0,
//				TIO_DigitalOutput2: 0,
//				TIO_GPSPower:       1,
//				TIO_MovementSensor: 1,
//				TIO_WorkingMode:    4,
//				TIO_GSMSignal:      3,
//				TIO_SleepMode:      0,
//			},
//		},
//		{
//			Bytes:    "00",
//			Expected: map[IOProperty]uint8{},
//		},
//	}
//
//	teltonika := FM1200Protocol{Imei: "generic-imei"}
//	for _, testCase := range testCases {
//		buf, _ := hex.DecodeString(testCase.Bytes)
//		reader := bufio.NewReader(bytes.NewReader(buf))
//
//		ioElement, err := teltonika.read1BProperties(reader)
//		if assert.NoError(t, err, "read1BProperties failed") {
//			assert.Equal(t, testCase.Expected, ioElement, "incorrect 1B properties")
//		}
//	}
//}

//func Test2BIOElementParsing(t *testing.T) {
//	type testCase struct {
//		Bytes    string
//		Expected map[IOProperty]uint16
//	}
//
//	testCases := []testCase{
//		{
//			Bytes: "08B50012B6000A423024180000CD0386CE0001431057440000",
//			Expected: map[IOProperty]uint16{
//				TIO_GPSPDOP:         18,
//				TIO_GPSHDOP:         10,
//				TIO_ExternalVoltage: 12324,
//				TIO_Speed:           0,
//				TIO_CellID:          902,
//				TIO_AreaCode:        1,
//				TIO_BatteryVoltage:  4183,
//				TIO_BatteryCurrent:  0,
//			},
//		},
//		{
//			Bytes:    "00",
//			Expected: map[IOProperty]uint16{},
//		},
//	}
//
//	teltonika := FM1200Protocol{Imei: "generic-imei"}
//	for _, testCase := range testCases {
//		buf, _ := hex.DecodeString(testCase.Bytes)
//		reader := bufio.NewReader(bytes.NewReader(buf))
//
//		ioElement, err := teltonika.read2BProperties(reader)
//		if assert.NoError(t, err, "read2BProperties failed") {
//			assert.Equal(t, testCase.Expected, ioElement, "incorrect 2B properties")
//		}
//	}
//}

//func Test4BIOElementParsing(t *testing.T) {
//	type testCase struct {
//		Bytes    string
//		Expected map[IOProperty]uint32
//	}
//
//	testCases := []testCase{
//		{
//			Bytes: "044600000112C700000000F10000601A4800000000",
//			Expected: map[IOProperty]uint32{
//				TIO_PCBTemperature:    274,
//				TIO_OdometerValue:     0,
//				TIO_GSMOperator:       24602,
//				TIO_DallasTemperature: 0,
//			},
//		},
//		{
//			Bytes:    "00",
//			Expected: map[IOProperty]uint32{},
//		},
//	}
//
//	teltonika := FM1200Protocol{Imei: "generic-imei"}
//	for _, testCase := range testCases {
//		buf, _ := hex.DecodeString(testCase.Bytes)
//		reader := bufio.NewReader(bytes.NewReader(buf))
//
//		ioElement, err := teltonika.read4BProperties(reader)
//		if assert.NoError(t, err, "read4BProperties failed") {
//			assert.Equal(t, testCase.Expected, ioElement, "incorrect 4B properties")
//		}
//	}
//}

//func Test16BIOElementParsing(t *testing.T) {
//	type testCase struct {
//		Bytes    string
//		Expected map[IOProperty]uint64
//	}
//
//	testCases := []testCase{
//		{
//			Bytes: "014E0000000000000000",
//			Expected: map[IOProperty]uint64{
//				TIO_IButtonID: 0,
//			},
//		},
//		{
//			Bytes:    "00",
//			Expected: map[IOProperty]uint64{},
//		},
//	}
//
//	teltonika := FM1200Protocol{Imei: "generic-imei"}
//	for _, testCase := range testCases {
//		buf, _ := hex.DecodeString(testCase.Bytes)
//		reader := bufio.NewReader(bytes.NewReader(buf))
//
//		ioElement, err := teltonika.read8BProperties(reader)
//		if assert.NoError(t, err, "read8BProperties failed") {
//			assert.Equal(t, testCase.Expected, ioElement, "incorrect 8B properties")
//		}
//	}
//}

func TestConvertDecimalToHexAndReverse(t *testing.T) {
	tests := []struct {
		decimalValue uint64
		expectedHex  string
	}{
		{
			decimalValue: 112474851603644550, // hex 018F974818000086
			expectedHex:  "8600001848978f01", // Expected reversed hex value
		},
		{
			decimalValue: 123456789012345678, //hex 01B69B4BA630F34E
			expectedHex:  "4ef330a64b9bb601", // Another test case
		},
		{
			decimalValue: 0,
			expectedHex:  "0000000000000000", // Edge case for 0
		},
	}

	for _, test := range tests {
		t.Run("TestConvertDecimalToHexAndReverse", func(t *testing.T) {
			result := ConvertDecimalToHexAndReverse(test.decimalValue)

			// Compare result with expected hex value
			if result != test.expectedHex {
				t.Errorf("For decimal value %d, expected reversed hex %s but got %s",
					test.decimalValue, test.expectedHex, result)
			}
		})
	}
}

// chanStore is the smallest store.Store: records land on ch.
type chanStore struct{ ch chan *types.DeviceStatus }

func (s chanStore) Save(_ context.Context, d *types.DeviceStatus) error {
	s.ch <- d
	return nil
}
func (s chanStore) Process(context.Context)                     {}
func (s chanStore) Response(context.Context)                    {}
func (s chanStore) GetProcessChan() chan *types.DeviceStatus    { return s.ch }
func (s chanStore) GetResponseChan() chan *types.DeviceResponse { return nil }
func (s chanStore) GetCloseChan() chan bool                     { return nil }
func (s chanStore) GetCloseResponseChan() chan bool             { return nil }

// BatteryLevel is the vehicle battery (IO 66 on the lead-acid chart); DeviceBatteryLevel is the
// tracker's own cell (IO 67, ÷42/÷90). Neither stands in for the other.
func TestBatteryVoltageSignals(t *testing.T) {
	status := func(io2b map[IOProperty]uint16) *types.DeviceStatus {
		r := Record{IMEI: "x", Record: AvlRecord{IOElement: IOElement{Properties2B: io2b}}}
		return r.ToProtobufDeviceStatus()
	}

	// production FMB frame (cheetah, 2026-11-30; GPS zeroed): IO 66 = 14357 mV (engine running), IO 67 = 4140 mV
	data, _ := hex.DecodeString("01000001A22B4F50A0000000000000000000000E00D4130008000F07EF01F00150051505C8004501FA0105B5000AB6000642381543102C44000003F10000B862C70000000210004EC7500001")
	packet, err, _ := (&FM1200Protocol{}).parseDataToRecord(bufio.NewReader(bytes.NewReader(data)), uint8(Codec8))
	if assert.NoError(t, err) && assert.Len(t, packet.Data, 1) {
		s := (&Record{IMEI: "x", Record: packet.Data[0]}).ToProtobufDeviceStatus()
		assert.Equal(t, int32(100), s.BatteryLevel, "vehicle battery from IO 66, charging")
		assert.Equal(t, int32(98), s.DeviceBatteryLevel, "tracker battery from IO 67 (4140/42)")
		assert.Zero(t, s.ControlModuleVoltage, "Teltonika leaves field 27 unset")
	}

	parked := status(map[IOProperty]uint16{TIO_ExternalVoltage: 12567, TIO_BatteryVoltage: 3944}) // both present
	assert.Equal(t, int32(85), parked.BatteryLevel)
	assert.Equal(t, int32(93), parked.DeviceBatteryLevel)

	weak := status(map[IOProperty]uint16{TIO_ExternalVoltage: 11416, TIO_BatteryVoltage: 4100})
	assert.Equal(t, int32(3), weak.BatteryLevel, "weak vehicle battery shows low even with a full tracker cell")
	assert.Equal(t, int32(97), weak.DeviceBatteryLevel)

	truck := status(map[IOProperty]uint16{TIO_ExternalVoltage: 24200, TIO_BatteryVoltage: 8337}) // 24 V vehicle, 2-cell tracker
	assert.Equal(t, int32(50), truck.BatteryLevel)
	assert.Equal(t, int32(92), truck.DeviceBatteryLevel)

	no66 := status(map[IOProperty]uint16{TIO_BatteryVoltage: 4099})
	assert.Zero(t, no66.BatteryLevel, "IO 66 missing must not fall back to IO 67")
	assert.Equal(t, int32(97), no66.DeviceBatteryLevel)

	no67 := status(map[IOProperty]uint16{TIO_ExternalVoltage: 12100, TIO_BatteryVoltage: 0}) // FMC130/FMB130 report 67 = 0
	assert.Equal(t, int32(50), no67.BatteryLevel)
	assert.Zero(t, no67.DeviceBatteryLevel, "IO 66 must not leak into the tracker battery")

	maxed := status(map[IOProperty]uint16{TIO_ExternalVoltage: 65535, TIO_BatteryVoltage: 65535}) // largest uint16 the wire can carry
	assert.Equal(t, int32(100), maxed.BatteryLevel)
	assert.Equal(t, int32(728), maxed.DeviceBatteryLevel, "IO 67 keeps today's formula unclamped (65535/90)")

	none := status(nil)
	assert.Zero(t, none.BatteryLevel)
	assert.Zero(t, none.DeviceBatteryLevel)
}

// FMB001 on a smart-alternator car (IMEI 353691849325856, 2026-12-01/02): ignition source is
// power voltage, IO 66 sits ~12.7 V while driving, so IO 239 reads 0 with the engine running.
func TestIgnitionFromEngineRPM(t *testing.T) {
	status := func(io1b map[IOProperty]uint8, io2b map[IOProperty]uint16) *types.DeviceStatus {
		r := Record{IMEI: "x", Record: AvlRecord{IOElement: IOElement{Properties1B: io1b, Properties2B: io2b}}}
		return r.ToProtobufDeviceStatus()
	}

	// raw frame captured from the device on 2026-12-02 03:25:35 UTC while driving: IO 239 = 0, IO 36 = 1418 rpm, IO 37 = 11 km/h, IO 66 = 12657 mV
	data, _ := hex.DecodeString("01000001A234C94398002B7E868A0B7B577C000500DC09000800160DEF00F0011505C80045011E001F29203E21002356250B260F302807B50011B6000942317118000743102644000024058A02F100009E2C10000000000001")
	packet, err, _ := (&FM1200Protocol{}).parseDataToRecord(bufio.NewReader(bytes.NewReader(data)), uint8(Codec8))
	if assert.NoError(t, err) && assert.Len(t, packet.Data, 1) {
		io := packet.Data[0].IOElement
		assert.Equal(t, uint8(0), io.Properties1B[TIO_Ignition], "device reports IO 239 = 0")
		assert.Equal(t, uint16(1418), io.Properties2B[TIO_RPM])
		s := (&Record{IMEI: "353691849325856", Record: packet.Data[0]}).ToProtobufDeviceStatus()
		assert.True(t, *s.VehicleStatus.Ignition, "engine at 1418 rpm -> ignition ON")
		assert.Equal(t, int32(1418), s.Rpm)
	}

	driving := status(map[IOProperty]uint8{TIO_Ignition: 0, TIO_Vehicle_Speed_OBD: 24}, map[IOProperty]uint16{TIO_RPM: 1380, TIO_ExternalVoltage: 12739})
	assert.True(t, *driving.VehicleStatus.Ignition, "engine RPM means ignition ON even when IO 239 is 0")

	falseTow := status(map[IOProperty]uint8{TIO_Ignition: 0, TIO_Towing: 1}, map[IOProperty]uint16{TIO_RPM: 960})
	assert.False(t, falseTow.VehicleStatus.Towing, "not towing while the engine runs")

	parked := status(map[IOProperty]uint8{TIO_Ignition: 0}, map[IOProperty]uint16{TIO_ExternalVoltage: 12539})
	assert.False(t, *parked.VehicleStatus.Ignition, "no RPM, IO 239 = 0 -> OFF")

	towed := status(map[IOProperty]uint8{TIO_Ignition: 0, TIO_Towing: 1}, nil)
	assert.True(t, towed.VehicleStatus.Towing, "real tow (engine off) still reported")

	canRPM := status(map[IOProperty]uint8{TIO_Ignition: 0}, map[IOProperty]uint16{TIO_RPM_CAN: 900}) // IO 85 = Engine RPM (CAN), FMB140 AVL table
	assert.True(t, *canRPM.VehicleStatus.Ignition, "CAN RPM also counts")

	ioOnly := status(map[IOProperty]uint8{TIO_Ignition: 1}, nil)
	assert.True(t, *ioOnly.VehicleStatus.Ignition, "IO 239 alone still turns ignition ON")
}

var errStoreDown = errors.New("store down")

// flakyStore stores the first ok records, then fails.
type flakyStore struct {
	chanStore
	ok, calls *int
}

func (s flakyStore) Save(context.Context, *types.DeviceStatus) error {
	if *s.calls++; *s.calls > *s.ok {
		return errStoreDown
	}
	return nil
}

const threeRecordPacket = "00000000000000A608030000013FEB40E0B2000F0EC760209A6B000062000006000000170A010002000300B300B4004501F00150041503C80008B50012B6000A423024180000CD0386CE0001431057440000044600000112C700000000F10000601A4800000000014E00000000000000000000013F14A1D1CE000F0EB790209A778000AB010C0500000000000000000000013F1498A63A000F0EB790209A77800095010C0400000000000000000300003390"

// A packet is acknowledged only when all its records are stored; otherwise the device keeps and resends it.
func TestDataPacket_AcknowledgedOnlyWhenAllStored(t *testing.T) {
	AckAfterStore = true
	t.Cleanup(func() { AckAfterStore = false })
	buf, _ := hex.DecodeString(threeRecordPacket)
	for _, ok := range []int{0, 2, 3} {
		calls := 0
		var ack bytes.Buffer
		err := (&FM1200Protocol{Imei: "x"}).ConsumeStream(bufio.NewReader(bytes.NewReader(buf)), &ack, flakyStore{ok: &ok, calls: &calls})
		if ok < 3 {
			assert.ErrorIs(t, err, errStoreDown, "%d of 3 stored", ok)
			assert.Empty(t, ack.Bytes(), "%d of 3 stored: no ACK", ok)
			assert.Equal(t, ok+1, calls, "stops at the first failure")
		} else {
			assert.ErrorIs(t, err, io.EOF)
			assert.Equal(t, []byte{0, 0, 0, 3}, ack.Bytes())
		}
	}
}

// Without -ackAfterStore (cheetah, bobcat, vialoopfleet) a packet is queued and acknowledged at once, as before:
// Save is never called, so a slow consumer cannot hold the ACK back.
func TestDataPacket_DefaultQueuesAndAcknowledges(t *testing.T) {
	buf, _ := hex.DecodeString(threeRecordPacket)
	ok, calls := 0, 0
	st := flakyStore{chanStore: chanStore{make(chan *types.DeviceStatus, 3)}, ok: &ok, calls: &calls}
	var ack bytes.Buffer
	err := (&FM1200Protocol{Imei: "x"}).ConsumeStream(bufio.NewReader(bytes.NewReader(buf)), &ack, st)
	assert.ErrorIs(t, err, io.EOF)
	assert.Equal(t, []byte{0, 0, 0, 3}, ack.Bytes())
	assert.Len(t, st.ch, 3, "all three records queued")
	assert.Zero(t, calls, "Save not called")
}

// A corrupt header claiming a huge packet is rejected before allocating it.
func TestDataPacket_OversizedLengthRejected(t *testing.T) {
	buf, _ := hex.DecodeString("000000007FFFFFFF08")
	var ack bytes.Buffer
	err := (&FM1200Protocol{Imei: "x"}).ConsumeStream(bufio.NewReader(bytes.NewReader(buf)), &ack, chanStore{make(chan *types.DeviceStatus, 1)})
	assert.ErrorContains(t, err, "data length 2147483647")
	assert.Empty(t, ack.Bytes())
}

// A command response claiming more data than its packet holds is rejected before allocating it.
func TestDeviceResponse_OversizedResponseRejected(t *testing.T) {
	// codec 12, quantity 1, type 6, response size 0xFFFFFFFF
	data, _ := hex.DecodeString("0106FFFFFFFF")
	_, err := (&FM1200Protocol{}).ParseDeviceResponse(bufio.NewReader(bytes.NewReader(data)), 8)
	assert.ErrorContains(t, err, "response size 4294967295")
}
