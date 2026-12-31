package ask

import (
	"encoding/json"
	"regexp"
	"strings"

	"bulwarkcp/internal/agent/exec"
)

// How each tool answers one question without its own functions, without a conversation that stays, and with the sign-in of the workspace.
// None starts in the project, whose settings could run commands. Tried with hostile projects, see ADR 053.

const (
	folderVariable = "BCP_ASK_FOLDER"
	// server is the name of our functions. It is ours alone, so that a person's own server doesn't take its place.
	server = "bcp_project"

	// Both belong to root. The second one has nothing but a plugin with our functions, the only way into Antigravity besides its home folder.
	emptyFolder  = "/usr/lib/bulwarkcp/coding/ask/empty"
	pluginFolder = "/usr/lib/bulwarkcp/coding/ask/antigravity"
	piExtension  = "/usr/lib/bulwarkcp/coding/ask/pi.js"

	maxTurns = "80"
)

type object = map[string]any

// inJSON is for our own values, which always have a form in JSON. Strings in it are also strings of TOML.
func inJSON(value any) string {
	text, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return string(text)
}

// run is what a tool needs. scratch is a private folder that goes away afterwards, session a new name for a conversation.
type run struct{ home, folder, scratch, model, question, session string }

var commands = map[string]func(run) exec.Cmd{
	"claude-code": claude, "codex": codex, "opencode": opencode, "antigravity": antigravity, "mistral-vibe": vibe, "pi": pi,
}

// forget deletes the conversation of a tool that has no option to keep none.
func forget(tool string, r run, said string) (c exec.Cmd, needed bool) {
	switch tool {
	case "opencode":
		c = opencode(r)
		c.Args = []string{"session", "delete", "--standalone", r.session}
	case "antigravity":
		id := conversation.FindStringSubmatch(said)
		if id == nil {
			return c, false
		}
		c = antigravity(r)
		c.Args = []string{"conversations", "clean", "--yes", id[1]}
	default:
		return c, false
	}
	c.Stdin = nil
	return c, true
}

var conversation = regexp.MustCompile(`"conversation_id":"([0-9a-f-]{36})"`)

func (r run) withModel(option string, args ...string) []string {
	if r.model != "" {
		args = append(args, option, r.model)
	}
	return args
}

func claude(r run) exec.Cmd {
	servers := inJSON(object{"mcpServers": object{server: object{"command": Program, "args": []string{filesMode}}}})
	return exec.Cmd{
		Bin: exec.Claude, Dir: emptyFolder, Stdin: strings.NewReader(r.question),
		Args: r.withModel("--model",
			"-p", "--tools", "", "--permission-prompts", "none", "--allowedTools", "mcp__"+server+"__*", "--setting-sources", "", "--settings", `{"disableAllHooks":true}`,
			"--strict-mcp-config", "--mcp-config", servers, "--no-session-persistence", "--output-format", "text", "--max-turns", maxTurns),
		Env: []string{"DISABLE_UPDATES=1", "DISABLE_TELEMETRY=1", "DISABLE_ERROR_REPORTING=1", "CLAUDE_CODE_MAX_RETRIES=2"},
	}
}

var codexOff = []string{
	"shell_tool", "unified_exec", "shell_snapshot", "multi_agent_v2", "apps", "hooks", "plugins", "remote_plugin", "plugin_sharing", "tool_suggest",
	"skill_mcp_dependency_install", "image_generation", "view_image", "sleep_tool", "goals", "memories", "browser_use", "browser_use_external",
	"computer_use", "in_app_browser", "workspace_dependencies", "daemon_auto_start", "daemon_updates", "external_agent_memory_import",
}

func codex(r run) exec.Cmd {
	args := []string{"exec", "--ignore-user-config", "--ignore-rules", "--ephemeral", "--skip-git-repo-check", "--color", "never", "-s", "read-only", "-C", emptyFolder}
	for _, setting := range []string{
		`approval_policy="never"`, `web_search="disabled"`, "project_doc_max_bytes=0", "check_for_update_on_startup=false", "analytics.enabled=false", "feedback.enabled=false",
		`history.persistence="none"`, "agents.enabled=false",
		"mcp_servers." + server + `={command=` + inJSON(Program) + `,args=["` + filesMode + `"],env_vars=["` + folderVariable + `"],required=true,default_tools_approval_mode="approve"}`,
	} {
		args = append(args, "-c", setting)
	}
	for _, name := range codexOff {
		args = append(args, "-c", "features."+name+"=false")
	}
	return exec.Cmd{Bin: exec.Codex, Dir: emptyFolder, Stdin: strings.NewReader(r.question), Args: append(r.withModel("-m", args...), "-")}
}

func opencode(r run) exec.Cmd {
	settings := inJSON(object{
		"share": "disabled", "autoupdate": false,
		"agents": object{"helper": object{"mode": "primary", "steps": 80, "permissions": []any{
			object{"action": "*", "resource": "*", "effect": "deny"}, object{"action": server + "_*", "resource": "*", "effect": "allow"},
		}}},
		"mcp": object{server: object{"type": "local", "enabled": true, "command": []string{Program, filesMode}}},
	})
	return exec.Cmd{
		Bin: exec.OpenCode, Dir: emptyFolder, Stdin: strings.NewReader(r.question),
		Args: r.withModel("--model", "run", "--standalone", "--title", "Question", "--archived", "--session", r.session, "--agent", "helper"),
		Env: []string{ // the sign-in is in the data folder, which stays that of the workspace
			"XDG_CONFIG_HOME=" + r.scratch, "OPENCODE_CONFIG_CONTENT=" + settings, "OPENCODE_DISABLE_AUTOUPDATE=1", "OPENCODE_CONFIG_PROJECT_DISABLE=1",
			"OPENCODE_DISABLE_PROJECT_CONFIG=1", "OPENCODE_DISABLE_CLAUDE_CODE=1", "NODE_USE_SYSTEM_CA=1",
		},
	}
}

func antigravity(r run) exec.Cmd {
	settings := inJSON(object{"permissions": object{
		"allow": []string{"mcp(bcp-project_" + server + "/*)"},
		"deny":  []string{"command(*)", "write_file(*)", "read_file(*)", "read_url(*)", "execute_url(*)", "download_url(*)", "unsandboxed(*)"},
	}})
	return exec.Cmd{
		Bin: exec.Antigravity, Dir: pluginFolder,
		Stdin: strings.NewReader(inJSON(object{"event": "user", "message": object{"role": "user", "content": r.question}}) + "\n"),
		Args:  r.withModel("--model", "--no-server", "--disable-slash-commands", "--settings", settings, "--input-format", "stream-json", "--output-format", "stream-json", "--print="),
		Env:   []string{"AGY_CLI_DISABLE_AUTO_UPDATE=1"},
	}
}

func vibe(r run) exec.Cmd {
	servers := inJSON([]any{object{"name": server, "transport": "stdio", "command": Program, "args": []string{filesMode}, "env": object{folderVariable: r.folder}}})
	env := []string{
		"VIBE_MCP_SERVERS=" + servers, "VIBE_SESSION_LOGGING__ENABLED=false", "VIBE_ENABLE_CONNECTORS=false", "VIBE_ENABLE_SUBAGENTS=false", "VIBE_ENABLE_BACKGROUND_PROCESSES=false",
		"VIBE_ENABLE_PR_MONITORING=false", "VIBE_ENABLE_MODEL_CATALOG=false",
		"VIBE_ENABLE_AUTO_UPDATE=false", "VIBE_ENABLE_UPDATE_CHECKS=false", "VIBE_ENABLE_TELEMETRY=false",
	}
	return exec.Cmd{
		Bin: exec.Vibe, Dir: emptyFolder, Stdin: strings.NewReader(r.question), Env: env,
		Args: r.withModel("--model", "--max-turns", maxTurns, "--enabled-tools", server+"_*", "--auto-approve", "-p"),
	}
}

func pi(r run) exec.Cmd {
	return exec.Cmd{
		Bin: exec.Pi, Dir: emptyFolder, Stdin: strings.NewReader(r.question),
		Args: r.withModel("--model", "--no-session", "--no-skills", "--no-prompt-templates", "--no-themes", "--no-context-files", "--no-approve", "--no-extensions",
			"-e", "builtin:mcp", "-e", piExtension, "--tools", "mcp__"+server+"__*", "-p"),
		Env: []string{"PI_SKIP_VERSION_CHECK=1", "NODE_USE_SYSTEM_CA=1"},
	}
}
