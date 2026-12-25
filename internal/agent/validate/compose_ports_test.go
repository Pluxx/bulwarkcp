package validate

import (
	"slices"
	"testing"
)

func TestComposePorts(t *testing.T) {
	const project = `services:
  web:
    image: nginx
    ports: ["8080:80", "81", "127.0.0.1:8081:81", "[::1]:8082:82/udp", "9000-9002:9000-9002/udp"]
  db:
    image: postgres
  admin:
    image: nginx
    ports:
      - {target: 80, published: 8090, host_ip: 127.0.0.1}
      - {target: 53, published: "8053", protocol: udp}
      - {target: 99}`
	got, err := ComposePorts(project)
	want := []PublishedPort{
		{"tcp", 8080}, {"tcp", 8081}, {"udp", 8082}, {"udp", 9000}, {"udp", 9001}, {"udp", 9002}, {"tcp", 8090}, {"udp", 8053},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("got %v, %v", got, err)
	}
	for _, bad := range []string{
		"services: {a: {image: x, ports: [{target: 80, published: 010000}]}}", // 4096 for YAML
		"services: {a: {image: x, ports: ['${PORT}:80']}}",
		"services: [",
	} {
		if got, err := ComposePorts(bad); err == nil {
			t.Errorf("%s was accepted as %v", bad, got)
		}
	}
}
