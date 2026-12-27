package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
)

// The part of Docker's API that the helpers use as the stack user. The docker command takes the same things as arguments,
// which every local user can read.

type dockerContainer struct {
	ID     string `json:"Id"`
	State  string
	Labels map[string]string
	Mounts []struct{ Type, Source string }
}

// execCall is the input of the helper "stack-exec". Input is a line for the command's stdin.
type execCall struct {
	Project, Service string
	Command          []string
	Input            string
}

func stackExecHelper([]string) error {
	var call execCall
	if err := json.NewDecoder(os.Stdin).Decode(&call); err != nil {
		return fmt.Errorf("read the command: %w", err)
	}
	if len(call.Command) == 0 || os.Geteuid() == 0 {
		return errors.New("usage, as a stack user: stack-exec, with a command on stdin")
	}
	ctx, cancel := helperContext()
	defer cancel()
	code, err := dockerExec(ctx, call, os.Stdout)
	if err != nil {
		return err
	}
	if code != 0 {
		os.Exit(min(max(code, 1), 125))
	}
	return nil
}

func dockerExec(ctx context.Context, call execCall, out io.Writer) (code int, err error) {
	list, err := dockerContainers(ctx, []string{
		"com.docker.compose.project=" + call.Project, "com.docker.compose.service=" + call.Service, "com.docker.compose.oneoff=False",
	})
	if err != nil {
		return 0, err
	}
	if len(list) == 0 {
		return 0, fmt.Errorf("the service %s is not running", call.Service)
	}
	var created struct {
		ID string `json:"Id"`
	}
	err = dockerJSON(ctx, "POST", "/containers/"+list[0].ID+"/exec", map[string]any{
		"AttachStdin": call.Input != "", "AttachStdout": true, "AttachStderr": true, "Cmd": call.Command,
	}, &created)
	if err != nil {
		return 0, err
	}
	conn, resp, err := dockerRequest(ctx, "POST", "/exec/"+created.ID+"/start", map[string]any{"Detach": false, "Tty": false})
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	if call.Input != "" {
		if _, err := io.WriteString(conn, call.Input+"\n"); err != nil {
			return 0, err
		}
		if err := conn.CloseWrite(); err != nil {
			return 0, err
		}
	}
	if err := copyFrames(out, resp); err != nil {
		return 0, err
	}
	var done struct{ ExitCode int }
	err = dockerJSON(ctx, "GET", "/exec/"+created.ID+"/json", nil, &done)
	return done.ExitCode, err
}

// copyFrames joins stdout and stderr. Each frame starts with the stream in one byte, three empty ones and the length.
func copyFrames(out io.Writer, in io.Reader) error {
	var header [8]byte
	for {
		if _, err := io.ReadFull(in, header[:]); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if _, err := io.CopyN(out, in, int64(binary.BigEndian.Uint32(header[4:]))); err != nil {
			return err
		}
	}
}

type dockerError struct {
	Status  int
	Message string
}

func (e *dockerError) Error() string { return fmt.Sprintf("docker: %s (%d)", e.Message, e.Status) }

func isGone(err error) bool {
	var e *dockerError
	return errors.As(err, &e) && e.Status == http.StatusNotFound
}

func isConflict(err error) bool {
	var e *dockerError
	return errors.As(err, &e) && e.Status == http.StatusConflict
}

// dockerContainers lists the running containers with these labels.
func dockerContainers(ctx context.Context, labels []string) ([]dockerContainer, error) {
	filters, err := json.Marshal(map[string][]string{"label": labels})
	if err != nil {
		return nil, err
	}
	var list []dockerContainer
	err = dockerJSON(ctx, "GET", "/containers/json?filters="+url.QueryEscape(string(filters)), nil, &list)
	return list, err
}

func stopContainer(ctx context.Context, id string) error {
	return dockerJSON(ctx, "POST", "/containers/"+id+"/stop", nil, nil)
}

func dockerJSON(ctx context.Context, method, path string, body, out any) error {
	conn, resp, err := dockerRequest(ctx, method, path, body)
	if err != nil {
		return err
	}
	defer conn.Close()
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp).Decode(out)
}

// dockerRequest uses one connection per request; for "exec" both sides go on talking on it after the answer.
func dockerRequest(ctx context.Context, method, path string, body any) (*net.UnixConn, io.Reader, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, nil, err
	}
	socket := strings.TrimPrefix(os.Getenv("DOCKER_HOST"), "unix://")
	dialed, err := new(net.Dialer).DialContext(ctx, "unix", socket)
	if err != nil {
		return nil, nil, fmt.Errorf("connect to Docker: %w", err)
	}
	conn := dialed.(*net.UnixConn)
	context.AfterFunc(ctx, func() { conn.Close() })
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+path, bytes.NewReader(data))
	if err != nil {
		conn.Close()
		return nil, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if err := req.Write(conn); err != nil {
		conn.Close()
		return nil, nil, fmt.Errorf("ask Docker: %w", err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), req) //nolint:bodyclose // the caller closes the connection
	if err != nil {
		conn.Close()
		return nil, nil, fmt.Errorf("read Docker's answer: %w", err)
	}
	if resp.StatusCode >= 400 {
		defer conn.Close()
		var problem struct{ Message string }
		_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&problem)
		return nil, nil, &dockerError{resp.StatusCode, problem.Message}
	}
	return conn, resp.Body, nil
}

// dockerStream sends body, which may be long, and reads the messages that Docker answers with while it works. It reports a failure in
// one of them, after the answer has begun with "200 OK".
func dockerStream(ctx context.Context, path string, header http.Header, body io.Reader) error {
	socket := strings.TrimPrefix(os.Getenv("DOCKER_HOST"), "unix://")
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "unix", socket)
	}}
	defer transport.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://docker"+path, body)
	if err != nil {
		return err
	}
	for key, values := range header {
		req.Header[key] = values
	}
	resp, err := transport.RoundTrip(req)
	if err != nil {
		return fmt.Errorf("ask Docker: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= http.StatusBadRequest {
		var problem struct{ Message string }
		_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&problem)
		return &dockerError{resp.StatusCode, problem.Message}
	}
	for messages := json.NewDecoder(resp.Body); ; {
		var m struct{ Error string }
		err := messages.Decode(&m)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read Docker's answer: %w", err)
		}
		if m.Error != "" {
			return errors.New(m.Error)
		}
	}
}
