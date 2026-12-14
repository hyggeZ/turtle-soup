package creator

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"turtle-soup/internal/harness"
)

var errCatalogMCP = errors.New("公开题库 MCP 不可用")

// CatalogMCP calls the one read-only public catalog tool over stdio.
type CatalogMCP struct {
	client  *mcp.Client
	command func() *exec.Cmd
	access  chan struct{}
	session *mcp.ClientSession
	done    chan struct{}
	closed  bool
}

func NewCatalogMCP(command func() *exec.Cmd) *CatalogMCP {
	return &CatalogMCP{
		client:  mcp.NewClient(&mcp.Implementation{Name: "turtle-soup-creator", Version: "1.0.0"}, nil),
		command: command, access: make(chan struct{}, 1),
	}
}

func (c *CatalogMCP) Search(ctx context.Context, query string) ([]Reference, error) {
	if !boundedText(query, 1, 160) {
		return nil, errCatalogMCP
	}
	// The first lookup includes the database-backed child's startup and discovery.
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	session, err := c.connect(ctx)
	if err != nil {
		return nil, err
	}
	callCtx, stopCall := context.WithTimeout(ctx, 3*time.Second)
	defer stopCall()
	reply, err := session.CallTool(callCtx, &mcp.CallToolParams{
		Name: "search_public", Arguments: map[string]string{"query": strings.TrimSpace(query)},
	})
	if err != nil || reply == nil || reply.IsError || len(reply.Content) != 1 {
		return nil, fmt.Errorf("%w: tool call", errCatalogMCP)
	}
	value, ok := reply.Content[0].(*mcp.TextContent)
	var result SearchResult
	if !ok || len(value.Text) > 24<<10 || harness.DecodeObject([]byte(value.Text), &result) != nil ||
		result.Mode != "keyword" || result.References == nil || len(result.References) > 5 {
		return nil, fmt.Errorf("%w: result contract", errCatalogMCP)
	}
	seen := make(map[int64]bool, len(result.References))
	for _, ref := range result.References {
		if ref.ID <= 0 || seen[ref.ID] || !boundedText(ref.Title, 1, 80) || !boundedText(ref.Surface, 1, 600) {
			return nil, fmt.Errorf("%w: reference contract", errCatalogMCP)
		}
		seen[ref.ID] = true
	}
	return result.References, nil
}

func (c *CatalogMCP) connect(ctx context.Context) (*mcp.ClientSession, error) {
	select {
	case c.access <- struct{}{}:
		defer func() { <-c.access }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if c.closed {
		return nil, errCatalogMCP
	}
	if c.session != nil {
		select {
		case <-c.done:
		default:
			return c.session, nil
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	session, err := c.client.Connect(ctx, &mcp.CommandTransport{Command: c.command()}, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: initialize", errCatalogMCP)
	}
	list, err := session.ListTools(ctx, nil)
	if err == nil && list != nil {
		for _, tool := range list.Tools {
			if tool != nil && tool.Name == "search_public" && tool.Annotations != nil && tool.Annotations.ReadOnlyHint {
				done := make(chan struct{})
				c.session, c.done = session, done
				go func() {
					_ = session.Wait()
					close(done)
				}()
				return session, nil
			}
		}
	}
	_ = session.Close()
	return nil, fmt.Errorf("%w: tool discovery", errCatalogMCP)
}

func (c *CatalogMCP) Close() {
	c.access <- struct{}{}
	defer func() { <-c.access }()
	c.closed = true
	if c.session != nil {
		_ = c.session.Close()
	}
}
