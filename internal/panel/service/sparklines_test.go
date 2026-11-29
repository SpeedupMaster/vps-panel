package service

import (
	"testing"
	"time"

	"vpspanel/internal/panel/store"
)

func TestOverviewSparklines(t *testing.T) {
	p := newTestPanel(t)
	now := time.Now().Unix()
	s1 := addNode(t, p, "US-1", "US", "1.1.1.1", true, false)
	// Backdate CreatedAt by 5 hours so hours 0..18 are untracked (-1) and 19..23 are tracked.
	p.St.DB.Model(&store.Server{}).Where("id = ?", s1.ID).Update("created_at", time.Unix(now-5*3600, 0))

	curHour := (now / 3600) * 3600
	curStep := (now / sparkStepSec) * sparkStepSec

	// Insert metrics for 3 hours: curHour-2h, curHour-1h, curHour (leaving curHour-3h offline).
	p.St.DB.Create(&store.MetricRaw{Metric: store.Metric{ServerID: s1.ID, TS: curHour - 2*3600 + 60, NetIn: 1000, NetOut: 500}})
	p.St.DB.Create(&store.MetricRaw{Metric: store.Metric{ServerID: s1.ID, TS: curHour - 3600 + 60, NetIn: 2000, NetOut: 1000}})
	p.St.DB.Create(&store.MetricRaw{Metric: store.Metric{ServerID: s1.ID, TS: curStep + 10, NetIn: 4000, NetOut: 2000}})

	// Insert backhaul probes: ok at curHour-2h, degraded (320ms) at curHour-1h, severe loss (100%) at curHour.
	p.St.DB.Create(&store.ProbeResult{ServerID: s1.ID, Target: "ct-1", TS: curHour - 2*3600 + 120, Kind: "backhaul", Avg: 150, Loss: 0})
	p.St.DB.Create(&store.ProbeResult{ServerID: s1.ID, Target: "ct-1", TS: curHour - 3600 + 120, Kind: "backhaul", Avg: 320, Loss: 0})
	p.St.DB.Create(&store.ProbeResult{ServerID: s1.ID, Target: "ct-1", TS: curStep + 10, Kind: "backhaul", Avg: -1, Loss: 100})

	res := p.OverviewSparklines()
	sp, ok := res.Servers[s1.ID]
	if !ok {
		t.Fatalf("missing server %d in sparklines", s1.ID)
	}
	if len(sp.Lat) != sparkBuckets || len(sp.Net) != sparkBuckets || len(sp.Beats) != beatHours {
		t.Fatalf("unexpected lengths: lat=%d net=%d beats=%d", len(sp.Lat), len(sp.Net), len(sp.Beats))
	}
	// Latest 15m bucket should have net=6000 and loss=100 (lat=-1).
	if sp.Net[sparkBuckets-1] != 6000 {
		t.Fatalf("latest net = %v, want 6000", sp.Net[sparkBuckets-1])
	}
	if sp.Lat[sparkBuckets-1] != -1 || sp.Loss[sparkBuckets-1] != 100 {
		t.Fatalf("latest probe = lat:%v loss:%v, want -1 / 100", sp.Lat[sparkBuckets-1], sp.Loss[sparkBuckets-1])
	}
	// Last 4 hourly beats: [..., 0 (offline -3h), 1 (ok -2h), 2 (degraded -1h), 3 (down curHour)].
	if sp.Beats[20] != 0 || sp.Beats[21] != 1 || sp.Beats[22] != 2 || sp.Beats[23] != 3 {
		t.Fatalf("last 4 beats = %v, want [0 1 2 3]", sp.Beats[20:24])
	}
	// Earlier hours before CreatedAt should be -1.
	if sp.Beats[0] != -1 {
		t.Fatalf("beats[0] = %d, want -1", sp.Beats[0])
	}
	// 6 tracked hours (h-5..h), 3 up -> 50%.
	if sp.UptimePct <= 0 || sp.UptimePct >= 100 {
		t.Fatalf("uptime_pct = %v, want partial percentage between 0 and 100", sp.UptimePct)
	}
}
