package monitoring

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"elka-desktop/backend/internal/services/ssh"
	xssh "golang.org/x/crypto/ssh"
)

const monitorMarker = "@monitor-frame@"

// monitorCollectorCommandTemplate reads /proc directly in one awk process per tick plus a single df. That
// keeps the remote cost to a few shell forks per second instead of spawning top/vmstat/iostat each
// time, which matters on small servers.
const monitorCollectorCommandTemplate = `while :; do
printf '%s\n' '` + monitorMarker + `'
awk '
FILENAME ~ /\/proc\/stat$/ {
    if ($1 == "cpu") {
        total = 0
        for (i = 2; i <= 9 && i <= NF; i++) total += $i
        busy = total - $5 - $6
        print "cpu", total, busy, $6, $4, $7, $8, $9
        next
    }
    if ($1 ~ /^cpu[0-9]+$/) {
        total = 0
        for (i = 2; i <= 9 && i <= NF; i++) total += $i
        busy = total - $5 - $6
        print "core", $1, total, busy, $6
        next
    }
}
FILENAME ~ /\/proc\/loadavg$/ { print "load", $1, $2, $3, $4 }
FILENAME ~ /\/proc\/uptime$/ { print "uptime", $1 }
FILENAME ~ /\/proc\/meminfo$/ {
    if ($1 == "MemTotal:") print "memtotal", $2
    if ($1 == "MemAvailable:") print "memavail", $2
    if ($1 == "SwapTotal:") print "swaptotal", $2
    if ($1 == "SwapFree:") print "swapfree", $2
    if ($1 == "Dirty:") print "memdirty", $2
    if ($1 == "Writeback:") print "memwriteback", $2
    if ($1 == "Cached:") print "memcached", $2
    if ($1 == "Buffers:") print "membuffers", $2
    if ($1 == "Slab:") print "memslab", $2
    if ($1 == "PageTables:") print "mempagetables", $2
}
FILENAME ~ /\/proc\/net\/dev$/ {
    if ($0 ~ /:/) {
        split($0, a, ":")
        iface = a[1]
        gsub(/^[ \t]+|[ \t]+$/, "", iface)
        split(a[2], fields)
        if (iface != "lo" && fields[1] != "") print "net", iface, fields[1], fields[9], fields[3], fields[4], fields[11], fields[12]
    }
}
FILENAME ~ /\/proc\/diskstats$/ {
    if ($3 ~ /^(sd[a-z]+|vd[a-z]+|xvd[a-z]+|hd[a-z]+|nvme[0-9]+n[0-9]+|mmcblk[0-9]+)$/) {
        print "diskio", $3, $4, $6, $7, $8, $10, $11, $13, $12
    }
}
FILENAME ~ /\/proc\/sys\/fs\/file-nr$/ { print "openfiles", $1 }
FILENAME ~ /\/proc\/net\/sockstat$/ { if ($1 == "TCP:") print "tcpconns", $3 }
FILENAME ~ /\/proc\/sys\/kernel\/random\/entropy_avail$/ { print "entropy", $1 }
' /proc/stat /proc/loadavg /proc/uptime /proc/meminfo /proc/net/dev /proc/diskstats /proc/sys/fs/file-nr /proc/net/sockstat /proc/sys/kernel/random/entropy_avail
awk '
FILENAME ~ /\/proc\/pressure\/(cpu|memory|io)$/ {
    resource = FILENAME
    sub(/^.*\//, "", resource)
    for (i = 2; i <= NF; i++) {
        split($i, kv, "=")
        if (kv[1] == "avg10") {
            if ($1 == "some") print "psi", resource, kv[2]
            if ($1 == "full") print "psifull", resource, kv[2]
        }
    }
}' /proc/pressure/* 2>/dev/null
awk '
/^TcpExt:/ || /^Tcp:/ {
    key = $1
    if (!(key in seen)) {
        seen[key] = 1
        print "netheader", $0
    } else {
        print "netvalues", $0
    }
}' /proc/net/netstat /proc/net/snmp
ps -eo stat= 2>/dev/null | awk '{ if ($1 ~ /^Z/) z++; else if ($1 ~ /^D/) d++ } END { print "proczombie", z+0; print "procdstate", d+0 }'
df -P -k 2>/dev/null | awk 'NR > 1 {
    pct = $5
    gsub(/%/, "", pct)
    mount = $6
    for (i = 7; i <= NF; i++) mount = mount " " $i
    if (mount != "" && pct != "") print "disk", pct, $2, $3, mount
}'
df -P -i 2>/dev/null | awk 'NR > 1 {
    pct = $5
    gsub(/%/, "", pct)
    mount = $6
    for (i = 7; i <= NF; i++) mount = mount " " $i
    if (mount != "" && pct != "") print "inode", pct, $3, $2, mount
}'
who 2>/dev/null | awk '{ print "user", $0 }'
sleep __INTERVAL__
done`

// buildCollectorCommand substitutes the requested sampling interval into the persistent remote
// collector loop. The interval is a clamped integer so it never becomes shell input.
func buildCollectorCommand(intervalSeconds int) string {
	if intervalSeconds < 1 {
		intervalSeconds = 1
	}
	if intervalSeconds > 3600 {
		intervalSeconds = 3600
	}
	return strings.Replace(monitorCollectorCommandTemplate, "__INTERVAL__", strconv.Itoa(intervalSeconds), 1)
}

type CoreSample struct {
	Name   string  `json:"name"`
	CPU    float64 `json:"cpu"`
	IOWait float64 `json:"ioWait"`
}

type InterfaceSample struct {
	Name   string  `json:"name"`
	Rx     float64 `json:"rx"`
	Tx     float64 `json:"tx"`
	Errors float64 `json:"errors,omitempty"`
	Drops  float64 `json:"drops,omitempty"`
}

type DiskSample struct {
	Mount      string  `json:"mount"`
	UsedBytes  float64 `json:"usedBytes"`
	TotalBytes float64 `json:"totalBytes"`
	Percent    float64 `json:"percent"`
}

type InodeSample struct {
	Mount   string  `json:"mount"`
	Used    float64 `json:"used"`
	Total   float64 `json:"total"`
	Percent float64 `json:"percent"`
}

type LoggedUser struct {
	Name    string `json:"name"`
	TTY     string `json:"tty"`
	LoginAt string `json:"loginAt,omitempty"`
	From    string `json:"from,omitempty"`
}

type DiskIOMetric struct {
	Device           string  `json:"device"`
	QueueDepth       float64 `json:"queueDepth"`
	ReadIOPS         float64 `json:"readIops"`
	WriteIOPS        float64 `json:"writeIops"`
	ReadAwaitMs      float64 `json:"readAwaitMs"`
	WriteAwaitMs     float64 `json:"writeAwaitMs"`
	AwaitMs          float64 `json:"awaitMs"`
	Util             float64 `json:"util"`
	ReadBytesPerSec  float64 `json:"readBytesPerSec"`
	WriteBytesPerSec float64 `json:"writeBytesPerSec"`
}

// Sample is one parsed point of the time series. Unknown values keep -1, the same convention the
// existing sidebar metrics use, so the UI can show a dash instead of a plausible zero.
type Sample struct {
	Timestamp                int64             `json:"timestamp"`
	CPU                      float64           `json:"cpu"`
	IOWait                   float64           `json:"ioWait"`
	Load1                    float64           `json:"load1"`
	Load5                    float64           `json:"load5"`
	Load15                   float64           `json:"load15"`
	Memory                   float64           `json:"memory"`
	Swap                     float64           `json:"swap"`
	Disk                     float64           `json:"disk"`
	NetworkIn                float64           `json:"networkIn"`
	NetworkOut               float64           `json:"networkOut"`
	Uptime                   float64           `json:"uptime"`
	ProcessesRunning         float64           `json:"processesRunning"`
	ProcessesTotal           float64           `json:"processesTotal"`
	Cores                    int               `json:"cores"`
	MemTotalBytes            float64           `json:"memTotalBytes"`
	SwapTotalBytes           float64           `json:"swapTotalBytes"`
	NetworkErrors            float64           `json:"networkErrors"`
	NetworkDrops             float64           `json:"networkDrops"`
	OpenFiles                float64           `json:"openFiles"`
	TCPConnections           float64           `json:"tcpConnections"`
	DiskReadBps              float64           `json:"diskReadBps"`
	DiskWriteBps             float64           `json:"diskWriteBps"`
	DiskReadIOPS             float64           `json:"diskReadIops"`
	DiskWriteIOPS            float64           `json:"diskWriteIops"`
	DiskAwaitMax             float64           `json:"diskAwaitMax"`
	DiskAwaitAvg             float64           `json:"diskAwaitAvg"`
	DiskUtil                 float64           `json:"diskUtil"`
	DiskQueueMax             float64           `json:"diskQueueMax"`
	DiskQueueTotal           float64           `json:"diskQueueTotal"`
	CPUSystem                float64           `json:"cpuSystem"`
	CPUSoftIRQ               float64           `json:"cpuSoftIrq"`
	CPUSteal                 float64           `json:"cpuSteal"`
	PSICPU                   float64           `json:"psiCpu"`
	PSIMemory                float64           `json:"psiMemory"`
	PSIIO                    float64           `json:"psiIo"`
	PSIMemoryFull            float64           `json:"psiMemoryFull"`
	PSIIOFull                float64           `json:"psiIoFull"`
	MemDirtyBytes            float64           `json:"memDirtyBytes"`
	MemWritebackBytes        float64           `json:"memWritebackBytes"`
	MemCachedBytes           float64           `json:"memCachedBytes"`
	MemBuffersBytes          float64           `json:"memBuffersBytes"`
	MemSlabBytes             float64           `json:"memSlabBytes"`
	MemPageTablesBytes       float64           `json:"memPageTablesBytes"`
	TCPRetransPerSec         float64           `json:"tcpRetransPerSec"`
	TCPRetransPercent        float64           `json:"tcpRetransPercent"`
	TCPListenOverflowsPerSec float64           `json:"tcpListenOverflowsPerSec"`
	TCPListenDropsPerSec     float64           `json:"tcpListenDropsPerSec"`
	TCPEstablished           float64           `json:"tcpEstablished"`
	EntropyBits              float64           `json:"entropyBits"`
	ZombieProcesses          float64           `json:"zombieProcesses"`
	DStateProcesses          float64           `json:"dStateProcesses"`
	PerCore                  []CoreSample      `json:"perCore,omitempty"`
	Interfaces               []InterfaceSample `json:"interfaces,omitempty"`
	Disks                    []DiskSample      `json:"disks,omitempty"`
	Inodes                   []InodeSample     `json:"inodes,omitempty"`
	DiskIO                   []DiskIOMetric    `json:"diskIo,omitempty"`
	Users                    []LoggedUser      `json:"users,omitempty"`
}

func emptySample() Sample {
	s := Sample{
		CPU: -1, IOWait: -1, Load1: -1, Load5: -1, Load15: -1, Memory: -1, Swap: -1, Disk: -1,
		NetworkIn: -1, NetworkOut: -1, Uptime: -1, ProcessesRunning: -1, ProcessesTotal: -1,
		NetworkErrors: -1, NetworkDrops: -1, OpenFiles: -1, TCPConnections: -1,
		DiskReadBps: -1, DiskWriteBps: -1, DiskReadIOPS: -1, DiskWriteIOPS: -1,
		DiskAwaitMax: -1, DiskAwaitAvg: -1, DiskUtil: -1, DiskQueueMax: -1, DiskQueueTotal: -1,
		CPUSystem: -1, CPUSoftIRQ: -1, CPUSteal: -1,
		PSICPU: -1, PSIMemory: -1, PSIIO: -1, PSIMemoryFull: -1, PSIIOFull: -1,
		MemDirtyBytes: -1, MemWritebackBytes: -1, MemCachedBytes: -1, MemBuffersBytes: -1, MemSlabBytes: -1, MemPageTablesBytes: -1,
		TCPRetransPerSec: -1, TCPRetransPercent: -1, TCPListenOverflowsPerSec: -1, TCPListenDropsPerSec: -1, TCPEstablished: -1,
		EntropyBits: -1, ZombieProcesses: -1, DStateProcesses: -1,
	}
	return s
}

type rawCPU struct {
	name    string
	total   float64
	busy    float64
	ioWait  float64
	system  float64
	irq     float64
	softirq float64
	steal   float64
}

type rawDisk struct {
	mount   string
	blocks  float64
	used    float64
	percent float64
}

type rawInode struct {
	mount   string
	total   float64
	used    float64
	percent float64
}

type rawInterface struct {
	rx, tx        float64
	rxErr, rxDrop float64
	txErr, txDrop float64
}

type rawDiskIO struct {
	device         string
	reads          float64
	sectorsRead    float64
	timeReadMs     float64
	writes         float64
	sectorsWritten float64
	timeWriteMs    float64
	timeIOMs       float64
	inProgress     float64
}

type tcpRawStats struct {
	retransSegs     float64
	outSegs         float64
	currEstab       float64
	listenOverflows float64
	listenDrops     float64
	hasRetrans      bool
	hasOut          bool
	hasCurrEstab    bool
	hasOverflows    bool
	hasDrops        bool
}

type rawSample struct {
	cpu           *rawCPU
	perCore       []rawCPU
	load1         float64
	load5         float64
	load15        float64
	running       float64
	processes     float64
	uptime        float64
	memTotal      float64
	memAvail      float64
	swapTotal     float64
	swapFree      float64
	interfaces    map[string]rawInterface
	disks         []rawDisk
	inodes        []rawInode
	diskIO        []rawDiskIO
	users         []LoggedUser
	psi           map[string]float64
	memDirty      float64
	memWriteback  float64
	memCached     float64
	memBuffers    float64
	memSlab       float64
	memPageTables float64
	entropy       float64
	procZombie    float64
	procDState    float64
	tcpStats      tcpRawStats
	openFiles     float64
	tcpConns      float64

	hasLoad       bool
	hasUptime     bool
	hasMem        bool
	hasMemDetails bool
	hasSwap       bool
	hasNet        bool
	hasOpenFiles  bool
	hasTCP        bool
	hasEntropy    bool
	hasProcStates bool
}

func parseRawSample(lines []string) rawSample {
	raw := rawSample{interfaces: make(map[string]rawInterface), psi: make(map[string]float64)}
	netHeaders := make(map[string][]string)
	for _, line := range lines {
		if strings.HasPrefix(line, "netheader ") {
			fields := strings.Fields(strings.TrimPrefix(line, "netheader "))
			if len(fields) > 0 {
				netHeaders[fields[0]] = fields[1:]
			}
			continue
		}
		if strings.HasPrefix(line, "netvalues ") {
			fields := strings.Fields(strings.TrimPrefix(line, "netvalues "))
			if len(fields) > 0 {
				applyTCPStats(&raw, netHeaders[fields[0]], fields[1:])
			}
			continue
		}
		if strings.HasPrefix(line, "user ") {
			if user, ok := parseLoggedUser(strings.TrimPrefix(line, "user ")); ok {
				raw.users = append(raw.users, user)
			}
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "cpu":
			if len(fields) >= 4 {
				cpu := &rawCPU{name: "cpu", total: parseFloat(fields[1]), busy: parseFloat(fields[2]), ioWait: parseFloat(fields[3])}
				if len(fields) >= 8 {
					cpu.system = parseFloat(fields[4])
					cpu.irq = parseFloat(fields[5])
					cpu.softirq = parseFloat(fields[6])
					cpu.steal = parseFloat(fields[7])
				}
				raw.cpu = cpu
			}
		case "core":
			if len(fields) >= 5 {
				raw.perCore = append(raw.perCore, rawCPU{name: fields[1], total: parseFloat(fields[2]), busy: parseFloat(fields[3]), ioWait: parseFloat(fields[4])})
			}
		case "load":
			if len(fields) >= 5 {
				raw.load1 = parseFloat(fields[1])
				raw.load5 = parseFloat(fields[2])
				raw.load15 = parseFloat(fields[3])
				running, total, ok := strings.Cut(fields[4], "/")
				if ok {
					raw.running = parseFloat(running)
					raw.processes = parseFloat(total)
				}
				raw.hasLoad = true
			}
		case "uptime":
			if len(fields) >= 2 {
				raw.uptime = parseFloat(fields[1])
				raw.hasUptime = true
			}
		case "memtotal":
			raw.memTotal = parseFloat(fieldAt(fields, 1)) * 1024
		case "memavail":
			raw.memAvail = parseFloat(fieldAt(fields, 1)) * 1024
			raw.hasMem = raw.memTotal > 0 && raw.memAvail > 0
		case "swaptotal":
			raw.swapTotal = parseFloat(fieldAt(fields, 1)) * 1024
		case "swapfree":
			raw.swapFree = parseFloat(fieldAt(fields, 1)) * 1024
			raw.hasSwap = raw.swapTotal > 0
		case "memdirty":
			raw.memDirty = parseFloat(fieldAt(fields, 1)) * 1024
			raw.hasMemDetails = true
		case "memwriteback":
			raw.memWriteback = parseFloat(fieldAt(fields, 1)) * 1024
			raw.hasMemDetails = true
		case "memcached":
			raw.memCached = parseFloat(fieldAt(fields, 1)) * 1024
			raw.hasMemDetails = true
		case "membuffers":
			raw.memBuffers = parseFloat(fieldAt(fields, 1)) * 1024
			raw.hasMemDetails = true
		case "memslab":
			raw.memSlab = parseFloat(fieldAt(fields, 1)) * 1024
			raw.hasMemDetails = true
		case "mempagetables":
			raw.memPageTables = parseFloat(fieldAt(fields, 1)) * 1024
			raw.hasMemDetails = true
		case "psi", "psifull":
			if len(fields) >= 3 {
				key := fields[1]
				if fields[0] == "psifull" {
					key += "_full"
				}
				raw.psi[key] = parseFloat(fields[2])
			}
		case "entropy":
			if len(fields) >= 2 {
				raw.entropy = parseFloat(fields[1])
				raw.hasEntropy = true
			}
		case "proczombie":
			if len(fields) >= 2 {
				raw.procZombie = parseFloat(fields[1])
				raw.hasProcStates = true
			}
		case "procdstate":
			if len(fields) >= 2 {
				raw.procDState = parseFloat(fields[1])
				raw.hasProcStates = true
			}
		case "net":
			if len(fields) >= 4 {
				iface := rawInterface{rx: parseFloat(fields[2]), tx: parseFloat(fields[3])}
				if len(fields) >= 8 {
					iface.rxErr = parseFloat(fields[4])
					iface.rxDrop = parseFloat(fields[5])
					iface.txErr = parseFloat(fields[6])
					iface.txDrop = parseFloat(fields[7])
				}
				raw.interfaces[fields[1]] = iface
				raw.hasNet = true
			}
		case "disk":
			if len(fields) >= 5 {
				mount := strings.Join(fields[4:], " ")
				raw.disks = append(raw.disks, rawDisk{
					mount:   mount,
					blocks:  parseFloat(fields[2]),
					used:    parseFloat(fields[3]),
					percent: parseFloat(fields[1]),
				})
			}
		case "inode":
			if len(fields) >= 5 {
				mount := strings.Join(fields[4:], " ")
				raw.inodes = append(raw.inodes, rawInode{
					mount:   mount,
					total:   parseFloat(fields[3]),
					used:    parseFloat(fields[2]),
					percent: parseFloat(fields[1]),
				})
			}
		case "diskio":
			if len(fields) >= 9 {
				device := rawDiskIO{
					device:         fields[1],
					reads:          parseFloat(fields[2]),
					sectorsRead:    parseFloat(fields[3]),
					timeReadMs:     parseFloat(fields[4]),
					writes:         parseFloat(fields[5]),
					sectorsWritten: parseFloat(fields[6]),
					timeWriteMs:    parseFloat(fields[7]),
					timeIOMs:       parseFloat(fields[8]),
				}
				if len(fields) >= 10 {
					device.inProgress = parseFloat(fields[9])
				}
				raw.diskIO = append(raw.diskIO, device)
			}
		case "openfiles":
			if len(fields) >= 2 {
				raw.openFiles = parseFloat(fields[1])
				raw.hasOpenFiles = true
			}
		case "tcpconns":
			if len(fields) >= 2 {
				raw.tcpConns = parseFloat(fields[1])
				raw.hasTCP = true
			}
		}
	}
	return raw
}

// sampleFromRaw converts two raw counter snapshots into rates and percentages.
func applyTCPStats(raw *rawSample, header, values []string) {
	for index, name := range header {
		if index >= len(values) {
			break
		}
		value := parseFloat(values[index])
		switch name {
		case "RetransSegs":
			raw.tcpStats.retransSegs = value
			raw.tcpStats.hasRetrans = true
		case "OutSegs":
			raw.tcpStats.outSegs = value
			raw.tcpStats.hasOut = true
		case "CurrEstab":
			raw.tcpStats.currEstab = value
			raw.tcpStats.hasCurrEstab = true
		case "ListenOverflows":
			raw.tcpStats.listenOverflows = value
			raw.tcpStats.hasOverflows = true
		case "ListenDrops":
			raw.tcpStats.listenDrops = value
			raw.tcpStats.hasDrops = true
		}
	}
}

func parseLoggedUser(line string) (LoggedUser, bool) {
	line = strings.TrimSpace(line)
	if line == "" {
		return LoggedUser{}, false
	}
	var user LoggedUser
	// who prints the remote host in parentheses at the end, for example
	// "gatinam  pts/0  2026-12-25 06:12 (203.0.113.5)".
	if open := strings.LastIndex(line, "("); open >= 0 && strings.HasSuffix(line, ")") {
		user.From = strings.TrimSpace(line[open+1 : len(line)-1])
		line = strings.TrimSpace(line[:open])
	}
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return LoggedUser{}, false
	}
	user.Name = fields[0]
	user.TTY = fields[1]
	if len(fields) > 2 {
		user.LoginAt = strings.Join(fields[2:], " ")
	}
	return user, true
}

func sampleFromRaw(current, previous rawSample, hasPrevious bool) (Sample, bool) {
	if current.cpu == nil {
		return Sample{}, false
	}
	s := emptySample()
	s.Timestamp = time.Now().UnixMilli()
	s.Cores = len(current.perCore)
	if s.Cores == 0 {
		s.Cores = 1
	}
	if hasPrevious && previous.cpu != nil {
		if delta := current.cpu.total - previous.cpu.total; delta > 0 {
			s.CPU = percentage(current.cpu.busy-previous.cpu.busy, delta)
			s.IOWait = percentage(current.cpu.ioWait-previous.cpu.ioWait, delta)
			s.CPUSystem = percentage(nonNegative(current.cpu.system-previous.cpu.system), delta)
			s.CPUSoftIRQ = percentage(nonNegative(current.cpu.softirq-previous.cpu.softirq), delta)
			s.CPUSteal = percentage(nonNegative(current.cpu.steal-previous.cpu.steal), delta)
		} else {
			s.CPU = 0
			s.IOWait = 0
			s.CPUSystem = 0
			s.CPUSoftIRQ = 0
			s.CPUSteal = 0
		}
	} else {
		return Sample{}, false
	}

	if current.hasLoad {
		s.Load1 = current.load1
		s.Load5 = current.load5
		s.Load15 = current.load15
		s.ProcessesRunning = current.running
		s.ProcessesTotal = current.processes
	}
	if current.hasUptime {
		s.Uptime = current.uptime
	}
	if current.hasMem && current.memTotal > 0 {
		s.Memory = percentage(current.memTotal-current.memAvail, current.memTotal)
		s.MemTotalBytes = current.memTotal
	}
	if current.hasSwap && current.swapTotal > 0 {
		s.Swap = percentage(current.swapTotal-current.swapFree, current.swapTotal)
		s.SwapTotalBytes = current.swapTotal
	}
	if current.hasMemDetails {
		s.MemDirtyBytes = current.memDirty
		s.MemWritebackBytes = current.memWriteback
		s.MemCachedBytes = current.memCached
		s.MemBuffersBytes = current.memBuffers
		s.MemSlabBytes = current.memSlab
		s.MemPageTablesBytes = current.memPageTables
	}
	if value, ok := current.psi["cpu"]; ok {
		s.PSICPU = clampPercent(value)
	}
	if value, ok := current.psi["memory"]; ok {
		s.PSIMemory = clampPercent(value)
	}
	if value, ok := current.psi["io"]; ok {
		s.PSIIO = clampPercent(value)
	}
	if value, ok := current.psi["memory_full"]; ok {
		s.PSIMemoryFull = clampPercent(value)
	}
	if value, ok := current.psi["io_full"]; ok {
		s.PSIIOFull = clampPercent(value)
	}
	if current.hasEntropy {
		s.EntropyBits = current.entropy
	}
	if current.hasProcStates {
		s.ZombieProcesses = current.procZombie
		s.DStateProcesses = current.procDState
	}

	s.PerCore = make([]CoreSample, 0, len(current.perCore))
	for index, core := range current.perCore {
		coreCPU := -1.0
		coreIO := -1.0
		if hasPrevious && index < len(previous.perCore) {
			prev := previous.perCore[index]
			if delta := core.total - prev.total; delta > 0 {
				coreCPU = percentage(core.busy-prev.busy, delta)
				coreIO = percentage(core.ioWait-prev.ioWait, delta)
			}
		}
		s.PerCore = append(s.PerCore, CoreSample{Name: core.name, CPU: clampPercent(coreCPU), IOWait: clampPercent(coreIO)})
	}

	if current.hasNet {
		totalIn, totalOut, totalErrors, totalDrops := 0.0, 0.0, 0.0, 0.0
		interfaces := make([]InterfaceSample, 0, len(current.interfaces))
		for name, counters := range current.interfaces {
			rx, tx, errs, drops := -1.0, -1.0, -1.0, -1.0
			if hasPrevious {
				if prev, ok := previous.interfaces[name]; ok && current.hasUptime && previous.hasUptime {
					if seconds := current.uptime - previous.uptime; seconds > 0 {
						rx = nonNegative((counters.rx - prev.rx) / seconds)
						tx = nonNegative((counters.tx - prev.tx) / seconds)
						errs = nonNegative(((counters.rxErr - prev.rxErr) + (counters.txErr - prev.txErr)) / seconds)
						drops = nonNegative(((counters.rxDrop - prev.rxDrop) + (counters.txDrop - prev.txDrop)) / seconds)
						totalIn += rx
						totalOut += tx
						totalErrors += errs
						totalDrops += drops
					}
				}
			}
			interfaces = append(interfaces, InterfaceSample{Name: name, Rx: rx, Tx: tx, Errors: errs, Drops: drops})
		}
		sortInterfaces(interfaces)
		s.Interfaces = interfaces
		if hasPrevious && current.hasUptime && previous.hasUptime && current.uptime > previous.uptime {
			s.NetworkIn = totalIn
			s.NetworkOut = totalOut
			s.NetworkErrors = totalErrors
			s.NetworkDrops = totalDrops
		}
	}

	disks := make([]DiskSample, 0, len(current.disks))
	rootPercent := -1.0
	for _, disk := range current.disks {
		if disk.mount == "" {
			continue
		}
		// Pseudo filesystems like /run or /dev are not interesting in the overview.
		if !strings.HasPrefix(disk.mount, "/") {
			continue
		}
		item := DiskSample{
			Mount:      disk.mount,
			UsedBytes:  disk.used * 1024,
			TotalBytes: disk.blocks * 1024,
			Percent:    clampPercent(disk.percent),
		}
		disks = append(disks, item)
		if disk.mount == "/" {
			rootPercent = item.Percent
		}
	}
	if rootPercent < 0 {
		for _, disk := range disks {
			if rootPercent < 0 || disk.Percent > rootPercent {
				rootPercent = disk.Percent
			}
		}
	}
	s.Disks = disks
	if rootPercent >= 0 {
		s.Disk = rootPercent
	}
	inodes := make([]InodeSample, 0, len(current.inodes))
	for _, inode := range current.inodes {
		if !strings.HasPrefix(inode.mount, "/") {
			continue
		}
		inodes = append(inodes, InodeSample{
			Mount:   inode.mount,
			Used:    inode.used,
			Total:   inode.total,
			Percent: clampPercent(inode.percent),
		})
	}
	s.Inodes = inodes
	s.Users = append([]LoggedUser(nil), current.users...)
	if current.hasOpenFiles {
		s.OpenFiles = current.openFiles
	}
	if current.hasTCP {
		s.TCPConnections = current.tcpConns
	}
	if current.tcpStats.hasCurrEstab {
		s.TCPEstablished = current.tcpStats.currEstab
	}
	if hasPrevious && current.hasUptime && previous.hasUptime {
		if seconds := current.uptime - previous.uptime; seconds > 0 {
			if current.tcpStats.hasRetrans && previous.tcpStats.hasRetrans {
				retrans := nonNegative(current.tcpStats.retransSegs - previous.tcpStats.retransSegs)
				s.TCPRetransPerSec = retrans / seconds
				if current.tcpStats.hasOut && previous.tcpStats.hasOut {
					out := nonNegative(current.tcpStats.outSegs - previous.tcpStats.outSegs)
					if out > 0 {
						s.TCPRetransPercent = clampPercent(retrans / out * 100)
					} else if retrans == 0 {
						s.TCPRetransPercent = 0
					}
				}
			}
			if current.tcpStats.hasOverflows && previous.tcpStats.hasOverflows {
				s.TCPListenOverflowsPerSec = nonNegative(current.tcpStats.listenOverflows-previous.tcpStats.listenOverflows) / seconds
			}
			if current.tcpStats.hasDrops && previous.tcpStats.hasDrops {
				s.TCPListenDropsPerSec = nonNegative(current.tcpStats.listenDrops-previous.tcpStats.listenDrops) / seconds
			}
		}
	}
	if len(current.diskIO) > 0 {
		previousByDevice := make(map[string]rawDiskIO, len(previous.diskIO))
		for _, device := range previous.diskIO {
			previousByDevice[device.device] = device
		}
		seconds := 1.0
		if hasPrevious && current.hasUptime && previous.hasUptime {
			if elapsed := current.uptime - previous.uptime; elapsed > 0 {
				seconds = elapsed
			}
		}
		diskIO := make([]DiskIOMetric, 0, len(current.diskIO))
		totalRead, totalWrite, totalReadBps, totalWriteBps := 0.0, 0.0, 0.0, 0.0
		maxAwait, sumAwait, awaitCount, maxUtil := 0.0, 0.0, 0, 0.0
		maxQueue, totalQueue := 0.0, 0.0
		for _, currentDevice := range current.diskIO {
			previousDevice, ok := previousByDevice[currentDevice.device]
			if !ok {
				continue
			}
			dReads := nonNegative(currentDevice.reads - previousDevice.reads)
			dWrites := nonNegative(currentDevice.writes - previousDevice.writes)
			dSectorsRead := nonNegative(currentDevice.sectorsRead - previousDevice.sectorsRead)
			dSectorsWritten := nonNegative(currentDevice.sectorsWritten - previousDevice.sectorsWritten)
			dReadMs := nonNegative(currentDevice.timeReadMs - previousDevice.timeReadMs)
			dWriteMs := nonNegative(currentDevice.timeWriteMs - previousDevice.timeWriteMs)
			dIOMs := nonNegative(currentDevice.timeIOMs - previousDevice.timeIOMs)
			metric := DiskIOMetric{
				Device:           currentDevice.device,
				QueueDepth:       currentDevice.inProgress,
				ReadIOPS:         dReads / seconds,
				WriteIOPS:        dWrites / seconds,
				ReadBytesPerSec:  dSectorsRead * 512 / seconds,
				WriteBytesPerSec: dSectorsWritten * 512 / seconds,
				Util:             clampPercent(dIOMs / (seconds * 1000) * 100),
			}
			if dReads > 0 {
				metric.ReadAwaitMs = dReadMs / dReads
			}
			if dWrites > 0 {
				metric.WriteAwaitMs = dWriteMs / dWrites
			}
			totalOps := dReads + dWrites
			if totalOps > 0 {
				metric.AwaitMs = (dReadMs + dWriteMs) / totalOps
			}
			diskIO = append(diskIO, metric)
			totalRead += metric.ReadIOPS
			totalWrite += metric.WriteIOPS
			totalReadBps += metric.ReadBytesPerSec
			totalWriteBps += metric.WriteBytesPerSec
			if metric.AwaitMs > maxAwait {
				maxAwait = metric.AwaitMs
			}
			if metric.Util > maxUtil {
				maxUtil = metric.Util
			}
			totalQueue += metric.QueueDepth
			if metric.QueueDepth > maxQueue {
				maxQueue = metric.QueueDepth
			}
			sumAwait += metric.AwaitMs
			awaitCount++
		}
		sort.SliceStable(diskIO, func(i, j int) bool {
			if diskIO[i].Util == diskIO[j].Util {
				return diskIO[i].AwaitMs > diskIO[j].AwaitMs
			}
			return diskIO[i].Util > diskIO[j].Util
		})
		if len(diskIO) > 0 {
			s.DiskIO = diskIO
			s.DiskReadIOPS = totalRead
			s.DiskWriteIOPS = totalWrite
			s.DiskReadBps = totalReadBps
			s.DiskWriteBps = totalWriteBps
			s.DiskQueueMax = maxQueue
			s.DiskQueueTotal = totalQueue
			if awaitCount > 0 {
				s.DiskAwaitMax = maxAwait
				s.DiskAwaitAvg = sumAwait / float64(awaitCount)
				s.DiskUtil = maxUtil
			}
		}
	}
	return s, true
}

func sortInterfaces(interfaces []InterfaceSample) {
	for i := 1; i < len(interfaces); i++ {
		for j := i; j > 0 && interfaces[j].Name < interfaces[j-1].Name; j-- {
			interfaces[j], interfaces[j-1] = interfaces[j-1], interfaces[j]
		}
	}
}

func nonNegative(value float64) float64 {
	if value < 0 {
		return 0
	}
	return value
}

func clampPercent(value float64) float64 {
	if value < 0 {
		return -1
	}
	if value > 100 {
		return 100
	}
	return value
}

func parseFloat(field string) float64 {
	value, err := strconv.ParseFloat(field, 64)
	if err != nil {
		return 0
	}
	return value
}

func fieldAt(fields []string, index int) string {
	if index >= len(fields) {
		return ""
	}
	return fields[index]
}

func percentage(part, whole float64) float64 {
	if whole <= 0 {
		return 0
	}
	return clampPercent(part / whole * 100)
}

func dialCollector(config *ssh.SSHConnectionConfig) (*xssh.Client, []*xssh.Client, error) {
	return ssh.DialMonitorClient(config)
}

func closeCollectorConnection(client *xssh.Client, jumps []*xssh.Client) {
	if client != nil {
		_ = client.Close()
	}
	for index := len(jumps) - 1; index >= 0; index-- {
		_ = jumps[index].Close()
	}
}

// runCollectorSession opens one remote metrics loop on an existing SSH connection. Cancelling the
// session context closes only the channel/session; the SSH connection itself stays alive, so pause
// and resume can reuse it without reconnecting.
func runCollectorSession(parent context.Context, client *xssh.Client, intervalSeconds int, onConnected func(), onSample func(Sample)) error {
	if onConnected != nil {
		onConnected()
	}
	session, err := client.NewSession()
	if err != nil {
		return fmt.Errorf("open the monitoring channel: %w", err)
	}
	defer func() { _ = session.Close() }()

	stdout, err := session.StdoutPipe()
	if err != nil {
		return fmt.Errorf("read the monitoring stream: %w", err)
	}
	stderr, err := session.StderrPipe()
	if err != nil {
		return fmt.Errorf("read the monitoring error stream: %w", err)
	}
	if err := session.Start(buildCollectorCommand(intervalSeconds)); err != nil {
		return fmt.Errorf("start collecting metrics: %w", err)
	}

	go func() {
		_, _ = io.Copy(io.Discard, stderr)
	}()
	sessionDone := make(chan struct{})
	defer close(sessionDone)
	go func() {
		select {
		case <-parent.Done():
			_ = session.Close()
		case <-sessionDone:
		}
	}()

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var previous rawSample
	var pending []string
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == monitorMarker {
			current := parseRawSample(pending)
			if sample, ok := sampleFromRaw(current, previous, len(pending) > 0 && previous.cpu != nil); ok && parent.Err() == nil {
				onSample(sample)
			}
			previous = current
			pending = pending[:0]
			continue
		}
		if parent.Err() != nil {
			return parent.Err()
		}
		pending = append(pending, line)
	}
	if err := scanner.Err(); err != nil && parent.Err() == nil {
		return fmt.Errorf("monitoring stream ended: %w", err)
	}
	if parent.Err() != nil {
		return parent.Err()
	}
	return fmt.Errorf("monitoring connection closed")
}

// connectCollector dials a dedicated SSH connection and runs one metrics loop. It is kept as the
// one-shot helper; the monitor window manages its own long-lived connection so pause keeps it open.
func connectCollector(parent context.Context, config *ssh.SSHConnectionConfig, intervalSeconds int, onConnected func(), onSample func(Sample)) error {
	client, jumps, err := dialCollector(config)
	if err != nil {
		return err
	}
	defer closeCollectorConnection(client, jumps)
	return runCollectorSession(parent, client, intervalSeconds, onConnected, onSample)
}
