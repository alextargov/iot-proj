// Package devicetools provides tenant-scoped, persisted device simulators and
// untrusted LAN discovery candidates. It never creates devices or fetches URLs.
package devicetools

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"net/netip"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	Running           = "RUNNING"
	Paused            = "PAUSED"
	Stopped           = "STOPPED"
	MaxSimulators     = 100
	MaxDiscoveries    = 500
	MaxDiscoveryBatch = 100
)

type SimulatorInput struct {
	DeviceID           string  `db:"device_id"`
	Name               string  `db:"name"`
	MetricName         string  `db:"metric_name"`
	Unit               *string `db:"unit"`
	Pattern            string  `db:"pattern"`
	MinValue           float64 `db:"min_value"`
	MaxValue           float64 `db:"max_value"`
	IntervalSeconds    int     `db:"interval_seconds"`
	PeriodSeconds      int     `db:"period_seconds"`
	SimulateOperations bool    `db:"simulate_operations"`
}

type Simulator struct {
	SimulatorInput
	ID          string     `db:"id"`
	TenantID    string     `db:"tenant_id"`
	State       string     `db:"state"`
	SampleCount int        `db:"sample_count"`
	LastRunAt   *time.Time `db:"last_run_at"`
	NextRunAt   *time.Time `db:"next_run_at"`
	LastError   *string    `db:"last_error"`
	CreatedAt   time.Time  `db:"created_at"`
	UpdatedAt   time.Time  `db:"updated_at"`
}

type DiscoveryInput struct {
	Fingerprint string  `json:"fingerprint" db:"fingerprint"`
	Name        string  `json:"name" db:"name"`
	Protocol    string  `json:"protocol" db:"protocol"`
	Address     string  `json:"address" db:"address"`
	ServiceType string  `json:"serviceType" db:"service_type"`
	Location    *string `json:"location,omitempty" db:"location"`
	Server      *string `json:"server,omitempty" db:"server"`
	TTLSeconds  int     `json:"ttlSeconds" db:"-"`
}

type Discovery struct {
	DiscoveryInput
	ID         string    `json:"id" db:"id"`
	TenantID   string    `json:"-" db:"tenant_id"`
	LastSeenAt time.Time `json:"lastSeenAt" db:"last_seen_at"`
	ExpiresAt  time.Time `json:"expiresAt" db:"expires_at"`
}

func ValidateID(id string) error {
	u, err := uuid.Parse(id)
	if err != nil || u == uuid.Nil {
		return fmt.Errorf("invalid nonzero UUID")
	}
	return nil
}

func text(value string, limit int, required bool) error {
	if !utf8.ValidString(value) {
		return fmt.Errorf("text must be valid UTF-8")
	}
	if len(value) > limit || (required && strings.TrimSpace(value) == "") {
		return fmt.Errorf("text must contain %d..%d bytes", boolInt(required), limit)
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return fmt.Errorf("control characters are not allowed")
		}
	}
	return nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (i SimulatorInput) Validate() error {
	if err := ValidateID(i.DeviceID); err != nil {
		return fmt.Errorf("deviceId: %w", err)
	}
	if err := text(i.Name, 128, true); err != nil {
		return fmt.Errorf("name: %w", err)
	}
	if err := text(i.MetricName, 128, true); err != nil {
		return fmt.Errorf("metricName: %w", err)
	}
	if i.Unit != nil {
		if err := text(*i.Unit, 32, false); err != nil {
			return fmt.Errorf("unit: %w", err)
		}
	}
	switch i.Pattern {
	case "CONSTANT", "RANDOM", "SINE", "STEP":
	default:
		return fmt.Errorf("unsupported simulator pattern")
	}
	// Bound magnitude as well as finiteness: subtraction/interpolation must not overflow.
	if math.IsNaN(i.MinValue) || math.IsNaN(i.MaxValue) || math.IsInf(i.MinValue, 0) || math.IsInf(i.MaxValue, 0) || math.Abs(i.MinValue) > 1e12 || math.Abs(i.MaxValue) > 1e12 || i.MinValue > i.MaxValue {
		return fmt.Errorf("minValue/maxValue must be finite, within +/-1e12, and minValue <= maxValue")
	}
	if i.IntervalSeconds < 1 || i.IntervalSeconds > 3600 {
		return fmt.Errorf("intervalSeconds must be 1..3600")
	}
	if i.PeriodSeconds < 2 || i.PeriodSeconds > 86400 {
		return fmt.Errorf("periodSeconds must be 2..86400")
	}
	return nil
}

func ValidateState(state string) error {
	if state != Running && state != Paused && state != Stopped {
		return fmt.Errorf("invalid simulator state")
	}
	return nil
}

func LocalAddress(value string) (netip.Addr, error) {
	a, err := netip.ParseAddr(value)
	if err != nil {
		return netip.Addr{}, fmt.Errorf("address must be a literal local IP")
	}
	a = a.Unmap()
	if a.Zone() != "" || (!a.IsPrivate() && !a.IsLinkLocalUnicast()) {
		return netip.Addr{}, fmt.Errorf("address must be private or link-local")
	}
	return a, nil
}

func (i *DiscoveryInput) Validate() error {
	if i.Protocol != "SSDP" {
		return fmt.Errorf("unsupported discovery protocol")
	}
	fingerprint, err := hex.DecodeString(i.Fingerprint)
	if err != nil || len(fingerprint) != sha256.Size {
		return fmt.Errorf("fingerprint must be a SHA-256 hex digest")
	}
	i.Fingerprint = strings.ToLower(i.Fingerprint)
	if err := text(i.Name, 128, true); err != nil {
		return fmt.Errorf("name: %w", err)
	}
	if err := text(i.ServiceType, 256, true); err != nil {
		return fmt.Errorf("serviceType: %w", err)
	}
	if i.Server != nil {
		if err := text(*i.Server, 256, false); err != nil {
			return fmt.Errorf("server: %w", err)
		}
	}
	a, err := LocalAddress(i.Address)
	if err != nil {
		return err
	}
	i.Address = a.String()
	if i.Location != nil && *i.Location != "" {
		if err := text(*i.Location, 1024, false); err != nil {
			return fmt.Errorf("location: %w", err)
		}
		u, err := url.Parse(*i.Location)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Fragment != "" {
			return fmt.Errorf("location must be an HTTP(S) URL without credentials or fragment")
		}
		host, err := netip.ParseAddr(u.Hostname())
		if err != nil || host.Unmap() != a {
			return fmt.Errorf("location must use the candidate's literal IP; DNS names are not accepted")
		}
	}
	if i.TTLSeconds < 30 || i.TTLSeconds > 86400 {
		return fmt.Errorf("ttlSeconds must be 30..86400")
	}
	return nil
}

// Value produces restart-stable values from the persisted sample count. RANDOM
// is deterministic pseudo-random test data, not a cryptographic random source.
func Value(s Simulator) float64 {
	phase := math.Mod(float64(s.SampleCount)*float64(s.IntervalSeconds), float64(s.PeriodSeconds)) / float64(s.PeriodSeconds)
	fraction := 0.0
	switch s.Pattern {
	case "RANDOM":
		h := sha256.Sum256([]byte(fmt.Sprintf("%s:%d", s.ID, s.SampleCount)))
		n := uint64(0)
		for _, b := range h[:8] {
			n = n<<8 | uint64(b)
		}
		fraction = float64(n>>11) / float64(uint64(1)<<53)
	case "SINE":
		fraction = (1 + math.Sin(2*math.Pi*phase)) / 2
	case "STEP":
		if phase >= 0.5 {
			fraction = 1
		}
	}
	return s.MinValue + (s.MaxValue-s.MinValue)*fraction
}
