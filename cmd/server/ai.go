package main

import (
	"errors"
	"os"
	"strings"

	"turtle-soup/internal/agent"
	"turtle-soup/internal/aiexec"
)

// 不设置执行进程地址时，主站沿用原来的百炼调用方式。
func newAIModel() (*agent.Qwen, func(), error) {
	addr := strings.TrimSpace(os.Getenv("AI_RUNTIME_ADDR"))
	if addr == "" {
		return agent.NewQwenFromEnv(), func() {}, nil
	}
	token := strings.TrimSpace(os.Getenv("AI_RUNTIME_TOKEN"))
	if len(token) < 32 {
		return nil, nil, errors.New("AI_RUNTIME_TOKEN 至少需要 32 个字节")
	}
	remote, err := aiexec.Dial(addr, token)
	if err != nil {
		return nil, nil, err
	}
	return agent.NewQwenWithRuntime(remote), func() { _ = remote.Close() }, nil
}
