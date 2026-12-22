package friends

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	lanPacketPath     = "/friends/v1/packet"
	lanHeaderMarker   = "X-Clowder-Friends"
	lanDialTimeout    = 400 * time.Millisecond
	lanRequestTimeout = 3 * time.Second
)

// isUsableLANIPv4 filters out non-LAN, loopback, link-local, unspecified, and RFC 2544
// benchmark / TUN fake-IP ranges (198.18.0.0/15 used by Clash/Mihomo/Surge virtual NICs).
func isUsableLANIPv4(ip4 net.IP) bool {
	if ip4 == nil {
		return false
	}
	ip4 = ip4.To4()
	if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() || ip4.IsLinkLocalMulticast() || ip4.IsUnspecified() {
		return false
	}
	if ip4[0] == 198 && (ip4[1] == 18 || ip4[1] == 19) {
		return false
	}
	return true
}

// filterLANAddrsExcluding removes addresses belonging to exclude (e.g. local listener addresses)
// and any RFC 2544 fake-IP addresses learned from older peers.
func filterLANAddrsExcluding(addrs, exclude []string) []string {
	if len(addrs) == 0 {
		return nil
	}
	excl := make(map[string]struct{}, len(exclude))
	for _, e := range exclude {
		if n := normalizeLANAddr(e); n != "" {
			excl[n] = struct{}{}
		}
	}
	out := make([]string, 0, len(addrs))
	for _, raw := range addrs {
		n := normalizeLANAddr(raw)
		if n == "" {
			continue
		}
		if _, skip := excl[n]; skip {
			continue
		}
		if host, _, err := net.SplitHostPort(n); err == nil {
			if ip4 := net.ParseIP(host).To4(); ip4 != nil && ip4[0] == 198 && (ip4[1] == 18 || ip4[1] == 19) {
				continue
			}
		}
		out = append(out, n)
	}
	return out
}

// DetectLocalLANAddrs enumerates non-loopback, non-link-local IPv4 addresses on this machine
// (LAN 192.168/10/172.16-31 and VPN/Tailscale 100.64-127 ranges) formatted as ip:port.
func DetectLocalLANAddrs(port int) []string {
	if port <= 0 {
		return nil
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var addrs []string
	seen := make(map[string]struct{})
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		ifAddrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range ifAddrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if !isUsableLANIPv4(ip) {
				continue
			}
			ip4 := ip.To4()
			hostPort := net.JoinHostPort(ip4.String(), strconv.Itoa(port))
			if _, dup := seen[hostPort]; dup {
				continue
			}
			seen[hostPort] = struct{}{}
			addrs = append(addrs, hostPort)
		}
	}
	sort.Slice(addrs, func(i, j int) bool {
		pi := lanAddrPriority(addrs[i])
		pj := lanAddrPriority(addrs[j])
		if pi != pj {
			return pi < pj
		}
		return addrs[i] < addrs[j]
	})
	return addrs
}

func lanAddrPriority(hostPort string) int {
	host, _, err := net.SplitHostPort(hostPort)
	if err != nil {
		return 9
	}
	ip := net.ParseIP(host).To4()
	if ip == nil {
		return 9
	}
	switch {
	case ip[0] == 192 && ip[1] == 168:
		return 0
	case ip[0] == 10:
		return 1
	case ip[0] == 172 && ip[1] >= 16 && ip[1] <= 31:
		return 2
	case ip[0] == 100 && ip[1] >= 64 && ip[1] <= 127:
		return 3 // Tailscale / CGNAT mesh
	default:
		return 4
	}
}

type lanServer struct {
	ln   net.Listener
	srv  *http.Server
	host string
	port int
}

// lanListenHostFor returns loopback during `go test` so ephemeral test binaries
// do not trigger Windows Defender Firewall prompts on 0.0.0.0 binds.
func lanListenHostFor(inTest bool) string {
	if inTest {
		return "127.0.0.1"
	}
	return "0.0.0.0"
}

// listenLAN binds the isolated LAN thin listener. When binding wildcard 0.0.0.0
// on a fixed port, it first probes 127.0.0.1:<port> so Windows/macOS cannot
// coexist a 0.0.0.0:<port> listener alongside an already-occupied loopback port.
func listenLAN(host string, port int) (net.Listener, error) {
	if host == "0.0.0.0" && port > 0 {
		probe, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
		if err != nil {
			return nil, fmt.Errorf("loopback port %d already in use: %w", port, err)
		}
		_ = probe.Close()
	}
	return net.Listen("tcp4", fmt.Sprintf("%s:%d", host, port))
}

func startLANServer(port int, onPacket func(ctx context.Context, raw []byte) ([]byte, int, error)) (*lanServer, error) {
	host := lanListenHostFor(testing.Testing())
	ln, err := listenLAN(host, port)
	if err != nil {
		return nil, err
	}
	actualPort := port
	if tcpAddr, ok := ln.Addr().(*net.TCPAddr); ok {
		actualPort = tcpAddr.Port
	}

	mux := http.NewServeMux()
	mux.HandleFunc("POST "+lanPacketPath, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(lanHeaderMarker, "1")
		body, err := io.ReadAll(io.LimitReader(r.Body, maxWirePacketBytes+1))
		if err != nil || len(body) == 0 || len(body) > maxWirePacketBytes {
			http.Error(w, "invalid packet", http.StatusBadRequest)
			return
		}
		respBytes, statusCode, err := onPacket(r.Context(), body)
		if err != nil {
			if statusCode == 0 {
				statusCode = http.StatusForbidden
			}
			http.Error(w, err.Error(), statusCode)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(respBytes)
	})

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      12 * time.Second,
	}
	srv.SetKeepAlivesEnabled(false)
	go func() {
		_ = srv.Serve(ln)
	}()
	return &lanServer{ln: ln, srv: srv, host: host, port: actualPort}, nil
}

func (l *lanServer) Close() {
	if l == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = l.srv.Shutdown(ctx)
	_ = l.ln.Close()
}

var lanHTTPClient = &http.Client{
	Transport: &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   lanDialTimeout,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ResponseHeaderTimeout: 2500 * time.Millisecond,
		DisableKeepAlives:     true,
	},
}

func sendLANPacket(ctx context.Context, hostPort string, rawPacket []byte) ([]byte, time.Duration, error) {
	hp := normalizeLANAddr(hostPort)
	if hp == "" {
		return nil, 0, errors.New("invalid lan address")
	}
	reqCtx, cancel := context.WithTimeout(ctx, lanRequestTimeout)
	defer cancel()

	start := time.Now()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, "http://"+hp+lanPacketPath, bytes.NewReader(rawPacket))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := lanHTTPClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()

	isClowder := strings.TrimSpace(resp.Header.Get(lanHeaderMarker)) == "1"
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxWirePacketBytes))
	if err != nil {
		return nil, 0, err
	}
	if resp.StatusCode != http.StatusOK {
		msg := strings.TrimSpace(string(body))
		if msg == "" {
			msg = fmt.Sprintf("http %d", resp.StatusCode)
		}
		return nil, 0, &lanHTTPError{status: resp.StatusCode, msg: msg, isClowder: isClowder}
	}
	return body, time.Since(start), nil
}

type lanHTTPError struct {
	status    int
	msg       string
	isClowder bool
}

func (e *lanHTTPError) Error() string { return e.msg }

// rankReachableLANAddrs probes TCP reachability in parallel with a tight timeout
// without sending any application payload, returning reachable addresses fastest-first.
func rankReachableLANAddrs(ctx context.Context, addrs []string) []string {
	if len(addrs) <= 1 {
		return addrs
	}
	probeCtx, cancel := context.WithTimeout(ctx, lanDialTimeout)
	defer cancel()

	type probeRes struct {
		addr string
		ok   bool
	}
	ch := make(chan probeRes, len(addrs))
	for _, raw := range addrs {
		a := normalizeLANAddr(raw)
		if a == "" {
			ch <- probeRes{ok: false}
			continue
		}
		go func(target string) {
			d := net.Dialer{Timeout: lanDialTimeout}
			c, err := d.DialContext(probeCtx, "tcp4", target)
			if err != nil {
				ch <- probeRes{addr: target, ok: false}
				return
			}
			_ = c.Close()
			ch <- probeRes{addr: target, ok: true}
		}(a)
	}

	var reachable []string
	for i := 0; i < len(addrs); i++ {
		res := <-ch
		if res.ok {
			reachable = append(reachable, res.addr)
		}
	}
	return reachable
}

// tryLANAddrs probes candidate LAN addresses by TCP reachability first and then sends
// the encrypted packet sequentially to ONE address at a time (never fanning out live
// payloads to multiple addresses). Responses must pass verifyResp (signature + reqId
// binding) before being accepted; unauthenticated 200/404 responses fall through to
// the next address or blind relay.
func tryLANAddrs(ctx context.Context, addrs []string, rawPacket []byte, verifyResp func([]byte) error) ([]byte, time.Duration, string, error) {
	if len(addrs) == 0 {
		return nil, 0, "", errors.New("no lan addresses")
	}
	candidates := rankReachableLANAddrs(ctx, addrs)
	if len(candidates) == 0 {
		return nil, 0, "", errors.New("no reachable lan addresses")
	}

	var lastErr error
	for _, addr := range candidates {
		resp, dur, err := sendLANPacket(ctx, addr, rawPacket)
		if err != nil {
			var httpErr *lanHTTPError
			// 403/400 on a LAN IP may come from a different Clowder instance colliding on the
			// same private subnet (e.g. two LANs both using 192.168.1.x:18991) or a stale DHCP IP,
			// so keep trying remaining LAN candidates and fall back to the authenticated blind relay.
			// Only 429 (hop limit reached) is an unambiguous stop.
			if errors.As(err, &httpErr) && httpErr.isClowder && httpErr.status == http.StatusTooManyRequests {
				return nil, dur, addr, err
			}
			lastErr = err
			continue
		}
		if verifyResp != nil {
			if verr := verifyResp(resp); verr != nil {
				// Unrelated HTTP 200 (wrong service on stale LAN IP) — try next candidate or relay.
				lastErr = verr
				continue
			}
		}
		return resp, dur, addr, nil
	}
	if lastErr == nil {
		lastErr = errors.New("lan delivery failed")
	}
	return nil, 0, "", lastErr
}
