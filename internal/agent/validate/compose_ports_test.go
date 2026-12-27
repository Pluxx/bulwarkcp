package validate

import (
	"reflect"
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
	got, err = ComposeLoopbackPorts(project)
	if want := []PublishedPort{{"tcp", 8081}, {"udp", 8082}, {"tcp", 8090}}; err != nil || !slices.Equal(got, want) {
		t.Errorf("loopback: got %v, %v", got, err)
	}
	// Published twice, once for everybody.
	got, err = ComposeLoopbackPorts(`services: {a: {image: x, ports: ["127.0.0.1:80:80", "[::]:80:80", "192.168.0.1:81:81", "0.0.0.0:82:82"]}}`)
	if err != nil || len(got) > 0 {
		t.Errorf("not for this server alone: %v, %v", got, err)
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

func TestComposeVolumes(t *testing.T) {
	const project = `services:
  a:
    image: x
    volumes: ["data:/data", "./data:/bind", "/anonymous", {type: volume, source: logs, target: /logs, read_only: true}]
  b:
    image: x
    volumes: ["data:/other:ro,z", {type: tmpfs, target: /data}]
volumes: {data: , logs: {name: own}, unused: {}, foreign: {external: true}}`
	got, err := ComposeVolumes(project, "shop", []string{"data", "logs", "unused"})
	want := []AppVolume{
		{"data", "shop_data", []VolumeMount{{"a", "/data", false}, {"b", "/other", true}}},
		{"logs", "own", []VolumeMount{{"a", "/logs", true}}},
		{Key: "unused", Name: "shop_unused"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v", got, err)
	}
	for _, key := range []string{"missing", "foreign", "./data", ""} {
		if got, err := ComposeVolumes(project, "shop", []string{key}); err == nil {
			t.Errorf("%q was accepted: %+v", key, got)
		}
	}
}

func TestAddressNeedsPort(t *testing.T) {
	for port, fine := range map[string]bool{
		`"127.0.0.1::80"`: false, `"[::1]::80/udp"`: false, `"0.0.0.0::80"`: false, `{target: 80, host_ip: 127.0.0.1}`: false,
		`{target: 80, host_ip: 127.0.0.1, published: ""}`: false, `"80"`: true, `{target: 80}`: true, `"127.0.0.1:8080:80"`: true,
	} {
		if err := ComposeFile("services: {a: {image: x, ports: [" + port + "]}}"); (err == nil) != fine {
			t.Errorf("%s: %v", port, err)
		}
	}
}
