package tasks

import (
	"context"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"vpspanel/internal/agent"
	"vpspanel/internal/agent/prober"
)

// DiagItem is one line of the "我连不上了" report.
type DiagItem struct {
	Name   string `json:"name"`
	Level  string `json:"level"` // ok | warn | fail
	Detail string `json:"detail"`
}

// Diagnose checks Xray, listening ports, firewall, backhaul reachability,
// outbound connectivity, clock skew, DNS, network tuning, resources and recent logs.
//
//	args["ports"]   = "443,8443"            ports Xray should listen on
//	args["targets"] = "telecom=host:80,..." backhaul probe targets
func Diagnose(ctx context.Context, a *agent.Agent, args map[string]string, out func(string)) []DiagItem {
	var items []DiagItem
	add := func(name, level, detail string) {
		items = append(items, DiagItem{name, level, detail})
		mark := map[string]string{"ok": "✓", "warn": "!", "fail": "✗"}[level]
		out(fmt.Sprintf("[%s] %s：%s\n", mark, name, detail))
	}

	// Xray
	if a.Xray != nil {
		st := a.Xray.State()
		switch {
		case !st.Installed:
			add("Xray", "fail", "未安装")
		case !st.Running:
			add("Xray", "fail", "已安装但未运行（"+st.Version+"）")
		default:
			p := a.Xray.Proc()
			add("Xray", "ok", fmt.Sprintf("运行中 %s，PID %d，已运行 %s", st.Version, p.PID, (time.Duration(p.Uptime)*time.Second).String()))
		}
		if st.Drift {
			add("配置", "warn", "本地配置文件被改动过，与面板最后下发的版本不一致")
		} else if st.Installed {
			add("配置", "ok", fmt.Sprintf("与面板一致（版本 v%d）", st.ConfigVer))
		}
	} else {
		add("Xray", "ok", "仅探针模式，未安装节点")
	}

	// listening ports
	listening := listeningPorts()
	for _, ps := range strings.Split(args["ports"], ",") {
		ps = strings.TrimSpace(ps)
		if ps == "" {
			continue
		}
		port, _ := strconv.Atoi(ps)
		if listening[port] {
			add("端口 "+ps, "ok", "正在监听")
			if d, err := prober.TCPPing("127.0.0.1", port, 2*time.Second); err == nil {
				add("本机连接 "+ps, "ok", fmt.Sprintf("%.1f ms", float64(d.Microseconds())/1000))
			}
		} else {
			add("端口 "+ps, "fail", "没有进程在监听")
		}
	}

	// firewall
	if have("ufw") {
		if s, _ := Output(ctx, "ufw", "status"); strings.Contains(s, "Status: active") {
			add("防火墙", "warn", "ufw 已启用，请确认入站端口已放行")
		}
	}
	if have("firewall-cmd") {
		if s, _ := Output(ctx, "firewall-cmd", "--state"); strings.TrimSpace(s) == "running" {
			add("防火墙", "warn", "firewalld 运行中，请确认入站端口已放行")
		}
	}

	// backhaul: probe all domestic targets concurrently to avoid serial timeout stalls.
	type targetSpec struct {
		name string
		host string
		port int
	}
	var specs []targetSpec
	for _, pair := range strings.Split(args["targets"], ",") {
		name, hp, found := strings.Cut(strings.TrimSpace(pair), "=")
		if !found {
			continue
		}
		host, ps, _ := net.SplitHostPort(hp)
		port, _ := strconv.Atoi(ps)
		if host == "" || port <= 0 {
			continue
		}
		specs = append(specs, targetSpec{name, host, port})
	}
	type probeOut struct {
		ok   bool
		text string
	}
	results := make([]probeOut, len(specs))
	var wg sync.WaitGroup
	for i, sp := range specs {
		wg.Add(1)
		go func(i int, sp targetSpec) {
			defer wg.Done()
			var rtts []float64
			for n := 0; n < 3; n++ {
				if d, err := prober.TCPPing(sp.host, sp.port, 3*time.Second); err == nil {
					rtts = append(rtts, float64(d.Microseconds())/1000)
				}
			}
			s := prober.Summarize(sp.name, rtts, 3)
			if s.Loss < 1 {
				results[i] = probeOut{ok: true, text: fmt.Sprintf("%s %.0fms", sp.name, s.Avg)}
			} else {
				results[i] = probeOut{ok: false, text: sp.name + " 超时"}
			}
		}(i, sp)
	}

	// Check IPv4 & IPv6 international outbound concurrently with backhaul probes.
	var intl4, intl6 bool
	var intl4Ms, intl6Ms float64
	wg.Add(2)
	go func() {
		defer wg.Done()
		if d, err := prober.TCPPing("1.1.1.1", 443, 3*time.Second); err == nil {
			intl4 = true
			intl4Ms = float64(d.Microseconds()) / 1000
		}
	}()
	go func() {
		defer wg.Done()
		if d, err := prober.TCPPing("2606:4700:4700::1111", 443, 3*time.Second); err == nil {
			intl6 = true
			intl6Ms = float64(d.Microseconds()) / 1000
		}
	}()
	wg.Wait()

	okN, total := 0, len(results)
	parts := make([]string, 0, total)
	for _, r := range results {
		if r.ok {
			okN++
		}
		parts = append(parts, r.text)
	}
	intl := intl4 || intl6
	switch {
	case total == 0:
	case okN == 0 && intl:
		add("回程", "fail", "国内目标全部不通但国外正常，IP 很可能被封："+strings.Join(parts, "，"))
	case okN == 0:
		add("回程", "fail", "全部不通，且国外也不通，检查 VPS 网络："+strings.Join(parts, "，"))
	case okN < total:
		add("回程", "warn", strings.Join(parts, "，"))
	default:
		add("回程", "ok", strings.Join(parts, "，"))
	}
	switch {
	case !intl:
		add("出站", "fail", "IPv4 / IPv6 均无法连接 1.1.1.1:443")
	case intl4 && intl6:
		add("出站", "ok", fmt.Sprintf("IPv4 %.0f ms · IPv6 %.0f ms", intl4Ms, intl6Ms))
	case intl4:
		add("出站", "ok", fmt.Sprintf("IPv4 %.0f ms · IPv6 不可用", intl4Ms))
	default:
		add("出站", "warn", fmt.Sprintf("仅 IPv6 可用（%.0f ms），IPv4 不通", intl6Ms))
	}

	// DNS with resolution latency
	c, cancel := context.WithTimeout(ctx, 5*time.Second)
	dnsStart := time.Now()
	if _, err := net.DefaultResolver.LookupHost(c, "www.apple.com"); err != nil {
		add("DNS", "fail", err.Error())
	} else {
		dnsMs := time.Since(dnsStart).Milliseconds()
		if dnsMs > 500 {
			add("DNS", "warn", fmt.Sprintf("解析较慢（%d ms）", dnsMs))
		} else {
			add("DNS", "ok", fmt.Sprintf("解析正常（%d ms）", dnsMs))
		}
	}
	cancel()

	// clock skew matters for Reality / VMess; try Cloudflare then Google as fallback.
	clockChecked := false
	for _, u := range []string{"https://www.cloudflare.com/cdn-cgi/trace", "https://www.google.com/generate_204"} {
		if resp, _, err := get(ctx, u, true); err == nil {
			if t, err := time.Parse(time.RFC1123, resp.Header.Get("Date")); err == nil {
				clockChecked = true
				skew := time.Since(t).Round(time.Second)
				if skew < 0 {
					skew = -skew
				}
				switch {
				case skew > 90*time.Second:
					add("时间", "fail", "系统时间偏差 "+skew.String()+"，Reality 握手会失败")
				case skew > 30*time.Second:
					add("时间", "warn", "系统时间偏差 "+skew.String()+"，建议同步 NTP")
				default:
					add("时间", "ok", "偏差 "+skew.String())
				}
				break
			}
		}
	}
	if !clockChecked {
		add("时间", "warn", "无法获取参考时间，跳过时钟偏差检查")
	}

	// network stack (BBR + live NIC qdisc)
	ns := NetStatus()
	if ns.Congestion != "" {
		liveQ := ns.LiveQdisc
		if liveQ == "" {
			liveQ = ns.Qdisc
		}
		switch {
		case ns.Congestion != "bbr":
			add("网络优化", "warn", fmt.Sprintf("当前为 %s / %s，建议在「网络优化」中开启 BBR + fq", ns.Congestion, liveQ))
		case ns.LiveQdisc != "" && ns.LiveQdisc != "noqueue" && ns.Qdisc != "" && ns.LiveQdisc != ns.Qdisc:
			add("网络优化", "warn", fmt.Sprintf("BBR 已开启，但网卡 %s 队列仍为 %s（默认 %s），重新应用即可实时刷新", ns.Iface, ns.LiveQdisc, ns.Qdisc))
		default:
			add("网络优化", "ok", fmt.Sprintf("%s · %s%s", ns.Congestion, liveQ, func() string {
				if ns.Tuned {
					return "（已应用面板调优）"
				}
				return ""
			}()))
		}
	}

	// resources
	m, sys := a.Col.Sample(), a.Col.System()
	if sys.MemTotal > 0 || sys.DiskTotal > 0 {
		memPct, diskPct := 0.0, 0.0
		if sys.MemTotal > 0 {
			memPct = float64(m.MemUsed) * 100 / float64(sys.MemTotal)
		}
		if sys.DiskTotal > 0 {
			diskPct = float64(m.DiskUsed) * 100 / float64(sys.DiskTotal)
		}
		lvl := "ok"
		if diskPct >= 95 || memPct >= 95 {
			lvl = "fail"
		} else if diskPct >= 85 || memPct >= 85 {
			lvl = "warn"
		}
		add("资源", lvl, fmt.Sprintf("内存 %.0f%% · 磁盘 %.0f%% · 负载 %.2f", memPct, diskPct, m.Load1))
	}

	// recent logs
	if a.Xray != nil && have("journalctl") {
		if s, err := Output(ctx, "journalctl", "-u", "xray", "-n", "30", "--no-pager", "-o", "cat"); err == nil {
			out("\n---- 最近 30 行 Xray 日志 ----\n" + s)
		}
	}
	return items
}

// listeningPorts reads /proc/net/tcp{,6} for LISTEN sockets.
func listeningPorts() map[int]bool {
	res := map[int]bool{}
	for _, f := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, l := range strings.Split(string(b), "\n")[1:] {
			fs := strings.Fields(l)
			if len(fs) < 4 || fs[3] != "0A" {
				continue
			}
			if i := strings.LastIndex(fs[1], ":"); i >= 0 {
				if p, err := strconv.ParseInt(fs[1][i+1:], 16, 32); err == nil {
					res[int(p)] = true
				}
			}
		}
	}
	return res
}
