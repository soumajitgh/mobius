package monitoring

// rates turns two counter reads of one container into a sample. It returns a
// cold sample when there is no usable previous read: the first sample after
// start, a restart that reset the counters, or out-of-order reads.
func rates(rt Runtime, cur Counters, prev *Counters, cpuLimit float64) Sandbox {
	s := Sandbox{
		ProjectID: rt.ProjectID, SessionID: rt.SessionID, ContainerID: rt.ContainerID, Status: rt.Status,
		MemUsed: cur.MemUsed, MemLimit: cur.MemLimit, PIDs: cur.PIDs, PIDLimit: cur.PIDLimit,
		CPULimit: cpuLimit,
	}
	if s.CPULimit <= 0 {
		s.CPULimit = float64(cur.OnlineCPUs)
	}
	if prev == nil || cur.CPUNanos < prev.CPUNanos {
		return s
	}
	elapsed := cur.Read.Sub(prev.Read).Seconds()
	if elapsed <= 0 {
		return s
	}
	s.Warm = true
	s.Cores = float64(cur.CPUNanos-prev.CPUNanos) / 1e9 / elapsed
	if s.CPULimit > 0 {
		s.CPU = clampPercent(100 * s.Cores / s.CPULimit)
	}
	rate := func(now, before uint64) float64 {
		if now < before {
			return 0
		}
		return float64(now-before) / elapsed
	}
	s.NetRx, s.NetTx = rate(cur.NetRx, prev.NetRx), rate(cur.NetTx, prev.NetTx)
	s.DiskRead, s.DiskWrite = rate(cur.DiskRead, prev.DiskRead), rate(cur.DiskWrite, prev.DiskWrite)
	return s
}
