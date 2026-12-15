package strictproxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/miekg/dns"
	"golang.org/x/net/proxy"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
)

const (
	healthURL = "https://www.gstatic.com/generate_204"
	exitURL   = "https://api.ipify.org/"
)

func checkedProxy() (*http.Client, error) {
	dial, err := proxy.SOCKS5("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(probePort)), nil, &net.Dialer{})
	if err != nil {
		return nil, err
	}
	contextDial, ok := dial.(proxy.ContextDialer)
	if !ok {
		return nil, errors.New("context-aware SOCKS dialer unavailable")
	}
	return &http.Client{
		Transport:     &http.Transport{DialContext: contextDial.DialContext, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, nil
}

func probe(ctx context.Context) error {
	msg := new(dns.Msg)
	msg.SetQuestion("www.gstatic.com.", dns.TypeA)
	dnsClient := &dns.Client{Net: "tcp"}
	answer, _, err := dnsClient.ExchangeContext(ctx, msg, net.JoinHostPort("127.0.0.1", strconv.Itoa(dnsProbePort)))
	if err != nil || answer == nil || answer.Rcode != dns.RcodeSuccess || len(answer.Answer) == 0 {
		return errors.New("DNS check failed")
	}
	h, err := checkedProxy()
	if err != nil {
		return err
	}
	return httpsThrough(ctx, h, healthURL, http.StatusNoContent, nil)
}

func httpsThrough(ctx context.Context, h *http.Client, url string, status int, consume func(io.Reader) error) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := h.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != status {
		return errors.New("unexpected probe status")
	}
	if consume != nil {
		return consume(resp.Body)
	}
	return nil
}

func exitIP(ctx context.Context) (string, error) {
	h, err := checkedProxy()
	if err != nil {
		return "", err
	}
	var text string
	err = httpsThrough(ctx, h, exitURL, http.StatusOK, func(r io.Reader) error {
		data, err := io.ReadAll(io.LimitReader(r, 128))
		if err != nil {
			return err
		}
		ip, err := netip.ParseAddr(strings.TrimSpace(string(data)))
		if err != nil {
			return errors.New("invalid exit address")
		}
		text = ip.String()
		return nil
	})
	return text, err
}

func connections(ctx context.Context) ([]model.StrictDeviceConnection, error) {
	local := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/connections", clashPort), nil)
	if err != nil {
		return nil, err
	}
	resp, err := local.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("connection table unavailable")
	}
	var source ports.ClashConnections
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&source); err != nil {
		return nil, err
	}
	out := make([]model.StrictDeviceConnection, 0, min(len(source.Connections), 100))
	for _, c := range source.Connections {
		m := c.Metadata
		if len(out) == cap(out) {
			break
		}
		if m.SourceIP == "127.0.0.1" || m.SourceIP == "::1" {
			continue
		}
		out = append(out, model.StrictDeviceConnection{Host: m.Host, IP: m.DestinationIP, Port: m.DestinationPort,
			Network: m.Network, Upload: c.Upload, Download: c.Download})
	}
	return out, nil
}

// Used only in the named netns; loopback controller/inbounds aren't reachable
// from ordinary LAN devices. No environment HTTP proxy or direct fallback.
func localCommand(ctx context.Context, _ *ports.Env, args []string) error {
	if len(args) != 1 {
		return errors.New("expected check, exit-ip, or connections")
	}
	ctx, cancel := context.WithTimeout(ctx, 3500*time.Millisecond)
	defer cancel()
	switch args[0] {
	case "check":
		return probe(ctx)
	case "exit-ip":
		ip, err := exitIP(ctx)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(os.Stdout, ip)
		return err
	case "connections":
		values, err := connections(ctx)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(values)
	}
	return errors.New("unknown strict proxy local operation")
}
