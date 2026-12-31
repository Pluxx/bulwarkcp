// Command textgen collects the texts that the server sends to the UI, so that they can be translated there. The API itself speaks
// English. Whatever is put into a sentence becomes {0}, {1} and so on.
package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const target = "web/src/lib/i18n/sentences.json"

var (
	folders = []string{"internal/acme", "internal/agent", "internal/api", "internal/apps", "internal/assistant", "internal/auth", "internal/costs", "internal/dnszone", "internal/features", "internal/issues", "internal/jobs", "internal/metrics", "internal/netguard", "internal/packs/llm/catalogue.go", "internal/packs/protocol", "internal/pagecache", "internal/panelupdate", "internal/policy", "internal/recipes", "internal/sftplink", "internal/siteconf"}
	// Texts of these calls never reach the UI.
	internalCalls = map[string]bool{"Error": true, "Warn": true, "Info": true, "Debug": true, "New": true, "Errorf": true, "MustCompile": true, "Println": true, "HasPrefix": true}
	// Their errors are answers to a form or the result of a job. They start with a small letter; the UI looks for the sentence.
	shownErrors = regexp.MustCompile(`^internal/(apps|auth|dnszone|issues|jobs|netguard|pagecache|sftplink|siteconf)/|^internal/acme/upload\.go$|^internal/agent/validate/validate\.go$|^internal/recipes/(render|values)\.go$`)
	// Findings in a Compose file, which start with a small letter: warn(rule, format, …).
	composeFindings = map[string]bool{"warn": true, "block": true, "never": true}
	// What these say, only AI models read.
	forModels = map[string]bool{"ai_diagnosis.go": true, "ai_labels.go": true, "packtest.go": true}
	namedJobs = map[string]bool{"applySite": true, "changeSite": true, "existingCron": true}
	titles    = map[string]bool{"Title": true, "title": true, "Detail": true, "Summary": true, "Cost": true, "Message": true}
	verb      = regexp.MustCompile(`%(\[\d+\])?[-+#0]*\d*(\.\d+)?[a-zA-Z]`)
	sentence  = regexp.MustCompile(`^(\{0\} )?[A-Z{][^\n]* [^\n]*$`)
	jobTitle  = regexp.MustCompile(`^[A-Z][A-Za-z ]+:? ?$`)
	openEnd   = regexp.MustCompile(`( of| in| for|:)$`)
	word      = regexp.MustCompile(`[A-Za-z]{3,}`)
	// Steps of the server that an error names for its log.
	steps = regexp.MustCompile(`^(read|start|install|stored|job|internal|unknown|pause|cancel|delete|look|plan|bring|dump|no|this function|env|port) .*|^(load the (app|interrupted|live release|repository of the app|site of the app|stack of|volumes of)|load release|open (a password|the variables) of the app|store (the (new release|password of the database|progress)|what the image is)|compare the databases|list the releases|empty the folder|note (that the database|the saved)|write the Compose|take the site offline|switch the site of)\b.*|^\{0\} has no (field|port) `)
	// Also what is said to an AI model.
	notText = regexp.MustCompile(`^(AND EXISTS|SQL_NO_CACHE|Duplicate entry|Traceback|Uncaught|BulwarkCP page|PHP (Fatal|Parse|\(Fatal)|FastCGI sent|Primary script|What became of|You summarize|Two to four|POST|SELECT|INSERT|UPDATE|DELETE|PRAGMA|WITH|Bearer|Content|Mozilla|GET|ReadWritePaths|CapabilityBoundingSet|DeviceAllow|InaccessiblePaths|BindReadOnlyPaths|TemporaryFileSystem|BulwarkCP site|Signature|Files\.Read(Write)?|Created-By|PRIVATE KEY|ENCRYPTED|Next elapse|No such file|Simplified Chinese|Is there a repository|You (are the|explain|turn|have reached your)|BulwarkCP (build|health check)|ERROR: |Host key verification|Permission denied \(|PGPASSWORD|Using custom model id|File exists|Address already in use|Unknown device type)\b|^(BCP|ERROR|AGY_ERROR): |^\{"|https?://\S+$|[;{]$|=\{?\d?\}?$`)
)

func main() {
	texts := map[string]bool{"{0}: {1}": true, "Load": true, ", between {0} and {1}": true, ", at least {0}": true, ", at most {0}": true} // "MariaDB: memory", "path: not a path inside the site"
	constants := map[string]string{}
	var files []*ast.File
	errorFiles, agentFiles := []*ast.File{}, []*ast.File{}
	for _, folder := range folders {
		err := filepath.WalkDir(folder, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.HasSuffix(path, ".gen.go") || forModels[filepath.Base(path)] {
				return err
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
			files = append(files, file)
			if shownErrors.MatchString(path) {
				errorFiles = append(errorFiles, file)
			}
			if strings.HasPrefix(path, "internal/agent/server/") {
				agentFiles = append(agentFiles, file)
			}
			return err
		})
		if err != nil {
			fail(err)
		}
	}
	for _, file := range files {
		for _, decl := range file.Decls { // a constant inside a function has a name that means something else elsewhere
			group, ok := decl.(*ast.GenDecl)
			if !ok || group.Tok != token.CONST {
				continue
			}
			for _, spec := range group.Specs {
				if spec := spec.(*ast.ValueSpec); len(spec.Names) == len(spec.Values) {
					for i, name := range spec.Names {
						if text, ok := literal(spec.Values[i]); ok {
							constants[name.Name] = text
						}
					}
				}
			}
		}
	}
	for _, file := range files {
		collect(file, constants, texts)
	}
	for _, file := range errorFiles {
		collectErrors(file, constants, texts)
	}
	for _, file := range agentFiles {
		collectAgentErrors(file, constants, texts)
	}
	if err := addRecipes(texts); err != nil {
		fail(err)
	}
	list := []string{}
	for text := range texts {
		if openEnd.MatchString(text) && texts[text+" {0}"] {
			continue // only the start of a title
		}
		if strings.HasPrefix(text, "(?") {
			continue // a regular expression
		}
		list = append(list, text)
	}
	slices.Sort(list)
	out, err := os.Create(target)
	if err != nil {
		fail(err)
	}
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	if err := enc.Encode(list); err != nil {
		fail(err)
	}
	if err := out.Close(); err != nil {
		fail(err)
	}
}

// addRecipes takes what the catalog of apps shows; names of apps stay as they are.
func addRecipes(texts map[string]bool) error {
	paths, err := filepath.Glob("recipes/docker/*.yaml")
	if err != nil {
		return err
	}
	for _, path := range paths {
		var recipe struct {
			Description string
			Notes       []string
			Fields      []struct {
				Label, Help  string
				Internal     bool
				OptionLabels []string `yaml:"option_labels"`
			}
			Ports    []struct{ Label string }
			Savegame struct{ Help string }
			Configs  []struct{ Help string }
		}
		data, err := os.ReadFile(path)
		if err == nil {
			err = yaml.Unmarshal(data, &recipe)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		shown := append(recipe.Notes, recipe.Description, recipe.Savegame.Help)
		for _, field := range recipe.Fields {
			if !field.Internal {
				shown = append(append(shown, field.Label, field.Help), field.OptionLabels...)
			}
		}
		for _, config := range recipe.Configs {
			shown = append(shown, config.Help)
		}
		for _, port := range recipe.Ports {
			shown = append(shown, port.Label)
		}
		for _, text := range shown {
			if word.MatchString(text) && !strings.HasPrefix(text, "https://") {
				texts[text] = true
			}
		}
	}
	return nil
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "textgen:", err)
	os.Exit(1)
}

func collect(root ast.Node, constants map[string]string, texts map[string]bool) {
	add := func(e ast.Expr, isTitle bool) {
		text := number(flatten(e, constants))
		plain := regexp.MustCompile(`\{\d+\}`).ReplaceAllString(text, "")
		if !word.MatchString(plain) || notText.MatchString(text) || !isTitle && !sentence.MatchString(text) || strings.Contains(text, "\n") {
			return
		}
		texts[text] = true
	}
	ast.Inspect(root, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ImportSpec:
			return false
		case *ast.CallExpr:
			if f, ok := n.Fun.(*ast.Ident); ok && f.Name == "state" && len(n.Args) == 4 { // of network connections
				add(n.Args[2], true)
			}
			if f, ok := n.Fun.(*ast.Ident); ok && composeFindings[f.Name] && len(n.Args) == 2 {
				add(n.Args[1], true)
			}
			if s, ok := n.Fun.(*ast.SelectorExpr); ok {
				if internalCalls[s.Sel.Name] {
					return false
				}
				if strings.HasSuffix(s.Sel.Name, "Job") || namedJobs[s.Sel.Name] { // these put the name of the object behind the title
					for _, arg := range n.Args {
						if text, ok := literal(arg); ok && jobTitle.MatchString(text) {
							texts[text+" {0}"] = true
						}
					}
					return true
				}
				if composeFindings[s.Sel.Name] && len(n.Args) > 1 {
					add(n.Args[1], true)
				}
			}
		case *ast.KeyValueExpr:
			if key, ok := n.Key.(*ast.Ident); ok && titles[key.Name] {
				add(n.Value, true)
			}
		case *ast.BinaryExpr:
			if n.Op == token.ADD {
				add(n, false)
				// Its parts are no texts of their own, but a call among them can hold some.
				for _, part := range []ast.Expr{n.X, n.Y} {
					if _, ok := part.(*ast.BasicLit); !ok {
						inspectParts(part, constants, texts)
					}
				}
				return false
			}
		case *ast.BasicLit:
			if text, ok := literal(n); ok && jobTitle.MatchString(text) && strings.HasSuffix(text, " ") && !notText.MatchString(text) {
				texts[text+"{0}"] = true
				return true
			}
			add(n, false)
		}
		return true
	})
}

// collectErrors takes errors.New and fmt.Errorf as whole sentences: "Not a domain name."
func collectErrors(root ast.Node, constants map[string]string, texts map[string]bool) {
	ast.Inspect(root, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 {
			return true
		}
		message := call.Args[0]
		switch f := call.Fun.(type) {
		case *ast.SelectorExpr:
			if f.Sel.Name != "New" && f.Sel.Name != "Errorf" {
				return true
			}
		case *ast.Ident:
			switch {
			case f.Name == "Message": // of package auth
			case f.Name == "pattern" && len(call.Args) == 2:
				message = call.Args[1]
			default:
				return true
			}
		default:
			return true
		}
		addError(message, constants, texts)
		return true
	})
}

func addError(message ast.Expr, constants map[string]string, texts map[string]bool) {
	text := number(flatten(message, constants))
	if !strings.Contains(text, " ") || !word.MatchString(strings.ReplaceAll(text, "{0}", "")) || steps.MatchString(text) {
		return
	}
	if !strings.HasSuffix(text, "}") && !strings.HasSuffix(text, ".") {
		text += "."
	}
	texts[strings.ToUpper(text[:1])+text[1:]] = true
}

// collectAgentErrors takes proto.Errorf(code, text, …), which the API passes on. It answers wrong input and missing things itself,
// and all other errors of the agent are for its log.
func collectAgentErrors(root ast.Node, constants map[string]string, texts map[string]bool) {
	ast.Inspect(root, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) < 2 {
			return true
		}
		f, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || f.Sel.Name != "Errorf" {
			return true
		}
		if from, ok := f.X.(*ast.Ident); !ok || from.Name != "proto" {
			return true
		}
		if code, _ := literal(call.Args[0]); code != "invalid" && code != "not_found" {
			addError(call.Args[1], constants, texts)
		}
		return true
	})
}

func inspectParts(e ast.Expr, constants map[string]string, texts map[string]bool) {
	if b, ok := e.(*ast.BinaryExpr); ok {
		for _, part := range []ast.Expr{b.X, b.Y} {
			if _, ok := part.(*ast.BasicLit); !ok {
				inspectParts(part, constants, texts)
			}
		}
		return
	}
	collect(e, constants, texts)
}

func literal(e ast.Expr) (string, bool) {
	l, ok := e.(*ast.BasicLit)
	if !ok || l.Kind != token.STRING {
		return "", false
	}
	text, err := strconv.Unquote(l.Value)
	return text, err == nil
}

const hole = "\x00"

func flatten(e ast.Expr, constants map[string]string) string {
	if text, ok := literal(e); ok {
		text = strings.ReplaceAll(text, "%%", "\x01")
		return strings.ReplaceAll(verb.ReplaceAllString(text, hole), "\x01", "%")
	}
	switch e := e.(type) {
	case *ast.BinaryExpr:
		if e.Op == token.ADD {
			return flatten(e.X, constants) + flatten(e.Y, constants)
		}
	case *ast.ParenExpr:
		return flatten(e.X, constants)
	case *ast.Ident:
		if text, ok := constants[e.Name]; ok {
			return text
		}
	case *ast.SelectorExpr:
		if text, ok := constants[e.Sel.Name]; ok {
			return text
		}
	case *ast.CallExpr:
		if s, ok := e.Fun.(*ast.SelectorExpr); ok && s.Sel.Name == "Sprintf" && len(e.Args) > 0 {
			return flatten(e.Args[0], constants)
		}
	}
	return hole
}

func number(text string) string {
	for i := 0; strings.Contains(text, hole); i++ {
		text = strings.Replace(text, hole, "{"+strconv.Itoa(i)+"}", 1)
	}
	return text
}
