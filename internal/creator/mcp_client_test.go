package creator

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"
)

type fixedReferences []Reference

func (c fixedReferences) PublicReferences(context.Context) ([]Reference, error) { return c, nil }

type timedOutCatalog struct{}

func (timedOutCatalog) PublicReferences(ctx context.Context) ([]Reference, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestCatalogMCPProcess(t *testing.T) {
	mode := os.Getenv("TURTLE_MCP_TEST_PROCESS")
	if mode == "" {
		return
	}
	var catalog Catalog = fixedReferences{{ID: 7, Title: "公开时钟", Surface: "时钟在关灯后停止走动。"}}
	if mode == "slow" {
		catalog = timedOutCatalog{}
	}
	if err := ServeMCP(context.Background(), os.Stdin, os.Stdout, Search{Catalog: catalog}); err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

func TestCatalogMCPHonorsCallerDeadline(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	client := NewCatalogMCP(func() *exec.Cmd {
		cmd := exec.Command(binary, "-test.run=^TestCatalogMCPProcess$")
		cmd.Env = []string{"TURTLE_MCP_TEST_PROCESS=slow"}
		return cmd
	})
	defer client.Close()
	handshake, stop := context.WithTimeout(t.Context(), 5*time.Second)
	_, err = client.connect(handshake)
	stop()
	if err != nil {
		t.Fatal(err)
	}
	query, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = client.Search(query, "时钟")
	if !errors.Is(err, errCatalogMCP) || !errors.Is(query.Err(), context.DeadlineExceeded) || time.Since(start) >= 2*time.Second {
		t.Fatalf("slow subprocess failed to honor the deadline: %v after %v", err, time.Since(start))
	}
}

func TestCatalogMCPUsesOneSessionAndReconnects(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var processes []*exec.Cmd
	client := NewCatalogMCP(func() *exec.Cmd {
		cmd := exec.Command(binary, "-test.run=^TestCatalogMCPProcess$")
		cmd.Env = []string{"TURTLE_MCP_TEST_PROCESS=1"}
		processes = append(processes, cmd)
		return cmd
	})
	defer client.Close()
	for range 2 {
		refs, err := client.Search(t.Context(), "时钟")
		if err != nil || len(refs) != 1 || refs[0].ID != 7 {
			t.Fatalf("public search through MCP: %v %v", refs, err)
		}
	}
	if len(processes) != 1 {
		t.Fatalf("expected one child process, got %d", len(processes))
	}
	if err := processes[0].Process.Kill(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-client.done:
	case <-time.After(5 * time.Second):
		t.Fatal("MCP did not observe the child exiting")
	}
	refs, err := client.Search(t.Context(), "时钟")
	if err != nil || len(refs) != 1 || len(processes) != 2 {
		t.Fatalf("expected a new session after child exits: %v, %v, %d", refs, err, len(processes))
	}
}

func TestCatalogMCPFallbackAndExplicitQuery(t *testing.T) {
	starts := 0
	client := NewCatalogMCP(func() *exec.Cmd {
		starts++
		return exec.Command("missing-catalog-mcp-" + strconv.Itoa(os.Getpid()))
	})
	defer client.Close()
	search := Search{
		MCP: client, Catalog: fixedReferences{{ID: 42, Title: "后台时钟", Surface: "大厅里的时钟多走了一格。"}},
	}
	if result, err := search.Find(t.Context(), "时钟", false); err != nil || result.Source != "" || starts != 0 {
		t.Fatalf("generated queries should stay local: %+v %v", result, err)
	}
	result, err := search.Find(t.Context(), "时钟", true)
	if err != nil || result.Source != "mcp_fallback" || len(result.References) != 1 || result.References[0].ID != 42 {
		t.Fatalf("catalog fallback: %+v %v", result, err)
	}
}
