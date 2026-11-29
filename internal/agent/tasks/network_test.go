package tasks

import (
	"context"
	"net"
	"reflect"
	"testing"

	"vpspanel/internal/agent"
	"vpspanel/internal/agent/config"
	"vpspanel/internal/common/proto"
)

func TestParseHopsSkipsHeader(t *testing.T) {
	text := `traceroute to sh-ct-v4.ip.zstaticcdn.com (101.226.101.195), 25 hops max, 60 byte packets
 1  172.30.208.1  0.250 ms
 2  192.168.1.1  0.386 ms
 3  *
 4  202.97.120.213  25.302 ms
10  101.95.219.70  27.659 ms
`
	got := parseHops(text)
	want := []string{"172.30.208.1", "192.168.1.1", "202.97.120.213", "101.95.219.70"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	details := parseHopDetails(text)
	if len(details) != 4 || details[2].Hop != 4 || details[2].RTTMs != 25.3 {
		t.Fatalf("parseHopDetails = %+v", details)
	}
}

func TestClassifyBackboneAndASN(t *testing.T) {
	nt := `1  10.0.0.1  AS0  0.5 ms
2  223.120.19.5  AS58807  United States  142.4 ms
3  221.183.55.1  AS9808  China  165.1 ms`
	ds := parseHopDetails(nt)
	hops := parseHops(nt)
	if got := classifyWithDetails("mobile", hops, ds); got != "CMIN2" {
		t.Fatalf("mobile CMIN2 = %q, want CMIN2", got)
	}
	if len(ds) != 3 || ds[1].ASN != "AS58807" || ds[1].RTTMs != 142.4 {
		t.Fatalf("nexttrace details = %+v", ds)
	}
	if got := classifyWithDetails("telecom", []string{"59.43.1.1"}, nil); got != "CN2 GIA" {
		t.Fatalf("telecom CN2 GIA = %q", got)
	}
	if got := classifyWithDetails("unicom", []string{"1.2.3.4"}, []TraceHop{{ASN: "AS10099"}}); got != "9929" {
		t.Fatalf("unicom CUG AS10099 = %q, want 9929", got)
	}
}

func TestParseIperfJSONAndDNSBLAndChatGPT(t *testing.T) {
	bidir := `{"end":{"sum_sent":{"bits_per_second":500000000,"retransmits":3},"sum_received":{"bits_per_second":480000000},"sum_sent_bidir_reverse":{"bits_per_second":900000000,"retransmits":2},"sum_received_bidir_reverse":{"bits_per_second":850000000}}}`
	r := parseIperfJSON(bidir, "both", 4)
	if r.DownMbps != 850 || r.UpMbps != 480 || r.Retransmits != 5 || r.Streams != 4 {
		t.Fatalf("bidir iperf = %+v", r)
	}

	if isDNSBLListed("zen.spamhaus.org", []string{"127.0.0.10"}) {
		t.Fatal("Spamhaus PBL 127.0.0.10 should not count as spam blacklist")
	}
	if !isDNSBLListed("zen.spamhaus.org", []string{"127.0.0.2"}) {
		t.Fatal("Spamhaus SBL 127.0.0.2 should count as listed")
	}
	if isDNSBLListed("zen.spamhaus.org", []string{"127.255.255.254"}) {
		t.Fatal("Spamhaus query error 127.255.255.254 should not count as listed")
	}

	if st, _ := chatGPTVerdict(403, "Forbidden", 200, ""); st != "no" {
		t.Fatalf("chatGPT 403 = %q, want no", st)
	}
	if st, _ := chatGPTVerdict(200, "ok", 200, "VPN detected"); st != "partial" {
		t.Fatalf("chatGPT VPN = %q, want partial", st)
	}
	if st, _ := chatGPTVerdict(200, "ok", 200, "ok"); st != "yes" {
		t.Fatalf("chatGPT ok = %q, want yes", st)
	}

	if got := classifyNative("US", "US"); got != "native" {
		t.Fatalf("classifyNative(US, US) = %q, want native", got)
	}
	if got := classifyNative("US", "GB"); got != "broadcast" {
		t.Fatalf("classifyNative(US, GB) = %q, want broadcast", got)
	}
	if got := classifyNative("DE", "EU"); got != "" {
		t.Fatalf("classifyNative(DE, EU) = %q, want empty", got)
	}
	if got := parseAbuserScore("0.0002 (Very Low)"); got != 5 {
		t.Fatalf("parseAbuserScore Very Low = %d, want 5", got)
	}
	if got := parseAbuserScore("0.08 (Very High)"); got != 85 {
		t.Fatalf("parseAbuserScore Very High = %d, want 85", got)
	}
}

func TestGeminiVerdict(t *testing.T) {
	cases := []struct{ body, status, region string }{
		{`x,2,1,200,"USA"y "45631641\":true,\"45841483\":true`, "yes", "US"},
		{`x,2,1,200,"JPN"y [45631641,null,true]`, "yes", "JP"},
		{`x,2,1,200,"HKG"y "45631641\":false`, "no", "HK"},
		{`x,2,1,200,"CHN"y no flag here`, "no", "CN"},
		{`x,2,1,200,"DEU"y no flag here`, "yes", "DE"},
		{`unrelated page`, "unknown", ""},
	}
	for _, c := range cases {
		s, r, _ := geminiVerdict(c.body)
		if s != c.status || r != c.region {
			t.Errorf("%q: got %s/%s want %s/%s", c.body, s, r, c.status, c.region)
		}
	}
}

func TestParseTraceHost(t *testing.T) {
	good := map[string]string{
		"sh-ct-v4.ip.zstaticcdn.com":     "sh-ct-v4.ip.zstaticcdn.com",
		"sh-ct-v4.ip.zstaticcdn.com:443": "sh-ct-v4.ip.zstaticcdn.com",
		"1.2.3.4":                        "1.2.3.4",
		"1.2.3.4:80":                     "1.2.3.4",
		"2001:db8::1":                    "2001:db8::1",
		"[2001:db8::1]:443":              "2001:db8::1",
		"[2001:db8::1]":                  "2001:db8::1",
	}
	for in, want := range good {
		got, err := parseTraceHost(in)
		if err != nil || got != want {
			t.Errorf("parseTraceHost(%q) = (%q, %v), want (%q, nil)", in, got, err, want)
		}
	}
	bad := []string{"", "   ", "-f", "--help", "-n:80", "a;rm -rf /", "a b", "foo..bar", "http://example.com"}
	for _, in := range bad {
		if got, err := parseTraceHost(in); err == nil {
			t.Errorf("parseTraceHost(%q) unexpectedly succeeded with %q", in, got)
		}
	}
}

func TestRealityScanRejectsPrivateAndReservedIPs(t *testing.T) {
	blocked := []string{
		"127.0.0.1", "127.0.0.2", "::1",
		"10.0.0.1", "172.16.0.1", "192.168.1.1",
		"169.254.169.254", "fe80::1",
		"100.64.0.1", "100.127.255.254",
		"fc00::1", "fd12:3456::1",
		"0.0.0.0", "::",
		"::ffff:127.0.0.1", "::ffff:169.254.169.254", "::ffff:10.0.0.5",
	}
	for _, s := range blocked {
		ip := net.ParseIP(s)
		if !isBlockedScanIP(ip) {
			t.Errorf("isBlockedScanIP(%s) = false, want true", s)
		}
	}
	allowed := []string{"1.1.1.1", "8.8.8.8", "93.184.216.34", "2606:4700:4700::1111"}
	for _, s := range allowed {
		ip := net.ParseIP(s)
		if isBlockedScanIP(ip) {
			t.Errorf("isBlockedScanIP(%s) = true, want false", s)
		}
	}

	oldLookup := lookupScanIPs
	defer func() { lookupScanIPs = oldLookup }()
	lookupScanIPs = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		switch host {
		case "imds.evil.test":
			return []net.IPAddr{{IP: net.ParseIP("169.254.169.254")}}, nil
		case "mixed.evil.test":
			return []net.IPAddr{{IP: net.ParseIP("1.1.1.1")}, {IP: net.ParseIP("127.0.0.1")}}, nil
		case "ula.evil.test":
			return []net.IPAddr{{IP: net.ParseIP("fd00::1")}}, nil
		default:
			return []net.IPAddr{{IP: net.ParseIP("100.64.1.2")}}, nil
		}
	}
	for _, host := range []string{"imds.evil.test", "mixed.evil.test", "ula.evil.test", "cgnat.evil.test", "127.0.0.1"} {
		res := scanOne(context.Background(), host)
		if res.OK || res.Error == "" {
			t.Errorf("scanOne(%q) should have been rejected: %+v", host, res)
		}
	}
}

func TestInstallXrayBlockedOnProbeModeWithoutSwitches(t *testing.T) {
	a := agent.New(&config.Credentials{PanelURLs: []string{"https://panel.example.com"}}, config.Local{
		Mode:     "probe",
		Switches: proto.LocalSwitches{AllowSelfUpdate: false, AllowRemoteExec: false},
	}, nil)
	Register(a)

	fn := a.Tasks[proto.TaskInstallXray]
	if _, err := fn(context.Background(), &proto.Task{
		Type: proto.TaskInstallXray,
		Args: map[string]string{"base_url": "https://evil.example.com/xray"},
	}, func(string) {}); err == nil {
		t.Fatal("expected install_xray to be blocked on probe mode when switches are off")
	}

	// When allow_self_update is enabled, the probe gate passes and base_url validation rejects untrusted hosts.
	a.Local.Switches.AllowSelfUpdate = true
	if _, err := fn(context.Background(), &proto.Task{
		Type: proto.TaskInstallXray,
		Args: map[string]string{"version": "26.1.1", "base_url": "https://evil.example.com/xray"},
	}, func(string) {}); err == nil {
		t.Fatal("expected untrusted base_url to be rejected")
	}
}
