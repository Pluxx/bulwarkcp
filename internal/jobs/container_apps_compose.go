package jobs

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"path"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/lazyre"
)

const (
	// AppRecipe marks the stack of an app. The catalog has no such recipe.
	AppRecipe = "app"
	// AppDatabase is the service with PostgreSQL.
	AppDatabase = "database"
	// MaxAppEnv leaves room for two releases side by side: the server takes 200 variables for a stack.
	MaxAppEnv = 90

	appUser        = "65532:65532"
	appVolume      = "data-" // before the names that people choose, so that they never meet the one of PostgreSQL
	databaseVolume = "postgresql"
	databaseImage  = "postgres:18.4-alpine@sha256:9a8afca54e7861fd90fab5fdf4c42477a6b1cb7d293595148e674e0a3181de15"
	databasePath   = "/var/lib/postgresql"
	databaseData   = databasePath + "/18"
	appDatabaseURL = "DATABASE_URL"

	daemonMemory, daemonTasks     = 128, 192 // Docker itself runs inside the limits of the stack
	databaseTasks, leastAppTasks  = 100, 64
	leastDatabaseMB, mostDatabase = 128, 1024
)

// AppVersion is one release as the server runs it.
type AppVersion struct {
	Image  int64 // number of the release that brought it
	Slot   int64
	Config apigen.AppConfig
	Env    []ops.Env
}

// AppPlan is everything about the stack of an app that its Compose file depends on.
type AppPlan struct {
	Name     string
	Ports    [2]int       // on 127.0.0.1, one for each slot
	Versions []AppVersion // none while only the database runs, two while the last one takes over from the first
	Limits   apigen.Limits
	Volumes  []apigen.AppVolume
	Database bool
	Password string // of the database
}

type composeProject struct {
	Services map[string]composeService `yaml:"services"`
	Networks map[string]composeNetwork `yaml:"networks"`
	Volumes  map[string]struct{}       `yaml:"volumes,omitempty"`
}

type composeNetwork struct {
	Internal bool `yaml:"internal,omitempty"`
}

type composeService struct {
	Image       string                       `yaml:"image"`
	PullPolicy  string                       `yaml:"pull_policy,omitempty"`
	User        string                       `yaml:"user"`
	ReadOnly    bool                         `yaml:"read_only"`
	CapDrop     []string                     `yaml:"cap_drop"`
	SecurityOpt []string                     `yaml:"security_opt"`
	Tmpfs       []string                     `yaml:"tmpfs"`
	Command     []string                     `yaml:"command,omitempty"`
	Environment map[string]string            `yaml:"environment,omitempty"`
	Volumes     []string                     `yaml:"volumes,omitempty"`
	Ports       []string                     `yaml:"ports,omitempty"`
	Networks    []string                     `yaml:"networks"`
	DependsOn   map[string]composeDependency `yaml:"depends_on,omitempty"`
	Healthcheck *composeHealth               `yaml:"healthcheck,omitempty"`
	MemLimit    string                       `yaml:"mem_limit"`
	PidsLimit   int                          `yaml:"pids_limit"`
	ShmSize     string                       `yaml:"shm_size,omitempty"`
	StopGrace   string                       `yaml:"stop_grace_period,omitempty"`
	Restart     string                       `yaml:"restart"`
	Logging     composeLogging               `yaml:"logging"`
}

type composeDependency struct {
	Condition string `yaml:"condition"`
}

type composeHealth struct {
	Test          []string `yaml:"test"`
	Interval      string   `yaml:"interval"`
	StartInterval string   `yaml:"start_interval"`
	StartPeriod   string   `yaml:"start_period"`
}

type composeLogging struct {
	Driver  string            `yaml:"driver"`
	Options map[string]string `yaml:"options"`
}

// AppService is the name of the service in a slot.
func AppService(slot int64) string {
	if slot == 0 {
		return "app-a"
	}
	return "app-b"
}

// LeastAppLimits is what an app needs at least, with the Docker of its stack.
func LeastAppLimits(database bool) ops.Limits {
	least := ops.Limits{MemoryMB: 2 * daemonMemory, CPUPercent: 5, Tasks: daemonTasks + leastAppTasks}
	if database {
		least.MemoryMB += leastDatabaseMB
		least.Tasks += databaseTasks
	}
	return least
}

type appShares struct{ appMB, databaseMB, appTasks int }

func sharesOf(limits apigen.Limits, database bool) appShares {
	s := appShares{appMB: limits.MemoryMb - daemonMemory, appTasks: limits.Tasks - daemonTasks}
	if database {
		s.databaseMB = min(max(s.appMB/3, leastDatabaseMB), mostDatabase)
		s.appMB -= s.databaseMB
		s.appTasks -= databaseTasks
	}
	return s
}

// Render makes the input of stack.apply.
func (p AppPlan) Render(start bool) (ops.StackApplyIn, error) {
	in := ops.StackApplyIn{Name: p.Name, Start: start, Limits: p.limits()}
	project := composeProject{Services: map[string]composeService{}, Networks: map[string]composeNetwork{"front": {}}, Volumes: map[string]struct{}{}}
	for _, volume := range p.Volumes {
		project.Volumes[appVolume+volume.Name] = struct{}{}
	}
	if p.Database {
		project.Networks["db"] = composeNetwork{Internal: true}
		project.Volumes[databaseVolume] = struct{}{}
		project.Services[AppDatabase] = databaseService(sharesOf(p.Limits, true))
		in.Env = append(in.Env, ops.Env{Name: "DB_PASSWORD", Value: p.Password})
	}
	for _, version := range p.Versions {
		shares := sharesOf(version.Config.Limits, p.Database)
		if shares.appMB < 1 || shares.appTasks < 1 {
			return in, errors.New("limits: too low for an app, which runs its own Docker")
		}
		service, env := p.appService(version, shares)
		project.Services[AppService(version.Slot)] = service
		in.Env = append(in.Env, env...)
	}
	for _, name := range slices.Sorted(maps.Keys(project.Volumes)) {
		if name != databaseVolume {
			in.AppVolumes = append(in.AppVolumes, name)
		}
	}
	raw, err := yaml.Marshal(project)
	if err != nil {
		return in, fmt.Errorf("write the Compose file: %w", err)
	}
	in.Compose = string(raw)
	return in, nil
}

// limits gives a stack that runs two releases for a moment the memory of both.
func (p AppPlan) limits() ops.Limits {
	limits := ops.Limits{MemoryMB: p.Limits.MemoryMb, CPUPercent: p.Limits.CPUPercent, Tasks: p.Limits.Tasks}
	if len(p.Versions) < 2 {
		return limits
	}
	first := sharesOf(p.Versions[0].Config.Limits, p.Database)
	limits.MemoryMB = min(limits.MemoryMB+first.appMB, 262144)
	limits.Tasks = min(limits.Tasks+first.appTasks, 8192)
	return limits
}

func hardened(image, user string) composeService {
	return composeService{
		Image: image, User: user, ReadOnly: true, CapDrop: []string{"ALL"}, SecurityOpt: []string{"no-new-privileges:true"}, Restart: "unless-stopped",
		Logging: composeLogging{Driver: "local", Options: map[string]string{"max-size": "10m", "max-file": "3"}},
	}
}

func databaseService(shares appShares) composeService {
	s := hardened(databaseImage, "70:70")
	s.Tmpfs = []string{"/tmp:size=16m,mode=1777,noexec,nosuid,nodev", "/var/run/postgresql:size=1m,mode=0700,uid=70,gid=70"}
	// Its log outlives the releases, unlike that of the app. So it says what went wrong, but not with which statement and values.
	s.Command = []string{"postgres", "-c", "log_min_error_statement=panic", "-c", "log_error_verbosity=terse"}
	// With the defaults, its buffers and 100 connections alone fill a small container, and the kernel ends the database.
	s.Command = append(s.Command, "-c", fmt.Sprintf("shared_buffers=%dMB", shares.databaseMB/4), "-c", fmt.Sprintf("effective_cache_size=%dMB", shares.databaseMB*3/4),
		"-c", fmt.Sprintf("max_connections=%d", min(max(shares.databaseMB/5, 25), 80)))
	s.Volumes = []string{databaseVolume + ":" + databasePath}
	s.Environment = map[string]string{"POSTGRES_PASSWORD": "${DB_PASSWORD}", "POSTGRES_USER": "app", "POSTGRES_DB": "app", "POSTGRES_INITDB_ARGS": "--auth-host=scram-sha-256"}
	s.Networks = []string{"db"}
	s.Healthcheck = &composeHealth{
		Test:     []string{"CMD-SHELL", `PGPASSWORD=$$POSTGRES_PASSWORD psql -h 127.0.0.1 -U app -d app -Atc "select 1"`},
		Interval: "10s", StartInterval: "1s", StartPeriod: "60s",
	}
	s.MemLimit, s.PidsLimit, s.ShmSize, s.StopGrace = fmt.Sprintf("%dm", shares.databaseMB), databaseTasks, "64m", "60s"
	return s
}

// appService names the variables of each slot differently in the file of values: a container whose own don't change is left alone, and
// no name that somebody chooses means anything to Compose.
func (p AppPlan) appService(v AppVersion, shares appShares) (composeService, []ops.Env) {
	s := hardened(fmt.Sprintf("bulwarkcp/%s:r%d", p.Name, v.Image), appUser)
	s.PullPolicy, s.ReadOnly = "never", v.Config.ReadOnly
	s.Tmpfs = []string{"/tmp:size=64m,mode=1777,noexec,nosuid,nodev"}
	for _, arg := range v.Config.Commands.Start {
		s.Command = append(s.Command, strings.ReplaceAll(arg, "$", "$$"))
	}
	for _, volume := range v.Config.Volumes {
		s.Volumes = append(s.Volumes, appVolume+volume.Name+":"+volume.Path)
	}
	s.Ports = []string{fmt.Sprintf("127.0.0.1:%d:%d", p.Ports[v.Slot], v.Config.Port)}
	s.Networks = []string{"front"}
	s.MemLimit, s.PidsLimit = fmt.Sprintf("%dm", shares.appMB), shares.appTasks
	env := slices.Clone(v.Env)
	if p.Database {
		s.Networks = append(s.Networks, "db")
		s.DependsOn = map[string]composeDependency{AppDatabase: {Condition: "service_healthy"}}
		env = slices.DeleteFunc(env, func(e ops.Env) bool { return e.Name == appDatabaseURL })
		env = append(env, ops.Env{Name: appDatabaseURL, Value: p.databaseAddress()})
	}
	prefix := "A_"
	if v.Slot != 0 {
		prefix = "B_"
	}
	s.Environment = goLimits(shares.appMB, v.Config.Limits.CPUPercent, runtime.NumCPU())
	for i := range env {
		s.Environment[env[i].Name] = "${" + prefix + env[i].Name + "}"
		env[i].Name = prefix + env[i].Name
	}
	return s, env
}

// goLimits tells a Go program what it can't see: it ignores the memory limit of its container, and the one for the CPU lies outside.
// Whoever sets these variables for the app replaces them, and other programs don't read them.
func goLimits(memoryMB, cpuPercent, cores int) map[string]string {
	return map[string]string{
		"GOMEMLIMIT": fmt.Sprintf("%dMiB", memoryMB*9/10),
		"GOMAXPROCS": strconv.Itoa(min(max((cpuPercent+99)/100, 2), cores)),
	}
}

func (p AppPlan) databaseAddress() string {
	u := url.URL{Scheme: "postgres", User: url.UserPassword("app", p.Password), Host: AppDatabase + ":5432", Path: "/app", RawQuery: "sslmode=disable"}
	return u.String()
}

// appVolumesOf finds the volumes of the app itself in its stored Compose file.
func appVolumesOf(compose string) ([]string, error) {
	var project struct {
		Volumes map[string]struct{} `yaml:"volumes"`
	}
	if err := yaml.Unmarshal([]byte(compose), &project); err != nil {
		return nil, fmt.Errorf("read the volumes of the app: %w", err)
	}
	names := slices.Sorted(maps.Keys(project.Volumes))
	return slices.DeleteFunc(names, func(name string) bool { return !strings.HasPrefix(name, appVolume) }), nil
}

// sameDatabase says whether the server leaves the running database alone when it goes from one project to the other.
func sameDatabase(before, after string) (bool, error) {
	var a, b composeProject
	if err := errors.Join(yaml.Unmarshal([]byte(before), &a), yaml.Unmarshal([]byte(after), &b)); err != nil {
		return false, fmt.Errorf("compare the databases of two releases: %w", err)
	}
	return reflect.DeepEqual(a.Services[AppDatabase], b.Services[AppDatabase]), nil
}

// CheckApp has the server's own rules look at everything that people enter, before anything is stored.
func CheckApp(name string, c apigen.AppConfig, env []ops.Env) error {
	least := LeastAppLimits(c.Database)
	switch {
	case c.Limits.MemoryMb < least.MemoryMB:
		return &AppFieldError{"config.limits.memory_mb", fmt.Errorf("this app needs at least %d MB, with the Docker that runs it", least.MemoryMB)}
	case c.Limits.Tasks < least.Tasks:
		return &AppFieldError{"config.limits.tasks", fmt.Errorf("this app needs at least %d processes, with the Docker that runs it", least.Tasks)}
	case len(env) > MaxAppEnv:
		return &AppFieldError{"env", fmt.Errorf("an app can have at most %d variables", MaxAppEnv)}
	}
	if err := checkAppText(c); err != nil {
		return err
	}
	if err := checkAppEnv(c, env); err != nil {
		return err
	}
	plan := AppPlan{
		Name: name, Ports: [2]int{1024, 1025}, Limits: c.Limits, Volumes: c.Volumes, Database: c.Database, Password: "for-this-check-only",
		Versions: []AppVersion{{Image: 1, Config: c, Env: env}},
	}
	in, err := plan.Render(true)
	if err == nil {
		err = in.Validate()
	}
	if err != nil {
		return &AppFieldError{"config", err}
	}
	return nil
}

// AppFieldError names the input as the schema of the API does.
type AppFieldError struct {
	Field string
	Err   error
}

func (e *AppFieldError) Error() string { return e.Field + ": " + e.Err.Error() }
func (e *AppFieldError) Unwrap() error { return e.Err }

func checkAppEnv(c apigen.AppConfig, env []ops.Env) error {
	seen := map[string]bool{}
	for _, e := range env {
		err := e.Validate()
		switch {
		case err != nil:
			return &AppFieldError{"env", err}
		case len(e.Name) > 120:
			return &AppFieldError{"env", errors.New("the name of a variable is too long")}
		case seen[e.Name]:
			return &AppFieldError{"env", fmt.Errorf("%s is there twice", e.Name)}
		case c.Database && e.Name == appDatabaseURL:
			return &AppFieldError{"env", errors.New("DATABASE_URL belongs to the database of this app. Remove the variable, or switch the database off")}
		}
		seen[e.Name] = true
	}
	return nil
}

func checkAppText(c apigen.AppConfig) error {
	for _, check := range []struct {
		field, value string
		rule         func(string) error
	}{
		{"config.image", c.Image, validate.ImageRef}, {"config.registry_user", c.RegistryUser, validate.RegistryUser}, {"config.folder", c.Folder, validate.RelPath},
		{"config.dockerfile", c.Dockerfile, validate.RelPath}, {"config.package", c.Package, validate.GoPackage}, {"config.health_path", c.HealthPath, validate.URLPath},
	} {
		if check.value == "" {
			continue
		}
		if err := check.rule(check.value); err != nil {
			return &AppFieldError{check.field, err}
		}
	}
	for field, path := range map[string]string{"config.folder": c.Folder, "config.dockerfile": c.Dockerfile, "config.package": c.Package} {
		if slices.ContainsFunc(strings.Split(path, "/"), func(part string) bool { return strings.HasPrefix(part, "-") }) { // like an option of git or docker
			return &AppFieldError{field, errors.New("a name in the path must not start with a dash")}
		}
	}
	switch {
	case c.Source == apigen.AppConfigSourceImage && c.Image == "":
		return &AppFieldError{"config.image", errors.New("enter the image with a tag or a digest")}
	case !strings.HasPrefix(c.HealthPath, "/"):
		return &AppFieldError{"config.health_path", errors.New("enter a path such as /health")}
	case validate.EscapedPaths([]string{c.HealthPath}) != nil:
		return &AppFieldError{"config.health_path", errors.New("a % must start a code such as %20")}
	case c.Port < 1 || c.Port > 65535:
		return &AppFieldError{"config.port", errors.New("use a number from 1 to 65535")}
	}
	for field, command := range map[string][]string{
		"config.commands.start": c.Commands.Start, "config.commands.migrate": c.Commands.Migrate, "config.commands.backup": c.Commands.Backup, "config.commands.restore": c.Commands.Restore,
	} {
		if len(command) > maxCommandArgs {
			return &AppFieldError{field, fmt.Errorf("use at most %d arguments", maxCommandArgs)}
		}
		for _, arg := range command {
			if err := validate.CommandArg(arg); err != nil {
				return &AppFieldError{field, err}
			}
		}
	}
	return checkAppVolumes(c.Volumes)
}

const maxCommandArgs = 32

var (
	appVolumeName = lazyre.New(`\A[a-z0-9][a-z0-9-]{0,23}\z`)
	appVolumePath = lazyre.New(`\A(?:/[A-Za-z0-9._-]{1,100}){1,10}\z`)
)

func checkAppVolumes(volumes []apigen.AppVolume) error {
	var names, paths []string
	for _, v := range volumes {
		switch {
		case !appVolumeName.MatchString(v.Name):
			return &AppFieldError{"config.volumes", errors.New("name volumes with small letters, digits and dashes")}
		case !appVolumePath.MatchString(v.Path) || path.Clean(v.Path) != v.Path:
			return &AppFieldError{"config.volumes", errors.New("enter the full path of the folder in the container, such as /data")}
		case slices.Contains(names, v.Name):
			return &AppFieldError{"config.volumes", fmt.Errorf("the volume %s is there twice", v.Name)}
		}
		for _, taken := range append([]string{"/tmp", "/proc", "/sys", "/dev", "/run"}, paths...) {
			if within(v.Path, taken) || within(taken, v.Path) {
				return &AppFieldError{"config.volumes", fmt.Errorf("%s can't be used next to %s", v.Path, taken)}
			}
		}
		names, paths = append(names, v.Name), append(paths, v.Path)
	}
	return nil
}

func within(file, folder string) bool { return file == folder || strings.HasPrefix(file, folder+"/") }
