package server

import (
	"encoding/json"
	"strings"

	"bulwarkcp/internal/lazyre"
)

// loggedError is an error as a program wrote it, not masked yet.
type loggedError struct {
	kind, level string
	message     string
	exception   string // from the end of a traceback of Python
	file, line  string
	at          int64
	traceback   bool // its next line that isn't indented is the exception
	panicked    bool // of Go, whose functions aren't indented
}

func (e *loggedError) text() string {
	switch {
	case e.message == "":
		return e.exception
	case e.exception == "":
		return e.message
	}
	return e.message + ": " + e.exception
}

const pythonTraceback = "Traceback (most recent call last):"

var (
	traceLine = lazyre.New(`^(?:\s|#\d+ |Stack trace:|\[stacktrace\]|Caused by: |Next [\w\\]+: |goroutine \d+ |thrown in |"?[)}\]]+[,;]?$|The above exception was |During handling of the above )`)
	// The place of an error in a line of its stack trace: of PHP, Python, PHP again, Node.js and Go
	tracePlaces = []*lazyre.Regexp{
		lazyre.New(`thrown in (.+) on line (\d{1,7})$`), lazyre.New(`^\s*File "([^"]+)", line (\d{1,7})`), lazyre.New(`^#\d+ (/[^()]+)\((\d{1,7})\)`),
		lazyre.New(`(/[^\s():]+):(\d{1,7})(?::\d+)?\)?(?: \+0x[0-9a-f]+)?$`),
	}
)

// goesOn takes a line that belongs to the error.
func (e *loggedError) goesOn(line string) bool {
	switch {
	case line == pythonTraceback:
		e.traceback = true
		return true
	case !traceLine.MatchString(line) && (!e.panicked || !strings.HasSuffix(line, ")")):
		if e.traceback {
			e.exception, e.traceback = line, false
			return true
		}
		return false
	}
	if e.file != "" && !e.traceback { // Python names the place last, the others first
		return true
	}
	for _, place := range tracePlaces {
		if m := place.FindStringSubmatch(line); m != nil {
			e.file, e.line = m[1], m[2]
			break
		}
	}
	return true
}

var logLevels = map[string]string{
	"EMERGENCY": "fatal", "EMERG": "fatal", "ALERT": "fatal", "CRITICAL": "fatal", "CRIT": "fatal", "FATAL": "fatal", "PANIC": "fatal",
	"ERROR": "error", "ERR": "error", "SEVERE": "error", "WARNING": "warning", "WARN": "warning",
}

var (
	phpError   = lazyre.New(`^(?:PHP message: )?PHP ((?:Core |Compile |Recoverable |Catchable )?[Ff]atal error|(?:Core |Compile )?[Ee]rror|Parse error|(?:Core |Compile )?[Ww]arning): +(.+)$`)
	phpPlace   = lazyre.New(`^(.*) in (\S.*?)(?: on line |:)(\d{1,7})$`)
	monolog    = lazyre.New(`^(?:\[[^\]]{8,40}\] )?[\w.-]{1,60}\.(DEBUG|INFO|NOTICE|WARNING|ERROR|CRITICAL|ALERT|EMERGENCY): (.+)$`)
	uncaught   = lazyre.New(`^(?:Uncaught PHP Exception|Uncaught Exception) ([\w\\]+): "(.*)" at (\S+) line (\d{1,7})`)
	objectAt   = lazyre.New(` at (/[^\s"]+?):(\d{1,7})\)`)
	typo3      = lazyre.New(`^.{0,60}?\[(\w+)\] request="[^"]*" component="[^"]*": (.+)$`)
	typo3Place = lazyre.New(`,? thrown in file (\S+) in line (\d{1,7})`)
	generic    = lazyre.New(`^(|.{0,80}?[\s\[(<|])(FATAL|CRITICAL|PANIC|SEVERE|ERROR)(?:$|[\])>|:\s])[\s\])>|:-]*(.*)$`)
	otherLog   = lazyre.New(`["']|INFO|DEBUG|TRACE|WARN|NOTICE|GET |POST |HEAD `) // of an access log, or of another level
	lowerCase  = lazyre.New(`^(?:\[error\]|error:)\s*(.+)$`)
	exception  = lazyre.New(`^(?:Uncaught |Unhandled |uncaught |unhandled )?(?:[\w$]+[.\\])*[\w$]*(?:Error|Exception|Failure)(?: \[\w+\])?: `)
	// Answers to a visitor's mistake
	visitorFault = lazyre.New(`(?:NotFound|MethodNotAllowed|AccessDenied|BadRequest|Gone|Unauthorized|TooManyRequests|NotAcceptable)HttpException|SuspiciousOperation|ResourceNotFoundException|PageNotFoundException`)
)

// recognize returns nil for a line that isn't the first one of an error.
func recognize(line string) *loggedError {
	for _, try := range []func(string) *loggedError{recognizePHP, recognizeMonolog, recognizeTYPO3, recognizeJSON, recognizeApp} {
		if e := try(line); e != nil {
			if e.level == "" || e.message == "" && !e.traceback || visitorFault.MatchString(e.message) || e.kind == "app" && e.level == "warning" {
				return nil
			}
			return e
		}
	}
	return nil
}

func recognizePHP(line string) *loggedError {
	m := phpError.FindStringSubmatch(line)
	if m == nil {
		return nil
	}
	e := &loggedError{kind: "php", level: "fatal", message: m[2]}
	if strings.HasSuffix(strings.ToLower(m[1]), "warning") {
		e.level = "warning"
	}
	if place := phpPlace.FindStringSubmatch(e.message); place != nil {
		e.message, e.file, e.line = place[1], place[2], place[3]
	}
	return e
}

func recognizeMonolog(line string) *loggedError {
	m := monolog.FindStringSubmatch(line)
	if m == nil {
		return nil
	}
	return monologError(logLevels[m[1]], m[2])
}

// monologError takes a message, perhaps with its context behind it.
func monologError(level, message string) *loggedError {
	e := &loggedError{kind: "php", level: level, message: message}
	if at := strings.Index(message, ` {"`); at >= 0 {
		if m := lastMatch(objectAt, strings.ReplaceAll(message[at:], `\/`, "/")); m != nil {
			e.file, e.line = m[1], m[2]
		}
		e.message = message[:at]
	}
	e.message = strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(e.message, "[]"), "[] "))
	if m := uncaught.FindStringSubmatch(e.message); m != nil {
		e.message = "Uncaught " + m[1] + ": " + m[2]
		if e.file == "" {
			e.file, e.line = m[3], m[4]
		}
	}
	return e
}

// lastMatch: what a visitor sent stands in the message, before the place that the program adds.
func lastMatch(find *lazyre.Regexp, s string) []string {
	all := find.FindAllStringSubmatch(s, -1)
	if len(all) == 0 {
		return nil
	}
	return all[len(all)-1]
}

func recognizeTYPO3(line string) *loggedError {
	m := typo3.FindStringSubmatch(line)
	if m == nil {
		return nil
	}
	e := monologError(logLevels[strings.ToUpper(m[1])], strings.TrimSuffix(cutBefore(m[2], ` - {"`), " "))
	if place := lastMatch(typo3Place, e.message); place != nil { // an address stands behind it
		e.message, e.file, e.line = e.message[:strings.LastIndex(e.message, place[0])], place[1], place[2]
	}
	return e
}

func cutBefore(s, sep string) string {
	before, _, _ := strings.Cut(s, sep)
	return before
}

// recognizeJSON knows the fields of Monolog, pino, winston and bunyan.
func recognizeJSON(line string) *loggedError {
	if !strings.HasPrefix(line, `{"`) {
		return nil
	}
	var entry struct {
		Level     any    `json:"level"`
		LevelName string `json:"level_name"`
		Severity  string `json:"severity"`
		Message   string `json:"message"`
		Msg       string `json:"msg"`
	}
	if json.Unmarshal([]byte(line), &entry) != nil {
		return nil
	}
	if entry.LevelName != "" {
		return monologError(logLevels[entry.LevelName], entry.Message)
	}
	level := logLevels[strings.ToUpper(entry.Severity)]
	switch v := entry.Level.(type) {
	case string:
		level = logLevels[strings.ToUpper(v)]
	case float64:
		if v >= 60 {
			level = "fatal"
		} else if v >= 50 {
			level = "error"
		}
	}
	if entry.Message == "" {
		entry.Message = entry.Msg
	}
	return &loggedError{kind: "app", level: level, message: cutBefore(entry.Message, "\n")}
}

func recognizeApp(line string) *loggedError {
	if line == pythonTraceback {
		return &loggedError{kind: "app", level: "error", traceback: true}
	}
	if rest, ok := strings.CutPrefix(line, "panic: "); ok {
		return &loggedError{kind: "app", level: "fatal", message: "panic: " + rest, panicked: true}
	}
	if exception.MatchString(line) {
		return &loggedError{kind: "app", level: "error", message: line}
	}
	if m := lowerCase.FindStringSubmatch(line); m != nil {
		return &loggedError{kind: "app", level: "error", message: m[1]}
	}
	m := generic.FindStringSubmatch(line)
	if m == nil || m[1] != "" && (!strings.ContainsAny(m[1], "0123456789[") || otherLog.MatchString(m[1])) {
		return nil
	}
	return &loggedError{kind: "app", level: logLevels[m[2]], message: m[3]}
}

var (
	nginxEntry = lazyre.New(`^ \[(\w+)\] \d+#\d+: (?:\*\d+ )?(.+)$`)
	// What visitors do wrong, or what the site has forbidden them
	nginxVisitor = lazyre.New(`\(2: No such file or directory\)|\(20: Not a directory\)|\(36: File name too long\)|^access forbidden by |is forbidden$|is not found$|^user "|^no user/password|^client |^limiting |` +
		`^delaying request|SSL_|while SSL handshaking|Primary script unknown|^invalid |^recv\(\) failed.* while (?:waiting for|reading client) request`)
)

// recognizeNginx takes what follows the time. Behind ", client:" stands mostly what the visitor chose.
func recognizeNginx(line string) *loggedError {
	m := nginxEntry.FindStringSubmatch(line)
	if m == nil {
		return nil
	}
	if stderr, ok := strings.CutPrefix(m[2], `FastCGI sent in stderr: "`); ok && !strings.HasPrefix(stderr, "Primary script unknown") {
		return recognize(cutBefore(cutBefore(stderr, `" while reading `), "; PHP message: "))
	}
	level, message := logLevels[strings.ToUpper(m[1])], cutBefore(m[2], ", client: ")
	if level != "fatal" && level != "error" || nginxVisitor.MatchString(message) {
		return nil
	}
	if m[1] == "crit" { // one request that failed
		level = "error"
	}
	return &loggedError{kind: "web", level: level, message: message}
}
