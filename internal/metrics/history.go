package metrics

import "sort"

type historyBucket struct {
	ts        int64
	n         int
	cpu       float64
	memUsed   uint64
	memTotal  uint64
	diskUsed  uint64
	diskTotal uint64
	load1     float64
	load5     float64
	load15    float64
	netRX     float64
	netTX     float64
}

func (b *historyBucket) add(s Sample) {
	b.n++
	b.cpu += s.CPU
	b.memUsed += s.MemUsedKB
	b.memTotal += s.MemTotalKB
	b.diskUsed += s.DiskUsedKB
	b.diskTotal += s.DiskTotalKB
	b.load1 += s.Load1
	b.load5 += s.Load5
	b.load15 += s.Load15
	b.netRX += s.NetRX
	b.netTX += s.NetTX
}

func (b *historyBucket) point() Point {
	n := uint64(b.n)
	out := Point{
		TS: b.ts, CPU: b.cpu / float64(b.n),
		MemUsedKB: b.memUsed / n, MemTotalKB: b.memTotal / n,
		DiskUsedKB: b.diskUsed / n, DiskTotalKB: b.diskTotal / n,
		Load1: b.load1 / float64(b.n), Load5: b.load5 / float64(b.n),
		Load15: b.load15 / float64(b.n), NetRX: b.netRX / float64(b.n),
		NetTX: b.netTX / float64(b.n),
	}
	out.MemPct = pct(out.MemUsedKB, out.MemTotalKB)
	out.DiskPct = pct(out.DiskUsedKB, out.DiskTotalKB)
	return out
}

func historyPoints(buckets map[int64]*historyBucket) []Point {
	out := make([]Point, 0, len(buckets))
	for _, b := range buckets {
		out = append(out, b.point())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TS < out[j].TS })
	return out
}
