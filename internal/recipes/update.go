package recipes

import (
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Update is what the catalog has for an app that runs with older images.
type Update struct {
	Image    string // the last part of its name; the main image if that changes
	From, To string // tags; the same if only the build is new
	// Small: every image keeps its release series, so nobody has to read about it first.
	Small bool
	// Images names the new version, to recognize it later.
	Images string
}

// Update compares a stack with the recipe. It is nil if there is nothing newer, also after the panel went back to an older version
// and its catalog with it.
func (r *Recipe) Update(compose string) (*Update, error) {
	example, err := r.Render(r.Example())
	if err != nil {
		return nil, err
	}
	now, err := serviceImages(compose)
	if err != nil {
		return nil, err
	}
	next, err := serviceImages(example.Compose)
	if err != nil {
		return nil, err
	}
	u := Update{Small: len(now) == len(next)}
	all := []string{}
	for _, service := range slices.Sorted(maps.Keys(next)) {
		all = append(all, next[service].text)
		have, known := now[service]
		if !known {
			u.Small = false
			continue
		}
		if have.text == next[service].text {
			continue
		}
		step := have.stepTo(next[service])
		if step == back {
			return nil, nil
		}
		u.Small = u.Small && step == small
		if u.Image == "" || next[service].text == r.Image {
			u.Image, u.From, u.To = next[service].name(), have.tag, next[service].tag
		}
	}
	if u.Image == "" {
		return nil, nil
	}
	u.Images = strings.Join(all, " ")
	return &u, nil
}

type image struct{ text, repository, tag string }

func (i image) name() string { return i.repository[strings.LastIndexByte(i.repository, '/')+1:] }

func parseImage(text string) image {
	name, _, _ := strings.Cut(text, "@")
	if at := strings.LastIndexByte(name, ':'); at > strings.LastIndexByte(name, '/') {
		return image{text, name[:at], name[at+1:]}
	}
	return image{text: text, repository: name}
}

func serviceImages(compose string) (map[string]image, error) {
	var project struct {
		Services map[string]struct{ Image string }
	}
	if err := yaml.Unmarshal([]byte(compose), &project); err != nil {
		return nil, err
	}
	images := map[string]image{}
	for service, def := range project.Services {
		images[service] = parseImage(def.Image)
	}
	return images, nil
}

type step int

const (
	back step = iota
	small
	big
)

var numbers = regexp.MustCompile(`[0-9]+(?:\.[0-9]+)*`)

// minorIsMajor are databases whose second number is a release series of its own.
var minorIsMajor = []string{"mariadb", "mysql", "clickhouse-server"}

// stepTo judges by the first version in the tags, such as 35.0.4 in "35.0.4-apache".
func (i image) stepTo(next image) step {
	if i.repository != next.repository {
		return big
	}
	if i.tag == next.tag {
		return small // a new build
	}
	a, b := numbers.FindStringIndex(i.tag), numbers.FindStringIndex(next.tag)
	if a == nil || b == nil {
		return big
	}
	old, newer := versionOf(i.tag[a[0]:a[1]]), versionOf(next.tag[b[0]:b[1]])
	order := slices.Compare(old, newer)
	if order > 0 {
		return back
	}
	same := 1
	if slices.Contains(minorIsMajor, i.name()) {
		same = 2
	}
	variant := i.tag[:a[0]] != next.tag[:b[0]] || i.tag[a[1]:] != next.tag[b[1]:]
	if variant || len(old) < same || len(newer) < same || !slices.Equal(old[:same], newer[:same]) || old[0] == 0 && !sameMinor(old, newer) {
		return big
	}
	return small
}

// sameMinor is for versions below 1, where every second number may break something.
func sameMinor(a, b []int) bool { return len(a) > 1 && len(b) > 1 && a[1] == b[1] }

func versionOf(text string) (v []int) {
	for part := range strings.SplitSeq(text, ".") {
		n, _ := strconv.Atoi(part)
		v = append(v, n)
	}
	return v
}
