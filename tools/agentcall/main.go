// Command agentcall sends one operation to the agent, for development in the VM:
// agentcall site.usage '{"name":"demo"}'
package main

import (
	"encoding/json"
	"fmt"
	"net"
	"os"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: agentcall <op> <json>")
		os.Exit(2)
	}
	conn, err := net.Dial("unix", "/run/bulwarkcp/agent.sock")
	if err == nil {
		err = proto.Write(conn, proto.Request{Version: ops.ProtocolVersion, Actor: "dev", Op: os.Args[1], Input: json.RawMessage(os.Args[2])})
	}
	for err == nil {
		var r proto.Response
		if err = proto.Read(conn, &r); err != nil {
			break
		}
		if !r.Done {
			fmt.Fprintln(os.Stderr, "|", r.Log)
			continue
		}
		if r.Error != nil {
			fmt.Fprintf(os.Stderr, "error %s: %s\n", r.Error.Code, r.Error.Message)
			os.Exit(1)
		}
		fmt.Println(string(r.Output))
		return
	}
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
