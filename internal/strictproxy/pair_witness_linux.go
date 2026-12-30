//go:build linux

package strictproxy

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"wayfinder/internal/ports"
	"wayfinder/internal/strictprobe"
)

// An independently provisioned process verifies the installed route graph,
// namespace and live rules. Its own TLS and DoH exchanges have fresh labels
// and do not use the check worker's observations or existing sockets.
type PairWitnessReader struct {
	backend      *linuxBackend
	device, node string
	transport    *mixedTransport
}

func NewPairWitnessReader(paths ports.Paths, device, node string, t PairProbeTargets, p strictprobe.EndpointProfile) (*PairWitnessReader, error) {
	b, ok := platformBackend(paths).(*linuxBackend)
	if !ok || b == nil || !idPattern.MatchString(device) || !strings.HasPrefix(node, "node:") || t.ID != p.ID || t.STUN != p.STUNPeer || t.HTTPS == t.DoH || p.Roots == nil {
		return nil, errPair
	}
	if _, e := strictprobe.NewFixedChannels(&mixedChannels{}, p); e != nil {
		return nil, errPair
	}
	other := p
	other.TLSName = t.DoHServerName
	if _, e := strictprobe.NewFixedChannels(&mixedChannels{}, other); e != nil {
		return nil, errPair
	}
	p.Roots = p.Roots.Clone()
	return &PairWitnessReader{b, device, node, &mixedTransport{bin: b.bin, targets: t, profile: p}}, nil
}

// Refuse aliases, another executable or a process with an unrelated config.
// Re-compile the graph from exactly the two installed (private) node records.
// Do not send or log the node definitions.
func (w *PairWitnessReader) installed(b PairProbeBinding) bool {
	dir := filepath.Join(w.backend.run, "pair", w.device)
	path := filepath.Join(dir, "config.json")
	proc := fmt.Sprintf("/proc/%d/cmdline", b.KernelPID)
	args, e := os.ReadFile(proc)
	if e != nil || !bytes.Contains(args, []byte("\x00-c\x00"+path+"\x00")) {
		return false
	}
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 1<<20 {
		return false
	}
	data, e := os.ReadFile(path)
	if e != nil {
		return false
	}
	defer clear(data)
	var graph struct {
		Outbounds []json.RawMessage
		Route     struct{ Final string }
	}
	if json.Unmarshal(data, &graph) != nil || len(graph.Outbounds) != 2 {
		return false
	}
	leg := pairBindingLeg(b.Device, b.Key, b.Targets)
	if leg < 0 || graph.Route.Final != "pair-out-0" && graph.Route.Final != "pair-out-1" {
		return false
	}
	selected := int(graph.Route.Final[len(graph.Route.Final)-1] - '0')
	if b.Key.Direction == "business" && selected != leg || b.Key.Direction == "recovery" && selected != 1 {
		return false
	}
	// The compiler replaces node tags before persisting the graph. Compare
	// exactly the runtime graph, leaving source-inventory seals to the manager.
	copy := b.Device
	paths := []*PairPath{&copy.Failover.Primary, &copy.Failover.Standby}
	defs := make([]ports.NodeDefinition, 2)
	for i, node := range graph.Outbounds {
		hash := sha256.Sum256(node)
		paths[i].Seal = hex.EncodeToString(hash[:])
		defs[i].Node.ID = paths[i].Node
		defs[i].Server = paths[i].Server
		defs[i].Port = int(paths[i].Port)
		defs[i].Outbound = node
	}
	expected, e := CompilePairTopology(copy, defs, paths[selected].Node, b.Targets)
	if e != nil {
		return false
	}
	defer clear(expected.KernelJSON)
	after, e := os.Stat(path)
	return e == nil && os.SameFile(info, after) && bytes.Equal(data, expected.KernelJSON)
}

func (w *PairWitnessReader) firewall(ctx context.Context, b PairProbeBinding) bool {
	d := b.Device
	if !w.backend.GuardPresent(ctx, []identity{identityOf(d)}) {
		return false
	}
	read := func(chain string) (string, bool) {
		out, e := exec.CommandContext(ctx, w.backend.ip, "netns", "exec", b.Namespace, w.backend.nft, "-s", "-nn", "list", "chain", "inet", namespaceTable, chain).Output()
		if e != nil || len(out) > 32768 {
			return "", false
		}
		return strings.Join(strings.Fields(string(out)), " "), true
	}
	out, ok := read("output")
	if !ok || !strings.Contains(out, "policy drop;") || !strings.Contains(out, "oifname \"lo\" accept") || !strings.Contains(out, "ip daddr "+d.IP+" meta mark 0x57465001 meta mark set 0x00000000 counter accept") || strings.Count(out, " accept") != 4 {
		return false
	}
	for i, path := range []PairPath{d.Failover.Primary, d.Failover.Standby} {
		want := fmt.Sprintf("ip daddr %s %s dport %d counter accept", path.Server, [2]string{"tcp", "udp"}[i], path.Port)
		if !strings.Contains(out, want) {
			return false
		}
	}
	forward, ok := read("forward")
	if !ok || !strings.Contains(forward, "policy drop;") || strings.Contains(forward, " accept") {
		return false
	}
	capture, ok := read("capture")
	if !ok || !strings.Contains(capture, "ip saddr "+d.IP+" ether saddr "+d.MAC+" meta mark 0x57465001") || !strings.Contains(capture, "ip saddr "+d.IP+" counter drop") || !strings.Contains(capture, "ether saddr "+d.MAC+" counter drop") {
		return false
	}
	for _, chain := range []string{"scrub_in", "scrub_out"} {
		text, ok := read(chain)
		if !ok || !strings.Contains(text, "meta mark set 0x00000000") {
			return false
		}
	}
	return true
}
func (w *PairWitnessReader) request(ctx context.Context, c *mixedChannels, peer netip.AddrPort, name string, question []byte) ([]byte, error) {
	conn, _, e := c.socks(ctx, 1, peer)
	if e != nil {
		return nil, errPair
	}
	defer conn.Close()
	stream := tls.Client(conn, &tls.Config{RootCAs: w.transport.profile.Roots, ServerName: name, MinVersion: tls.VersionTLS13, NextProtos: []string{"http/1.1"}})
	if stream.HandshakeContext(ctx) != nil {
		return nil, errPair
	}
	if question == nil {
		_, e = fmt.Fprintf(stream, "GET /wayfinder/v1/exit-ip HTTP/1.1\r\nHost: %s\r\nConnection: close\r\nAccept: text/plain\r\n\r\n", name)
	} else {
		_, e = fmt.Fprintf(stream, "POST /dns-query HTTP/1.1\r\nHost: %s\r\nConnection: close\r\nContent-Length: %d\r\nContent-Type: application/dns-message\r\nAccept: application/dns-message\r\n\r\n", name, len(question))
		if e == nil {
			_, e = stream.Write(question)
		}
	}
	if e != nil {
		return nil, errPair
	}
	res, e := http.ReadResponse(bufio.NewReader(io.LimitReader(stream, 12288)), nil)
	if e != nil {
		return nil, errPair
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || question != nil && res.Header.Get("Content-Type") != "application/dns-message" {
		return nil, errPair
	}
	body, e := io.ReadAll(io.LimitReader(res.Body, 4097))
	if e != nil || len(body) > 4096 {
		return nil, errPair
	}
	return body, nil
}
func (w *PairWitnessReader) domain(ctx context.Context, c *mixedChannels) bool {
	var nonce [14]byte
	rand.Read(nonce[:])
	name, e := dnsmessage.NewName(hex.EncodeToString(nonce[:12]) + "." + w.transport.profile.Zone + ".")
	if e != nil {
		return false
	}
	question := dnsmessage.Question{Name: name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}
	msg := dnsmessage.Message{Header: dnsmessage.Header{ID: uint16(nonce[12])<<8 | uint16(nonce[13]), RecursionDesired: true}, Questions: []dnsmessage.Question{question}}
	body, e := msg.Pack()
	if e != nil {
		return false
	}
	t := w.transport.targets
	reply, e := w.request(ctx, c, t.DoH, t.DoHServerName, body)
	var answer dnsmessage.Message
	if e != nil || answer.Unpack(reply) != nil || !answer.Response || answer.ID != msg.ID || answer.Truncated || answer.RCode != dnsmessage.RCodeSuccess || len(answer.Questions) != 1 || answer.Questions[0] != question || len(answer.Answers) == 0 {
		return false
	}
	for _, a := range answer.Answers {
		record, ok := a.Body.(*dnsmessage.AResource)
		if !ok || a.Header.Name != name || a.Header.Class != dnsmessage.ClassINET {
			return false
		}
		ip := netip.AddrFrom4(record.A)
		if _, ok := public4(ip.String()); !ok || netip.MustParsePrefix("198.18.0.0/15").Contains(ip) {
			return false
		}
	}
	return true
}
func (w *PairWitnessReader) Observe(ctx context.Context, op string, raw json.RawMessage) (any, error) {
	var b PairProbeBinding
	if op != "witness" || json.Unmarshal(raw, &b) != nil || !b.validMixedBinding() || b.Device.ID != w.device || b.Targets != w.transport.targets || w.node != "node:"+b.Device.Failover.Primary.Node || !validPairApproval(b.Device, b.Targets) {
		return nil, errPair
	}
	before, ok := w.transport.identify(b, 0)
	if !ok || !w.installed(b) || !w.firewall(ctx, b) {
		return nil, errPair
	}
	probe := &mixedProbe{owner: w.transport, binding: b, identity: before}
	channels := &mixedChannels{probe: probe, key: pairRoundKey(b.Key), guard: func(ctx context.Context) bool { return ctx.Err() == nil }}
	dns := make(chan bool, 1)
	go func() { dns <- w.domain(ctx, channels) }()
	result, e := w.request(ctx, channels, b.Targets.HTTPS, w.transport.profile.TLSName, nil)
	good := <-dns
	ip, valid := public4(strings.TrimSpace(string(result)))
	if e != nil || !valid || !good || !probe.live(ctx, 0, "") || !w.installed(b) || !w.firewall(ctx, b) || !probe.live(ctx, 0, "") {
		return nil, errPair
	}
	now := time.Now().UTC()
	return PairBoundWitness{Binding: b, Exit: ip, DoHNode: b.Key.Node, Witness: PairLocalWitness{Key: b.Key, Sampled: now, Expires: now.Add(16 * time.Second), DNS: good, HTTPS: valid, Identity: true, Firewall: true}}, nil
}
