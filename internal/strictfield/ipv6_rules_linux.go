//go:build linux

package strictfield

import (
	"context"
	"os/exec"
	"regexp"
	"slices"
	"strings"
)

// The strict firewall names its own tables; a protected device's IPv6 is
// dropped by both the host guard and its gateway namespace's capture chain.
const (
	guardTable, guardChain   = "wayfinder_strict", "protect"
	deviceTable, deviceChain = "wf_strict_device", "capture"
)

// IPv6Dropped reads the installed rules that keep a protected device's IPv6
// from being forwarded. ok is false when neither a missing rule nor both rules
// could be established, so the caller has no evidence either way.
func IPv6Dropped(ctx context.Context, namespace, mac string) (dropped, ok bool) {
	host, hostRead := readTable(ctx, []string{"nft"}, guardTable)
	device, deviceRead := readTable(ctx, []string{"ip", "netns", "exec", namespace, "nft"}, deviceTable)
	return ipv6Drops(mac, host, hostRead, device, deviceRead)
}

func ipv6Drops(mac, host string, hostRead bool, device string, deviceRead bool) (bool, bool) {
	switch {
	case hostRead && !HostDropsIPv6(host, mac), deviceRead && !DeviceDropsIPv6(device, mac):
		return false, true
	case hostRead && deviceRead:
		return true, true
	}
	return false, false
}

// HostDropsIPv6 reports whether a listing of the host guard table drops every
// packet from mac.
func HostDropsIPv6(listing, mac string) bool {
	return tableHolds(listing, guardTable, guardChain, "-310", "ether saddr "+mac+" counter drop", guardPredecessor)
}

// DeviceDropsIPv6 reports whether a listing of the gateway namespace table
// drops every packet from mac that the IPv4 rules before it did not take.
func DeviceDropsIPv6(listing, mac string) bool {
	return tableHolds(listing, deviceTable, deviceChain, "-150", `iifname "wfslan" ether saddr `+mac+" counter drop", devicePredecessor)
}

// readTable lists one inet table. A table that nft does not list is read as
// empty; a failed command proves nothing.
func readTable(ctx context.Context, nft []string, table string) (listing string, read bool) {
	run := func(args ...string) ([]byte, error) {
		return exec.CommandContext(ctx, nft[0], append(slices.Clone(nft[1:]), args...)...).Output()
	}
	if out, err := run("-s", "-nn", "list", "table", "inet", table); err == nil {
		return string(out), true
	}
	names, err := run("list", "tables")
	if err != nil || slices.Contains(strings.Split(string(names), "\n"), "table inet "+table) {
		return "", false
	}
	return "", true
}

// Only the generated IPv4 rules and earlier guard drops are known to leave
// IPv6 either dropped or still on the path to this device's drop. Include
// both the input syntax and the normalized numeric output of nft -s -nn.
const (
	ipMatch  = `ip saddr [0-9]+(?:\.[0-9]+){3}`
	macMatch = `ether saddr [0-9a-f]{2}(?::[0-9a-f]{2}){5}`
)

var (
	guardPredecessor  = regexp.MustCompile(`^(?:` + ipMatch + `|` + macMatch + `) counter drop$`)
	devicePredecessor = regexp.MustCompile(`^iifname "wfslan" ` + ipMatch + ` (?:counter drop|` + macMatch +
		` (?:ip saddr @ready|meta mark 0x57465001) meta l4proto \{ (?:6, 17|tcp, udp) \} counter tproxy ip to 127\.0\.0\.1:[0-9]+ meta mark set (?:1|0x00000001) accept)$`)
)

// Do not infer a drop from a line hidden behind an earlier verdict, jump or
// unknown statement. A complete table and a single hooked chain are required.
func tableHolds(listing, table, chain, priority, rule string, before *regexp.Regexp) bool {
	depth := 0
	seen, inside, hooked, found := false, false, false, false
	for _, line := range strings.Split(listing, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		switch {
		case depth == 0:
			if seen || strings.HasPrefix(line, "table ") && line != "table inet "+table+" {" {
				return false
			}
			if line != "table inet "+table+" {" {
				continue // generated header and table replacement commands
			}
			seen = true
		case depth == 1 && strings.HasPrefix(line, "flags ") && strings.Contains(line, "dormant"):
			return false
		case depth == 1 && line == "chain "+chain+" {":
			if hooked {
				return false
			}
			inside = true
		case inside && line == "}":
			if !found {
				return false
			}
			inside = false
		case inside && !hooked:
			if line != "type filter hook prerouting priority "+priority+"; policy accept;" {
				return false
			}
			hooked = true
		case inside && line == rule:
			found = true
		case inside && !found && !before.MatchString(line):
			return false
		}
		depth += strings.Count(line, "{") - strings.Count(line, "}")
	}
	return seen && depth == 0 && !inside && hooked && found
}
