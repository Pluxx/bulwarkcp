package ask

import (
	"encoding/json"
	"fmt"
	"io"

	"bulwarkcp/internal/coding"
)

// output reads what a tool prints. Those without a limit of their own print events, so that their rounds can be counted.
type output struct {
	tool    string
	enough  func() // the tool asked its model as often as it may
	rounds  int
	last    string
	problem string
	whole   tail // of a tool that prints only its answer
}

func (o *output) writer() io.Writer {
	read, ok := map[string]func([]byte){"codex": o.codex, "pi": o.pi, "antigravity": o.antigravity}[o.tool]
	if !ok {
		o.whole.max = 1 << 20
		return &o.whole
	}
	return &coding.Events{Each: func(line []byte) {
		if coding.Round(o.tool, line) {
			o.rounds++
		}
		if o.rounds > coding.MostRounds(o.tool) {
			o.enough()
		}
		read(line)
	}}
}

func (o *output) answer() string {
	if o.whole.max > 0 {
		return o.whole.text()
	}
	return o.last
}

func (o *output) codex(line []byte) {
	var e struct {
		Type, Message string
		Error         struct{ Message string }
		Item          struct{ Type, Text string }
	}
	if json.Unmarshal(line, &e) != nil {
		return
	}
	switch {
	case e.Type == "item.completed" && e.Item.Type == "agent_message":
		o.last = e.Item.Text
	case e.Type == "error": // it may try again
		o.problem = e.Message
	case e.Type == "turn.failed":
		o.problem = e.Error.Message
	case e.Type == "turn.completed":
		o.problem = ""
	}
}

func (o *output) pi(line []byte) {
	var e struct {
		Type    string
		Message struct {
			Role, StopReason, ErrorMessage string
			Content                        []struct{ Type, Text string }
		}
	}
	if json.Unmarshal(line, &e) != nil || e.Type != "message_end" || e.Message.Role != "assistant" {
		return
	}
	o.last, o.problem = "", e.Message.ErrorMessage
	for _, part := range e.Message.Content {
		if part.Type == "text" {
			o.last += part.Text
		}
	}
}

func (o *output) antigravity(line []byte) {
	var e struct {
		Event  string
		Result struct{ Status, Response, Error string }
	}
	if json.Unmarshal(line, &e) != nil || e.Event != "result" {
		return
	}
	if o.last = e.Result.Response; e.Result.Status == "ERROR" || e.Result.Error != "" {
		o.last, o.problem = "", "error: "+e.Result.Error
	}
}

// gate answers Antigravity before it uses a function, see hooks.json. It has no option without its own, some of which need no
// permission: they search the web or start further agents.
func gate(from io.Reader, to io.Writer) error {
	var in struct {
		Call struct {
			Name string
			Args struct{ ServerName string }
		} `json:"toolCall"`
	}
	err := json.NewDecoder(io.LimitReader(from, 4<<20)).Decode(&in)
	if err == nil && in.Call.Name == "call_mcp_tool" && in.Call.Args.ServerName == pluginServer {
		_, err := fmt.Fprintln(to, `{"decision":"allow"}`)
		return err
	}
	_, err = fmt.Fprintln(to, `{"decision":"deny","reason":"Only list_files, read_file and search of `+pluginServer+` work here."}`)
	return err
}
