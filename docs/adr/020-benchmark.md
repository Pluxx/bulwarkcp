# 20. The benchmark is YABS, as a fixed copy

**Decision:** System, Benchmark runs [YABS](https://github.com/masonr/yet-another-bench-script) from the package (`packaging/yabs`, unchanged), not the usual
`curl … | bash`. A new version comes with a review and a release of the panel.
- It runs as a user that exists only for this run, without rights, home folders, sites or the server's own network, with at most 75 % of the memory
  and as the first to go when memory runs out.
- The script downloads fio and iperf3 from its GitHub releases and checks them against the checksums there, and Geekbench from its maker without a
  check. That is why the sandbox matters.
- Its lookup of the server's address at ip-api.com (unencrypted) is always off. Geekbench publishes its result, so that test is off until chosen.
- Nothing runs or is installed until someone starts it. The last 10 results stay in the settings table.

**Rejected:** own tests with fio (numbers that can't be compared with those of others), running as root as most people do (not needed).

## Repeated measurements
**Decision:** a series of small measurements (every 1, 3, 6 or 24 hours for at most 30 days) shows when a server is slow and whether its host is the reason. YABS is too heavy for that: 2 GB written and many GB sent
each time.
- `internal/hostprobe` runs in the worker without rights and without other programs: up to 64 MB with `O_DIRECT` in a file without a name, connections to public resolvers instead of pings, which would need rights,
  and a download of 10 MB from Cloudflare.
- Off until someone starts it, ends by itself. The next series replaces the results, which stay in the settings table (at most 720).
