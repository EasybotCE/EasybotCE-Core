package runtime

import (
	"context"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/mem"
	gnet "github.com/shirou/gopsutil/v4/net"
)

// A missing value is different from an idle host. Keep partial samples.
type HostSample struct {
	At     time.Time `json:"at"`
	CPU    *float64  `json:"cpu"`
	Memory *Usage    `json:"memory"`
	Disk   *Usage    `json:"disk"`
	RX     *float64  `json:"rx"`
	TX     *float64  `json:"tx"`
}
type Usage struct {
	Used  uint64 `json:"used"`
	Total uint64 `json:"total"`
}

type HostMonitor struct {
	mu      sync.RWMutex
	samples []HostSample
}

func (h *HostMonitor) Snapshot() []HostSample {
	if h == nil {
		return nil
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return append([]HostSample(nil), h.samples...)
}

func (h *HostMonitor) Run(ctx context.Context, path string) {
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	var prev gnet.IOCountersStat
	var last time.Time
	for {
		s := HostSample{At: time.Now()}
		if v, err := cpu.PercentWithContext(ctx, 200*time.Millisecond, false); err == nil && len(v) > 0 {
			s.CPU = &v[0]
		}
		if v, err := mem.VirtualMemoryWithContext(ctx); err == nil {
			s.Memory = &Usage{v.Used, v.Total}
		}
		if v, err := disk.UsageWithContext(ctx, path); err == nil {
			s.Disk = &Usage{v.Used, v.Total}
		}
		if v, err := gnet.IOCountersWithContext(ctx, false); err == nil && len(v) > 0 {
			n := v[0]
			if seconds := s.At.Sub(last).Seconds(); !last.IsZero() && seconds > 0 && n.BytesRecv >= prev.BytesRecv && n.BytesSent >= prev.BytesSent {
				rx, tx := float64(n.BytesRecv-prev.BytesRecv)/seconds, float64(n.BytesSent-prev.BytesSent)/seconds
				s.RX, s.TX = &rx, &tx
			}
			prev, last = n, s.At
		}
		h.mu.Lock()
		h.samples = append(h.samples, s)
		if len(h.samples) > 41 {
			h.samples = h.samples[1:]
		}
		h.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
