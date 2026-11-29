package devicetools

import (
	"math"
	"net/netip"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const testTenant = "11111111-1111-4111-8111-111111111111"
const otherTenant = "22222222-2222-4222-8222-222222222222"
const testDevice = "33333333-3333-4333-8333-333333333333"
const testSimulator = "44444444-4444-4444-8444-444444444444"

func validSimulator() SimulatorInput {
	return SimulatorInput{DeviceID: testDevice, Name: "Temperature", MetricName: "temperature", Pattern: "SINE", MinValue: 10, MaxValue: 30, IntervalSeconds: 1, PeriodSeconds: 60, SimulateOperations: true}
}

func validDiscovery() DiscoveryInput {
	location := "http://192.168.1.20:8080/device.xml"
	return DiscoveryInput{Fingerprint: strings.Repeat("a", 64), Name: "LAN switch", Protocol: "SSDP", Address: "192.168.1.20", ServiceType: "upnp:rootdevice", Location: &location, TTLSeconds: 300}
}

func TestSimulatorValidation(t *testing.T) {
	require.NoError(t, validSimulator().Validate())
	tests := map[string]func(*SimulatorInput){
		"unknown pattern":     func(i *SimulatorInput) { i.Pattern = "MISSING" },
		"zero interval":       func(i *SimulatorInput) { i.IntervalSeconds = 0 },
		"negative interval":   func(i *SimulatorInput) { i.IntervalSeconds = -1 },
		"large interval":      func(i *SimulatorInput) { i.IntervalSeconds = 3601 },
		"short period":        func(i *SimulatorInput) { i.PeriodSeconds = 1 },
		"large period":        func(i *SimulatorInput) { i.PeriodSeconds = 86401 },
		"NaN":                 func(i *SimulatorInput) { i.MinValue = math.NaN() },
		"infinity":            func(i *SimulatorInput) { i.MaxValue = math.Inf(1) },
		"overflow magnitude":  func(i *SimulatorInput) { i.MaxValue = 1e100 },
		"inverted range":      func(i *SimulatorInput) { i.MinValue = 31 },
		"zero device UUID":    func(i *SimulatorInput) { i.DeviceID = "00000000-0000-0000-0000-000000000000" },
		"invalid device UUID": func(i *SimulatorInput) { i.DeviceID = "not-a-uuid" },
		"blank name":          func(i *SimulatorInput) { i.Name = " " },
		"control characters":  func(i *SimulatorInput) { i.MetricName = "temp\n" },
		"oversized metric":    func(i *SimulatorInput) { i.MetricName = strings.Repeat("x", 129) },
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) { input := validSimulator(); change(&input); require.Error(t, input.Validate()) })
	}
	for _, pattern := range []string{"CONSTANT", "RANDOM", "SINE", "STEP"} {
		input := validSimulator()
		input.Pattern = pattern
		input.MinValue, input.MaxValue = -1e12, 1e12
		require.NoError(t, input.Validate())
	}
}

func TestPatternValuesAreDeterministicAndBounded(t *testing.T) {
	for _, pattern := range []string{"CONSTANT", "RANDOM", "SINE", "STEP"} {
		s := Simulator{SimulatorInput: validSimulator(), ID: testSimulator}
		s.Pattern = pattern
		for n := 0; n < 500; n++ {
			s.SampleCount = n
			value := Value(s)
			require.GreaterOrEqual(t, value, s.MinValue)
			require.LessOrEqual(t, value, s.MaxValue)
			require.Equal(t, value, Value(s))
		}
	}
	s := Simulator{SimulatorInput: validSimulator()}
	s.Pattern = "SINE"
	s.PeriodSeconds = 4
	for n, expected := range []float64{20, 30, 20, 10} {
		s.SampleCount = n
		require.InDelta(t, expected, Value(s), 1e-9)
	}
	s.Pattern = "STEP"
	for n, expected := range []float64{10, 10, 30, 30, 10} {
		s.SampleCount = n
		require.Equal(t, expected, Value(s))
	}
	s.Pattern = "CONSTANT"
	require.Equal(t, 10.0, Value(s))
}

func TestDiscoveryValidation(t *testing.T) {
	input := validDiscovery()
	require.NoError(t, input.Validate())
	tests := map[string]func(*DiscoveryInput){
		"public address":      func(i *DiscoveryInput) { i.Address = "8.8.8.8" },
		"loopback":            func(i *DiscoveryInput) { i.Address = "127.0.0.1" },
		"hostname":            func(i *DiscoveryInput) { i.Address = "router.local" },
		"multicast":           func(i *DiscoveryInput) { i.Address = "239.255.255.250" },
		"location off-device": func(i *DiscoveryInput) { s := "http://192.168.1.21/device.xml"; i.Location = &s },
		"DNS location":        func(i *DiscoveryInput) { s := "http://attacker.test/device.xml"; i.Location = &s },
		"file location":       func(i *DiscoveryInput) { s := "file:///etc/passwd"; i.Location = &s },
		"URL credentials":     func(i *DiscoveryInput) { s := "http://user:pass@192.168.1.20/"; i.Location = &s },
		"URL fragment":        func(i *DiscoveryInput) { s := "http://192.168.1.20/#x"; i.Location = &s },
		"fingerprint":         func(i *DiscoveryInput) { i.Fingerprint = "invalid" },
		"short TTL":           func(i *DiscoveryInput) { i.TTLSeconds = 29 },
		"long TTL":            func(i *DiscoveryInput) { i.TTLSeconds = 86401 },
		"unknown protocol":    func(i *DiscoveryInput) { i.Protocol = "ARP" },
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) { input := validDiscovery(); change(&input); require.Error(t, input.Validate()) })
	}
	input = validDiscovery()
	input.Address = "fd00::1"
	input.Location = nil
	require.NoError(t, input.Validate())
	input.Fingerprint = strings.Repeat("A", 64)
	require.NoError(t, input.Validate())
	require.Equal(t, strings.Repeat("a", 64), input.Fingerprint)
}

func TestSSDPParsing(t *testing.T) {
	response := []byte("HTTP/1.1 200 OK\r\nUSN: uuid:switch-1::upnp:rootdevice\r\nST: upnp:rootdevice\r\nLOCATION: http://192.168.1.20:8080/device.xml\r\nSERVER: Test/1 UPnP/1.1\r\nCACHE-CONTROL: max-age=1800\r\n\r\n")
	source := netip.MustParseAddr("192.168.1.20")
	subnet := netip.MustParsePrefix("192.168.1.0/24")
	input, err := ParseSSDPResponse(response, source, subnet)
	require.NoError(t, err)
	require.Equal(t, 1800, input.TTLSeconds)
	require.Len(t, input.Fingerprint, 64)
	other, err := ParseSSDPResponse(response, source, subnet)
	require.NoError(t, err)
	require.Equal(t, input.Fingerprint, other.Fingerprint)
	_, err = ParseSSDPResponse(response, netip.MustParseAddr("192.168.2.20"), subnet)
	require.Error(t, err)
	_, err = ParseSSDPResponse([]byte("bad"), source, subnet)
	require.Error(t, err)
	_, err = ParseSSDPResponse([]byte(strings.Repeat("x", 8193)), source, subnet)
	require.Error(t, err)
	_, err = ParseSSDPResponse([]byte(strings.ReplaceAll(string(response), "192.168.1.20:8080", "attacker.test")), source, subnet)
	require.Error(t, err)
	_, err = ParseSSDPResponse([]byte(strings.ReplaceAll(string(response), "200 OK", "500 Error")), source, subnet)
	require.Error(t, err)
	for _, ttl := range []string{"0", "999999", "invalid"} {
		input, err := ParseSSDPResponse([]byte(strings.ReplaceAll(string(response), "1800", ttl)), source, subnet)
		require.NoError(t, err)
		require.GreaterOrEqual(t, input.TTLSeconds, 30)
		require.LessOrEqual(t, input.TTLSeconds, 86400)
	}
}
