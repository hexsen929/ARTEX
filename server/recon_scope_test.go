package server

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/recon"
)

func TestReconScopeRoutesRejectConflictingTaskAndCompanyScope(t *testing.T) {
	g := newGateServer(t)
	owner := g.newTask(t, db.TaskCreateOptions{})
	other := g.newTask(t, db.TaskCreateOptions{})
	for _, tt := range []struct {
		query string
		want  int
	}{
		{"", 200},
		{"?task_id=" + owner.ID, 200},
		{"?task_id=" + other.ID, 400},
		{"?task_id=" + owner.ID + "&task_id=" + owner.ID, 400},
		{"?company_id=999999999", 404},
	} {
		for _, operation := range []struct{ method, suffix, body string }{
			{"GET", "", ""}, {"POST", "/1/decide", `{"action":"approve"}`},
		} {
			code, out := g.do(t, operation.method, fmt.Sprintf("/api/tasks/%s/pending-scope%s%s", owner.ID, operation.suffix, tt.query), operation.body)
			want := tt.want
			if operation.method == "POST" && want == 200 {
				want = 404 // valid scope, synthetic missing suggestion
			}
			if code != want {
				t.Fatalf("%s %s: status=%d want=%d output=%v", operation.method, tt.query, code, want, out)
			}
		}
	}
}

func TestReconScopeDoesNotAuthorizeItsOwnAutomaticObservation(t *testing.T) {
	automatic := []db.TaskScope{{Kind: "ip", Net: "10.42.3.9/32", Source: "auto"}}
	if reconIPCovered("10.42.3.9", automatic) {
		t.Fatal("automatic observation covered itself")
	}
	manual := append(automatic, db.TaskScope{Kind: "cidr", Net: "10.42.3.0/24", Source: "manual"})
	if !reconIPCovered("10.42.3.9", manual) || reconIPCovered("10.42.4.9", manual) {
		t.Fatal("declared network matching failed")
	}
	if got := reconNetwork("2001:db8:42::5"); got != "2001:db8:42::/48" {
		t.Fatalf("IPv6 network=%q", got)
	}
	for _, ip := range []string{"127.0.0.1", "0.0.0.0", "169.254.1.1", "224.0.0.1", "bad"} {
		if reconNetwork(ip) != "" {
			t.Fatalf("invalid suggestion: %s", ip)
		}
	}
}

func TestPassiveReconConnectionFallbackRunsWhenSSMissing(t *testing.T) {
	commands := passiveReconCommands("linux")
	for _, command := range commands {
		if command.key == "conns" && !strings.Contains(command.command, "ss -antu") {
			t.Fatal("combined ss output must retain Netid for the parser")
		}
	}
	windows := passiveReconCommands("windows")
	if len(windows) != 5 || windows[0].command != "ipconfig /all" {
		t.Fatalf("Windows commands=%v", windows)
	}
}

func TestObservedTopologyIncludesHostsNetworksServicesWithoutSessions(t *testing.T) {
	port := 5432
	base, edges := assembleWorkspaceTopology([]*db.SessionRecord{{ID: 1, URL: "https://10.42.3.9/shell", Status: db.SessionAlive}}, nil)
	nodes, edges := mergeObservedAssetTopology(base, edges, []*db.Asset{{ID: 10, Type: "ip", IP: "10.42.3.9"}, {ID: 11, Type: "ip", IP: "10.42.3.10"}, {ID: 12, Type: "service", IP: "10.42.3.10", Port: &port, ServiceName: "PostgreSQL"}})
	kinds := map[string]int{}
	for _, node := range nodes {
		kinds[node.Kind]++
		if strings.Contains(node.Label, "shell") {
			t.Fatal("reusable session path leaked")
		}
	}
	if kinds["host"] != 2 || kinds["network"] != 1 || kinds["service"] != 1 {
		t.Fatalf("node kinds=%v", kinds)
	}
	for _, edge := range edges {
		if edge.Kind != "session" && edge.Status != "observed" {
			t.Fatalf("unproven reachability: %+v", edge)
		}
	}
}

func TestCombinedSSObservationParsesProtocolStateAndPeer(t *testing.T) {
	listeners, peers := recon.ParseConnTable("Netid State Recv-Q Send-Q Local Address:Port Peer Address:Port\ntcp LISTEN 0 128 0.0.0.0:5432 0.0.0.0:*\ntcp ESTAB 0 0 10.42.3.9:50000 10.42.4.9:443\nudp UNCONN 0 0 0.0.0.0:53 0.0.0.0:*")
	if len(listeners) != 2 || len(peers) != 1 || peers[0].IP != "10.42.4.9" {
		t.Fatalf("listeners=%+v peers=%+v", listeners, peers)
	}
}

func TestReconPlatformUsesPersistedPlatformAndExplicitOptions(t *testing.T) {
	for _, tt := range []struct{ secret, lang, want string }{
		{`{"platform":"windows"}`, "php", "windows"},
		{`{"platform":"unix","http_options":{"target_os":"windows"}}`, "jsp", "windows"},
		{`{"target_os":"darwin"}`, "php", "darwin"},
		{`{}`, "aspx", "windows"},
	} {
		if got := reconTargetOS(&db.SessionRecord{Lang: tt.lang, Secret: []byte(tt.secret)}); got != tt.want {
			t.Fatalf("platform %s: got=%s want=%s", tt.secret, got, tt.want)
		}
	}
}

func TestReconListenerAssetsRespectCapturedBindAddresses(t *testing.T) {
	nics := []recon.NIC{{IP: "192.0.2.9"}, {IP: "192.0.2.10"}, {IP: "2001:db8::9"}}
	for _, tt := range []struct{ bind, want string }{
		{"127.0.0.1", ""}, {"::1", ""}, {"", ""}, {"invalid", ""},
		{"198.51.100.9", ""}, {"0.0.0.0", "192.0.2.9"}, {"*", "192.0.2.9"},
		{"::", "2001:db8::9"}, {"192.0.2.10", "192.0.2.10"},
	} {
		if got := reconListenerAssetIP(recon.Listener{BindAddress: tt.bind}, nics); got != tt.want {
			t.Fatalf("bind %q mapped to %q, want %q", tt.bind, got, tt.want)
		}
	}
	listeners, _ := recon.ParseConnTable("tcp 0 0 127.0.0.1:5432 0.0.0.0:* LISTEN\ntcp 0 0 192.0.2.10:5432 0.0.0.0:* LISTEN")
	if len(listeners) != 2 || listeners[0].BindAddress != "127.0.0.1" || listeners[1].BindAddress != "192.0.2.10" {
		t.Fatalf("listener bindings collapsed: %+v", listeners)
	}
}
