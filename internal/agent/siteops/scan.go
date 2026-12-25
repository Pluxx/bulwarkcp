package siteops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"
	"syscall"
	"time"

	"bulwarkcp/internal/agent/ops"
)

const (
	maxFindings = 500
	maxScanFile = 2 << 20
	scanTime    = 14 * time.Minute // below the timeout of the operation, so partial results arrive
	recentDays  = 14
	tinyScript  = 1500
)

const (
	request = `\$_(?:GET|POST|REQUEST|COOKIE|FILES)\b`
	decoder = `(?:base64_decode|gzinflate|gzuncompress|gzdecode|str_rot13|convert_uudecode|hex2bin|strrev|rawurldecode|urldecode)`
	runner  = `(?:eval|system|passthru|shell_exec|exec|popen|proc_open|pcntl_exec)`
	call    = `(?i:^|[^\w>:$])` // a function, not a method or a variable
)

var (
	phpExtension    = regexp.MustCompile(`(?i)\.(?:php[3-8]?|phtml|pht|inc)\z`)
	mediaExtension  = regexp.MustCompile(`(?i)\.(?:jpe?g|png|gif|ico|webp|avif|bmp|svg|woff2?|ttf|eot|mp[34]|webm|css)\z`)
	doubleExtension = regexp.MustCompile(`(?i)\.(?:jpe?g|png|gif|ico|webp|pdf|txt)\.(?:php[3-8]?|phtml|pht)\z`)
	uploadFolder    = regexp.MustCompile(`(?:\A|/)(?:wp-content/uploads|fileadmin|public/uploads|public/storage|public/media|pub/media|web/uploads|storage/app/public|sites/[^/]+/files)/|\A(?:uploads|files)/`)
	phpTag          = regexp.MustCompile(`(?i)<\?php\s`)
	prependSetting  = regexp.MustCompile(`(?im)^\s*auto_(?:prepend|append)_file\s*=\s*["']?([^"'\s]+)`)

	codeRules = []struct {
		match  *regexp.Regexp
		reason string
	}{
		{regexp.MustCompile(`(?i)` + call + `(?:eval|assert|create_function)\s*\(\s*@?\s*` + decoder + `\s*\(`), "runs code that is hidden by encoding"},
		{regexp.MustCompile(`(?i)` + call + `eval\s*\(\s*[^;]{0,120}?` + request), "runs code from a web request"},
		{regexp.MustCompile(`(?i)` + call + `assert\s*\(\s*@?` + request), "runs code from a web request"},
		{regexp.MustCompile(`(?i)` + call + runner + `\s*\(\s*[^;]{0,120}?` + request), "runs commands from a web request"},
		{regexp.MustCompile(`(?i)` + request + `\s*\[[^\]]{0,60}\]\s*\(`), "calls a function named by a web request"},
		{regexp.MustCompile(`(?i)` + call + `(?:include|require)(?:_once)?\s*\(?\s*@?(?:` + request + `|["']remote:)`), "loads code from a web request or another server"},
		{regexp.MustCompile(`(?i)` + call + `(?:call_user_func(?:_array)?|array_map|array_filter|array_walk|usort|register_shutdown_function)\s*\(\s*@?(?:` + request + `\s*\[|["'](?:assert|eval|system|passthru|shell_exec|exec|popen|create_function)["'])[^;]*` + request), "calls a function named by a web request"},
		{regexp.MustCompile(`(?i)` + call + `file_put_contents\s*\(\s*@?` + request), "writes files named by a web request"},
		{regexp.MustCompile(`(?:\$\{|\$GLOBALS\s*\[)\s*"\\x"`), "hides its variable names"},
	}
	evalCall     = regexp.MustCompile(`(?i)` + call + `eval\s*\(`)
	variableCall = regexp.MustCompile(`(?i)\$\w+\s*\(\s*@?` + request)
	assigned     = regexp.MustCompile(`(?i)\$(\w+)\s*=\s*@?\s*(?:` + request + `|` + decoder + `\s*\()`)
	runsVariable = regexp.MustCompile(`(?i)` + call + runner + `\s*\(\s*[^;]{0,60}?\$(\w+)\b`)
	requestUse   = regexp.MustCompile(request)
)

// Scan reports files that look like web shells. It changes nothing and leaves the judgment to a person.
func Scan(ctx context.Context, root *os.Root, _ ops.SiteScanIn) (out ops.SiteScanOut, err error) {
	limited, cancel := context.WithTimeout(ctx, scanTime)
	defer cancel()
	out.Findings = []string{}
	size := 0
	add := func(name, reason string) error {
		finding := printable(name + ": " + reason) // reasons may quote link targets and errors with names in them
		line, _ := json.Marshal(finding)
		if size += len(line) + 1; size > maxReply || len(out.Findings) == maxFindings {
			return errEnough
		}
		out.Findings = append(out.Findings, finding)
		return nil
	}
	err = walk(limited, root, ".", func(name string, e fs.DirEntry, err error) error {
		if err != nil {
			return add(name, "could not be read: "+err.Error())
		}
		if e.IsDir() {
			return nil
		}
		out.Scanned++
		for _, reason := range inspect(root, name, e) {
			if err := add(name, reason); err != nil {
				return err
			}
		}
		return nil
	})
	if errors.Is(err, errEnough) || (limited.Err() != nil && ctx.Err() == nil) {
		out.Findings, err = append(out.Findings, ".: the scan stopped early, there may be more"), nil
	}
	return out, err
}

func inspect(root *os.Root, name string, e fs.DirEntry) (reasons []string) {
	st, err := e.Info()
	if err != nil {
		return nil
	}
	if e.Type()&fs.ModeSymlink != 0 {
		if target, err := root.Readlink(name); err == nil && leavesApp(root, name, target) {
			return []string{"link that leads outside the site: " + target}
		}
		return nil
	}
	if !st.Mode().IsRegular() {
		return nil
	}
	if st.Mode()&(fs.ModeSetuid|fs.ModeSetgid) != 0 {
		reasons = append(reasons, "runs with the rights of its owner (setuid or setgid)")
	}
	isPHP, isMedia := phpExtension.MatchString(name), mediaExtension.MatchString(name)
	isIni := path.Base(name) == ".user.ini"
	if !isPHP && !isMedia && !isIni {
		return reasons
	}
	data, err := readStart(root, name)
	switch {
	case err != nil:
		return append(reasons, "could not be read")
	case isIni:
		if m := prependSetting.FindSubmatch(data); m != nil && path.Base(string(m[1])) != "wordfence-waf.php" {
			reasons = append(reasons, "loads "+string(m[1])+" before or after every script")
		}
		return reasons
	case isMedia:
		if phpTag.Match(data) {
			reasons = append(reasons, "media or style file with PHP code inside")
		}
		return reasons
	}
	php := reducePHP(string(data))
	if strings.Trim(php.code, "; \t\r\n") == "" { // such as WordPress' "Silence is golden" files
		return reasons
	}
	if doubleExtension.MatchString(name) {
		reasons = append(reasons, "PHP file that pretends to be another type")
	}
	if uploadFolder.MatchString(name) {
		reason := "PHP file in an upload folder"
		if changedRecently(st) {
			reason += ", new or changed in the last 14 days"
		}
		reasons = append(reasons, reason)
	}
	return append(reasons, suspiciousCode(php)...)
}

func leavesApp(root *os.Root, name, target string) bool {
	if path.IsAbs(target) {
		return !strings.HasPrefix(path.Clean(target)+"/", path.Clean(root.Name())+"/")
	}
	_, err := resolve(root, name)
	return err != nil && strings.Contains(err.Error(), "leads outside")
}

func readStart(root *os.Root, name string) ([]byte, error) {
	f, _, err := openFile(root, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxScanFile))
}

// changedRecently uses the inode's change time: unlike the modification time, a script cannot set it back.
func changedRecently(st fs.FileInfo) bool {
	sys, ok := st.Sys().(*syscall.Stat_t)
	return ok && time.Since(time.Unix(sys.Ctim.Unix())) < recentDays*24*time.Hour
}

func suspiciousCode(php phpSource) (reasons []string) {
	seen := map[string]bool{}
	add := func(reason string) {
		if !seen[reason] {
			seen[reason] = true
			reasons = append(reasons, reason)
		}
	}
	code := []byte(php.code)
	for _, rule := range codeRules {
		for _, m := range rule.match.FindAll(code, 20) {
			if !bytes.Contains(m, []byte("escapeshell")) {
				add(rule.reason)
				break
			}
		}
	}
	for _, command := range php.shell {
		if requestUse.MatchString(command) {
			add("runs commands from a web request")
		}
	}
	tainted := map[string]bool{}
	for _, m := range assigned.FindAllSubmatch(code, 1000) {
		tainted[string(m[1])] = true
	}
	for _, m := range runsVariable.FindAllSubmatch(code, 1000) {
		if tainted[string(m[1])] && !bytes.Contains(m[0], []byte("escapeshell")) {
			add("runs code or commands from decoded or requested data")
		}
	}
	if php.longest >= 2000 && evalCall.Match(code) {
		add("runs code next to a long encoded text")
	}
	if len(code) < tinyScript && variableCall.Match(code) {
		add("tiny script that calls a variable function with request data")
	}
	return reasons
}
