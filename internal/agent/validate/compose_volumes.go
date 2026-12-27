package validate

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// AppVolume is a named volume of a project, with the places where services mount it.
type AppVolume struct {
	// Key is the name inside the project, Name the one that Docker knows.
	Key, Name string
	Mounts    []VolumeMount
}

type VolumeMount struct {
	Service, Target string
	ReadOnly        bool
}

// ComposeVolumes finds these volumes in a project that passed ComposeFile. It is an error if one of them isn't there or isn't the project's own.
func ComposeVolumes(s, project string, keys []string) ([]AppVolume, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	l := &composeLinter{count: map[bool]int{}, maxSize: maxComposeSize}
	root := l.parse(s)
	if root == nil {
		return nil, ComposeFile(s)
	}
	found := map[string]*AppVolume{}
	eachPair(child(root, "volumes"), func(key string, def *yaml.Node) {
		volume := &AppVolume{Key: key, Name: project + "_" + key}
		if own := valueOf(def, "name"); own != "" {
			volume.Name = own
		}
		if external := valueOf(def, "external"); external == "" || external == "false" {
			found[key] = volume
		}
	})
	eachPair(child(root, "services"), func(service string, def *yaml.Node) {
		mounts := child(def, "volumes")
		if mounts == nil {
			return
		}
		for _, item := range mounts.Content {
			key, mount := volumeMount(item)
			if volume := found[key]; volume != nil {
				mount.Service = service
				volume.Mounts = append(volume.Mounts, mount)
			}
		}
	})
	out := make([]AppVolume, 0, len(keys))
	for _, key := range keys {
		if found[key] == nil {
			return nil, fmt.Errorf("the project has no volume of its own called %q", key)
		}
		out = append(out, *found[key])
	}
	return out, nil
}

// volumeMount returns an empty name for what is no named volume.
func volumeMount(item *yaml.Node) (key string, mount VolumeMount) {
	if item.Kind == yaml.MappingNode {
		if valueOf(item, "type") != "volume" {
			return "", mount
		}
		return valueOf(item, "source"), VolumeMount{Target: valueOf(item, "target"), ReadOnly: valueOf(item, "read_only") == "true"}
	}
	parts := strings.Split(item.Value, ":")
	if len(parts) < 2 {
		return "", mount
	}
	mount.Target = parts[1]
	if len(parts) == 3 {
		for option := range strings.SplitSeq(parts[2], ",") {
			mount.ReadOnly = mount.ReadOnly || option == "ro"
		}
	}
	return parts[0], mount
}
