package service

import (
	"math"
	"time"

	"vpspanel/internal/panel/store"
)

// ServerSparkline holds compact 6h trend buckets and 24h hourly availability
// heartbeats for one server on the overview dashboard.
type ServerSparkline struct {
	Lat       []float64 `json:"lat"`        // 24 buckets (15m each over 6h); -1 = no data/timeout
	Loss      []float64 `json:"loss"`       // 24 buckets (avg packet loss % over 15m); -1 = no data
	Net       []float64 `json:"net"`        // 24 buckets (avg net_in+net_out bytes/s over 15m); -1 = no data
	Beats     []int     `json:"beats"`      // 24 hourly buckets over 24h: -1=before created, 0=offline, 1=ok, 2=degraded, 3=down
	UptimePct float64   `json:"uptime_pct"` // 0..100 over tracked hours, -1 when no tracked hours
}

// OverviewSparklinesResult is the response payload for GET /api/overview/sparklines.
type OverviewSparklinesResult struct {
	TS        int64                    `json:"ts"`
	WindowSec int64                    `json:"window_sec"`
	StepSec   int64                    `json:"step_sec"`
	HourStart int64                    `json:"hour_start"` // unix ts of beats[0]
	Servers   map[uint]ServerSparkline `json:"servers"`
}

const (
	sparkBuckets = 24
	sparkStepSec = int64(900) // 15m -> 24 * 15m = 6h
	beatHours    = 24
)

// OverviewSparklines aggregates 6h latency/bandwidth sparklines and 24h hourly
// availability heartbeats for all servers in a small fixed number of SQL queries.
func (p *Panel) OverviewSparklines() OverviewSparklinesResult {
	p.FlushTelemetry()
	now := time.Now().Unix()
	curStep := now / sparkStepSec
	firstStep := curStep - (sparkBuckets - 1)
	start6h := firstStep * sparkStepSec

	curHour := now / 3600
	firstHour := curHour - (beatHours - 1)
	start24h := firstHour * 3600

	var svs []store.Server
	p.St.R().Select("id, status, created_at").Find(&svs)

	res := OverviewSparklinesResult{
		TS:        now,
		WindowSec: sparkBuckets * sparkStepSec,
		StepSec:   sparkStepSec,
		HourStart: start24h,
		Servers:   make(map[uint]ServerSparkline, len(svs)),
	}
	if len(svs) == 0 {
		return res
	}

	createdHour := make(map[uint]int64, len(svs))
	for _, sv := range svs {
		lat := make([]float64, sparkBuckets)
		loss := make([]float64, sparkBuckets)
		net := make([]float64, sparkBuckets)
		beats := make([]int, beatHours)
		for i := 0; i < sparkBuckets; i++ {
			lat[i] = -1
			loss[i] = -1
			net[i] = -1
		}
		ch := sv.CreatedAt.Unix() / 3600
		createdHour[sv.ID] = ch
		for i := 0; i < beatHours; i++ {
			h := firstHour + int64(i)
			if ch > 0 && h < ch {
				beats[i] = -1
			} else {
				beats[i] = 0
			}
		}
		res.Servers[sv.ID] = ServerSparkline{
			Lat:       lat,
			Loss:      loss,
			Net:       net,
			Beats:     beats,
			UptimePct: -1,
		}
	}

	db := p.St.R()

	// 1. 6h backhaul probe sparklines (15m buckets).
	var probe6h []struct {
		ServerID uint
		Bucket   int64
		AvgLat   float64
		AvgLoss  float64
	}
	db.Raw(`SELECT server_id, (ts / ?) AS bucket,
		COALESCE(AVG(CASE WHEN loss < 100 AND avg > 0 THEN avg END), -1) AS avg_lat,
		AVG(loss) AS avg_loss
		FROM probe_results
		WHERE kind = 'backhaul' AND ts >= ?
		GROUP BY server_id, bucket`, sparkStepSec, start6h).Scan(&probe6h)
	for _, r := range probe6h {
		sp, ok := res.Servers[r.ServerID]
		if !ok {
			continue
		}
		idx := int(r.Bucket - firstStep)
		if idx < 0 || idx >= sparkBuckets {
			continue
		}
		if r.AvgLat > 0 {
			sp.Lat[idx] = math.Round(r.AvgLat*10) / 10
		} else {
			sp.Lat[idx] = -1
		}
		sp.Loss[idx] = math.Round(r.AvgLoss*10) / 10
		res.Servers[r.ServerID] = sp
	}

	// 2. 6h bandwidth sparklines (15m buckets from metrics_raw).
	var net6h []struct {
		ServerID uint
		Bucket   int64
		AvgNet   float64
	}
	db.Raw(`SELECT server_id, (ts / ?) AS bucket, AVG(net_in + net_out) AS avg_net
		FROM metrics_raw
		WHERE ts >= ?
		GROUP BY server_id, bucket`, sparkStepSec, start6h).Scan(&net6h)
	for _, r := range net6h {
		sp, ok := res.Servers[r.ServerID]
		if !ok {
			continue
		}
		idx := int(r.Bucket - firstStep)
		if idx < 0 || idx >= sparkBuckets {
			continue
		}
		sp.Net[idx] = math.Round(r.AvgNet)
		res.Servers[r.ServerID] = sp
	}

	// 3. 24h online presence from metrics_1m + metrics_raw (so unrolled recent hours are covered).
	hasMetric := map[uint]map[int64]bool{}
	markMetric := func(sid uint, h int64) {
		if hasMetric[sid] == nil {
			hasMetric[sid] = map[int64]bool{}
		}
		hasMetric[sid][h] = true
	}
	var mHours []struct {
		ServerID uint
		Hour     int64
	}
	db.Raw(`SELECT server_id, (ts / 3600) AS hour FROM metrics_1m WHERE ts >= ? GROUP BY server_id, hour`, start24h).Scan(&mHours)
	for _, r := range mHours {
		markMetric(r.ServerID, r.Hour)
	}
	mHours = nil
	db.Raw(`SELECT server_id, (ts / 3600) AS hour FROM metrics_raw WHERE ts >= ? GROUP BY server_id, hour`, start24h).Scan(&mHours)
	for _, r := range mHours {
		markMetric(r.ServerID, r.Hour)
	}

	// 4. 24h backhaul health per hour.
	type probeHourStat struct {
		avgLat  float64
		avgLoss float64
	}
	probe24 := map[uint]map[int64]probeHourStat{}
	var pHours []struct {
		ServerID uint
		Hour     int64
		AvgLat   float64
		AvgLoss  float64
	}
	db.Raw(`SELECT server_id, (ts / 3600) AS hour,
		COALESCE(AVG(CASE WHEN loss < 100 AND avg > 0 THEN avg END), -1) AS avg_lat,
		AVG(loss) AS avg_loss
		FROM probe_results
		WHERE kind = 'backhaul' AND ts >= ?
		GROUP BY server_id, hour`, start24h).Scan(&pHours)
	for _, r := range pHours {
		if probe24[r.ServerID] == nil {
			probe24[r.ServerID] = map[int64]probeHourStat{}
		}
		probe24[r.ServerID][r.Hour] = probeHourStat{avgLat: r.AvgLat, avgLoss: r.AvgLoss}
	}

	// Combine presence + probe quality into 24 hourly heartbeats and 24h availability %.
	for _, sv := range svs {
		sp := res.Servers[sv.ID]
		// If a server has data earlier than CreatedAt (e.g. seeded/migrated), mark those hours tracked too.
		onlineNow := p.Hub != nil && p.Hub.Online(sv.ID)
		tracked, up := 0, 0
		for i := 0; i < beatHours; i++ {
			h := firstHour + int64(i)
			seen := hasMetric[sv.ID][h] || (i == beatHours-1 && onlineNow)
			ps, hasProbe := probe24[sv.ID][h]
			if seen || hasProbe {
				if hasProbe && (ps.avgLoss >= 50 || ps.avgLat < 0) {
					sp.Beats[i] = 3
				} else if hasProbe && (ps.avgLoss >= 5 || ps.avgLat >= 250) {
					sp.Beats[i] = 2
				} else {
					sp.Beats[i] = 1
				}
			}
			if sp.Beats[i] >= 0 {
				tracked++
				if sp.Beats[i] >= 1 {
					up++
				}
			}
		}
		if tracked > 0 {
			sp.UptimePct = math.Round(float64(up)/float64(tracked)*1000) / 10
		}
		res.Servers[sv.ID] = sp
	}

	return res
}
