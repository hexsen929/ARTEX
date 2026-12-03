package recon

import (
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
)

// ParseBSDIfconfig parses already-captured Darwin/BSD ifconfig text, including
// hexadecimal IPv4 netmasks and scoped IPv6 addresses. It performs no lookups.
func ParseBSDIfconfig(text string) []NIC {
	out := []NIC{}
	iface := ""
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if line[0] != ' ' && line[0] != '\t' && strings.HasSuffix(fields[0], ":") {
			iface = strings.TrimSuffix(fields[0], ":")
			continue
		}
		if iface == "" || len(fields) < 2 || (fields[0] != "inet" && fields[0] != "inet6") {
			continue
		}
		address := bsdWithoutZone(fields[1])
		prefix := -1
		if parsed, err := netip.ParsePrefix(address); err == nil {
			address, prefix = parsed.Addr().String(), parsed.Bits()
		}
		ip, err := netip.ParseAddr(address)
		if err != nil || ip.Is4() != (fields[0] == "inet") {
			continue
		}
		for i := 2; i+1 < len(fields); i++ {
			switch fields[i] {
			case "netmask":
				if ip.Is4() {
					prefix = bsdMaskBits(fields[i+1])
				}
			case "prefixlen":
				if ip.Is6() {
					if n, err := strconv.Atoi(fields[i+1]); err == nil && n >= 0 && n <= 128 {
						prefix = n
					} else {
						prefix = -1
					}
				}
			}
		}
		if prefix >= 0 && prefix <= ip.BitLen() {
			out = append(out, NIC{Iface: iface, IP: ip.String(), Prefix: prefix})
		}
	}
	return dedupNICs(out)
}

func bsdMaskBits(raw string) int {
	var mask net.IPMask
	if strings.HasPrefix(strings.ToLower(raw), "0x") {
		n, err := strconv.ParseUint(raw[2:], 16, 32)
		if err != nil {
			return -1
		}
		mask = net.IPMask{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}
	} else {
		ip := net.ParseIP(raw)
		if ip == nil || ip.To4() == nil {
			return -1
		}
		mask = net.IPMask(ip.To4())
	}
	ones, bits := mask.Size()
	if bits != 32 {
		return -1 // non-contiguous masks must not silently become /24
	}
	return ones
}

// ParseBSDRoutes parses numeric netstat -rn tables for both address families.
// Abbreviated IPv4 destinations are expanded and masked. Link-layer gateways
// remain direct routes; only explicit non-default static gateway routes receive
// IsStatic. Table entries describe configuration, not reachability or authority.
func ParseBSDRoutes(text string) []Route {
	out := []Route{}
	seen := map[string]bool{}
	ifaceColumn := -1
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if fields[0] == "Destination" {
			ifaceColumn = -1
			for i, field := range fields {
				if field == "Netif" || field == "Iface" || field == "Interface" {
					ifaceColumn = i
				}
			}
			continue
		}
		if len(fields) < 4 {
			continue
		}
		destination, ok := bsdRouteDestination(fields[0])
		if !ok {
			continue
		}
		route := Route{Dest: destination}
		if gateway, err := netip.ParseAddr(fields[1]); err == nil {
			route.Via = gateway.String()
		} else if strings.HasPrefix(fields[1], "link#") {
			if index, err := strconv.ParseUint(strings.TrimPrefix(fields[1], "link#"), 10, 32); err != nil || index == 0 {
				continue
			}
		} else if _, err := net.ParseMAC(fields[1]); err != nil {
			continue
		}
		if ifaceColumn >= 0 && ifaceColumn < len(fields) && bsdInterfaceName(fields[ifaceColumn]) {
			route.Iface = fields[ifaceColumn]
		} else {
			// Older BSD tables include Refs/Use/Mtu before the interface.
			for _, field := range fields[3:] {
				if bsdInterfaceName(field) {
					route.Iface = field
					break
				}
			}
		}
		flags := fields[2]
		route.IsStatic = route.Dest != "default" && route.Via != "" && strings.Contains(flags, "G") && strings.Contains(flags, "S") && !strings.ContainsAny(flags, "BR")
		key := route.Dest + "|" + route.Via + "|" + route.Iface
		if !seen[key] {
			seen[key] = true
			out = append(out, route)
		}
	}
	return out
}

func bsdWithoutZone(value string) string {
	zone := strings.IndexByte(value, '%')
	if zone < 0 {
		return value
	}
	if slash := strings.IndexByte(value[zone:], '/'); slash >= 0 {
		return value[:zone] + value[zone+slash:]
	}
	return value[:zone]
}

func bsdRouteDestination(raw string) (string, bool) {
	if raw == "default" {
		return "default", true
	}
	value := bsdWithoutZone(raw)
	address, bitText, explicit := strings.Cut(value, "/")
	if !strings.Contains(address, ":") {
		octets := strings.Split(address, ".")
		if len(octets) == 0 || len(octets) > 4 {
			return "", false
		}
		bits := len(octets) * 8
		for i, octet := range octets {
			n, err := strconv.ParseUint(octet, 10, 8)
			if err != nil {
				return "", false
			}
			octets[i] = strconv.FormatUint(n, 10)
		}
		for len(octets) < 4 {
			octets = append(octets, "0")
		}
		address = strings.Join(octets, ".")
		if !explicit {
			bitText = strconv.Itoa(bits)
		}
	} else if !explicit {
		bitText = "128"
	}
	prefix, err := netip.ParsePrefix(address + "/" + bitText)
	if err != nil {
		return "", false
	}
	if prefix.Bits() == 0 {
		return "default", true
	}
	return prefix.Masked().String(), true
}

func bsdInterfaceName(value string) bool {
	if value == "" || !((value[0] >= 'A' && value[0] <= 'Z') || (value[0] >= 'a' && value[0] <= 'z')) {
		return false
	}
	for _, r := range value {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_.:-", r) {
			continue
		}
		return false
	}
	return true
}

// ParseBSDConnTable parses already-captured numeric netstat -an rows. Darwin
// uses tcp4/tcp6/udp4/udp6 and host.port instead of Linux's host:port notation.
// IPv6 zones are removed from recorded peer identities; no DNS is performed.
func ParseBSDConnTable(text string) (listening []Listener, peers []Peer) {
	listening, peers = []Listener{}, []Peer{}
	seenListeners, seenPeers := map[string]bool{}, map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		protocol := strings.ToLower(fields[0])
		base := ""
		switch protocol {
		case "tcp", "tcp4", "tcp6", "tcp46":
			base = "tcp"
		case "udp", "udp4", "udp6", "udp46":
			base = "udp"
		default:
			continue
		}
		if _, err := strconv.ParseUint(fields[1], 10, 64); err != nil {
			continue
		}
		if _, err := strconv.ParseUint(fields[2], 10, 64); err != nil {
			continue
		}
		localHost, localPort, localOK := bsdHostPort(fields[3])
		foreign, foreignPort, foreignOK := bsdHostPort(fields[4])
		state := ""
		if len(fields) > 5 {
			state = strings.ToLower(fields[5])
		}
		wildcardPeer := bsdWildcardEndpoint(fields[4])
		isListener := state == "listen" || state == "listening" || state == "unconn" || base == "udp" && state == "" && wildcardPeer
		if isListener && localOK {
			key := base + "|" + localHost + "|" + strconv.Itoa(localPort)
			if !seenListeners[key] {
				seenListeners[key] = true
				listening = append(listening, Listener{Port: localPort, Proto: base, BindAddress: localHost})
			}
			continue
		}
		if !localOK || !foreignOK || (state != "established" && state != "estab") {
			continue
		}
		ip, err := netip.ParseAddr(foreign)
		if err != nil {
			continue
		}
		ip = ip.Unmap()
		if ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsMulticast() {
			continue
		}
		key := ip.String() + "|" + strconv.Itoa(foreignPort)
		if !seenPeers[key] {
			seenPeers[key] = true
			peers = append(peers, Peer{IP: ip.String(), Port: foreignPort})
		}
	}
	sort.Slice(listening, func(i, j int) bool {
		if listening[i].Port != listening[j].Port {
			return listening[i].Port < listening[j].Port
		}
		if listening[i].Proto != listening[j].Proto {
			return listening[i].Proto < listening[j].Proto
		}
		return listening[i].BindAddress < listening[j].BindAddress
	})
	sort.Slice(peers, func(i, j int) bool {
		if peers[i].IP != peers[j].IP {
			return peers[i].IP < peers[j].IP
		}
		return peers[i].Port < peers[j].Port
	})
	return listening, peers
}

func bsdHostPort(value string) (string, int, bool) {
	dot := strings.LastIndexByte(value, '.')
	if dot <= 0 {
		return "", 0, false
	}
	host, portText := value[:dot], value[dot+1:]
	port, err := strconv.Atoi(portText)
	if err != nil || port <= 0 || port > 65535 {
		return "", 0, false
	}
	if host == "*" {
		return host, port, true
	}
	ip, err := netip.ParseAddr(bsdWithoutZone(host))
	if err != nil {
		return "", 0, false
	}
	return ip.String(), port, true
}

func bsdWildcardEndpoint(value string) bool {
	dot := strings.LastIndexByte(value, '.')
	if dot <= 0 || (value[dot+1:] != "*" && value[dot+1:] != "0") {
		return false
	}
	host := value[:dot]
	if host == "*" {
		return true
	}
	ip, err := netip.ParseAddr(bsdWithoutZone(host))
	return err == nil && ip.IsUnspecified()
}
