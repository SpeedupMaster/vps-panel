package service

import (
	"encoding/json"
	"testing"
	"time"

	"vpspanel/internal/common/proto"
	"vpspanel/internal/panel/store"
)

func TestAlertEngine(t *testing.T) {
	p := newTestPanel(t)
	e := NewAlertEngine(p)
	p.Alert = e
	sv := addNode(t, p, "HK-01", "HK", "1.1.1.1", true, false)

	var cpu store.AlertRule
	p.St.DB.First(&cpu, "kind = ?", "cpu")
	p.St.DB.Model(&cpu).Update("duration", 0)

	count := func(status string) int64 {
		var n int64
		p.St.DB.Model(&store.AlertEvent{}).Where("kind = ? AND status = ?", "cpu", status).Count(&n)
		return n
	}
	e.Observe("cpu", sv.ID, 50)
	if count("firing") != 0 {
		t.Fatal("fired below threshold")
	}
	e.Observe("cpu", sv.ID, 95)
	e.Observe("cpu", sv.ID, 97) // dedup while firing
	if count("firing") != 1 {
		t.Fatalf("firing = %d", count("firing"))
	}
	e.Observe("cpu", sv.ID, 10)
	if count("firing") != 0 || count("resolved") != 1 {
		t.Fatal("not resolved")
	}
	// fire + recovery are queued; flush clears the queue.
	if len(e.queue) != 2 {
		t.Fatalf("queue %d", len(e.queue))
	}
	e.flush()
	if len(e.queue) != 0 {
		t.Fatal("queue not flushed")
	}

	// Disabled rules suppress Fire.
	p.St.DB.Model(&store.AlertRule{}).Where("kind = ?", "offline").Update("enabled", false)
	e.Fire("offline", sv.ID, "offline", "critical", "x")
	var n int64
	p.St.DB.Model(&store.AlertEvent{}).Where("kind = ?", "offline").Count(&n)
	if n != 0 {
		t.Fatal("disabled rule fired")
	}
	// Scope: probe-only rule does not match a node.
	p.St.DB.Create(&store.AlertRule{Name: "x", Kind: "mem", Threshold: 1, Scope: "probe", Enabled: true})
	p.St.DB.Model(&store.AlertRule{}).Where("kind = ? AND scope = ?", "mem", "all").Update("enabled", false)
	e.Observe("mem", sv.ID, 99)
	p.St.DB.Model(&store.AlertEvent{}).Where("kind = ?", "mem").Count(&n)
	if n != 0 {
		t.Fatal("scope ignored")
	}
}

func TestQuietHours(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2026, 1, 1, h, m, 0, 0, time.Local) }
	if !inQuiet("23:00-07:00", at(2, 0)) || inQuiet("23:00-07:00", at(12, 0)) || !inQuiet("12:00-13:30", at(13, 0)) || inQuiet("", at(1, 0)) {
		t.Fatal("quiet hours")
	}
}

func TestBlockDetection(t *testing.T) {
	p := newTestPanel(t)
	e := NewAlertEngine(p)
	p.Alert = e
	a := addNode(t, p, "A", "HK", "1.1.1.1", true, false)
	b := addNode(t, p, "B", "JP", "2.2.2.2", true, false)
	now := time.Now().Unix()
	lost := []proto.ProbeSample{{Target: "zs-he-cm", Avg: -1, Loss: 1}, {Target: "zs-he-ct", Avg: -1, Loss: 1}}
	good := []proto.ProbeSample{{Target: "zs-he-cm", Avg: 40, Loss: 0}}
	p.ingestProbe(b.ID, &proto.ProbeResult{TS: now, Kind: "backhaul", Samples: good})
	for i := 0; i < 3; i++ {
		p.ingestProbe(a.ID, &proto.ProbeResult{TS: now + int64(i*60), Kind: "backhaul", Samples: append([]proto.ProbeSample(nil), lost...)})
	}
	var sv store.Server
	p.St.DB.First(&sv, a.ID)
	if !sv.Blocked {
		t.Fatal("not marked blocked")
	}
	p.FlushTelemetry()
	var row store.ProbeResult
	p.St.DB.First(&row, "server_id = ? AND target = ?", a.ID, "zs-he-cm")
	if row.Loss != 100 {
		t.Fatalf("loss stored as %v, want percent", row.Loss)
	}
	p.ingestProbe(a.ID, &proto.ProbeResult{TS: now + 300, Kind: "backhaul", Samples: append([]proto.ProbeSample(nil), good...)})
	p.St.DB.First(&sv, a.ID)
	if sv.Blocked {
		t.Fatal("not recovered")
	}
	if bh := p.backhaulAvg(a.ID); bh != 40 {
		t.Fatalf("backhaul avg %v", bh)
	}
}

func TestBotReply(t *testing.T) {
	p := newTestPanel(t)
	addNode(t, p, "HK-01", "HK", "1.1.1.1", true, false)
	if r := p.BotReply("/status@mybot"); r == "" {
		t.Fatal("empty status")
	}
	if r := p.BotReply("/vps hk"); r == "" || r == "未找到 hk" {
		t.Fatal(r)
	}
	if p.BotReply("hello") != "" {
		t.Fatal("non-command answered")
	}
}

func TestZstaticSnapshot(t *testing.T) {
	var z zstaticNodes
	if err := json.Unmarshal(zstaticSnapshot, &z); err != nil || len(z.ProvinceNodes) < 30 {
		t.Fatalf("snapshot: %v %d", err, len(z.ProvinceNodes))
	}
	id, host, port := zstaticID("he-cm-v4.zstaticcdn.com:80")
	if id != "zs-he-cm" || host != "he-cm-v4.zstaticcdn.com" || port != 80 {
		t.Fatal(id, host, port)
	}
}

func TestAlertEngineRuleCacheAndInvalidation(t *testing.T) {
	p := newTestPanel(t)
	e := NewAlertEngine(p)
	p.Alert = e

	// First lookup populates cache; second lookup serves from cache.
	rs1 := e.rules("cpu")
	if len(rs1) == 0 {
		t.Fatal("expected default cpu rule")
	}
	e.mu.Lock()
	cached := e.ruleCache != nil
	e.mu.Unlock()
	if !cached {
		t.Fatal("ruleCache was not populated")
	}

	// Updating a rule in DB must invalidate cache immediately.
	p.St.DB.Model(&store.AlertRule{}).Where("kind = ?", "cpu").Update("threshold", 77)
	rs2 := e.rules("cpu")
	if len(rs2) == 0 || rs2[0].Threshold != 77 {
		t.Fatalf("stale cache after DB update: got %+v", rs2)
	}
}

func TestAlertOverviewCountsBeyondLimit(t *testing.T) {
	p := newTestPanel(t)
	s1 := addNode(t, p, "US-1", "US", "1.1.1.1", true, false)
	s2 := addNode(t, p, "US-2", "US", "2.2.2.2", true, false)
	base := time.Now().Add(-time.Hour)
	// Create 3 firing alerts (1 critical on s1, 2 warnings: one on s1, one on s2)
	// followed by 6 newer info notifications that push the firing alerts past limit=6.
	p.St.DB.Create(&store.AlertEvent{ServerID: s1.ID, Kind: "offline", Key: "k1", Severity: "critical", Status: "firing", Text: "c1", StartedAt: base})
	p.St.DB.Create(&store.AlertEvent{ServerID: s1.ID, Kind: "backhaul_latency", Key: "k2", Severity: "warning", Status: "firing", Text: "w1", StartedAt: base.Add(time.Minute)})
	p.St.DB.Create(&store.AlertEvent{ServerID: s2.ID, Kind: "backhaul_latency", Key: "k3", Severity: "warning", Status: "firing", Text: "w2", StartedAt: base.Add(2 * time.Minute)})
	for i := 0; i < 6; i++ {
		p.St.DB.Create(&store.AlertEvent{ServerID: s2.ID, Kind: "sub_pull", Key: "info", Severity: "info", Status: "info", Text: "info", StartedAt: base.Add(time.Duration(10+i) * time.Minute)})
	}

	sum := p.AlertOverview(6)
	if sum.Firing != 3 || sum.Critical != 1 || sum.Warning != 2 {
		t.Fatalf("counts = firing:%d critical:%d warning:%d, want 3/1/2", sum.Firing, sum.Critical, sum.Warning)
	}
	if sum.FiringByServer[s1.ID] != 2 || sum.FiringByServer[s2.ID] != 1 {
		t.Fatalf("firing_by_server = %+v", sum.FiringByServer)
	}
	if len(sum.Recent) != 6 {
		t.Fatalf("recent len = %d, want 6", len(sum.Recent))
	}
}

func TestBackhaulByCarrier(t *testing.T) {
	p := newTestPanel(t)
	s1 := addNode(t, p, "US-1", "US", "1.1.1.1", true, false)
	// Ensure targets exist with known carriers.
	p.St.DB.Save(&store.ProbeTarget{ID: "ct-1", Source: "custom", Carrier: "telecom", Name: "CT1", Type: "tcp", Host: "1.1.1.1", Port: 80, Enabled: true})
	p.St.DB.Save(&store.ProbeTarget{ID: "ct-2", Source: "custom", Carrier: "telecom", Name: "CT2", Type: "tcp", Host: "1.1.1.2", Port: 80, Enabled: true})
	p.St.DB.Save(&store.ProbeTarget{ID: "cu-1", Source: "custom", Carrier: "unicom", Name: "CU1", Type: "tcp", Host: "2.2.2.2", Port: 80, Enabled: true})
	p.St.DB.Save(&store.ProbeTarget{ID: "cm-1", Source: "custom", Carrier: "mobile", Name: "CM1", Type: "tcp", Host: "3.3.3.3", Port: 80, Enabled: true})

	now := time.Now().Unix()
	p.ingestProbe(s1.ID, &proto.ProbeResult{
		TS:   now,
		Kind: "backhaul",
		Samples: []proto.ProbeSample{
			{Target: "ct-1", Avg: 140, Jitter: 2, Loss: 0},
			{Target: "ct-2", Avg: 160, Jitter: 4, Loss: 0.1}, // 10%
			{Target: "cu-1", Avg: -1, Jitter: 0, Loss: 1},    // 100% timeout
			{Target: "cm-1", Avg: 185, Jitter: 5, Loss: 0},
		},
	})

	all := p.BackhaulByCarrier()
	m := all[s1.ID]
	if m["telecom"].Avg != 150 || m["telecom"].Loss != 5 || m["telecom"].Jitter != 3 {
		t.Fatalf("telecom = %+v", m["telecom"])
	}
	if m["unicom"].Avg != -1 || m["unicom"].Loss != 100 {
		t.Fatalf("unicom = %+v", m["unicom"])
	}
	if m["mobile"].Avg != 185 || m["mobile"].Loss != 0 {
		t.Fatalf("mobile = %+v", m["mobile"])
	}
}
