package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"vpspanel/internal/common/proto"
)

type IPQualityResult struct {
	IP         string     `json:"ip"`
	ASN        string     `json:"asn"`
	Org        string     `json:"org"`
	ISP        string     `json:"isp,omitempty"`
	Reverse    string     `json:"reverse,omitempty"`
	Country    string     `json:"country"`
	City       string     `json:"city"`
	RegCountry string     `json:"reg_country,omitempty"`
	RIR        string     `json:"rir,omitempty"`
	Native     string     `json:"native,omitempty"` // native | broadcast | ""
	Type       string     `json:"type"`
	Risk       int        `json:"risk"`
	RiskKnown  bool       `json:"risk_known"`
	Proxy      bool       `json:"proxy"`
	Blacklist  []string   `json:"blacklist"`
	Checked    int        `json:"checked"`
	Sources    []IPSource `json:"sources"`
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
		return fmt.Sprintf("%-15s 跳过：%s\n", s.Name, s.Skipped)
	}
	if s.Error != "" {
		return fmt.Sprintf("%-15s 查询失败：%s\n", s.Name, s.Error)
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
	return fmt.Sprintf("%-15s %s\n", s.Name, strings.Join(parts, "  "))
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

func normCountry(c string) string {
	c = strings.ToUpper(strings.TrimSpace(c))
	if c == "UK" {
		return "GB"
	}
	return c
}

func classifyNative(geoCountry, regCountry string) string {
	g, reg := normCountry(geoCountry), normCountry(regCountry)
	if g == "" || reg == "" || reg == "EU" {
		return ""
	}
	if g == reg {
		return "native"
	}
	return "broadcast"
}

func IPQuality(ctx context.Context, keys proto.IPQualityKeys, out func(string)) (*IPQualityResult, error) {
	defer sharedCheckTransport.CloseIdleConnections()
	ip, asn, org, country, city, err := lookupIPMeta(ctx)
	if err != nil {
		return nil, err
	}
	r := &IPQualityResult{IP: ip, ASN: asn, Org: org, Country: normCountry(country), City: city}
	out(fmt.Sprintf("IP %s  %s %s  %s %s\n", r.IP, r.Country, r.City, r.ASN, r.Org))

	var (
		mu             sync.Mutex
		pcOK           bool
		pcType         string
		pcRisk         int
		pcProxy        bool
		ipapiIsOK      bool
		ipapiIsType    string
		ipapiIsRIR     string
		ipapiIsRisk    int
		ipapiIsProxy   bool
		abuseOK        bool
		abuseScore     int
		abuseProxy     bool
		ip2locOK       bool
		ip2locType     string
		ip2locProxy    bool
		iaISP          string
		iaRev          string
		iaHosting      bool
		iaProxy        bool
		rdapRegCountry string
		rdapRIR        string
	)

	providers := []func(context.Context, string) IPSource{
		func(ctx context.Context, ip string) IPSource {
			s, typ, risk, proxy := checkProxyCheck(ctx, ip)
			mu.Lock()
			if s.Error == "" {
				pcOK, pcType, pcRisk, pcProxy = true, typ, risk, proxy
			}
			mu.Unlock()
			return s
		},
		func(ctx context.Context, ip string) IPSource {
			s, rir, risk, proxy := checkIPAPIIs(ctx, ip, keys.IPAPIIs)
			mu.Lock()
			if s.Error == "" && s.Skipped == "" {
				ipapiIsOK, ipapiIsType, ipapiIsRIR, ipapiIsRisk, ipapiIsProxy = true, s.Type, rir, risk, proxy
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
		func(ctx context.Context, ip string) IPSource {
			s, score, proxy := checkAbuseIPDB(ctx, ip, keys.AbuseIPDB)
			mu.Lock()
			if s.Error == "" && s.Skipped == "" {
				abuseOK, abuseScore, abuseProxy = true, score, proxy
			}
			mu.Unlock()
			return s
		},
		func(ctx context.Context, ip string) IPSource {
			s, typ, proxy := checkIP2Location(ctx, ip, keys.IP2Location)
			mu.Lock()
			if s.Error == "" && s.Skipped == "" {
				ip2locOK, ip2locType, ip2locProxy = true, typ, proxy
			}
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
	wg.Add(2)
	go func() { defer wg.Done(); r.Blacklist, r.Checked = checkDNSBL(ctx, r.IP) }()
	go func() {
		defer wg.Done()
		rc, rir := checkRDAP(ctx, r.IP)
		mu.Lock()
		rdapRegCountry, rdapRIR = rc, rir
		mu.Unlock()
	}()
	wg.Wait()

	r.ISP = iaISP
	r.Reverse = iaRev
	r.RegCountry = normCountry(rdapRegCountry)
	if rdapRIR != "" {
		r.RIR = rdapRIR
	} else if ipapiIsRIR != "" {
		r.RIR = ipapiIsRIR
	}
	r.Native = classifyNative(r.Country, r.RegCountry)

	// Pick best IP type with priority: proxycheck -> ip2location -> ipapi.is -> ip-api hosting.
	switch {
	case pcOK && pcType != "":
		r.Type = pcType
	case ip2locOK && ip2locType != "":
		r.Type = ip2locType
	case ipapiIsOK && ipapiIsType != "":
		r.Type = ipapiIsType
	case iaHosting:
		r.Type = "Hosting"
	}

	// Composite risk score (0..100): take the strongest risk signal across authoritative sources + DNSBL hits.
	maxRisk := 0
	if pcOK {
		r.RiskKnown = true
		maxRisk = max(maxRisk, pcRisk)
	}
	if abuseOK {
		r.RiskKnown = true
		maxRisk = max(maxRisk, abuseScore)
	}
	if ipapiIsOK && ipapiIsRisk >= 0 {
		r.RiskKnown = true
		maxRisk = max(maxRisk, ipapiIsRisk)
	}
	if len(r.Blacklist) > 0 {
		r.RiskKnown = true
		maxRisk = min(100, max(maxRisk, len(r.Blacklist)*25))
	}
	r.Risk = maxRisk
	r.Proxy = pcProxy || ipapiIsProxy || abuseProxy || ip2locProxy || iaProxy

	if r.Native != "" {
		lbl := map[string]string{"native": "原生 IP", "broadcast": "广播 IP"}[r.Native]
		out(fmt.Sprintf("RDAP (%s)       %s（注册 %s / 定位 %s）\n", r.RIR, lbl, r.RegCountry, r.Country))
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

// checkRDAP queries the official IANA RDAP bootstrapper to get the IP's RIR registration country.
func checkRDAP(ctx context.Context, ip string) (regCountry, rir string) {
	var d struct {
		Country string `json:"country"`
		Port43  string `json:"port43"`
		Links   []struct {
			Href string `json:"href"`
		} `json:"links"`
		Entities []struct {
			VCardArray []json.RawMessage `json:"vcardArray"`
		} `json:"entities"`
	}
	err := getJSONHeaders(ctx, "https://rdap.org/ip/"+url.PathEscape(ip), map[string]string{
		"Accept": "application/rdap+json, application/json",
	}, &d)
	if err != nil {
		return "", ""
	}
	regCountry = normCountry(d.Country)
	if regCountry == "" {
		regCountry = extractRDAPVCardCountry(d.Entities)
	}
	rir = detectRIR(d.Port43, d.Links)
	return regCountry, rir
}

func detectRIR(port43 string, links []struct {
	Href string `json:"href"`
}) string {
	check := strings.ToLower(port43)
	for _, l := range links {
		check += " " + strings.ToLower(l.Href)
	}
	switch {
	case strings.Contains(check, "arin"):
		return "ARIN"
	case strings.Contains(check, "ripe"):
		return "RIPE"
	case strings.Contains(check, "apnic"):
		return "APNIC"
	case strings.Contains(check, "lacnic"):
		return "LACNIC"
	case strings.Contains(check, "afrinic"):
		return "AFRINIC"
	}
	return ""
}

func extractRDAPVCardCountry(entities []struct {
	VCardArray []json.RawMessage `json:"vcardArray"`
}) string {
	for _, ent := range entities {
		if len(ent.VCardArray) < 2 {
			continue
		}
		var props [][]json.RawMessage
		if json.Unmarshal(ent.VCardArray[1], &props) != nil {
			continue
		}
		for _, prop := range props {
			if len(prop) < 4 {
				continue
			}
			var key string
			if json.Unmarshal(prop[0], &key) != nil || key != "adr" {
				continue
			}
			var params map[string]any
			if json.Unmarshal(prop[1], &params) == nil {
				if cc, ok := params["cc"].(string); ok && len(strings.TrimSpace(cc)) == 2 {
					return normCountry(cc)
				}
			}
		}
	}
	return ""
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

// parseAbuserScore converts ipapi.is abuser_score strings (e.g. "0.0023 (Low)") to 0..100, or -1 if absent.
func parseAbuserScore(raw string) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return -1
	}
	low := strings.ToLower(raw)
	switch {
	case strings.Contains(low, "very high"):
		return 85
	case strings.Contains(low, "high"):
		return 65
	case strings.Contains(low, "elevated"):
		return 40
	case strings.Contains(low, "very low"):
		return 5
	case strings.Contains(low, "low"):
		return 15
	}
	numStr, _, _ := strings.Cut(raw, " ")
	v, err := strconv.ParseFloat(numStr, 64)
	if err != nil {
		return -1
	}
	switch {
	case v <= 0.0005:
		return 5
	case v <= 0.0025:
		return 15
	case v <= 0.01:
		return 40
	case v <= 0.05:
		return 65
	default:
		return 85
	}
}

// ipapi.is: works keyless (1,000 req/day per IP); optional API key increases reliability/quota.
func checkIPAPIIs(ctx context.Context, ip, key string) (s IPSource, rir string, risk int, proxy bool) {
	s.Name = "ipapi.is"
	risk = -1
	var d struct {
		Error        string `json:"error"`
		RIR          string `json:"rir"`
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
		ASN struct {
			Type        string `json:"type"`
			AbuserScore string `json:"abuser_score"`
		} `json:"asn"`
	}
	q := url.Values{"q": {ip}}
	if key != "" {
		q.Set("key", key)
	}
	if err := getJSON(ctx, "https://api.ipapi.is/?"+q.Encode(), &d); err != nil {
		if key == "" && strings.Contains(err.Error(), "429") {
			s.Error = "免 Key 额度已用完，可在设置填入免费 API Key"
		} else {
			s.Error = errText(err)
		}
		return
	}
	if d.Error != "" {
		s.Error = d.Error
		return
	}
	rir = strings.ToUpper(strings.TrimSpace(d.RIR))
	s.Type = d.Company.Type
	if s.Type == "" {
		s.Type = d.ASN.Type
	}
	for _, f := range []struct {
		on   bool
		name string
	}{{d.IsDatacenter, "机房"}, {d.IsVPN, "VPN"}, {d.IsProxy, "代理"}, {d.IsTor, "Tor"}, {d.IsAbuser, "滥用"}, {d.IsMobile, "移动网络"}, {d.IsCrawler, "爬虫"}} {
		s.Flags = flagIf(s.Flags, f.on, f.name)
	}
	abuserRaw := d.Company.AbuserScore
	if abuserRaw == "" {
		abuserRaw = d.ASN.AbuserScore
	}
	if abuserRaw != "" {
		s.Score = "滥用分 " + abuserRaw
		risk = parseAbuserScore(abuserRaw)
	}
	if d.IsAbuser && risk < 60 {
		risk = 60
	}
	proxy = d.IsProxy || d.IsVPN || d.IsTor
	return
}

// AbuseIPDB: authoritative crowd-sourced abuse reputation (1,000 req/day free key).
func checkAbuseIPDB(ctx context.Context, ip, key string) (s IPSource, score int, proxy bool) {
	s.Name = "AbuseIPDB"
	if key == "" {
		s.Skipped = "未配置 API Key（免费 1000 次/天）"
		return
	}
	var resp struct {
		Data struct {
			AbuseConfidenceScore int    `json:"abuseConfidenceScore"`
			TotalReports         int    `json:"totalReports"`
			UsageType            string `json:"usageType"`
			IsTor                bool   `json:"isTor"`
		} `json:"data"`
	}
	u := "https://api.abuseipdb.com/api/v2/check?ipAddress=" + url.QueryEscape(ip) + "&maxAgeInDays=90"
	err := getJSONHeaders(ctx, u, map[string]string{
		"Key":    key,
		"Accept": "application/json",
	}, &resp)
	if err != nil {
		s.Error = errText(err)
		return
	}
	score = resp.Data.AbuseConfidenceScore
	s.Type = resp.Data.UsageType
	s.Score = fmt.Sprintf("滥用置信 %d%%（%d 次举报）", score, resp.Data.TotalReports)
	s.Flags = flagIf(s.Flags, resp.Data.IsTor, "Tor")
	s.Flags = flagIf(s.Flags, score >= 25, "滥用")
	proxy = resp.Data.IsTor
	return
}

var ip2locUsageMap = map[string]string{
	"DCH":     "机房 (DCH)",
	"ISP":     "家宽 (ISP)",
	"COM":     "商宽 (COM)",
	"MOB":     "移动 (MOB)",
	"ISP/MOB": "家宽/移动",
	"CDN":     "CDN",
	"EDU":     "教育网",
	"GOV":     "政府机构",
	"ORG":     "组织机构",
}

// IP2Location.io: commercial-grade usage_type & proxy detection (50,000 req/month free key).
func checkIP2Location(ctx context.Context, ip, key string) (s IPSource, typ string, proxy bool) {
	s.Name = "IP2Location.io"
	if key == "" {
		s.Skipped = "未配置 API Key（免费 5 万次/月）"
		return
	}
	var d struct {
		IsProxy   bool   `json:"is_proxy"`
		UsageType string `json:"usage_type"`
		Proxy     struct {
			ProxyType string `json:"proxy_type"`
			Threat    string `json:"threat"`
		} `json:"proxy"`
		Error struct {
			ErrorMessage string `json:"error_message"`
		} `json:"error"`
	}
	q := url.Values{"key": {key}, "ip": {ip}}
	if err := getJSON(ctx, "https://api.ip2location.io/?"+q.Encode(), &d); err != nil {
		s.Error = errText(err)
		return
	}
	if d.Error.ErrorMessage != "" {
		s.Error = d.Error.ErrorMessage
		return
	}
	if mapped, ok := ip2locUsageMap[d.UsageType]; ok {
		typ = mapped
	} else {
		typ = d.UsageType
	}
	s.Type = typ
	s.Flags = flagIf(s.Flags, d.UsageType == "DCH", "机房")
	s.Flags = flagIf(s.Flags, d.IsProxy, "代理")
	switch strings.ToUpper(d.Proxy.ProxyType) {
	case "VPN":
		s.Flags = flagIf(s.Flags, true, "VPN")
	case "TOR":
		s.Flags = flagIf(s.Flags, true, "Tor")
	case "RES":
		s.Flags = flagIf(s.Flags, true, "住宅代理")
	}
	if d.Proxy.Threat != "" && d.Proxy.Threat != "-" {
		s.Score = "威胁 " + d.Proxy.Threat
		s.Flags = flagIf(s.Flags, true, "滥用")
	}
	proxy = d.IsProxy
	return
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
