package main

import "testing"

func TestNewAIModelUsesLocalOrRemoteExecution(t *testing.T) {
	t.Setenv("DASHSCOPE_API_KEY", "")
	t.Setenv("AI_RUNTIME_ADDR", "")
	t.Setenv("AI_RUNTIME_TOKEN", "")

	local, closeLocal, err := newAIModel()
	if err != nil || local == nil || local.Ready() {
		t.Fatalf("未配置密钥的本地模式：%v %v", local != nil, err)
	}
	closeLocal()

	t.Setenv("AI_RUNTIME_ADDR", "127.0.0.1:18086")
	if _, _, err := newAIModel(); err == nil {
		t.Fatal("远端执行配置缺少服务间令牌却启动成功")
	}
	t.Setenv("AI_RUNTIME_TOKEN", "fixture-0123456789-0123456789-0123456789")
	remote, closeRemote, err := newAIModel()
	if err != nil || remote == nil || !remote.Ready() || remote.Key != "" {
		t.Fatalf("远端执行不应依赖主站持有百炼密钥：%v", err)
	}
	closeRemote()
}
