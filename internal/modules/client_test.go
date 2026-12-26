package modules

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// runner answers one call with whatever a test wants.
func runner(t *testing.T, answer func(net.Conn, Request)) Client {
	t.Helper()
	path := filepath.Join(t.TempDir(), "s")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			req, err := ReadRequest(bufio.NewReader(conn))
			if err != nil {
				t.Errorf("the request: %v", err)
			}
			answer(conn, req)
			conn.Close()
		}
	}()
	return Client{Socket: path}
}

func says(t *testing.T, line string) Client {
	return runner(t, func(c net.Conn, _ Request) { _, _ = io.WriteString(c, line+"\n") })
}

func request(call string) Request {
	req := Request{Call: call, Script: "x", Hosts: []string{"modrinth.com"}}
	if call == CallAction {
		req.Action = "add"
	}
	return req
}

func TestAsk(t *testing.T) {
	line := strings.ReplaceAll(`{"protocol":1,"blocks":[{"kind":"text","text":" one\u202e\ntwo\u0007 "},{"kind":"table","caption":"T","columns":["A\nB"],
		"rows":[{"cells":[{"text":"x\ny","url":"https://modrinth.com/mod/a?b=c"}],"buttons":[{"label":"Go","action":"go","args":null}]},{"cells":[{"text":""}],"buttons":null}]}]}`, "\n\t\t", "")
	a, err := says(t, line).Ask(t.Context(), request(CallPage))
	if err != nil {
		t.Fatal(err)
	}
	if got := a.Blocks[0].Text; got != "one\ntwo" {
		t.Errorf("text %q", got)
	}
	rows := a.Blocks[1].Rows
	if a.Blocks[1].Columns[0] != "A B" || rows[0].Cells[0].Text != "x y" || rows[0].Buttons[0].Args == nil || rows[1].Buttons == nil {
		t.Errorf("table %+v", a.Blocks[1])
	}
	change := `{"protocol":1,"change":{"title":"T","lines":null,"warnings":[],"fields":{"version":"1"},"env":{"MODS":"a\nb"},"notes":"{\"a\":1}"}}`
	a, err = says(t, change).Ask(t.Context(), request(CallAction))
	if err != nil || a.Change.Env["MODS"] != "a\nb" || a.Change.Lines == nil {
		t.Errorf("change %+v, %v", a.Change, err)
	}
	if _, err := says(t, `{"protocol":1}`).Ask(t.Context(), request(CallCheck)); err != nil {
		t.Errorf("check: %v", err)
	}
	_, err = says(t, `{"protocol":1,"failure":{"code":"refused","message":"No\u202e way\n`+strings.Repeat("x", 900)+`"}}`).Ask(t.Context(), request(CallPage))
	if f, ok := errors.AsType[*Failure](err); !ok || f.Code != "refused" || !strings.HasPrefix(f.Message, "No way x") || len([]rune(f.Message)) != maxFailure {
		t.Errorf("failure %v", err)
	}
}

func TestAskRefusesAnswers(t *testing.T) {
	button := `{"label":"x","action":"a","args":{}}`
	cell := func(rest string) string {
		return `{"kind":"table","caption":"c","columns":["a"],"rows":[{"cells":[{"text":"x"` + rest + `}],"buttons":[]}]}`
	}
	form := func(fields, args string) string {
		return `{"kind":"form","fields":[` + fields + `],"buttons":[{"label":"x","action":"a","args":{` + args + `}}]}`
	}
	many := func(n int, part string) string { return strings.TrimSuffix(strings.Repeat(part+",", n), ",") }
	blocks := map[string]string{
		"no blocks":             ``,
		"unknown kind":          `{"kind":"html","text":"x"}`,
		"unknown member":        `{"kind":"text","text":"x","html":"y"}`,
		"member of another":     `{"kind":"text","text":"x","buttons":[` + button + `]}`,
		"empty text":            `{"kind":"text","text":"\u200b"}`,
		"long text":             `{"kind":"text","text":"` + strings.Repeat("x", maxText+1) + `"}`,
		"unknown tone":          `{"kind":"notice","text":"x","tone":"red"}`,
		"too many blocks":       many(maxBlocks+1, `{"kind":"text","text":"x"}`),
		"table without name":    `{"kind":"table","columns":["a"],"rows":[]}`,
		"table without columns": `{"kind":"table","caption":"c","columns":[],"rows":[]}`,
		"cells and columns":     `{"kind":"table","caption":"c","columns":["a","b"],"rows":[{"cells":[{"text":"x"}],"buttons":[]}]}`,
		"too many rows":         `{"kind":"table","caption":"c","columns":["a"],"rows":[` + many(maxRows+1, `{"cells":[{"text":"x"}],"buttons":[]}`) + `]}`,
		"tone of a cell":        cell(`,"tone":"red"`),
		"http link":             cell(`,"url":"http://modrinth.com/"`),
		"foreign link":          cell(`,"url":"https://example.com/"`),
		"host below":            cell(`,"url":"https://a.modrinth.com/"`),
		"link with a user":      cell(`,"url":"https://modrinth.com@example.com/"`),
		"link with a password":  cell(`,"url":"https://a:b@modrinth.com/"`),
		"link with a port":      cell(`,"url":"https://modrinth.com:8443/"`),
		"link with a backslash": cell(`,"url":"https://modrinth.com\\@example.com/"`),
		"link with a break":     cell(`,"url":"https://modrinth.com/\na"`),
		"javascript link":       cell(`,"url":"javascript:alert(1)//modrinth.com"`),
		"link without scheme":   cell(`,"url":"//modrinth.com/"`),
		"no buttons":            `{"kind":"buttons","buttons":[]}`,
		"too many buttons":      `{"kind":"buttons","buttons":[` + many(maxButtons+1, button) + `]}`,
		"name of the action":    `{"kind":"buttons","buttons":[{"label":"x","action":"../a","args":{}}]}`,
		"argument is a number":  `{"kind":"buttons","buttons":[{"label":"x","action":"a","args":{"n":1}}]}`,
		"argument name":         `{"kind":"buttons","buttons":[{"label":"x","action":"a","args":{"N-1":"1"}}]}`,
		"long argument":         `{"kind":"buttons","buttons":[{"label":"x","action":"a","args":{"n":"` + strings.Repeat("x", maxArg+1) + `"}}]}`,
		"control in argument":   `{"kind":"buttons","buttons":[{"label":"x","action":"a","args":{"n":"\u0000"}}]}`,
		"form without fields":   form("", ""),
		"unknown type":          form(`{"name":"a","label":"A","type":"password","value":""}`, ""),
		"field twice":           form(`{"name":"a","label":"A","type":"text","value":""},{"name":"a","label":"A","type":"text","value":""}`, ""),
		"field and argument":    form(`{"name":"a","label":"A","type":"text","value":""}`, `"a":"1"`),
		"select without value":  form(`{"name":"a","label":"A","type":"select","value":"x","options":[{"value":"y","label":"Y"}]}`, ""),
		"options of a text":     form(`{"name":"a","label":"A","type":"text","value":"","options":[{"value":"y","label":"Y"}]}`, ""),
		"two buttons":           `{"kind":"form","fields":[{"name":"a","label":"A","type":"text","value":""}],"buttons":[` + button + `,` + button + `]}`,
	}
	lines := map[string]string{
		"no JSON":          `hello`,
		"other protocol":   `{"protocol":2,"blocks":[{"kind":"text","text":"x"}]}`,
		"nothing":          `{"protocol":1}`,
		"change on a page": `{"protocol":1,"change":{"title":"T","lines":[],"warnings":[],"fields":{},"env":{},"notes":""}}`,
		"two answers":      `{"protocol":1,"blocks":[{"kind":"text","text":"x"}],"failure":{"code":"script","message":"x"}}`,
		"unknown code":     `{"protocol":1,"failure":{"code":"ok","message":"x"}}`,
		"member twice":     `{"protocol":1,"protocol":1,"blocks":[{"kind":"text","text":"x"}]}`,
		"too large":        `{"protocol":1,"blocks":[{"kind":"text","text":"` + strings.Repeat("x", maxLine) + `"}]}`,
	}
	for name, block := range blocks {
		lines[name] = `{"protocol":1,"blocks":[` + block + `]}`
	}
	for name, line := range lines {
		_, err := says(t, line).Ask(t.Context(), request(CallPage))
		if f, ok := errors.AsType[*Failure](err); !ok || f.Code != "script" {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := says(t, lines["change on a page"]).Ask(t.Context(), request(CallAction)); err != nil {
		t.Errorf("the change itself is fine: %v", err)
	}
	for name, change := range map[string]string{
		"no title":  `"title":"","lines":[],"warnings":[],"fields":{},"env":{},"notes":""`,
		"env name":  `"title":"T","lines":[],"warnings":[],"fields":{},"env":{"a=b":"c"},"notes":""`,
		"env value": `"title":"T","lines":[],"warnings":[],"fields":{},"env":{"A":"\u0000"},"notes":""`,
		"notes":     `"title":"T","lines":[],"warnings":[],"fields":{},"env":{},"notes":"{"`,
	} {
		if _, err := says(t, `{"protocol":1,"change":{`+change+`}}`).Ask(t.Context(), request(CallAction)); err == nil {
			t.Errorf("change, %s: accepted", name)
		}
	}
	if _, err := says(t, `{"protocol":1,"blocks":[{"kind":"text","text":"x"}]}`).Ask(t.Context(), request(CallCheck)); err == nil {
		t.Error("check with blocks: accepted")
	}
}

func TestAskWithoutAnswer(t *testing.T) {
	_, err := Client{Socket: filepath.Join(t.TempDir(), "none")}.Ask(t.Context(), request(CallPage))
	if !errors.Is(err, ErrUnavailable) {
		t.Errorf("no socket: %v", err)
	}
	_, err = runner(t, func(net.Conn, Request) {}).Ask(t.Context(), request(CallPage))
	if f, ok := errors.AsType[*Failure](err); !ok || f.Code != "limit" {
		t.Errorf("a runner that was killed: %v", err)
	}
	path := filepath.Join(t.TempDir(), "s")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() { // like systemd with too many connections
		conn, err := l.Accept()
		if err == nil {
			time.Sleep(50 * time.Millisecond)
			conn.Close()
		}
	}()
	if _, err := (Client{Socket: path}).Ask(t.Context(), request(CallPage)); !errors.Is(err, ErrUnavailable) {
		t.Errorf("a connection that nobody reads: %v", err)
	}

	left := make(chan struct{})
	waits := runner(t, func(c net.Conn, _ Request) {
		_, _ = c.Read(make([]byte, 1)) // until the panel hangs up
		close(left)
	})
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := waits.Ask(ctx, request(CallPage)); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("canceled: %v", err)
	}
	select {
	case <-left:
	case <-time.After(5 * time.Second):
		t.Error("the runner doesn't notice that the panel has left")
	}
}

func TestAskRefusesRequests(t *testing.T) {
	c := says(t, `{"protocol":1}`)
	for name, change := range map[string]func(*Request){
		"call":     func(r *Request) { r.Call = "eval" },
		"host":     func(r *Request) { r.Hosts = []string{"127.0.0.1"} },
		"action":   func(r *Request) { r.Call, r.Action = CallAction, "A b" },
		"argument": func(r *Request) { r.Args = map[string]string{"a": "\x00"} },
		"script":   func(r *Request) { r.Script = strings.Repeat("x", MaxScript+1) },
		"notes":    func(r *Request) { r.Context.Notes = strings.Repeat("x", maxNotes+1) },
		"time":     func(r *Request) { r.Context.Clock = &Clock{} },
		"no time":  func(r *Request) { r.Call = CallTick },
		"console":  func(r *Request) { r.Context.Console = make([]Console, maxConsole+1) },
	} {
		req := request(CallPage)
		change(&req)
		_, err := c.Ask(t.Context(), req)
		if _, failure := errors.AsType[*Failure](err); err == nil || failure {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestTidyKeepsCharactersWhole(t *testing.T) {
	a := Answer{Blocks: []Block{{Kind: "table", Caption: "c", Columns: []string{"a"}, Rows: []Row{{Cells: []Cell{{Text: strings.Repeat("ä", 400)}}}}}}}
	a.Tidy()
	if got := []rune(a.Blocks[0].Rows[0].Cells[0].Text); len(got) != maxCell || got[len(got)-1] != '…' {
		t.Errorf("%d characters", len(got))
	}
}

// Which commands an app takes says its recipe. Here it is about what people see being what is sent.
func TestCommandsOfAnswers(t *testing.T) {
	ask := func(call, part string) error {
		req := request(call)
		if call == CallTick {
			req.Context.Clock = &Clock{}
		}
		_, err := says(t, `{"protocol":1,`+part+`}`).Ask(t.Context(), req)
		return err
	}
	change := func(commands string) string {
		return `"change":{"title":"T","lines":[],"warnings":[],"fields":{},"env":{},"notes":"","commands":[` + commands + `]}`
	}
	for name, c := range map[string][2]string{
		"ask on a page":     {CallPage, `"ask":{"commands":["list"]}`},
		"ask, then act":     {CallPage, `"ask":{"commands":["list"],"action":"home","args":{"a":"b"}}`},
		"ask in a tick":     {CallTick, `"ask":{"commands":["list"]}`},
		"keep":              {CallTick, `"keep":{"memo":"{}","commands":["say hi"]}`},
		"keep nothing":      {CallTick, `"keep":{}`},
		"change with words": {CallAction, change(`"kick Steve Größe zählt"`)},
	} {
		if err := ask(c[0], c[1]); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, c := range map[string][2]string{
		"ask nothing":            {CallPage, `"ask":{"commands":[]}`},
		"ask too much":           {CallPage, `"ask":{"commands":["a","a","a","a","a","a"]}`},
		"ask while checking":     {CallCheck, `"ask":{"commands":["list"]}`},
		"act from a tick":        {CallTick, `"ask":{"commands":["list"],"action":"home"}`},
		"arguments for nothing":  {CallPage, `"ask":{"commands":["list"],"args":{"a":"b"}}`},
		"keep on a page":         {CallPage, `"keep":{}`},
		"page in a tick":         {CallTick, `"blocks":[{"kind":"text","text":"x"}]`},
		"change in a tick":       {CallTick, change("")},
		"nothing in a tick":      {CallTick, `"protocol":1`},
		"two answers":            {CallPage, `"ask":{"commands":["list"]},"blocks":[{"kind":"text","text":"x"}]`},
		"memo is no JSON":        {CallTick, `"keep":{"memo":"{"}`},
		"large memo":             {CallTick, `"keep":{"memo":"\"` + strings.Repeat("x", maxMemo) + `\""}`},
		"line break":             {CallAction, change(`"say hi\nstop"`)},
		"invisible":              {CallAction, change(`"say h\u200bi"`)},
		"backwards":              {CallAction, change(`"say \u202ehi"`)},
		"color code of a screen": {CallAction, change(`"say \u001b[8mhi"`)},
		"two spaces":             {CallAction, change(`"say  hi"`)},
		"space at the end":       {CallAction, change(`"say hi "`)},
		"empty":                  {CallAction, change(`""`)},
		"long":                   {CallAction, change(`"` + strings.Repeat("x", MaxCommand+1) + `"`)},
		"too many":               {CallAction, change(strings.TrimSuffix(strings.Repeat(`"a",`, maxCommand+1), ","))},
	} {
		if _, ok := errors.AsType[*Failure](ask(c[0], c[1])); !ok {
			t.Errorf("%s: accepted", name)
		}
	}
}

// "Nothing to do" and "forget everything" look empty, but must not get lost on the way.
func TestEmptyAnswersArrive(t *testing.T) {
	empty, off := "", false
	send := func(call string, a Answer) Answer {
		t.Helper()
		req := request(call)
		if call == CallTick {
			req.Context.Clock = &Clock{}
		}
		got, err := runner(t, func(c net.Conn, _ Request) { _ = WriteAnswer(c, a) }).Ask(t.Context(), req)
		if err != nil {
			t.Fatalf("%s: %v", call, err)
		}
		return got
	}
	if a := send(CallTick, Answer{Keep: &Keep{}}); a.Keep == nil || a.Keep.Memo != nil {
		t.Errorf("nothing to do: %+v", a.Keep)
	}
	if a := send(CallTick, Answer{Keep: &Keep{Memo: &empty}}); a.Keep == nil || a.Keep.Memo == nil {
		t.Errorf("an empty memo: %+v", a.Keep)
	}
	if a := send(CallAction, Answer{Change: &Change{Title: "T", Background: &off}}); a.Change.Background == nil {
		t.Error("switching off got lost")
	}
}
