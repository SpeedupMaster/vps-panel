package tasks

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"vpspanel/internal/agent/prober"
)

// ---------- backhaul route trace ----------

type TraceHop struct {
	Hop   int     `json:"hop"`
	IP    string  `json:"ip"`
	RTTMs float64 `json:"rtt_ms,omitempty"`
	ASN   string  `json:"asn,omitempty"`
}

type TraceResult struct {
	Carrier string     `json:"carrier"`
	Target  string     `json:"target"`
	Line    string     `json:"line"`
	Hops    []string   `json:"hops"`
	Details []TraceHop `json:"details,omitempty"`
}

var (
	ipRe        = regexp.MustCompile(`\b(\d{1,3}\.){3}\d{1,3}\b`)
	hopNumRe    = regexp.MustCompile(`^\s*(\d+)\s`)
	rttRe       = regexp.MustCompile(`(\d+(?:\.\d+)?)\s*ms\b`)
	asnRe       = regexp.MustCompile(`\bAS(\d{2,10})\b`)
	traceHostRe = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9.-]*[A-Za-z0-9])?$`)
)

// parseTraceHost extracts and validates a traceroute target host, safely
// handling host:port, bracketed IPv6 [addr]:port, and bare IPv6 addresses
// while rejecting option injection (leading '-') or shell/control characters.
func parseTraceHost(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.Contains(s, "://") {
		return "", fmt.Errorf("非法目标主机：%q", raw)
	}
	if h, p, err := net.SplitHostPort(s); err == nil {
		if pn, perr := strconv.Atoi(p); perr != nil || pn < 1 || pn > 65535 {
			return "", fmt.Errorf("非法目标主机：%q", raw)
		}
		s = h
	} else if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		s = s[1 : len(s)-1]
	}
	if s == "" || strings.HasPrefix(s, "-") || len(s) > 253 {
		return "", fmt.Errorf("非法目标主机：%q", raw)
	}
	if ip := net.ParseIP(s); ip != nil {
		return ip.String(), nil
	}
	trimmed := strings.TrimSuffix(s, ".")
	if trimmed == "" || !traceHostRe.MatchString(trimmed) || strings.Contains(trimmed, "..") {
		return "", fmt.Errorf("非法目标主机：%q", raw)
	}
	return s, nil
}

// parseHopDetails extracts numbered hops with IP, RTT (ms), and optional ASN.
// Only numbered hop lines count: the "traceroute to host (ip)" header is skipped.
func parseHopDetails(text string) []TraceHop {
	var details []TraceHop
	for _, l := range strings.Split(text, "\n") {
		hm := hopNumRe.FindStringSubmatch(l)
		if hm == nil {
			continue
		}
		ip := ipRe.FindString(l)
		if ip == "" {
			continue
		}
		hopNum, _ := strconv.Atoi(hm[1])
		h := TraceHop{Hop: hopNum, IP: ip}
		if rm := rttRe.FindStringSubmatch(l); rm != nil {
			if v, err := strconv.ParseFloat(rm[1], 64); err == nil {
				h.RTTMs = math.Round(v*10) / 10
			}
		}
		if am := asnRe.FindStringSubmatch(l); am != nil {
			h.ASN = "AS" + am[1]
		}
		details = append(details, h)
	}
	return details
}

// parseHops returns the responding IP of each hop.
func parseHops(text string) []string {
	ds := parseHopDetails(text)
	hops := make([]string, len(ds))
	for i, d := range ds {
		hops[i] = d.IP
	}
	return hops
}

// classify guesses the carrier backbone from hop prefixes (and ASNs when available).
func classify(carrier string, hops []string) string {
	return classifyWithDetails(carrier, hops, nil)
}

func classifyWithDetails(carrier string, hops []string, details []TraceHop) string {
	hasIP := func(prefixes ...string) bool {
		for _, h := range hops {
			for _, p := range prefixes {
				if strings.HasPrefix(h, p) {
					return true
				}
			}
		}
		return false
	}
	hasASN := func(asns ...string) bool {
		for _, d := range details {
			for _, a := range asns {
				if d.ASN == a {
					return true
				}
			}
		}
		return false
	}
	switch carrier {
	case "telecom":
		hasCN2 := hasIP("59.43.") || hasASN("AS4809", "AS23764")
		has163 := hasIP("202.97.") || hasASN("AS4134")
		switch {
		case hasCN2 && !has163:
			return "CN2 GIA"
		case hasCN2:
			return "CN2 GT"
		case has163:
			return "163"
		}
	case "unicom":
		switch {
		case hasIP("218.105.", "210.51.") || hasASN("AS9929", "AS10099"):
			return "9929"
		case hasIP("219.158.") || hasASN("AS4837"):
			return "4837"
		}
	case "mobile":
		switch {
		case hasIP("223.120.19.", "223.120.17.") || hasASN("AS58807"):
			return "CMIN2"
		case hasIP("223.120.", "223.118.", "223.119.", "223.121.") || hasASN("AS58453"):
			return "CMI"
		case hasIP("221.183.", "221.176.") || hasASN("AS9808"):
			return "CMNET"
		}
	}
	return "未知"
}

// Trace runs nexttrace (preferred) or traceroute concurrently against carrier targets.
// args["targets"] = "telecom=host,unicom=host,mobile=host".
func Trace(ctx context.Context, args map[string]string, out func(string)) ([]TraceResult, error) {
	tool := ""
	switch {
	case have("nexttrace"):
		tool = "nexttrace"
	case have("traceroute"):
		tool = "traceroute"
	default:
		out("未找到 traceroute，尝试安装\n")
		for _, pm := range [][]string{{"apt-get", "install", "-y", "-qq", "traceroute"}, {"dnf", "install", "-y", "-q", "traceroute"}, {"apk", "add", "-q", "traceroute"}} {
			if have(pm[0]) {
				_ = nonInteractiveCmd(ctx, pm[0], pm[1:]...).Run()
				break
			}
		}
		if !have("traceroute") {
			return nil, errors.New("没有可用的 traceroute / nexttrace")
		}
		tool = "traceroute"
	}

	type targetItem struct {
		carrier string
		host    string
	}
	var items []targetItem
	for _, pair := range strings.Split(args["targets"], ",") {
		carrier, rawHost, ok := strings.Cut(strings.TrimSpace(pair), "=")
		if !ok {
			continue
		}
		host, herr := parseTraceHost(rawHost)
		if herr != nil {
			out("跳过非法目标：" + herr.Error() + "\n")
			continue
		}
		items = append(items, targetItem{carrier, host})
	}

	results := make([]*TraceResult, len(items))
	var outMu sync.Mutex
	var wg sync.WaitGroup
	for i, it := range items {
		wg.Add(1)
		go func(i int, it targetItem) {
			defer wg.Done()
			var text string
			var err error
			if tool == "nexttrace" {
				text, err = Output(ctx, "nexttrace", "-q", "1", "--no-color", "-g", "en", "--", it.host)
			} else {
				text, err = Output(ctx, "traceroute", "-n", "-q", "1", "-w", "2", "-m", "25", "--", it.host)
			}
			outMu.Lock()
			defer outMu.Unlock()
			out(fmt.Sprintf("== %s → %s\n", it.carrier, it.host))
			if err != nil && text == "" {
				out("失败：" + err.Error() + "\n")
				return
			}
			details := parseHopDetails(text)
			hops := make([]string, len(details))
			for idx, d := range details {
				hops[idx] = d.IP
			}
			r := &TraceResult{
				Carrier: it.carrier,
				Target:  it.host,
				Hops:    hops,
				Details: details,
				Line:    classifyWithDetails(it.carrier, hops, details),
			}
			out(text + "线路：" + r.Line + "\n")
			results[i] = r
		}(i, it)
	}
	wg.Wait()

	var res []TraceResult
	for _, r := range results {
		if r != nil {
			res = append(res, *r)
		}
	}
	return res, nil
}

// ---------- speed test (Cloudflare) ----------

type SpeedResult struct {
	Server         string  `json:"server"`
	Colo           string  `json:"colo,omitempty"`
	PingMs         float64 `json:"ping_ms"`
	JitterMs       float64 `json:"jitter_ms,omitempty"`
	SingleDownMbps float64 `json:"single_down_mbps,omitempty"`
	DownMbps       float64 `json:"down_mbps"`
	UpMbps         float64 `json:"up_mbps"`
}

// repeatReader serves a pre-generated random buffer repeatedly with zero per-write crypto CPU cost.
type repeatReader struct {
	buf []byte
	pos int
}

func (r *repeatReader) Read(p []byte) (int, error) {
	n := copy(p, r.buf[r.pos:])
	r.pos += n
	if r.pos >= len(r.buf) {
		r.pos = 0
	}
	return n, nil
}

func newSpeedHTTPClient() (*http.Client, *http.Transport) {
	// Disable HTTP/2 multiplexing so each stream uses its own independent TCP connection.
	tr := &http.Transport{
		MaxIdleConns:        16,
		MaxIdleConnsPerHost: 16,
		MaxConnsPerHost:     16,
		IdleConnTimeout:     15 * time.Second,
		TLSNextProto:        map[string]func(string, *tls.Conn) http.RoundTripper{},
		DialContext:         (&net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
	}
	return &http.Client{Transport: tr}, tr
}

func Speedtest(ctx context.Context, out func(string)) (*SpeedResult, error) {
	r := &SpeedResult{Server: "speed.cloudflare.com"}
	var rtts []float64
	for i := 0; i < 6; i++ {
		if d, err := prober.TCPPing("speed.cloudflare.com", 443, 3*time.Second); err == nil {
			rtts = append(rtts, float64(d.Microseconds())/1000)
		}
	}
	sum := prober.Summarize("", rtts, 6)
	r.PingMs = math.Round(sum.Avg*10) / 10
	r.JitterMs = math.Round(sum.Jitter*10) / 10
	out(fmt.Sprintf("延迟 %.1f ms（抖动 %.1f ms）\n", r.PingMs, r.JitterMs))

	client, tr := newSpeedHTTPClient()
	defer tr.CloseIdleConnections()

	var coloOnce sync.Once
	recordColo := func(resp *http.Response) {
		coloOnce.Do(func() {
			if ray := resp.Header.Get("Cf-Ray"); ray != "" {
				if _, colo, ok := strings.Cut(ray, "-"); ok && colo != "" {
					r.Colo = colo
				}
			}
		})
	}

	downReq := func(ctx context.Context, count *countWriter) error {
		req, _ := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("https://speed.cloudflare.com/__down?bytes=%d", speedChunkDown), nil)
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("下载返回 HTTP %d", resp.StatusCode)
		}
		recordColo(resp)
		_, err = io.Copy(count, resp.Body)
		return err
	}

	// Single-stream download first (reflects real single-connection proxy throughput).
	if sDown, err := speedPhaseN(ctx, 1, speedSingleDur, downReq); err == nil {
		r.SingleDownMbps = sDown
		out(fmt.Sprintf("单线程下行 %.1f Mbps\n", sDown))
	}

	down, err := speedPhaseN(ctx, speedStreams, speedDuration, downReq)
	if err != nil {
		return nil, fmt.Errorf("下行测速失败：%w", err)
	}
	r.DownMbps = down
	out(fmt.Sprintf("多线程下行 %.1f Mbps\n", down))

	// Pre-generate 64 KiB pseudo-random upload payload once so CSPRNG does not cap 1 vCPU VPSes.
	payloadBuf := make([]byte, 64<<10)
	_, _ = rand.Read(payloadBuf)

	up, err := speedPhaseN(ctx, speedStreams, speedDuration, func(ctx context.Context, count *countWriter) error {
		body := io.TeeReader(io.LimitReader(&repeatReader{buf: payloadBuf}, speedChunkUp), count)
		req, _ := http.NewRequestWithContext(ctx, "POST", "https://speed.cloudflare.com/__up", body)
		req.ContentLength = speedChunkUp
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("上传返回 HTTP %d", resp.StatusCode)
		}
		recordColo(resp)
		return nil
	})
	if err != nil {
		out("上行测速失败：" + err.Error() + "\n")
	} else {
		r.UpMbps = up
		out(fmt.Sprintf("多线程上行 %.1f Mbps\n", up))
	}
	if r.Colo != "" {
		out("测速节点：" + r.Server + " (" + r.Colo + ")\n")
	}
	return r, nil
}

// Cloudflare refuses single downloads somewhere under 100 MB, so the test
// runs parallel streams of moderate chunks for a fixed time instead of
// one big transfer.
const (
	speedChunkDown = 25_000_000
	speedChunkUp   = 5_000_000
	speedStreams   = 4
	speedSingleDur = 5 * time.Second
	speedDuration  = 8 * time.Second
)

type countWriter struct{ n atomic.Int64 }

func (c *countWriter) Write(p []byte) (int, error) { c.n.Add(int64(len(p))); return len(p), nil }

// speedPhaseN runs one() in streams parallel loops for dur and returns the measured Mbps.
func speedPhaseN(ctx context.Context, streams int, dur time.Duration, one func(context.Context, *countWriter) error) (float64, error) {
	ctx, cancel := context.WithTimeout(ctx, dur)
	defer cancel()
	var count countWriter
	var wg sync.WaitGroup
	var firstErr error
	var mu sync.Mutex
	start := time.Now()
	for i := 0; i < streams; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				if err := one(ctx, &count); err != nil {
					if ctx.Err() == nil {
						mu.Lock()
						if firstErr == nil {
							firstErr = err
						}
						mu.Unlock()
						cancel()
					}
					return
				}
			}
		}()
	}
	wg.Wait()
	n := count.n.Load()
	if n == 0 && firstErr != nil {
		return 0, firstErr
	}
	if n == 0 {
		return 0, errors.New("没有收到数据")
	}
	mbps := float64(n*8) / time.Since(start).Seconds() / 1e6
	return float64(int(mbps*10)) / 10, nil
}

// ---------- iperf3 between VPS ----------

type IperfResult struct {
	Mbps        float64 `json:"mbps"`
	DownMbps    float64 `json:"down_mbps,omitempty"`
	UpMbps      float64 `json:"up_mbps,omitempty"`
	Retransmits int     `json:"retransmits,omitempty"`
	Streams     int     `json:"streams,omitempty"`
	Mode        string  `json:"mode,omitempty"`
}

// Iperf runs iperf3 as a one-shot server (role=server) or as a client.
// Client args: host, port, streams (1..8, default 4), mode (download|upload|both, default download).
func Iperf(ctx context.Context, args map[string]string, out func(string)) (any, error) {
	if !have("iperf3") {
		out("安装 iperf3\n")
		for _, pm := range [][]string{{"apt-get", "install", "-y", "-qq", "iperf3"}, {"dnf", "install", "-y", "-q", "iperf3"}, {"apk", "add", "-q", "iperf3"}} {
			if have(pm[0]) {
				_ = nonInteractiveCmd(ctx, pm[0], pm[1:]...).Run()
				break
			}
		}
		if !have("iperf3") {
			return nil, errors.New("无法安装 iperf3")
		}
	}
	port := args["port"]
	if port == "" {
		port = "45201"
	}
	if args["role"] == "server" {
		_, err := RunStream(ctx, out, "iperf3", "-s", "-1", "-p", port)
		return nil, err
	}
	host := args["host"]
	if net.ParseIP(host) == nil {
		return nil, errors.New("缺少对端 IP")
	}
	streams, _ := strconv.Atoi(args["streams"])
	if streams < 1 || streams > 8 {
		streams = 4
	}
	mode := args["mode"]
	if mode != "upload" && mode != "both" {
		mode = "download"
	}
	cmdArgs := []string{"-c", host, "-p", port, "-t", "10", "-P", strconv.Itoa(streams), "-J"}
	switch mode {
	case "download":
		cmdArgs = append(cmdArgs, "-R")
	case "both":
		cmdArgs = append(cmdArgs, "--bidir")
	}

	var lastErr error
	for i := 0; i < 8; i++ { // wait for the server side to start
		text, err := Output(ctx, "iperf3", cmdArgs...)
		if err == nil {
			res := parseIperfJSON(text, mode, streams)
			switch mode {
			case "both":
				out(fmt.Sprintf("%s ↔ 本机 ↓%.0f ↑%.0f Mbps（%d 线程，重传 %d）\n", host, res.DownMbps, res.UpMbps, streams, res.Retransmits))
			case "upload":
				out(fmt.Sprintf("本机 → %s %.0f Mbps（%d 线程，重传 %d）\n", host, res.UpMbps, streams, res.Retransmits))
			default:
				out(fmt.Sprintf("%s → 本机 %.0f Mbps（%d 线程，重传 %d）\n", host, res.DownMbps, streams, res.Retransmits))
			}
			return res, nil
		}
		lastErr = err
		time.Sleep(time.Second)
	}
	return nil, lastErr
}

func parseIperfJSON(text, mode string, streams int) *IperfResult {
	var j struct {
		End struct {
			SumSent struct {
				BitsPerSecond float64 `json:"bits_per_second"`
				Retransmits   int     `json:"retransmits"`
			} `json:"sum_sent"`
			SumReceived struct {
				BitsPerSecond float64 `json:"bits_per_second"`
			} `json:"sum_received"`
			SumSentBidirReverse struct {
				BitsPerSecond float64 `json:"bits_per_second"`
				Retransmits   int     `json:"retransmits"`
			} `json:"sum_sent_bidir_reverse"`
			SumReceivedBidirReverse struct {
				BitsPerSecond float64 `json:"bits_per_second"`
			} `json:"sum_received_bidir_reverse"`
		} `json:"end"`
	}
	_ = json.Unmarshal([]byte(text), &j)
	round1 := func(bps float64) float64 { return math.Round(bps/1e5) / 10 }

	res := &IperfResult{Streams: streams, Mode: mode}
	switch mode {
	case "both":
		res.UpMbps = round1(j.End.SumReceived.BitsPerSecond)
		res.DownMbps = round1(j.End.SumReceivedBidirReverse.BitsPerSecond)
		res.Mbps = res.DownMbps
		res.Retransmits = j.End.SumSent.Retransmits + j.End.SumSentBidirReverse.Retransmits
	case "upload":
		res.UpMbps = round1(j.End.SumReceived.BitsPerSecond)
		res.Mbps = res.UpMbps
		res.Retransmits = j.End.SumSent.Retransmits
	default:
		res.DownMbps = round1(j.End.SumReceived.BitsPerSecond)
		res.Mbps = res.DownMbps
		res.Retransmits = j.End.SumSent.Retransmits
	}
	return res
}
