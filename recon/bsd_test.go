package recon

import (
	"reflect"
	"testing"
)

func TestBSDIfconfigHexMasksAndScopedIPv6(t *testing.T) {
	fixture := `lo0: flags=8049<UP,LOOPBACK,RUNNING,MULTICAST> mtu 16384
	inet 127.0.0.1 netmask 0xff000000
	inet6 ::1 prefixlen 128
en0: flags=8863<UP,BROADCAST,SMART,RUNNING,SIMPLEX,MULTICAST> mtu 1500
	ether 02:00:00:00:00:10
	inet6 fe80::10%en0 prefixlen 64 secured scopeid 0x6
	inet 192.0.2.9 netmask 0xffffff00 broadcast 192.0.2.255
	inet 192.0.2.9 netmask 0xffffff00 broadcast 192.0.2.255
	inet6 2001:db8:42::9 prefixlen 64 autoconf secured
utun2: flags=8051<UP,POINTOPOINT,RUNNING,MULTICAST> mtu 1380
	inet 198.51.100.9 --> 198.51.100.10 netmask 0xffffffff
	inet6 2001:db8:43::9 prefixlen 128
en1: flags=8863<UP,BROADCAST,RUNNING> mtu 1500
	inet 203.0.113.9 netmask 255.255.255.128 broadcast 203.0.113.127
	inet 203.0.113.10 netmask 0xff00ff00
	inet 203.0.113.11 netmask 0x100000000
	inet6 2001:db8:44::9 prefixlen 129
	inet6 malformed prefixlen 64
`
	want := []NIC{
		{Iface: "lo0", IP: "127.0.0.1", Prefix: 8},
		{Iface: "lo0", IP: "::1", Prefix: 128},
		{Iface: "en0", IP: "fe80::10", Prefix: 64},
		{Iface: "en0", IP: "192.0.2.9", Prefix: 24},
		{Iface: "en0", IP: "2001:db8:42::9", Prefix: 64},
		{Iface: "utun2", IP: "198.51.100.9", Prefix: 32},
		{Iface: "utun2", IP: "2001:db8:43::9", Prefix: 128},
		{Iface: "en1", IP: "203.0.113.9", Prefix: 25},
	}
	if got := ParseBSDIfconfig(fixture); !reflect.DeepEqual(got, want) {
		t.Fatalf("NICs = %#v, want %#v", got, want)
	}
}

func TestBSDRoutesParseBothFamiliesAndOlderColumnLayouts(t *testing.T) {
	fixture := `Routing tables

Internet:
Destination        Gateway            Flags       Netif Expire
default            192.0.2.1          UGScg         en0
10.42/16           192.0.2.2          UGSc        utun2
10.43/16           192.0.2.2          UGD         utun2
192.0.2            link#6             UCS           en0      !
192.0.2.254        02:00:00:00:00:fe  UHLWIir       en0   1199
127.0.0.1          127.0.0.1          UH            lo0
10.44/80           192.0.2.2          UGSc          en0
10.45/16           invalid            UGSc          en0
10.46/16           link#invalid       UCS           en0

Internet6:
Destination                   Gateway                       Flags       Netif Expire
default                       fe80::1%en0                  UGcg          en0
2001:db8:44::/48               2001:db8:42::1               UGSc        utun2
2001:db8:42::/64               link#6                       UC            en0
fe80::%en0/64                  link#6                       UCI           en0
fe80::%utun2/64                link#20                      UCI         utun2

Destination        Gateway            Flags    Refs Use Mtu   Netif Expire
default            192.0.2.1          UGSc        0   0 1500    en0
`
	want := []Route{
		{Dest: "default", Via: "192.0.2.1", Iface: "en0"},
		{Dest: "10.42.0.0/16", Via: "192.0.2.2", Iface: "utun2", IsStatic: true},
		{Dest: "10.43.0.0/16", Via: "192.0.2.2", Iface: "utun2"},
		{Dest: "192.0.2.0/24", Iface: "en0"},
		{Dest: "192.0.2.254/32", Iface: "en0"},
		{Dest: "127.0.0.1/32", Via: "127.0.0.1", Iface: "lo0"},
		{Dest: "default", Via: "fe80::1%en0", Iface: "en0"},
		{Dest: "2001:db8:44::/48", Via: "2001:db8:42::1", Iface: "utun2", IsStatic: true},
		{Dest: "2001:db8:42::/64", Iface: "en0"},
		{Dest: "fe80::/64", Iface: "en0"},
		{Dest: "fe80::/64", Iface: "utun2"},
	}
	if got := ParseBSDRoutes(fixture); !reflect.DeepEqual(got, want) {
		t.Fatalf("routes = %#v, want %#v", got, want)
	}
}

func TestBSDConnTableParsesHostDotPortAndBothAddressFamilies(t *testing.T) {
	fixture := `Active Internet connections (including servers)
Proto Recv-Q Send-Q  Local Address          Foreign Address         (state)
tcp4       0      0  127.0.0.1.5432         *.*                     LISTEN
tcp6       0      0  *.5432                 *.*                     LISTEN
tcp46      0      0  *.8080                 *.*                     LISTEN
udp4       0      0  *.5353                 *.*
udp6       0      0  fe80::10%en0.5353       *.*
udp4       0      0  192.0.2.9.4000         198.51.100.2.53
tcp4       0      0  192.0.2.9.52000        198.51.100.2.443         ESTABLISHED
tcp4       0      0  192.0.2.9.52001        198.51.100.2.443         ESTABLISHED
tcp6       0      0  2001:db8:42::9.52000    2001:db8:43::2.8443      ESTABLISHED
tcp6       0      0  ::ffff:192.0.2.9.52001  ::ffff:203.0.113.2.443   ESTABLISHED
tcp6       0      0  fe80::10%en0.52000      fe80::20%en0.443        ESTABLISHED
tcp6       0      0  ::1.52000              ::1.443                 ESTABLISHED
tcp4       0      0  192.0.2.9.52002        198.51.100.3.443         TIME_WAIT
tcp4       0      0  *.70000                *.*                     LISTEN
tcp4       0      0  malformed.80           *.*                     LISTEN
tcp4       X      0  *.8888                 *.*                     LISTEN
unix       0      0  /tmp/example.sock
`
	listeners, peers := ParseBSDConnTable(fixture)
	wantListeners := []Listener{{Port: 5353, Proto: "udp", BindAddress: "*"}, {Port: 5353, Proto: "udp", BindAddress: "fe80::10"}, {Port: 5432, Proto: "tcp", BindAddress: "*"}, {Port: 5432, Proto: "tcp", BindAddress: "127.0.0.1"}, {Port: 8080, Proto: "tcp", BindAddress: "*"}}
	wantPeers := []Peer{{IP: "198.51.100.2", Port: 443}, {IP: "2001:db8:43::2", Port: 8443}, {IP: "203.0.113.2", Port: 443}}
	if !reflect.DeepEqual(listeners, wantListeners) || !reflect.DeepEqual(peers, wantPeers) {
		t.Fatalf("listeners=%#v peers=%#v", listeners, peers)
	}
}

func TestBSDParsersRejectInvalidMasksPrefixesAndEndpoints(t *testing.T) {
	for _, mask := range []string{"0xff00ff00", "0x100000000", "0xnope", "255.0.255.0", "bad"} {
		if got := bsdMaskBits(mask); got != -1 {
			t.Fatalf("accepted mask %q as /%d", mask, got)
		}
	}
	for raw, want := range map[string]string{"10": "10.0.0.0/8", "10.42/16": "10.42.0.0/16", "192.0.2.9/24": "192.0.2.0/24", "fe80::%en0/64": "fe80::/64", "::/0": "default"} {
		if got, ok := bsdRouteDestination(raw); !ok || got != want {
			t.Fatalf("destination %q = %q, %v; want %q", raw, got, ok, want)
		}
	}
	for _, raw := range []string{"10.1/80", "300.1/16", "10..1/24", "::/129", "fe80::%en0/nope", "hostname.example"} {
		if _, ok := bsdRouteDestination(raw); ok {
			t.Fatalf("accepted malformed route %q", raw)
		}
	}
	for _, raw := range []string{"*.*", "*.0", "*.65536", "1.2.3.4", "bad.443", "2001:db8::bad.port"} {
		if _, _, ok := bsdHostPort(raw); ok {
			t.Fatalf("accepted malformed endpoint %q", raw)
		}
	}
	if got := ParseBSDIfconfig("inet 192.0.2.9 netmask 0xffffff00"); len(got) != 0 {
		t.Fatal("address without an interface invented a NIC", got)
	}
	listeners, peers := ParseBSDConnTable("not a connection table")
	if len(listeners) != 0 || len(peers) != 0 || len(ParseBSDRoutes("not a route table")) != 0 {
		t.Fatal("malformed text created observations")
	}
}
