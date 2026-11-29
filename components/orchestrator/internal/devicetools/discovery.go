package devicetools

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/net/ipv4"
)

const maxSSDPPackets = 256

// CollectSSDP sends one multicast M-SEARCH on an explicitly selected IPv4
// interface, listens for bounded unicast responses, and never fetches LOCATION.
// Run on the user's LAN, not in a Kubernetes pod on another subnet.
func CollectSSDP(ctx context.Context, interfaceName string, timeout time.Duration) ([]DiscoveryInput, error) {
	if interfaceName == "" {
		return nil, fmt.Errorf("an explicit interface is required")
	}
	if timeout < time.Second || timeout > 30*time.Second {
		return nil, fmt.Errorf("discovery timeout must be 1..30 seconds")
	}
	iface, err := net.InterfaceByName(interfaceName)
	if err != nil {
		return nil, err
	}
	if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagMulticast == 0 {
		return nil, fmt.Errorf("interface must be up, non-loopback and multicast-capable")
	}
	addresses, err := iface.Addrs()
	if err != nil {
		return nil, err
	}
	var local netip.Addr
	var subnet netip.Prefix
	for _, address := range addresses {
		prefix, err := netip.ParsePrefix(address.String())
		if err == nil && prefix.Addr().Is4() {
			if _, err := LocalAddress(prefix.Addr().String()); err == nil {
				local, subnet = prefix.Addr(), prefix.Masked()
				break
			}
		}
	}
	if !local.IsValid() {
		return nil, fmt.Errorf("interface has no private/link-local IPv4 address")
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IP(local.AsSlice())})
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	stopClose := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopClose()
	packet := ipv4.NewPacketConn(conn)
	if err := packet.SetMulticastInterface(iface); err != nil {
		return nil, err
	}
	if err := packet.SetMulticastTTL(1); err != nil {
		return nil, err
	}
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		return nil, err
	}
	mx := int(timeout / time.Second)
	if mx > 3 {
		mx = 3
	}
	request := fmt.Sprintf("M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: \"ssdp:discover\"\r\nMX: %d\r\nST: ssdp:all\r\n\r\n", mx)
	if _, err := conn.WriteToUDP([]byte(request), &net.UDPAddr{IP: net.IPv4(239, 255, 255, 250), Port: 1900}); err != nil {
		return nil, err
	}
	candidates := make(map[string]DiscoveryInput)
	buffer := make([]byte, 8193)
	for packets := 0; packets < maxSSDPPackets && len(candidates) < MaxDiscoveryBatch; packets++ {
		n, remote, err := conn.ReadFromUDP(buffer)
		if err != nil {
			if errors.Is(ctx.Err(), context.Canceled) {
				return nil, ctx.Err()
			}
			var netErr net.Error
			if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.As(err, &netErr) && netErr.Timeout() {
				break
			}
			return nil, err
		}
		if n > 8192 {
			continue
		}
		source, ok := netip.AddrFromSlice(remote.IP)
		if !ok {
			continue
		}
		candidate, err := ParseSSDPResponse(buffer[:n], source.Unmap(), subnet)
		if err != nil {
			continue
		}
		candidates[candidate.Fingerprint] = candidate
	}
	result := make([]DiscoveryInput, 0, len(candidates))
	for _, candidate := range candidates {
		result = append(result, candidate)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Fingerprint < result[j].Fingerprint })
	return result, nil
}

// ParseSSDPResponse is pure and testable without a network. Source IP must be on
// the selected interface's subnet; metadata is validated just like submissions.
func ParseSSDPResponse(data []byte, source netip.Addr, subnet netip.Prefix) (DiscoveryInput, error) {
	if len(data) == 0 || len(data) > 8192 || !subnet.Contains(source) {
		return DiscoveryInput{}, fmt.Errorf("invalid or off-subnet SSDP response")
	}
	if _, err := LocalAddress(source.String()); err != nil {
		return DiscoveryInput{}, err
	}
	response, err := http.ReadResponse(bufio.NewReader(bytes.NewReader(data)), nil)
	if err != nil {
		return DiscoveryInput{}, fmt.Errorf("invalid SSDP HTTP response")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return DiscoveryInput{}, fmt.Errorf("SSDP response is not 200 OK")
	}
	usn, service := strings.TrimSpace(response.Header.Get("USN")), strings.TrimSpace(response.Header.Get("ST"))
	if err := text(usn, 256, true); err != nil {
		return DiscoveryInput{}, fmt.Errorf("invalid USN")
	}
	if err := text(service, 256, true); err != nil {
		return DiscoveryInput{}, fmt.Errorf("invalid ST")
	}
	digest := sha256.Sum256([]byte(usn + "|" + service))
	name := usn
	if len(name) > 128 {
		name = name[:128]
		for !utf8.ValidString(name) {
			name = name[:len(name)-1]
		}
	}
	input := DiscoveryInput{Fingerprint: hex.EncodeToString(digest[:]), Name: name, Protocol: "SSDP", Address: source.String(), ServiceType: service, TTLSeconds: 300}
	if location := response.Header.Get("LOCATION"); location != "" {
		input.Location = &location
	}
	if server := response.Header.Get("SERVER"); server != "" {
		input.Server = &server
	}
	for _, directive := range strings.Split(response.Header.Get("CACHE-CONTROL"), ",") {
		key, value, ok := strings.Cut(strings.TrimSpace(directive), "=")
		if ok && strings.EqualFold(key, "max-age") {
			seconds, err := strconv.Atoi(strings.Trim(value, "\" "))
			if err == nil {
				if seconds < 30 {
					seconds = 30
				}
				if seconds > 86400 {
					seconds = 86400
				}
				input.TTLSeconds = seconds
			}
		}
	}
	if err := input.Validate(); err != nil {
		return DiscoveryInput{}, err
	}
	return input, nil
}
