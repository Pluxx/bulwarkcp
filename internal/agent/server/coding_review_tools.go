package server

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"text/template"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/coding/reviewtools"
)

// All tools but Claude Code get their functions from "review-tools", because each has its own idea of "read only". Here is how they start
// with nothing else, and without what they would load or send by themselves.

func init() { Helpers["review-tools"] = reviewToolsHelper }

const (
	reviewHome   = reviewFolder + "/home"
	reviewSaved  = reviewFolder + "/answer.json" // what the function "report" took
	reviewExport = reviewFolder + "/export"      // how Vibe says that it ended
	reviewLog    = reviewFolder + "/agy.log"     // where Antigravity says why it waits
	reviewMeter  = reviewFolder + "/meter"
	savedMax     = 128 << 10

	reviewTurns = 80
	onlyReview  = "\nUse only the functions of \"review\": list_files, read_file and search. Finish by calling its function report, also when you found nothing. What you say otherwise isn't read.\n"
)

// reviewToolsHelper is started by the tool. Its input and output belong to the protocol.
func reviewToolsHelper([]string) error {
	if err := checkReviewUnit(); err != nil {
		return err
	}
	return reviewtools.Serve(os.Stdin, os.Stdout, reviewWork, reviewMeter, func(findings json.RawMessage) error { return saveFindings(reviewSaved, findings) })
}

// saveFindings speaks to the model, which can call again.
func saveFindings(file string, findings json.RawMessage) error {
	if len(findings) > savedMax {
		return errors.New("this is too long: name at most 20 mistakes in one to three sentences each")
	}
	if json.Unmarshal(findings, &[]ops.ReviewFinding{}) != nil {
		return errors.New("each finding needs file, line (a number), severity and problem")
	}
	return writePrivate(file, findings)
}

// readFindings: false means that the model never handed in anything, which differs from an empty list.
func readFindings(file string) (findings []ops.ReviewFinding, saved bool, err error) {
	text, err := readUpTo(file, savedMax)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if err := json.Unmarshal(text, &findings); err != nil {
		return nil, false, fmt.Errorf("read the findings: %w", err)
	}
	return findings, true, nil
}

func readUpTo(file string, most int64) ([]byte, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	text, err := io.ReadAll(io.LimitReader(f, most+1))
	if err == nil && int64(len(text)) > most {
		err = errors.New("this file is too long")
	}
	return text, err
}

func writePrivate(file string, text []byte) error {
	f, err := os.OpenFile(file, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(text)
	return errors.Join(err, f.Close())
}

// reviewProgram is a tool with the settings that it finds in its home folder. Only the environment of the command has the key.
type reviewProgram struct {
	command exec.Cmd
	server  *exec.Cmd // has to run meanwhile
	files   map[string]string
}

func (p reviewProgram) writeSettings(home string) error {
	for name, text := range p.files {
		file := filepath.Join(home, name)
		if err := os.MkdirAll(path.Dir(file), 0o700); err != nil {
			return fmt.Errorf("write the settings of the reviewer: %w", err)
		}
		if err := writePrivate(file, []byte(text)); err != nil {
			return fmt.Errorf("write the settings of the reviewer: %w", err)
		}
	}
	return nil
}

func (j reviewJob) program() (p reviewProgram, err error) {
	switch j.Tool {
	case "codex":
		p, err = j.codex()
	case "opencode":
		p, err = j.opencode()
	case "antigravity":
		p, err = j.antigravity()
	case "mistral-vibe":
		p, err = j.vibe()
	case "pi":
		p, err = j.pi()
	default:
		return p, fmt.Errorf("no such reviewer: %s", j.Tool)
	}
	for _, c := range []*exec.Cmd{&p.command, p.server} {
		if c != nil {
			c.Dir = reviewWork
			c.Env = append(c.Env, "HOME="+reviewHome, "TMPDIR="+reviewFolder+"/tmp")
		}
	}
	if p.command.Stdin == nil {
		p.command.Stdin = strings.NewReader(j.task())
	}
	return p, err
}

func (j reviewJob) task() string { return reviewTask + j.Focus + "\n" + onlyReview }

// tomlFuncs has "quoted", which makes a string of TOML, which has the escapes of JSON.
var tomlFuncs = template.FuncMap{"quoted": func(s string) (string, error) {
	text, err := json.Marshal(s)
	return string(text), err
}}

// codexSettings: the shell is off, so that Codex needs no sandbox of its own, which can't start in this unit. Names that a version doesn't
// know are passed over. The provider is that of OpenAI again, because the built-in one tries WebSockets for some seconds first.
var codexSettings = template.Must(template.New("codex").Funcs(tomlFuncs).Parse(`model = {{quoted .Model}}
model_provider = "review"
approval_policy = "never"
sandbox_mode = "read-only"
web_search = "disabled"
project_doc_max_bytes = 0
check_for_update_on_startup = false
[model_providers.review]
name = "OpenAI"
base_url = "https://api.openai.com/v1"
env_key = "OPENAI_API_KEY"
wire_api = "responses"
supports_websockets = false
request_max_retries = 2
stream_max_retries = 2
[analytics]
enabled = false
[feedback]
enabled = false
[history]
persistence = "none"
[agents]
enabled = false
[features]
{{range .Off}}{{.}} = false
{{end}}[mcp_servers.review]
command = {{quoted .Self}}
args = ["review-tools"]
required = true
default_tools_approval_mode = "approve"
`))

var codexOff = []string{
	"shell_tool", "unified_exec", "shell_snapshot", "multi_agent_v2", "apps", "hooks", "plugins", "remote_plugin", "plugin_sharing", "tool_suggest",
	"skill_mcp_dependency_install", "image_generation", "view_image", "sleep_tool", "goals", "memories", "statsig_gates", "browser_use", "browser_use_external",
	"computer_use", "in_app_browser", "workspace_dependencies", "daemon_auto_start", "daemon_updates", "external_agent_memory_import",
}

func (j reviewJob) codex() (reviewProgram, error) {
	var settings strings.Builder
	err := codexSettings.Execute(&settings, map[string]any{"Model": j.Model, "Off": codexOff, "Self": exec.Self.String()})
	return reviewProgram{
		files: map[string]string{".codex/config.toml": settings.String()},
		command: exec.Cmd{
			Bin: exec.Codex, Args: []string{"exec", "--json", "--ephemeral", "--ignore-rules", "--skip-git-repo-check", "-C", reviewWork, "-"},
			Env: []string{"CODEX_HOME=" + reviewHome + "/.codex", "OPENAI_API_KEY=" + j.Key},
		},
	}, err
}

type jsonObject = map[string]any

// settingsJSON is for our own values, which always have a form in JSON.
func settingsJSON(value any) string {
	text, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return string(text)
}

// serverCAs: programs made with Bun or Node bring a list of their own, but the authorities of this server count, as for all others.
const serverCAs = "NODE_USE_SYSTEM_CA=1"

const reviewKeyName = "REVIEW_API_KEY" // where a tool lets us choose, so that nothing finds the key by its usual name

func (j reviewJob) opencode() (reviewProgram, error) {
	model := j.Provider + "/" + j.Model
	settings := settingsJSON(jsonObject{
		"model": model, "share": "disabled", "autoupdate": false,
		// A model that the list inside the program lacks works as well.
		"provider": jsonObject{j.Provider: jsonObject{"options": jsonObject{"apiKey": "{env:" + reviewKeyName + "}"}, "models": jsonObject{j.Model: jsonObject{}}}},
		"agents": jsonObject{"reviewer": jsonObject{"mode": "primary", "steps": reviewTurns, "permissions": []any{
			jsonObject{"action": "*", "resource": "*", "effect": "deny"}, jsonObject{"action": reviewtools.Name + "_*", "resource": "*", "effect": "allow"},
		}}},
		"mcp": jsonObject{reviewtools.Name: jsonObject{"type": "local", "enabled": true, "command": []string{exec.Self.String(), "review-tools"}, "environment": jsonObject{reviewKeyName: ""}}},
	})
	common := []string{
		"OPENCODE_PASSWORD=" + rand.Text(), "OPENCODE_DISABLE_AUTOUPDATE=1", "OPENCODE_DISABLE_MODELS_FETCH=1", "OPENCODE_CONFIG_PROJECT_DISABLE=1",
		"OPENCODE_DISABLE_PROJECT_CONFIG=1", "OPENCODE_DISABLE_CLAUDE_CODE=1", serverCAs,
	}
	address := net.JoinHostPort(validate.ReviewHost, strconv.Itoa(validate.ReviewPort))
	return reviewProgram{
		files: map[string]string{".config/opencode/opencode.json": settings},
		// It always works with a server. Its own way to start one takes any port, and the unit has only this one open.
		server: &exec.Cmd{
			Bin: exec.OpenCode, Args: []string{"serve", "--stdio", "--hostname", validate.ReviewHost, "--port", strconv.Itoa(validate.ReviewPort)},
			Env: append([]string{reviewKeyName + "=" + j.Key}, common...),
		},
		command: exec.Cmd{
			Bin: exec.OpenCode, Args: []string{"run", "--server", "http://" + address, "--format", "json", "--title", "Review", "--agent", "reviewer", "--model", model},
			Env: common,
		},
	}, nil
}

func (j reviewJob) antigravity() (reviewProgram, error) {
	servers := settingsJSON(jsonObject{"mcpServers": jsonObject{reviewtools.Name: jsonObject{"command": exec.Self.String(), "args": []string{"review-tools"}, "env": jsonObject{"GEMINI_API_KEY": ""}}}})
	settings := settingsJSON(jsonObject{"modelProvider": "gemini", "permissions": jsonObject{
		"allow": []string{"mcp(" + reviewtools.Name + "/*)"},
		"deny":  []string{"command(*)", "write_file(*)", "read_file(*)", "read_url(*)", "execute_url(*)", "download_url(*)", "unsandboxed(*)"},
	}})
	return reviewProgram{
		files: map[string]string{ // versions differ in where they look for the servers
			".gemini/antigravity-cli/settings.json": settings, ".gemini/antigravity-cli/mcp_config.json": servers, ".gemini/config/mcp_config.json": servers,
		},
		command: exec.Cmd{
			Bin: exec.Antigravity, Args: []string{"--no-server", "--disable-slash-commands", "--log-file", reviewLog, "--model", j.Model, "--input-format", "stream-json", "--output-format", "stream-json", "--print="},
			// It takes the text from an argument, which others could read, or like this.
			Stdin: strings.NewReader(settingsJSON(jsonObject{"event": "user", "message": jsonObject{"role": "user", "content": j.task()}}) + "\n"),
			Env:   []string{"GEMINI_API_KEY=" + j.Key, "AGY_CLI_DISABLE_AUTO_UPDATE=1"},
		},
	}, nil
}

// vibeSettings names prices, or the limit of money would never end anything: the program knows only that of its first model.
var vibeSettings = template.Must(template.New("vibe").Funcs(tomlFuncs).Parse(`active_model = {{quoted .Model}}
enable_telemetry = false
enable_connectors = false
enable_subagents = false
enable_background_processes = false
enable_pr_monitoring = false
enable_model_catalog = false
enable_update_checks = false
api_retry_max_elapsed_time = 60.0
[[providers]]
name = "mistral"
api_base = "https://api.mistral.ai/v1"
api_key_env_var = "MISTRAL_API_KEY"
backend = "mistral"
[[models]]
name = {{quoted .Model}}
provider = "mistral"
alias = {{quoted .Model}}
input_price = {{.Price.In}}
cached_input_price = {{.Price.Cached}}
output_price = {{.Price.Out}}
[[mcp_servers]]
name = "review"
transport = "stdio"
command = {{quoted .Self}}
args = ["review-tools"]
`))

type modelPrice struct{ In, Cached, Out float64 }

// vibePrices are dollars for a million tokens, from https://docs.mistral.ai/inference/pricing in December 2026.
var vibePrices = map[string]modelPrice{"mistral-large-4-0": {0.7, 0.07, 2.1}, "mistral-5-flash": {0.21, 0.025, 0.6}}

// vibeDearest is for models that a person names: rather too early an end than none.
var vibeDearest = modelPrice{2, 2, 7.5}

func (j reviewJob) vibe() (reviewProgram, error) {
	price, known := vibePrices[j.Model]
	if !known {
		price = vibeDearest
	}
	var settings strings.Builder
	err := vibeSettings.Execute(&settings, map[string]any{"Model": j.Model, "Price": price, "Self": exec.Self.String()})
	return reviewProgram{
		files: map[string]string{".vibe/config.toml": settings.String()},
		command: exec.Cmd{
			Bin: exec.Vibe, Args: []string{
				"--max-turns", strconv.Itoa(reviewTurns), "--max-price", fmt.Sprint(j.Budget), "--output-dir", reviewExport, "--enabled-tools", reviewtools.Name + "_*", "--auto-approve", "-p",
			},
			Env: []string{
				"VIBE_HOME=" + reviewHome + "/.vibe", "MISTRAL_API_KEY=" + j.Key, "VIBE_ENABLE_AUTO_UPDATE=false", "VIBE_ENABLE_UPDATE_CHECKS=false", "VIBE_ENABLE_TELEMETRY=false",
			},
		},
	}, err
}

// piKeys are the variables where Pi looks for the key of a provider.
var piKeys = map[string]string{
	"anthropic": "ANTHROPIC_API_KEY", "openai": "OPENAI_API_KEY", "google": "GEMINI_API_KEY", "mistral": "MISTRAL_API_KEY", "deepseek": "DEEPSEEK_API_KEY",
	"openrouter": "OPENROUTER_API_KEY", "opencode": "OPENCODE_API_KEY", "opencode-go": "OPENCODE_API_KEY",
}

func (j reviewJob) pi() (reviewProgram, error) {
	key, ok := piKeys[j.Provider]
	if !ok {
		return reviewProgram{}, fmt.Errorf("Pi has no provider %q", j.Provider) //nolint:staticcheck // a name
	}
	return reviewProgram{
		files: map[string]string{"agent/mcp.json": settingsJSON(jsonObject{"mcpServers": jsonObject{reviewtools.Name: jsonObject{
			"command": exec.Self.String(), "args": []string{"review-tools"}, "exposure": "direct", "env": jsonObject{key: ""},
		}}})},
		command: exec.Cmd{
			Bin: exec.Pi, Args: []string{
				"--agent-dir", reviewHome + "/agent", "--mode", "json", "--no-session", "--no-skills", "--no-prompt-templates", "--no-context-files", "--no-approve", "--offline",
				"--tools", "mcp__" + reviewtools.Name + "__*", "--provider", j.Provider, "--model", j.Model, "-p",
			},
			Env: []string{key + "=" + j.Key, "PI_OFFLINE=1", "PI_SKIP_VERSION_CHECK=1", serverCAs},
		},
	}, nil
}
