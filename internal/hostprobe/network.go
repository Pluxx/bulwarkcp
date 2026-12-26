package hostprobe

import (
	"context"
	"io"
	"net"
	"net/http"
	"time"
)

const (
	tries       = 10
	pause       = 100 * time.Millisecond
	patience    = 3 * time.Second
	retried     = 900 * time.Millisecond // the kernel repeats a lost first packet after a second
	downloadMax = 10_000_000
	downloadURL = "https://speed.cloudflare.com/__down?bytes=10000000"
)

// servers answer everywhere from a place nearby: the public resolvers of Cloudflare, Google and Quad9, by IPv4 and by IPv6.
var servers = [][]string{
	{"1.1.1.1:443", "8.8.8.8:443", "9.9.9.9:443"},
	{"[2606:4700:4700::1111]:443", "[2001:4860:4860::8888]:443", "[2620:fe::fe]:443"},
}

// Network holds the time until the nearest server accepts a connection, the percentage of attempts whose first packet got lost, and
// the bytes a second of a download, 0 when it failed.
type Network struct {
	LatencyMS float64 `json:"latency_ms"`
	Lost      float64 `json:"lost"`
	Download  int64   `json:"download"`
}

// MeasureNetwork needs no rights: an ordinary connection takes as long as a ping.
func MeasureNetwork(ctx context.Context) (n Network, err error) {
	for _, group := range servers {
		if n = connect(ctx, group); n.Lost < 100 {
			break
		}
	}
	if ctx.Err() == nil && n.Lost < 100 {
		n.Download = download(ctx, downloadURL)
	}
	return n, ctx.Err()
}

func connect(ctx context.Context, group []string) (n Network) {
	dialer := net.Dialer{Timeout: patience}
	lost, all := 0, 0
	for _, server := range group {
		var times []time.Duration
		for i := range tries {
			if ctx.Err() != nil {
				return n
			}
			all++
			begin := time.Now()
			conn, err := dialer.DialContext(ctx, "tcp", server)
			took := time.Since(begin)
			if err == nil {
				conn.Close()
			}
			if err != nil || took > retried {
				lost++
				if i == 2 && len(times) == 0 { // not reachable: three times tell enough
					lost, all = lost+tries-3, all+tries-3
					break
				}
				continue
			}
			times = append(times, took)
			time.Sleep(pause)
		}
		if middle := milliseconds(times, 0.5); len(times) > 0 && (n.LatencyMS == 0 || middle < n.LatencyMS) {
			n.LatencyMS = middle
		}
	}
	n.Lost = float64(lost) / float64(all) * 100
	return n
}

// download counts from the first byte on, so that the time until the answer isn't in it.
func download(ctx context.Context, url string) int64 {
	client := http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0
	}
	answer, err := client.Do(request)
	if err != nil {
		return 0
	}
	defer answer.Body.Close()
	begin := time.Now()
	size, err := io.Copy(io.Discard, io.LimitReader(answer.Body, downloadMax))
	if err != nil || answer.StatusCode != http.StatusOK || size < downloadMax/2 {
		return 0
	}
	return int64(float64(size) / time.Since(begin).Seconds())
}
