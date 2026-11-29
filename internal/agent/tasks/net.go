package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"vpspanel/internal/agent/collector"
	"vpspanel/internal/agent/config"
)

const sysctlFile = "/etc/sysctl.d/99-vpspanel.conf"

// bbrModulesConf loads tcp_bbr at boot when we had to load it ourselves.
const bbrModulesConf = "/etc/modules-load.d/vpspanel-bbr.conf"

func sysctlPath(key string) string {
	return "/proc/sys/" + strings.ReplaceAll(key, ".", "/")
}

func sysctlExists(key string) bool {
	_, err := os.Stat(sysctlPath(key))
	return err == nil
}

func readSysctl(key string) string {
	b, _ := os.ReadFile(sysctlPath(key))
	return strings.Join(strings.Fields(string(b)), " ")
}

func writeSysctl(key, val string) error {
	return os.WriteFile(sysctlPath(key), []byte(val), 0o644)
}

type sysctlSpec struct {
	Key      string
	Category string // congestion | buffer | connection | queue
}

var tunedSpecs = []sysctlSpec{
	// Congestion control & pacing
	{"net.core.default_qdisc", "congestion"},
	{"net.ipv4.tcp_congestion_control", "congestion"},
	{"net.ipv4.tcp_slow_start_after_idle", "congestion"},
	{"net.ipv4.tcp_no_metrics_save", "congestion"},
	{"net.ipv4.tcp_mtu_probing", "congestion"},
	{"net.ipv4.tcp_ecn", "congestion"},
	{"net.ipv4.tcp_window_scaling", "congestion"},
	{"net.ipv4.tcp_sack", "congestion"},
	{"net.ipv4.tcp_timestamps", "congestion"},
	// TCP / UDP buffers & autotuning
	{"net.ipv4.tcp_moderate_rcvbuf", "buffer"},
	{"net.core.rmem_max", "buffer"},
	{"net.core.wmem_max", "buffer"},
	{"net.core.rmem_default", "buffer"},
	{"net.core.wmem_default", "buffer"},
	{"net.ipv4.tcp_rmem", "buffer"},
	{"net.ipv4.tcp_wmem", "buffer"},
	{"net.ipv4.udp_rmem_min", "buffer"},
	{"net.ipv4.udp_wmem_min", "buffer"},
	{"net.core.optmem_max", "buffer"},
	{"net.ipv4.tcp_notsent_lowat", "buffer"},
	// Connections & handshake
	{"net.ipv4.tcp_fastopen", "connection"},
	{"net.ipv4.tcp_tw_reuse", "connection"},
	{"net.ipv4.tcp_fin_timeout", "connection"},
	{"net.ipv4.tcp_keepalive_time", "connection"},
	{"net.ipv4.tcp_keepalive_intvl", "connection"},
	{"net.ipv4.tcp_keepalive_probes", "connection"},
	{"net.ipv4.ip_local_port_range", "connection"},
	// NIC queue, concurrency & hardening
	{"net.core.netdev_max_backlog", "queue"},
	{"net.core.somaxconn", "queue"},
	{"net.ipv4.tcp_max_syn_backlog", "queue"},
	{"net.ipv4.tcp_max_tw_buckets", "queue"},
	{"net.ipv4.tcp_syncookies", "queue"},
	{"net.ipv4.tcp_rfc1337", "queue"},
}

type NetInfo struct {
	Kernel     string            `json:"kernel"`
	Virt       string            `json:"virt"`
	Congestion string            `json:"congestion"`
	Qdisc      string            `json:"qdisc"`
	LiveQdisc  string            `json:"live_qdisc,omitempty"`
	Iface      string            `json:"iface,omitempty"`
	Available  string            `json:"available"`
	BBRVersion string            `json:"bbr_version,omitempty"`
	MemTotal   uint64            `json:"mem_total,omitempty"`
	Tuned      bool              `json:"tuned"`
	Profile    string            `json:"profile,omitempty"`
	HasBackup  bool              `json:"has_backup"`
	Supported  bool              `json:"supported"`
	Reason     string            `json:"reason,omitempty"`
	Values     map[string]string `json:"values"`
}

func kernelAtLeast(major, minor int) bool {
	k := readFirst("/proc/sys/kernel/osrelease")
	parts := strings.SplitN(k, ".", 3)
	if len(parts) < 2 {
		return false
	}
	ma, _ := strconv.Atoi(parts[0])
	mi, _ := strconv.Atoi(strings.TrimFunc(parts[1], func(r rune) bool { return r < '0' || r > '9' }))
	return ma > major || (ma == major && mi >= minor)
}

func readFirst(p string) string {
	b, _ := os.ReadFile(p)
	return strings.TrimSpace(string(b))
}

func parseTunedProfile(conf string) string {
	first, _, _ := strings.Cut(conf, "\n")
	if _, after, ok := strings.Cut(first, "profile="); ok {
		for i, r := range after {
			if r == ' ' || r == ';' || r == '；' || r == ',' || r == '\r' {
				return after[:i]
			}
		}
		return strings.TrimSpace(after)
	}
	return ""
}

func defaultRouteIface() string {
	b, err := os.ReadFile("/proc/net/route")
	if err != nil {
		return ""
	}
	for i, line := range strings.Split(string(b), "\n") {
		if i == 0 {
			continue
		}
		f := strings.Fields(line)
		if len(f) >= 4 && f[1] == "00000000" {
			flags, _ := strconv.ParseUint(f[3], 16, 32)
			if flags&1 != 0 {
				return f[0]
			}
		}
	}
	return ""
}

// parseLiveQdisc extracts the effective packet-scheduling qdisc from `tc qdisc show dev <iface>`.
// On multiqueue NICs, the root is `mq` and leaf child queues carry the actual qdisc (e.g. fq).
func parseLiveQdisc(output string) (live string, isMQ bool) {
	var root, leaf string
	for _, line := range strings.Split(output, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || f[0] != "qdisc" {
			continue
		}
		if slices.Contains(f, "root") {
			root = f[1]
		} else if leaf == "" {
			leaf = f[1]
		}
	}
	if root == "mq" {
		if leaf != "" {
			return leaf, true
		}
		return "mq", true
	}
	return root, false
}

func readLiveQdisc(iface string) (string, bool) {
	if iface == "" || !have("tc") {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "tc", "qdisc", "show", "dev", iface).Output()
	if err != nil {
		return "", false
	}
	return parseLiveQdisc(string(out))
}

func detectBBRVersion() string {
	if v := readFirst("/sys/module/tcp_bbr/version"); v != "" {
		if strings.HasPrefix(v, "3") {
			return "v3"
		}
		if strings.HasPrefix(v, "2") {
			return "v2"
		}
		return "v" + v
	}
	if have("modinfo") {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if out, err := exec.CommandContext(ctx, "modinfo", "-F", "version", "tcp_bbr").Output(); err == nil {
			if v := strings.TrimSpace(string(out)); v != "" {
				if strings.HasPrefix(v, "3") {
					return "v3"
				}
				if strings.HasPrefix(v, "2") {
					return "v2"
				}
				return "v" + v
			}
		}
	}
	return ""
}

func NetStatus() *NetInfo {
	n := &NetInfo{
		Kernel:     readFirst("/proc/sys/kernel/osrelease"),
		Virt:       collector.DetectVirt(),
		Congestion: readSysctl("net.ipv4.tcp_congestion_control"),
		Qdisc:      readSysctl("net.core.default_qdisc"),
		Available:  readSysctl("net.ipv4.tcp_available_congestion_control"),
		BBRVersion: detectBBRVersion(),
		MemTotal:   memTotalBytes(),
		Values:     map[string]string{},
	}
	if n.Iface = defaultRouteIface(); n.Iface != "" {
		n.LiveQdisc, _ = readLiveQdisc(n.Iface)
	}
	if b, err := os.ReadFile(sysctlFile); err == nil {
		n.Tuned = true
		n.Profile = parseTunedProfile(string(b))
	}
	if _, err := os.Stat(filepath.Join(config.DataDir, "sysctl-backup.json")); err == nil {
		n.HasBackup = true
	}
	for _, s := range tunedSpecs {
		if v := readSysctl(s.Key); v != "" {
			n.Values[s.Key] = v
		}
	}
	n.Supported = true
	switch {
	case n.Virt == "openvz" || n.Virt == "lxc" || n.Virt == "docker":
		n.Supported = false
		n.Reason = n.Virt + " 容器共享宿主机内核，拥塞控制和 sysctl 只能由商家修改"
	case !kernelAtLeast(4, 9):
		n.Supported = false
		n.Reason = "内核版本低于 4.9，不支持 BBR"
	}
	return n
}

func normalizeProfile(profile string) string {
	switch profile {
	case "conservative", "aggressive":
		return profile
	default:
		return "balanced"
	}
}

func normalizeQdisc(qdisc string) string {
	switch qdisc {
	case "fq_codel", "cake":
		return qdisc
	default:
		return "fq"
	}
}

func alignUp(v, step int) int {
	if step <= 0 || v <= 0 {
		return v
	}
	return ((v + step - 1) / step) * step
}

// tunePlan captures all derived tuning parameters for a given profile, link, and RAM size.
type tunePlan struct {
	Profile       string
	Qdisc         string
	BandwidthMbps float64
	RTTMs         float64
	BDPBytes      int
	MaxBuf        int
	RmemDef       int
	WmemDef       int
	CoreDef       int
	UDPMin        int
	OptmemMax     int
	NotsentLowat  int
	NetdevBacklog int
	Somaxconn     int
	SynBacklog    int
	MaxTWBuckets  int
	FinTimeout    int
	KeepaliveTime int
	KeepaliveInt  int
	KeepalivePrb  int
	MemCapped     bool
}

const lowRAMThreshold = 512 << 20

// bufferSize returns the un-capped TCP buffer cap for a profile from bandwidth × RTT.
// Factors account for Linux tcp_adv_win_scale=1 (~50% sk_buff overhead):
// conservative 2× BDP (≈1× window), balanced 3× BDP (≈1.5× window), aggressive 4× BDP (≈2× window).
func bufferSize(profile string, bwMbps, rttMs float64) int {
	if bwMbps <= 0 {
		bwMbps = 1000
	}
	if rttMs <= 0 {
		rttMs = 180
	}
	bdp := bwMbps * 1e6 / 8 * rttMs / 1000
	factor, lo, hi := 3.0, 8<<20, 32<<20
	switch normalizeProfile(profile) {
	case "conservative":
		factor, lo, hi = 2.0, 4<<20, 16<<20
	case "aggressive":
		factor, lo, hi = 4.0, 16<<20, 64<<20
	}
	size := alignUp(int(bdp*factor), 1<<20)
	return max(lo, min(hi, size))
}

func calcTunePlan(profile, qdisc string, bwMbps, rttMs float64, memBytes uint64) tunePlan {
	profile = normalizeProfile(profile)
	qdisc = normalizeQdisc(qdisc)
	if bwMbps <= 0 {
		bwMbps = 1000
	}
	if rttMs <= 0 {
		rttMs = 180
	}
	bdp := int(bwMbps * 1e6 / 8 * rttMs / 1000)

	p := tunePlan{
		Profile:       profile,
		Qdisc:         qdisc,
		BandwidthMbps: bwMbps,
		RTTMs:         rttMs,
		BDPBytes:      bdp,
		MaxBuf:        bufferSize(profile, bwMbps, rttMs),
		KeepalivePrb:  5,
	}
	switch profile {
	case "conservative":
		p.RmemDef, p.WmemDef = 131072, 65536
		p.CoreDef = 262144
		p.UDPMin, p.OptmemMax, p.NotsentLowat = 16384, 65536, 65536
		p.NetdevBacklog, p.Somaxconn, p.SynBacklog, p.MaxTWBuckets = 4096, 4096, 4096, 65536
		p.FinTimeout, p.KeepaliveTime, p.KeepaliveInt = 30, 600, 30
	case "aggressive":
		// Allow up to 128 MiB on multi-gigabit hosts with >= 4 GiB RAM.
		if bwMbps >= 2000 && (memBytes == 0 || memBytes >= 4<<30) {
			hi := 128 << 20
			size := alignUp(int(float64(bdp)*4.0), 1<<20)
			p.MaxBuf = max(16<<20, min(hi, size))
		}
		p.RmemDef, p.WmemDef = 524288, 262144
		p.CoreDef = 1048576
		p.UDPMin, p.OptmemMax, p.NotsentLowat = 65536, 262144, 262144
		p.NetdevBacklog, p.Somaxconn, p.SynBacklog, p.MaxTWBuckets = 16384, 16384, 16384, 262144
		p.FinTimeout, p.KeepaliveTime, p.KeepaliveInt = 15, 300, 15
	default: // balanced
		p.RmemDef, p.WmemDef = 262144, 131072
		p.CoreDef = 524288
		p.UDPMin, p.OptmemMax, p.NotsentLowat = 32768, 131072, 131072
		p.NetdevBacklog, p.Somaxconn, p.SynBacklog, p.MaxTWBuckets = 8192, 8192, 8192, 131072
		p.FinTimeout, p.KeepaliveTime, p.KeepaliveInt = 20, 600, 30
	}

	if memBytes > 0 && memBytes < lowRAMThreshold {
		scale := float64(memBytes) / float64(lowRAMThreshold)
		scaled := int(float64(p.MaxBuf) * scale)
		memCap := int(memBytes / 64)
		if memCap < 1<<20 {
			memCap = 1 << 20
		}
		target := max(1<<20, min(scaled, memCap))
		target = max(1<<20, (target/(256<<10))*(256<<10))
		if target < p.MaxBuf {
			p.MaxBuf = target
			p.MemCapped = true
		}
		p.RmemDef = min(131072, max(16384, int(float64(p.RmemDef)*scale)))
		p.WmemDef = min(65536, max(16384, int(float64(p.WmemDef)*scale)))
		p.CoreDef = min(262144, max(65536, int(float64(p.CoreDef)*scale)))
		p.UDPMin = 16384
		p.OptmemMax = 65536
		p.NotsentLowat = min(p.NotsentLowat, 65536)
		p.NetdevBacklog = min(p.NetdevBacklog, 4096)
		p.Somaxconn = min(p.Somaxconn, 4096)
		p.SynBacklog = min(p.SynBacklog, 4096)
		p.MaxTWBuckets = min(p.MaxTWBuckets, 32768)
	} else if memBytes >= lowRAMThreshold {
		// Prevent over-allocating socket buffer ceiling on 512 MiB / 1 GiB hosts.
		memCap := int(memBytes / 16)
		if p.MaxBuf > memCap {
			p.MaxBuf = max(4<<20, (memCap/(1<<20))*(1<<20))
			p.MemCapped = true
		}
	}

	p.CoreDef = min(p.CoreDef, p.MaxBuf)
	p.RmemDef = min(p.RmemDef, p.MaxBuf)
	p.WmemDef = min(p.WmemDef, p.MaxBuf)
	return p
}

// bufferParamsForMem scales TCP socket buffers proportionally when total RAM
// is under 512 MiB so 256 MiB VPSes do not OOM under load.
func bufferParamsForMem(profile string, bwMbps, rttMs float64, memBytes uint64) (maxBuf, rmemDef, wmemDef int) {
	p := calcTunePlan(profile, "fq", bwMbps, rttMs, memBytes)
	return p.MaxBuf, p.RmemDef, p.WmemDef
}

func memTotalBytes() uint64 {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "MemTotal:"); ok {
			f := strings.Fields(v)
			if len(f) > 0 {
				n, _ := strconv.ParseUint(f[0], 10, 64)
				return n * 1024
			}
		}
	}
	return 0
}

func nonInteractiveCmd(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	if name == "apt-get" {
		cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive")
	}
	return cmd
}

type TuneChange struct {
	Key      string `json:"key"`
	Category string `json:"category"` // congestion | buffer | connection | queue
	Current  string `json:"current"`
	Target   string `json:"target"`
	Changed  bool   `json:"changed"`
	LiveOnly bool   `json:"live_only,omitempty"`
}

type TuneResult struct {
	Diff             []string     `json:"diff"`
	Applied          bool         `json:"applied"`
	Profile          string       `json:"profile,omitempty"`
	Qdisc            string       `json:"qdisc,omitempty"`
	BandwidthMbps    float64      `json:"bandwidth_mbps,omitempty"`
	RTTMs            float64      `json:"rtt_ms,omitempty"`
	BDPBytes         int          `json:"bdp_bytes,omitempty"`
	MaxBufBytes      int          `json:"max_buf_bytes,omitempty"`
	MemCapped        bool         `json:"mem_capped,omitempty"`
	LiveQdiscApplied bool         `json:"live_qdisc_applied,omitempty"`
	Changes          []TuneChange `json:"changes,omitempty"`
	// Status is the state afterwards, so the panel can refresh what it shows.
	Status *NetInfo `json:"status,omitempty"`
}

func bbrAvailable() bool {
	return slices.Contains(strings.Fields(readSysctl("net.ipv4.tcp_available_congestion_control")), "bbr")
}

// ensureBBR makes the bbr congestion control available. The available list
// only names loaded algorithms, so "reno cubic" usually just means tcp_bbr is
// a module nobody loaded yet; some minimal images ship it in an extra package.
func ensureBBR(ctx context.Context, out func(string)) error {
	if bbrAvailable() {
		return nil
	}
	load := func() bool { return exec.CommandContext(ctx, "modprobe", "tcp_bbr").Run() == nil && bbrAvailable() }
	out("BBR 未加载，加载 tcp_bbr 模块\n")
	if !load() {
		rel := readFirst("/proc/sys/kernel/osrelease")
		var cmds [][]string
		switch {
		case have("apt-get"):
			cmds = [][]string{{"apt-get", "update", "-qq"}, {"apt-get", "install", "-y", "-qq", "linux-modules-" + rel}, {"apt-get", "install", "-y", "-qq", "linux-modules-extra-" + rel}}
		case have("dnf"):
			cmds = [][]string{{"dnf", "install", "-y", "-q", "kernel-modules-" + rel}, {"dnf", "install", "-y", "-q", "kernel-modules-extra-" + rel}}
		case have("yum"):
			cmds = [][]string{{"yum", "install", "-y", "-q", "kernel-modules-" + rel}, {"yum", "install", "-y", "-q", "kernel-modules-extra-" + rel}}
		}
		for _, c := range cmds {
			if c[1] != "install" {
				_ = nonInteractiveCmd(ctx, c[0], c[1:]...).Run()
				continue
			}
			out("内核里没有 tcp_bbr，安装 " + c[len(c)-1] + "\n")
			if nonInteractiveCmd(ctx, c[0], c[1:]...).Run() == nil && load() {
				break
			}
		}
		if !bbrAvailable() {
			return fmt.Errorf("当前内核 %s 没有 BBR 模块，也没能装上。需要换成带 BBR 的内核并重启后再优化；本次没有修改任何参数", rel)
		}
	}
	_ = os.WriteFile(bbrModulesConf, []byte("tcp_bbr\n"), 0o644)
	out("BBR 已可用\n")
	return nil
}

func ensureQdiscModule(ctx context.Context, qdisc string, out func(string)) {
	mod := "sch_" + qdisc
	_ = exec.CommandContext(ctx, "modprobe", mod).Run()
}

// applyLiveQdisc switches the active default-route interface to qdisc immediately
// so the user does not need to reboot after updating net.core.default_qdisc.
func applyLiveQdisc(ctx context.Context, iface, qdisc string, out func(string)) bool {
	if iface == "" || qdisc == "" || !have("tc") {
		return false
	}
	live, isMQ := readLiveQdisc(iface)
	if live == "noqueue" {
		out(fmt.Sprintf("网卡 %s 为 noqueue，跳过实时队列切换\n", iface))
		return false
	}
	if live == qdisc {
		return true
	}
	var cmd *exec.Cmd
	if isMQ {
		// Replacing root mq recreates its child queues using the new net.core.default_qdisc.
		cmd = exec.CommandContext(ctx, "tc", "qdisc", "replace", "dev", iface, "root", "mq")
	} else {
		cmd = exec.CommandContext(ctx, "tc", "qdisc", "replace", "dev", iface, "root", qdisc)
	}
	if b, err := cmd.CombinedOutput(); err != nil {
		out(fmt.Sprintf("实时切换网卡 %s 队列失败（重启后仍按 default_qdisc 生效）：%v %s\n", iface, err, strings.TrimSpace(string(b))))
		return false
	}
	after, _ := readLiveQdisc(iface)
	if after != "" {
		out(fmt.Sprintf("已立即刷新网卡 %s 队列：%s → %s（无需重启）\n", iface, live, after))
	} else {
		out(fmt.Sprintf("已立即刷新网卡 %s 队列为 %s（无需重启）\n", iface, qdisc))
	}
	return after == qdisc || after == ""
}

func buildWantMap(p tunePlan, curTWBuckets string) map[string]string {
	twTarget := p.MaxTWBuckets
	if cur, err := strconv.Atoi(curTWBuckets); err == nil && cur > twTarget {
		twTarget = cur
	}
	return map[string]string{
		"net.core.default_qdisc":             p.Qdisc,
		"net.ipv4.tcp_congestion_control":    "bbr",
		"net.ipv4.tcp_slow_start_after_idle": "0",
		"net.ipv4.tcp_no_metrics_save":       "1",
		"net.ipv4.tcp_mtu_probing":           "1",
		"net.ipv4.tcp_ecn":                   "2",
		"net.ipv4.tcp_window_scaling":        "1",
		"net.ipv4.tcp_sack":                  "1",
		"net.ipv4.tcp_timestamps":            "1",

		"net.ipv4.tcp_moderate_rcvbuf": "1",
		"net.core.rmem_max":            strconv.Itoa(p.MaxBuf),
		"net.core.wmem_max":            strconv.Itoa(p.MaxBuf),
		"net.core.rmem_default":        strconv.Itoa(p.CoreDef),
		"net.core.wmem_default":        strconv.Itoa(p.CoreDef),
		"net.ipv4.tcp_rmem":            fmt.Sprintf("4096 %d %d", p.RmemDef, p.MaxBuf),
		"net.ipv4.tcp_wmem":            fmt.Sprintf("4096 %d %d", p.WmemDef, p.MaxBuf),
		"net.ipv4.udp_rmem_min":        strconv.Itoa(p.UDPMin),
		"net.ipv4.udp_wmem_min":        strconv.Itoa(p.UDPMin),
		"net.core.optmem_max":          strconv.Itoa(p.OptmemMax),
		"net.ipv4.tcp_notsent_lowat":   strconv.Itoa(p.NotsentLowat),

		"net.ipv4.tcp_fastopen":         "3",
		"net.ipv4.tcp_tw_reuse":         "1",
		"net.ipv4.tcp_fin_timeout":      strconv.Itoa(p.FinTimeout),
		"net.ipv4.tcp_keepalive_time":   strconv.Itoa(p.KeepaliveTime),
		"net.ipv4.tcp_keepalive_intvl":  strconv.Itoa(p.KeepaliveInt),
		"net.ipv4.tcp_keepalive_probes": strconv.Itoa(p.KeepalivePrb),
		// Start above Xray API port 10085 to avoid ephemeral port collisions.
		"net.ipv4.ip_local_port_range": "16384 65535",

		"net.core.netdev_max_backlog":  strconv.Itoa(p.NetdevBacklog),
		"net.core.somaxconn":           strconv.Itoa(p.Somaxconn),
		"net.ipv4.tcp_max_syn_backlog": strconv.Itoa(p.SynBacklog),
		"net.ipv4.tcp_max_tw_buckets":  strconv.Itoa(twTarget),
		"net.ipv4.tcp_syncookies":      "1",
		"net.ipv4.tcp_rfc1337":         "1",
	}
}

// TuneNet enables BBR + qdisc and tunes TCP/UDP buffers, connection reuse, and NIC queues.
// Original values are backed up (and merged across upgrades) so RestoreNet can roll back cleanly.
func TuneNet(ctx context.Context, profile, bw, rtt, qdisc string, dryRun bool, out func(string)) (*TuneResult, error) {
	st := NetStatus()
	if !st.Supported {
		return nil, errors.New(st.Reason)
	}
	bwF, _ := strconv.ParseFloat(bw, 64)
	rttF, _ := strconv.ParseFloat(rtt, 64)
	plan := calcTunePlan(profile, qdisc, bwF, rttF, st.MemTotal)
	want := buildWantMap(plan, readSysctl("net.ipv4.tcp_max_tw_buckets"))

	res := &TuneResult{
		Profile:       plan.Profile,
		Qdisc:         plan.Qdisc,
		BandwidthMbps: plan.BandwidthMbps,
		RTTMs:         plan.RTTMs,
		BDPBytes:      plan.BDPBytes,
		MaxBufBytes:   plan.MaxBuf,
		MemCapped:     plan.MemCapped,
	}

	activeSpecs := make([]sysctlSpec, 0, len(tunedSpecs))
	for _, spec := range tunedSpecs {
		target, ok := want[spec.Key]
		if !ok || !sysctlExists(spec.Key) {
			continue
		}
		activeSpecs = append(activeSpecs, spec)
		cur := readSysctl(spec.Key)
		changed := cur != target
		res.Changes = append(res.Changes, TuneChange{
			Key:      spec.Key,
			Category: spec.Category,
			Current:  cur,
			Target:   target,
			Changed:  changed,
		})
		if changed {
			res.Diff = append(res.Diff, fmt.Sprintf("- %s = %s", spec.Key, cur), fmt.Sprintf("+ %s = %s", spec.Key, target))
		}
	}

	needLiveQdisc := st.Iface != "" && st.LiveQdisc != "" && st.LiveQdisc != "noqueue" && st.LiveQdisc != plan.Qdisc && have("tc")
	if needLiveQdisc {
		liveKey := "live_qdisc (" + st.Iface + ")"
		res.Changes = append(res.Changes, TuneChange{
			Key:      liveKey,
			Category: "congestion",
			Current:  st.LiveQdisc,
			Target:   plan.Qdisc,
			Changed:  true,
			LiveOnly: true,
		})
		res.Diff = append(res.Diff, fmt.Sprintf("- %s = %s", liveKey, st.LiveQdisc), fmt.Sprintf("+ %s = %s", liveKey, plan.Qdisc))
	}

	if dryRun {
		out(fmt.Sprintf("方案：%s · 队列：%s · 带宽 %.0f Mbps · RTT %.0f ms · BDP %.1f MB · 缓冲区上限 %.1f MB\n",
			plan.Profile, plan.Qdisc, plan.BandwidthMbps, plan.RTTMs,
			float64(plan.BDPBytes)/(1<<20), float64(plan.MaxBuf)/(1<<20)))
		if plan.MemCapped {
			out("已按主机内存自动收紧缓冲区上限，防止高并发 OOM\n")
		}
		if !bbrAvailable() {
			out("BBR 尚未加载，应用时会先加载 tcp_bbr 模块，内核里没有时尝试安装\n")
		}
		res.Status = st
		return res, nil
	}

	// Nothing is changed unless BBR can actually be switched on.
	if err := ensureBBR(ctx, out); err != nil {
		res.Status = NetStatus()
		return res, err
	}
	ensureQdiscModule(ctx, plan.Qdisc, out)

	// Verify qdisc can be written before mutating other keys (e.g. cake on kernels without sch_cake).
	origQdisc := readSysctl("net.core.default_qdisc")
	if err := writeSysctl("net.core.default_qdisc", plan.Qdisc); err != nil {
		if origQdisc != "" {
			_ = writeSysctl("net.core.default_qdisc", origQdisc)
		}
		res.Status = NetStatus()
		return res, fmt.Errorf("当前内核不支持 %s 队列（%v），请改用 fq 或 fq_codel", plan.Qdisc, err)
	}
	// Restore temporarily until backup captures the true original value.
	if origQdisc != "" && origQdisc != plan.Qdisc {
		_ = writeSysctl("net.core.default_qdisc", origQdisc)
	}

	// Save original values once; merge any newly introduced keys when upgrading from older Agent.
	backup := filepath.Join(config.DataDir, "sysctl-backup.json")
	backupVals := map[string]string{}
	backupExists := false
	if b, err := os.ReadFile(backup); err == nil {
		backupExists = true
		_ = json.Unmarshal(b, &backupVals)
	}
	backupDirty := !backupExists
	for _, spec := range activeSpecs {
		if _, exists := backupVals[spec.Key]; !exists {
			if v := readSysctl(spec.Key); v != "" {
				backupVals[spec.Key] = v
				backupDirty = true
			}
		}
	}
	if backupDirty {
		b, _ := json.MarshalIndent(backupVals, "", "  ")
		if err := os.WriteFile(backup, b, 0o600); err != nil {
			return nil, err
		}
		if !backupExists {
			out("已备份原始参数\n")
		} else {
			out("已补充备份新增调优项的原值\n")
		}
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("# 由 vps-panel 生成，profile=%s qdisc=%s bw=%.0f rtt=%.0f；还原请在面板操作，或删除本文件后重启\n",
		plan.Profile, plan.Qdisc, plan.BandwidthMbps, plan.RTTMs))
	for _, spec := range activeSpecs {
		val := want[spec.Key]
		sb.WriteString(spec.Key + " = " + val + "\n")
		if err := writeSysctl(spec.Key, val); err != nil {
			out(fmt.Sprintf("设置 %s 失败：%v\n", spec.Key, err))
		}
	}
	if err := os.WriteFile(sysctlFile, []byte(sb.String()), 0o644); err != nil {
		return nil, err
	}
	out("已写入 " + sysctlFile + "\n")

	if st.Iface != "" {
		res.LiveQdiscApplied = applyLiveQdisc(ctx, st.Iface, plan.Qdisc, out)
	}

	res.Status = NetStatus()
	if got := res.Status.Congestion; got != "bbr" {
		return res, fmt.Errorf("拥塞控制仍为 %s，内核可能未编译 BBR", got)
	}
	res.Applied = true
	return res, nil
}

func RestoreNet(out func(string)) (any, error) {
	backup := filepath.Join(config.DataDir, "sysctl-backup.json")
	b, err := os.ReadFile(backup)
	if err != nil {
		return nil, errors.New("没有找到优化前的备份")
	}
	var vals map[string]string
	if err := json.Unmarshal(b, &vals); err != nil {
		return nil, err
	}
	// Restore default_qdisc before tcp_congestion_control if present, then the rest.
	if q := vals["net.core.default_qdisc"]; q != "" {
		if err := writeSysctl("net.core.default_qdisc", q); err != nil {
			out(fmt.Sprintf("还原 net.core.default_qdisc 失败：%v\n", err))
		}
	}
	for _, spec := range tunedSpecs {
		if spec.Key == "net.core.default_qdisc" {
			continue
		}
		if v := vals[spec.Key]; v != "" && sysctlExists(spec.Key) {
			if err := writeSysctl(spec.Key, v); err != nil {
				out(fmt.Sprintf("还原 %s 失败：%v\n", spec.Key, err))
			}
		}
	}
	// Also restore any legacy key in backup not in tunedSpecs.
	known := make(map[string]bool, len(tunedSpecs))
	for _, spec := range tunedSpecs {
		known[spec.Key] = true
	}
	for k, v := range vals {
		if known[k] || v == "" || !sysctlExists(k) {
			continue
		}
		if err := writeSysctl(k, v); err != nil {
			out(fmt.Sprintf("还原 %s 失败：%v\n", k, err))
		}
	}
	if q := vals["net.core.default_qdisc"]; q != "" {
		if iface := defaultRouteIface(); iface != "" {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			applyLiveQdisc(ctx, iface, q, out)
			cancel()
		}
	}
	_ = os.Remove(sysctlFile)
	_ = os.Remove(bbrModulesConf)
	_ = os.Remove(backup)
	out("已还原并删除 " + sysctlFile + "\n")
	return NetStatus(), nil
}
