package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"vpspanel/internal/common/proto"
)

type IPQualityResult struct {
	IP        string     `json:"ip"`
	ASN       string     `json:"asn"`
	Org       string     `json:"org"`
	ISP       string     `json:"isp,omitempty"`
	Reverse   string     `json:"reverse,omitempty"`
	Country   string     `json:"country"`
	City      string     `json:"city"`
	Type      string     `json:"type"`
	Risk      int        `json:"risk"`
	Proxy     bool       `json:"proxy"`
	Blacklist []string   `json:"blacklist"`
	Checked   int        `json:"checked"`
	Sources   []IPSource `json:"sources"` // per-provider verdicts; top fields mirror proxycheck.io with fallbacks
}

// IPSource is one provider's verdict on the IP.
type IPSource struct {
	Name    string   `json:"name"`
	Type    string   `json:"type,omitempty"`
	Flags   []string `json:"flags,omitempty"`
	Score   string   `json:"score,omitempty"`
	Error   string   `json:"error,omitempty"`
	Skipped string   `json:"skipped,omitempty"`
}

func (s IPSource) line() string {
	if s.Skipped != "" {
		return fmt.Sprintf("%-14s 跳过：%s\n", s.Name, s.Skipped)
	}
	if s.Error != "" {
		return fmt.Sprintf("%-14s 查询失败：%s\n", s.Name, s.Error)
	}
	var parts []string
	if s.Type != "" {
		parts = append(parts, "类型 "+s.Type)
	}
	if len(s.Flags) > 0 {
		parts = append(parts, strings.Join(s.Flags, " "))
	} else {
		parts = append(parts, "无标记")
	}
	if s.Score != "" {
		parts = append(parts, s.Score)
	}
	return fmt.Sprintf("%-14s %s\n", s.Name, strings.Join(parts, "  "))
}

func flagIf(flags []string, cond bool, name string) []string {
	if cond {
		return append(flags, name)
	}
	return flags
}

// Active DNSBL zones (dead SORBS removed; Spamhaus PBL 127.0.0.10/11 filtered out below).
var dnsbls = []string{
	"zen.spamhaus.org", "bl.spamcop.net", "b.barracudacentral.org", "psbl.surriel.com",
	"dnsbl-1.uceprotect.net", "dnsbl.dronebl.org", "ix.dnsbl.manitu.net", "truncate.gbudb.net",
	"bl.mailspike.net", "all.s5h.net", "bl.0spam.org", "spam.dnsbl.anonmails.de",
}

func lookupIPMeta(ctx context.Context) (ip, asn, org, country, city string, err error) {
	// Primary: ipinfo.io
	var info struct{ IP, City, Country, Org string }
	if e := getJSON(ctx, "https://ipinfo.io/json", &info); e == nil && info.IP != "" {
		asnStr, orgStr, ok := strings.Cut(info.Org, " ")
		if !ok {
			orgStr = info.Org
		}
		return info.IP, asnStr, orgStr, info.Country, info.City, nil
	} else {
		err = e
	}
	// Fallback 1: ip.sb
	var sb struct {
		IP          string `json:"ip"`
		CountryCode string `json:"country_code"`
		City        string `json:"city"`
		ASN         int    `json:"asn"`
		Org         string `json:"organization"`
	}
	if e := getJSON(ctx, "https://api.ip.sb/geoip", &sb); e == nil && sb.IP != "" {
		a := ""
		if sb.ASN > 0 {
			a = fmt.Sprintf("AS%d", sb.ASN)
		}
		return sb.IP, a, sb.Org, sb.CountryCode, sb.City, nil
	}
	// Fallback 2: ip-api.com
	var ia struct {
		Status      string `json:"status"`
		Query       string `json:"query"`
		CountryCode string `json:"countryCode"`
		City        string `json:"city"`
		AS          string `json:"as"`
		Org         string `json:"org"`
	}
	if e := getJSON(ctx, "http://ip-api.com/json/?fields=status,query,countryCode,city,as,org", &ia); e == nil && ia.Status == "success" && ia.Query != "" {
		a, _, _ := strings.Cut(ia.AS, " ")
		return ia.Query, a, ia.Org, ia.CountryCode, ia.City, nil
	}
	if err == nil {
		err = errors.New("无法获取公网 IP 归属信息")
	}
	return "", "", "", "", "", err
}

func IPQuality(ctx context.Context, keys proto.IPQualityKeys, out func(string)) (*IPQualityResult, error) {
	defer sharedCheckTransport.CloseIdleConnections()
	ip, asn, org, country, city, err := lookupIPMeta(ctx)
	if err != nil {
		return nil, err
	}
	r := &IPQualityResult{IP: ip, ASN: asn, Org: org, Country: country, City: city}
	out(fmt.Sprintf("IP %s  %s %s  %s %s\n", r.IP, r.Country, r.City, r.ASN, r.Org))

	var (
		pcOK         bool
		ipapiIsType  string
		ipapiIsProxy bool
		iaISP        string
		iaRev        string
		iaHosting    bool
		iaProxy      bool
		mu           sync.Mutex
	)

	providers := []func(context.Context, string) IPSource{
		func(ctx context.Context, ip string) IPSource {
			s, typ, risk, proxy := checkProxyCheck(ctx, ip)
			mu.Lock()
			if s.Error == "" {
				pcOK = true
				r.Type, r.Risk, r.Proxy = typ, risk, proxy
			}
			mu.Unlock()
			return s
		},
		func(ctx context.Context, ip string) IPSource {
			s, proxy := checkIPAPIIs(ctx, ip, keys.IPAPIIs)
			mu.Lock()
			if s.Error == "" && s.Skipped == "" {
				ipapiIsType, ipapiIsProxy = s.Type, proxy
			}
			mu.Unlock()
			return s
		},
		func(ctx context.Context, ip string) IPSource {
			s, isp, rev, hosting, proxy := checkIPAPICom(ctx, ip)
			mu.Lock()
			iaISP, iaRev, iaHosting, iaProxy = isp, rev, hosting, proxy
			mu.Unlock()
			return s
		},
	}
	r.Sources = make([]IPSource, len(providers))
	var wg sync.WaitGroup
	for i, p := range providers {
		wg.Add(1)
		go func(i int, p func(context.Context, string) IPSource) { defer wg.Done(); r.Sources[i] = p(ctx, r.IP) }(i, p)
	}
	wg.Add(1)
	go func() { defer wg.Done(); r.Blacklist, r.Checked = checkDNSBL(ctx, r.IP) }()
	wg.Wait()

	r.ISP = iaISP
	r.Reverse = iaRev
	if !pcOK {
		// Fall back to secondary sources when proxycheck.io is rate-limited or unreachable.
		if ipapiIsType != "" {
			r.Type = ipapiIsType
		} else if iaHosting {
			r.Type = "Hosting"
		}
		r.Proxy = ipapiIsProxy || iaProxy
	}

	for _, s := range r.Sources {
		out(s.line())
	}
	if r.Checked > 0 {
		out(fmt.Sprintf("黑名单 %d / %d 命中 %s\n", len(r.Blacklist), r.Checked, strings.Join(r.Blacklist, ", ")))
	} else {
		out("黑名单 未检查（仅支持 IPv4）\n")
	}
	return r, nil
}

func checkProxyCheck(ctx context.Context, ip string) (s IPSource, typ string, risk int, proxy bool) {
	s.Name = "proxycheck.io"
	var pc map[string]json.RawMessage
	if err := getJSON(ctx, "https://proxycheck.io/v2/"+ip+"?vpn=1&risk=1&asn=1", &pc); err != nil {
		s.Error = errText(err)
		return
	}
	var status, msg string
	_ = json.Unmarshal(pc["status"], &status)
	_ = json.Unmarshal(pc["message"], &msg)
	if status == "denied" || status == "error" || pc[ip] == nil {
		s.Error = msg
		if s.Error == "" {
			s.Error = "无结果 (" + status + ")"
		}
		return
	}
	var d struct {
		Proxy, Type string
		Risk        int
	}
	_ = json.Unmarshal(pc[ip], &d)
	typ, risk, proxy = d.Type, d.Risk, d.Proxy == "yes"
	s.Type, s.Flags, s.Score = d.Type, flagIf(s.Flags, proxy, "代理"), fmt.Sprintf("风险 %d", d.Risk)
	return
}

// ipapi.is: detection flags require a free account key; skip when unconfigured.
func checkIPAPIIs(ctx context.Context, ip, key string) (IPSource, bool) {
	s := IPSource{Name: "ipapi.is"}
	if key == "" {
		s.Skipped = "未配置 API key"
		return s, false
	}
	var d struct {
		Error        string `json:"error"`
		IsDatacenter bool   `json:"is_datacenter"`
		IsVPN        bool   `json:"is_vpn"`
		IsProxy      bool   `json:"is_proxy"`
		IsTor        bool   `json:"is_tor"`
		IsAbuser     bool   `json:"is_abuser"`
		IsMobile     bool   `json:"is_mobile"`
		IsCrawler    bool   `json:"is_crawler"`
		Company      struct {
			Type        string `json:"type"`
			AbuserScore string `json:"abuser_score"`
		} `json:"company"`
	}
	q := url.Values{"q": {ip}, "key": {key}}
	if err := getJSON(ctx, "https://api.ipapi.is/?"+q.Encode(), &d); err != nil {
		s.Error = errText(err)
		return s, false
	}
	if d.Error != "" {
		s.Error = d.Error
		return s, false
	}
	s.Type = d.Company.Type
	for _, f := range []struct {
		on   bool
		name string
	}{{d.IsDatacenter, "机房"}, {d.IsVPN, "VPN"}, {d.IsProxy, "代理"}, {d.IsTor, "Tor"}, {d.IsAbuser, "滥用"}, {d.IsMobile, "移动网络"}, {d.IsCrawler, "爬虫"}} {
		s.Flags = flagIf(s.Flags, f.on, f.name)
	}
	if d.Company.AbuserScore != "" {
		s.Score = "滥用分 " + d.Company.AbuserScore
	}
	return s, d.IsProxy || d.IsVPN || d.IsTor
}

// ip-api.com: free, no key, 45 req/min, HTTP only on the free tier.
func checkIPAPICom(ctx context.Context, ip string) (s IPSource, isp, reverse string, hosting, proxy bool) {
	s.Name = "ip-api.com"
	var d struct {
		Status, Message, ISP, Reverse string
		Proxy, Hosting, Mobile        bool
	}
	if err := getJSON(ctx, "http://ip-api.com/json/"+ip+"?fields=status,message,isp,reverse,proxy,hosting,mobile", &d); err != nil {
		s.Error = errText(err)
		return
	}
	if d.Status != "success" {
		s.Error = d.Message
		if s.Error == "" {
			s.Error = "无结果"
		}
		return
	}
	isp, reverse, hosting, proxy = d.ISP, d.Reverse, d.Hosting, d.Proxy
	s.Flags = flagIf(flagIf(flagIf(s.Flags, d.Hosting, "机房"), d.Proxy, "代理"), d.Mobile, "移动网络")
	return
}

// isDNSBLListed filters out Spamhaus resolver-error codes (127.255.x.x) and PBL
// policy-list codes (127.0.0.10/11) which do not indicate spam/abuse blacklisting.
func isDNSBLListed(zone string, addrs []string) bool {
	for _, a := range addrs {
		if !strings.HasPrefix(a, "127.0.0.") {
			continue
		}
		if zone == "zen.spamhaus.org" && (a == "127.0.0.10" || a == "127.0.0.11") {
			continue
		}
		return true
	}
	return false
}

// checkDNSBL looks the IPv4 address up in each DNSBL; IPv6 is skipped (checked = 0).
func checkDNSBL(ctx context.Context, addr string) (listed []string, checked int) {
	ip := net.ParseIP(addr).To4()
	if ip == nil {
		return nil, 0
	}
	rev := fmt.Sprintf("%d.%d.%d.%d", ip[3], ip[2], ip[1], ip[0])
	var mu sync.Mutex
	var wg sync.WaitGroup
	res := net.Resolver{}
	for _, bl := range dnsbls {
		wg.Add(1)
		go func(bl string) {
			defer wg.Done()
			c, cancel := context.WithTimeout(ctx, 4*time.Second)
			defer cancel()
			addrs, err := res.LookupHost(c, rev+"."+bl)
			mu.Lock()
			checked++
			if err == nil && isDNSBLListed(bl, addrs) {
				listed = append(listed, bl)
			}
			mu.Unlock()
		}(bl)
	}
	wg.Wait()
	sort.Strings(listed)
	return listed, checked
}
