package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/policy"
	"bulwarkcp/internal/store/db"
)

// The bridge lets an AI app use the panel over SSH: the app speaks to this program through its input and output, and
// this program passes each message on to the panel. The panel needs no open port for it.
const (
	mcpAddress  = "http://127.0.0.1:8443/api/mcp" // not localhost: a site could listen on ::1
	mcpSession  = 7 * 24 * time.Hour
	mcpMessage  = 1 << 20
	mcpAnswer   = 8 << 20
	mcpParallel = 4
	mcpLifetime = time.Hour // at most; the policy can ask for less
)

type bridge struct {
	url    string
	client *http.Client
	// fresh returns a token; renew asks for a new one because the last was refused.
	fresh func(ctx context.Context, renew bool) (string, error)
	// refused gets a value once the panel takes no token of this program any more.
	refused chan struct{}
	mu      sync.Mutex // around out
	out     io.Writer
}

// mcpWithToken runs the bridge for people without root, with a token that an owner made in the panel.
func mcpWithToken(file string) error {
	raw, err := os.ReadFile(file) //nolint:gosec // the file of the person who runs this
	if err != nil {
		return err
	}
	token := strings.TrimSpace(string(raw))
	return newBridge(os.Stdout, func(context.Context, bool) (string, error) { return token, nil }).run(context.Background(), os.Stdin)
}

// mcpAsAgent makes its own short tokens. The SSH key that got the person here is the proof.
func mcpAsAgent(ctx context.Context, p *panel, args []string) error {
	f := flag.NewFlagSet("mcp", flag.ContinueOnError)
	name := f.String("agent", "", "name of the agent, as in the panel")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *name == "" || f.NArg() > 0 {
		return errors.New("use: bulwarkcp mcp --agent <name>, or --token-file <file>")
	}
	agents, err := p.st.ListAgents(ctx, db.ListAgentsParams{Now: time.Now().Unix()})
	if err != nil {
		return err
	}
	var agent *db.AiAgent
	for _, a := range agents {
		if a.AiAgent.Name == *name {
			agent = &a.AiAgent
		}
	}
	if agent == nil {
		return fmt.Errorf("there is no agent %q", *name)
	}
	if err := p.audit(ctx, "mcp", agent.Name); err != nil {
		return err
	}
	keys := &sshTokens{p: p, agentID: agent.ID}
	defer keys.drop()
	return newBridge(os.Stdout, keys.get).run(ctx, os.Stdin)
}

type sshTokens struct {
	p       *panel
	agentID int64
	mu      sync.Mutex
	id      int64
	userID  int64
	token   string
	renewAt time.Time
}

func (t *sshTokens) get(ctx context.Context, renew bool) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !renew && t.token != "" && time.Now().Before(t.renewAt) {
		return t.token, nil
	}
	agent, err := t.p.st.GetAgent(ctx, t.agentID)
	if err != nil {
		return "", errors.New("the agent was deleted")
	}
	rules, err := policy.Parse(agent.Policy)
	if err != nil {
		return "", err
	}
	all, err := t.p.st.Setting(ctx, "agents_paused")
	if err != nil {
		return "", err
	}
	if (all != "" && all != "0") || agent.Paused != 0 || rules.Expired(time.Now()) {
		return "", errors.New("the agent is paused or its policy has expired")
	}
	lifetime := min(time.Duration(rules.TokenMinutes)*time.Minute, mcpLifetime)
	old := t.id
	id, token, err := (&auth.Service{Store: t.p.st, Box: t.p.box}).NewAPIToken(ctx, agent.OwnerID, &agent.ID, agent.Name+" (SSH)", false, lifetime)
	if err != nil {
		return "", err
	}
	if old != 0 { // a call may still be running with it
		time.AfterFunc(5*time.Minute, func() { t.remove(old, agent.OwnerID) })
	}
	t.id, t.userID, t.token, t.renewAt = id, agent.OwnerID, token, time.Now().Add(lifetime*3/4)
	return token, nil
}

func (t *sshTokens) remove(id, userID int64) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = t.p.st.DeleteToken(ctx, db.DeleteTokenParams{ID: id, UserID: userID})
}

func (t *sshTokens) drop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.id != 0 {
		t.remove(t.id, t.userID)
	}
}

func newBridge(out io.Writer, fresh func(context.Context, bool) (string, error)) *bridge {
	return &bridge{url: mcpAddress, client: &http.Client{Timeout: 3 * time.Minute}, fresh: fresh, refused: make(chan struct{}, 1), out: out}
}

var errRefused = errors.New("the panel refused the token")

// run ends with the input, or when the panel refuses even a new token. After a database came back from a backup, this program still has
// the old one open, and only a new start helps. Apps start it again by themselves or when asked.
func (b *bridge) run(ctx context.Context, in io.Reader) error {
	done := make(chan error, 1)
	go func() { done <- b.serve(ctx, in) }() // it may wait for input forever; the program ends without it
	select {
	case err := <-done:
		return err
	case <-b.refused:
		return errRefused
	}
}

func (b *bridge) serve(ctx context.Context, in io.Reader) error {
	lines := bufio.NewScanner(in)
	lines.Buffer(make([]byte, 0, 64<<10), mcpMessage)
	slots := make(chan struct{}, mcpParallel)
	var running sync.WaitGroup
	for lines.Scan() {
		message := bytes.Clone(bytes.TrimSpace(lines.Bytes()))
		if len(message) == 0 {
			continue
		}
		slots <- struct{}{}
		running.Go(func() {
			defer func() { <-slots }()
			b.pass(ctx, message)
		})
	}
	running.Wait()
	return lines.Err()
}

func (b *bridge) pass(ctx context.Context, message []byte) {
	answer, err := b.ask(ctx, message)
	if err != nil {
		var request struct {
			ID json.RawMessage `json:"id"`
		}
		if json.Unmarshal(message, &request) != nil || len(request.ID) == 0 {
			fmt.Fprintln(os.Stderr, "bulwarkcp:", err)
			if errors.Is(err, errRefused) {
				b.end()
			}
			return
		}
		answer, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "id": request.ID, "error": map[string]any{"code": -32000, "message": err.Error()}})
	}
	var line bytes.Buffer
	if len(answer) == 0 || json.Compact(&line, answer) != nil {
		return
	}
	line.WriteByte('\n')
	b.write(line.Bytes())
	if errors.Is(err, errRefused) {
		b.end()
	}
}

func (b *bridge) write(line []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, _ = b.out.Write(line)
}

func (b *bridge) end() {
	select {
	case b.refused <- struct{}{}:
	default:
	}
}

func (b *bridge) ask(ctx context.Context, message []byte) ([]byte, error) {
	for _, renew := range []bool{false, true} {
		token, err := b.fresh(ctx, renew)
		if err != nil {
			return nil, err
		}
		r, err := http.NewRequestWithContext(ctx, http.MethodPost, b.url, bytes.NewReader(message))
		if err != nil {
			return nil, err
		}
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		res, err := b.client.Do(r)
		if err != nil {
			return nil, errors.New("the panel can't be reached")
		}
		body, err := io.ReadAll(io.LimitReader(res.Body, mcpAnswer))
		res.Body.Close()
		switch {
		case err != nil:
			return nil, errors.New("the answer of the panel broke off")
		case res.StatusCode == http.StatusUnauthorized && !renew:
			continue
		case res.StatusCode == http.StatusUnauthorized:
			return nil, errRefused
		case res.StatusCode >= http.StatusBadRequest:
			var problem struct {
				Message string `json:"message"`
			}
			if json.Unmarshal(body, &problem) == nil && problem.Message != "" {
				return nil, errors.New(problem.Message)
			}
			return nil, fmt.Errorf("the panel answered with status %d", res.StatusCode)
		}
		return body, nil
	}
	return nil, errRefused
}
