package server

import (
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strings"

	"github.com/hexsen929/openai/db"
)

// mergeObservedAssetTopology includes discovered hosts without sessions. Edges
// describe stored relationships, never tested reachability or network approval.
func mergeObservedAssetTopology(nodes []workspaceTopologyNode, edges []workspaceTopologyEdge, assets []*db.Asset) ([]workspaceTopologyNode, []workspaceTopologyEdge) {
	byID := map[string]*workspaceTopologyNode{}
	hostByAddress := map[string]string{}
	for i := range nodes {
		node := nodes[i]
		byID[node.ID] = &node
		if node.Kind == "host" && node.IP != "" {
			hostByAddress[strings.ToLower(node.IP)] = node.ID
		}
	}
	edgeSet := map[string]bool{}
	for _, edge := range edges {
		edgeSet[edge.Source+"\x00"+edge.Target+"\x00"+edge.Kind] = true
	}
	addEdge := func(source, target, kind string) {
		key := source + "\x00" + target + "\x00" + kind
		if !edgeSet[key] {
			edges = append(edges, workspaceTopologyEdge{Source: source, Target: target, Kind: kind, Status: "observed"})
			edgeSet[key] = true
		}
	}
	for _, asset := range assets {
		if asset == nil {
			continue
		}
		address := asset.IP
		if address == "" {
			address = asset.Domain
		}
		address = strings.ToLower(strings.TrimSpace(address))
		if address == "" || (asset.Type != "ip" && asset.Type != "service" && asset.Type != "subdomain") {
			continue
		}
		hostID := hostByAddress[address]
		if hostID == "" {
			hostID = "host:" + address
			if asset.Type == "ip" || asset.Type == "subdomain" {
				hostID = fmt.Sprintf("asset:%d", asset.ID)
			}
			byID[hostID] = &workspaceTopologyNode{ID: hostID, Label: address, Kind: "host", IP: address, SessionIDs: []int64{}, Status: "observed"}
			hostByAddress[address] = hostID
		}
		if network := reconNetwork(address); network != "" {
			networkID := "network:" + network
			if byID[networkID] == nil {
				byID[networkID] = &workspaceTopologyNode{ID: networkID, Label: network, Kind: "network", IP: network, SessionIDs: []int64{}, Status: "observed"}
			}
			addEdge(networkID, hostID, "member")
		}
		if asset.Type == "service" && asset.Port != nil && *asset.Port > 0 && *asset.Port <= 65535 {
			serviceID := fmt.Sprintf("service:%d", asset.ID)
			label := net.JoinHostPort(address, fmt.Sprint(*asset.Port))
			name := asset.ServiceName
			if name == "" {
				name = asset.ServiceType
			}
			if name != "" {
				label += " " + name
			}
			byID[serviceID] = &workspaceTopologyNode{ID: serviceID, Label: label, Kind: "service", IP: address, SessionIDs: []int64{}, Status: "observed"}
			addEdge(hostID, serviceID, "service")
		}
		// A hostname can have a task-observed IP. No DNS resolution is performed
		// while opening the topology page.
		if asset.Domain != "" && asset.IP != "" && asset.Domain != asset.IP {
			if _, err := netip.ParseAddr(asset.IP); err == nil {
				byID[hostID].Label = asset.Domain + " (" + asset.IP + ")"
			}
		}
	}
	result := make([]workspaceTopologyNode, 0, len(byID))
	for _, node := range byID {
		result = append(result, *node)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	sort.SliceStable(edges, func(i, j int) bool {
		a, b := edges[i], edges[j]
		if a.Source != b.Source {
			return a.Source < b.Source
		}
		if a.Target != b.Target {
			return a.Target < b.Target
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.TunnelID < b.TunnelID
	})
	return result, edges
}
