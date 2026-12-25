package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

const (
	benchmarkKind     = "system.benchmark"
	settingBenchmarks = "benchmarks"
	keptBenchmarks    = 10
	geekbenchResults  = "https://browser.geekbench.com/"
)

// Benchmark is one result. Speeds are bytes a second for disks and bits a second for the network; 0 means not measured.
// The parts have the fields of the API in its order, so that they convert.
type Benchmark struct {
	At        int64              `json:"at"`
	Disk      []BenchmarkDisk    `json:"disk,omitempty"`
	Network   []BenchmarkNetwork `json:"network,omitempty"`
	Processor *BenchmarkScore    `json:"processor,omitempty"`
}

type BenchmarkDisk struct {
	Block    string `json:"block"`
	Read     int64  `json:"read"`
	ReadOps  int64  `json:"read_ops"`
	Write    int64  `json:"write"`
	WriteOps int64  `json:"write_ops"`
}

type BenchmarkNetwork struct {
	Latency  float64 `json:"latency"` // milliseconds
	Place    string  `json:"place"`
	Protocol string  `json:"protocol"`
	Provider string  `json:"provider"`
	Receive  int64   `json:"receive"`
	Send     int64   `json:"send"`
}

type BenchmarkScore struct {
	Single int64  `json:"single"`
	Multi  int64  `json:"multi"`
	URL    string `json:"url"`
}

func BenchmarkSpec(in ops.SystemBenchmarkIn) Spec {
	return Spec{Kind: benchmarkKind, Title: "Run the benchmark", Lock: SystemLock, Args: in}
}

// Benchmarks lists the last results, newest first.
func Benchmarks(ctx context.Context, s *store.Store) ([]Benchmark, error) {
	raw, err := s.Setting(ctx, settingBenchmarks)
	if err != nil || raw == "" {
		return nil, err
	}
	var list []Benchmark
	return list, json.Unmarshal([]byte(raw), &list)
}

func runBenchmark(ctx context.Context, r *Run, in ops.SystemBenchmarkIn) error {
	out, err := r.Agent.SystemBenchmark(ctx, in)
	if err != nil {
		return err
	}
	result, err := readBenchmark(out.Result)
	if err != nil {
		return err
	}
	result.At = time.Now().Unix()
	list, err := Benchmarks(ctx, r.Store)
	if err != nil {
		return err
	}
	list = append([]Benchmark{result}, list[:min(len(list), keptBenchmarks-1)]...)
	raw, err := json.Marshal(list)
	if err != nil {
		return err
	}
	if err := r.Store.SetSetting(ctx, db.SetSettingParams{Key: settingBenchmarks, Value: string(raw)}); err != nil {
		return err
	}
	return systemChanged(ctx, r)
}

// readBenchmark reads what YABS prints with -j.
func readBenchmark(raw string) (b Benchmark, err error) {
	var in struct {
		Fio []struct {
			BS     string
			SpeedR float64 `json:"speed_r"` // KiB a second, whatever speed_units says
			SpeedW float64 `json:"speed_w"`
			IopsR  float64 `json:"iops_r"`
			IopsW  float64 `json:"iops_w"`
		}
		Iperf     []struct{ Mode, Provider, Loc, Send, Recv, Latency string }
		Geekbench []struct {
			Single, Multi int64
			URL           string
		}
	}
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		return b, fmt.Errorf("read the result of the benchmark: %w", err)
	}
	for _, d := range in.Fio {
		b.Disk = append(b.Disk, BenchmarkDisk{Block: d.BS, Read: int64(d.SpeedR * 1024), Write: int64(d.SpeedW * 1024), ReadOps: int64(d.IopsR), WriteOps: int64(d.IopsW)})
	}
	for _, n := range in.Iperf {
		one := BenchmarkNetwork{Provider: n.Provider, Place: n.Loc, Protocol: n.Mode, Send: bitRate(n.Send), Receive: bitRate(n.Recv)}
		if ms, ok := strings.CutSuffix(n.Latency, " ms"); ok {
			one.Latency, _ = strconv.ParseFloat(ms, 64)
		}
		b.Network = append(b.Network, one)
	}
	for _, g := range in.Geekbench {
		if g.Single > 0 && strings.HasPrefix(g.URL, geekbenchResults) {
			b.Processor = &BenchmarkScore{Single: g.Single, Multi: g.Multi, URL: g.URL}
		}
	}
	if b.Disk == nil && b.Network == nil && b.Processor == nil {
		return b, errors.New("no test gave a result. The log shows why")
	}
	return b, nil
}

// bitRate reads "9.41 Gbits/sec". A test server that is busy counts as not measured.
func bitRate(text string) int64 {
	value, unit, _ := strings.Cut(text, " ")
	n, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return 0
	}
	return int64(n * map[string]float64{"bits/sec": 1, "Kbits/sec": 1e3, "Mbits/sec": 1e6, "Gbits/sec": 1e9}[unit])
}

func init() { Handle(benchmarkKind, runBenchmark) }
