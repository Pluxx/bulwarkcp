package reviewtools

import "bulwarkcp/internal/lazyre"

var (
	// Settings and instructions of agents could steer the reviewer, and those of its runtime could start programs.
	agentNames = lazyre.New(`(?i)(^|/)(\.git|\.claude[^/]*|claude(\.local)?\.md|\.agents?|agents?(\.override)?\.md|\.gemini|gemini\.md|\.mcp\.json|\.opencode|opencode\.jsonc?|\.codex|\.cursor|\.cursorrules|\.pi|\.vibe|bunfig\.toml)(/|$)`)
	// Files that usually hold passwords or keys.
	secretNames = lazyre.New(`(?i)((^|/)(\.ssh|\.aws|\.azure|\.gnupg|\.kube|\.docker)/|(^|/)(\.env[^/]*|[^/]*\.env|\.envrc|\.npmrc|\.yarnrc(\.yml)?|\.netrc|_netrc|\.pgpass|\.my\.cnf|\.htpasswd|\.pypirc|\.git-credentials|kubeconfig|auth\.json|(client[_-]?)?(secrets?|credentials?)(\.(ya?ml|json|toml|ini|env|txt|conf|cfg|properties|xml|enc))?|service[_-]?account[^/]*\.json|id_(rsa|dsa|ecdsa|ed25519)[^/]*|wp-config[^/]*\.php|localconfiguration\.php|[^/]*\.(pem|key|p12|pfx|jks|keystore|kdbx|ppk|asc|gpg|age|tfstate|tfvars)(\.(bak|backup|old|orig|save|enc|txt|json))?)$|(^|/)secrets?/(.*/)?[^/.]+$|(^|/)secrets?/.*\.(ya?ml|json|env|txt|ini|toml|conf)$)`)
)

// Readable says whether the model of another company may see a file of a project, by its name.
func Readable(name string) bool {
	return !agentNames.MatchString(name) && !secretNames.MatchString(name)
}
