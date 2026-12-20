package collector

import (
	"context"
	"net"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"
	gnet "github.com/shirou/gopsutil/v4/net"

	"github.com/pulsegrid/pulsegrid/internal/store"
	"github.com/pulsegrid/pulsegrid/internal/version"
)

// SystemCollector gathers cross-platform host metrics with delta rate tracking.
type SystemCollector struct {
	mu           sync.Mutex
	prevAt       time.Time
	prevNetRx    uint64
	prevNetTx    uint64
	prevDiskRead uint64
	prevDiskWr   uint64
	hasPrev      bool
}

// NewSystemCollector initializes the collector and primes CPU & I/O baselines.
func NewSystemCollector() *SystemCollector {
	c := &SystemCollector{}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	// Prime CPU percent delta and initial counters
	_, _ = cpu.PercentWithContext(ctx, 0, false)
	rx, tx := readNetTotals(ctx)
	dr, dw := readDiskIOTotals(ctx)
	c.prevAt = time.Now()
	c.prevNetRx = rx
	c.prevNetTx = tx
	c.prevDiskRead = dr
	c.prevDiskWr = dw
	c.hasPrev = true
	return c
}

// CollectMeta gathers host hardware/OS identification metadata.
func (c *SystemCollector) CollectMeta(ctx context.Context) *store.HostMetaUpdate {
	meta := &store.HostMetaUpdate{
		OS:           runtime.GOOS,
		Arch:         runtime.GOARCH,
		CPUCores:     runtime.NumCPU(),
		AgentVersion: version.Version,
		IPAddrs:      localIPv4Addrs(),
	}

	if info, err := host.InfoWithContext(ctx); err == nil && info != nil {
		meta.Hostname = info.Hostname
		if info.Platform != "" {
			if info.PlatformVersion != "" {
				meta.Platform = strings.TrimSpace(info.Platform + " " + info.PlatformVersion)
			} else {
				meta.Platform = info.Platform
			}
		}
		meta.Kernel = info.KernelVersion
	}
	if cpuInfos, err := cpu.InfoWithContext(ctx); err == nil && len(cpuInfos) > 0 {
		meta.CPUModel = strings.TrimSpace(cpuInfos[0].ModelName)
	}
	if vm, err := mem.VirtualMemoryWithContext(ctx); err == nil && vm != nil {
		meta.MemTotalBytes = vm.Total
	}
	_, diskTotal, _ := readDiskUsage(ctx)
	meta.DiskTotalBytes = diskTotal
	return meta
}

// CollectSample gathers one point-in-time host metric snapshot.
func (c *SystemCollector) CollectSample(ctx context.Context) store.HostMetricPoint {
	now := time.Now()
	pt := store.HostMetricPoint{
		TS: now.Unix(),
	}

	if pcts, err := cpu.PercentWithContext(ctx, 0, false); err == nil && len(pcts) > 0 {
		pt.CPUPct = pcts[0]
	}

	if vm, err := mem.VirtualMemoryWithContext(ctx); err == nil && vm != nil {
		pt.MemPct = vm.UsedPercent
		pt.MemUsedBytes = vm.Used
		pt.MemTotalBytes = vm.Total
	}
	if sw, err := mem.SwapMemoryWithContext(ctx); err == nil && sw != nil {
		pt.SwapPct = sw.UsedPercent
	}

	diskUsed, diskTotal, diskPct := readDiskUsage(ctx)
	pt.DiskUsedBytes = diskUsed
	pt.DiskTotalBytes = diskTotal
	pt.DiskPct = diskPct

	if avg, err := load.AvgWithContext(ctx); err == nil && avg != nil {
		pt.Load1 = avg.Load1
		pt.Load5 = avg.Load5
		pt.Load15 = avg.Load15
	}
	if misc, err := load.MiscWithContext(ctx); err == nil && misc != nil {
		pt.ProcsTotal = misc.ProcsTotal
		pt.ProcsRunning = misc.ProcsRunning
	}
	if info, err := host.InfoWithContext(ctx); err == nil && info != nil {
		pt.UptimeSec = info.Uptime
		if pt.ProcsTotal == 0 && info.Procs > 0 {
			pt.ProcsTotal = int(info.Procs)
		}
	}

	rx, tx := readNetTotals(ctx)
	dr, dw := readDiskIOTotals(ctx)

	c.mu.Lock()
	if c.hasPrev {
		elapsed := now.Sub(c.prevAt).Seconds()
		if elapsed >= 0.5 {
			if rx >= c.prevNetRx {
				pt.NetRxBPS = float64(rx-c.prevNetRx) / elapsed
			}
			if tx >= c.prevNetTx {
				pt.NetTxBPS = float64(tx-c.prevNetTx) / elapsed
			}
			if dr >= c.prevDiskRead {
				pt.DiskReadBPS = float64(dr-c.prevDiskRead) / elapsed
			}
			if dw >= c.prevDiskWr {
				pt.DiskWriteBPS = float64(dw-c.prevDiskWr) / elapsed
			}
		}
	}
	c.prevAt = now
	c.prevNetRx = rx
	c.prevNetTx = tx
	c.prevDiskRead = dr
	c.prevDiskWr = dw
	c.hasPrev = true
	c.mu.Unlock()

	return pt
}

func readDiskUsage(ctx context.Context) (used, total uint64, pct float64) {
	parts, err := disk.PartitionsWithContext(ctx, false)
	if err != nil || len(parts) == 0 {
		fallback := "/"
		if runtime.GOOS == "windows" {
			fallback = "C:\\"
		}
		if u, err := disk.UsageWithContext(ctx, fallback); err == nil && u != nil {
			return u.Used, u.Total, u.UsedPercent
		}
		return 0, 0, 0
	}

	seenDev := make(map[string]struct{}, len(parts))
	for _, p := range parts {
		if shouldSkipPartition(p) {
			continue
		}
		if p.Device != "" {
			if _, ok := seenDev[p.Device]; ok {
				continue
			}
			seenDev[p.Device] = struct{}{}
		}
		u, err := disk.UsageWithContext(ctx, p.Mountpoint)
		if err != nil || u == nil || u.Total == 0 {
			continue
		}
		used += u.Used
		total += u.Total
	}
	if total == 0 {
		fallback := "/"
		if runtime.GOOS == "windows" {
			fallback = "C:\\"
		}
		if u, err := disk.UsageWithContext(ctx, fallback); err == nil && u != nil && u.Total > 0 {
			return u.Used, u.Total, u.UsedPercent
		}
		return 0, 0, 0
	}
	return used, total, (float64(used) / float64(total)) * 100.0
}

func shouldSkipPartition(p disk.PartitionStat) bool {
	fs := strings.ToLower(p.Fstype)
	switch fs {
	case "tmpfs", "devtmpfs", "overlay", "squashfs", "proc", "sysfs", "cgroup", "cgroup2",
		"nsfs", "autofs", "ramfs", "mqueue", "hugetlbfs", "debugfs", "tracefs", "fusectl", "pstore", "efivarfs":
		return true
	}
	mp := p.Mountpoint
	skipPrefixes := []string{"/var/lib/docker/", "/var/lib/containerd/", "/var/lib/kubelet/", "/run/", "/snap/", "/proc/", "/sys/", "/dev/"}
	for _, pref := range skipPrefixes {
		if strings.HasPrefix(mp, pref) {
			return true
		}
	}
	return false
}

func readNetTotals(ctx context.Context) (rx, tx uint64) {
	counters, err := gnet.IOCountersWithContext(ctx, true)
	if err != nil {
		return 0, 0
	}
	for _, c := range counters {
		name := strings.ToLower(c.Name)
		if isVirtualNetIface(name) {
			continue
		}
		rx += c.BytesRecv
		tx += c.BytesSent
	}
	return rx, tx
}

func isVirtualNetIface(name string) bool {
	if name == "lo" || strings.HasPrefix(name, "loopback") {
		return true
	}
	skipPrefixes := []string{
		"veth", "docker", "br-", "cni", "flannel", "cali", "kube", "virbr", "tun", "tap", "wg", "tailscale",
	}
	for _, pref := range skipPrefixes {
		if strings.HasPrefix(name, pref) {
			return true
		}
	}
	return false
}

func readDiskIOTotals(ctx context.Context) (readBytes, writeBytes uint64) {
	counters, err := disk.IOCountersWithContext(ctx)
	if err != nil {
		return 0, 0
	}
	for name, c := range counters {
		lower := strings.ToLower(name)
		if strings.HasPrefix(lower, "loop") || strings.HasPrefix(lower, "ram") || strings.HasPrefix(lower, "dm-") {
			continue
		}
		// Skip Linux partition entries like sda1, nvme0n1p1 when whole-disk entries exist
		if runtime.GOOS == "linux" && isLinuxPartitionName(lower) {
			continue
		}
		readBytes += c.ReadBytes
		writeBytes += c.WriteBytes
	}
	return readBytes, writeBytes
}

func isLinuxPartitionName(name string) bool {
	if strings.HasPrefix(name, "nvme") || strings.HasPrefix(name, "mmcblk") {
		idx := strings.LastIndexByte(name, 'p')
		if idx > 0 && idx < len(name)-1 {
			for i := idx + 1; i < len(name); i++ {
				if name[i] < '0' || name[i] > '9' {
					return false
				}
			}
			return true
		}
		return false
	}
	if strings.HasPrefix(name, "sd") || strings.HasPrefix(name, "vd") || strings.HasPrefix(name, "xvd") || strings.HasPrefix(name, "hd") {
		last := name[len(name)-1]
		return last >= '0' && last <= '9'
	}
	return false
}

func localIPv4Addrs() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var ips []string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if isVirtualNetIface(strings.ToLower(iface.Name)) {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok || ipNet.IP == nil {
				continue
			}
			v4 := ipNet.IP.To4()
			if v4 == nil || v4.IsLoopback() || v4.IsLinkLocalUnicast() {
				continue
			}
			ips = append(ips, v4.String())
			if len(ips) >= 4 {
				return ips
			}
		}
	}
	return ips
}
