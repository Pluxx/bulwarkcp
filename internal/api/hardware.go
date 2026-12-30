package api

import (
	"context"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/metrics"
)

func (s *Server) GetHardware(ctx context.Context, _ apigen.GetHardwareRequestObject) (apigen.GetHardwareResponseObject, error) {
	modules, err := s.Agent.SystemMemory(ctx, ops.SystemMemoryIn{})
	if err != nil {
		s.Log.Warn("memory modules", "error", err) // the rest is worth showing without them
	}
	h := metrics.ReadHardware("/")
	if !who(ctx).AllSites() { // these tell how the server is built
		h.Disks, h.Spaces, h.Networks, modules = nil, nil, nil, ops.SystemMemoryOut{}
	}
	out := apigen.Hardware{
		Os: h.OS, Kernel: h.Kernel, Arch: h.Arch, Machine: h.Machine, Provider: h.Provider, Virtual: h.Virtual, BootedAt: h.BootedAt,
		Disks: mapAll(h.Disks, func(d metrics.Disk) apigen.Disk {
			return apigen.Disk{Name: d.Name, Model: d.Model, Type: apigen.DiskType(d.Type), Bytes: d.Bytes, Raids: append([]string{}, d.Raids...), Temperature: measured(d.Temperature)}
		}),
		Spaces: mapAll(h.Spaces, func(v metrics.Space) apigen.DiskSpace {
			return apigen.DiskSpace{Path: v.Path, FileSystem: v.FileSystem, Disk: v.Disk, Total: v.Total, Used: v.Used}
		}),
		Networks: mapAll(h.Networks, func(n metrics.Network) apigen.NetworkCard {
			return apigen.NetworkCard{Name: n.Name, Up: n.Up, Mbps: n.Mbps}
		}),
	}
	out.CPU.Model, out.CPU.Sockets, out.CPU.Cores, out.CPU.Threads = h.CPU.Model, h.CPU.Sockets, h.CPU.Cores, h.CPU.Threads
	out.CPU.MaxMhz, out.CPU.Temperature = h.CPU.MaxMHz, measured(h.CPU.Temperature)
	out.Memory.Total, out.Memory.Used, out.Memory.SwapTotal, out.Memory.SwapUsed = h.MemoryTotal, h.MemoryUsed, h.SwapTotal, h.SwapUsed
	out.Memory.Slots, out.Memory.Ecc = modules.Slots, modules.Ecc
	out.Memory.Modules = mapAll(modules.Modules, func(m ops.MemoryModule) apigen.MemoryModule {
		return apigen.MemoryModule{Bytes: m.Bytes, Type: m.Type, Speed: m.Speed, Maker: m.Maker}
	})
	return apigen.GetHardware200JSONResponse(out), nil
}

// measured is nil when there is no sensor.
func measured(degrees float64) *float32 {
	if degrees == 0 {
		return nil
	}
	return new(float32(degrees))
}
