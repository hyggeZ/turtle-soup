package aiexec

import "testing"

func TestCreatorProviderOverridesAreIndependent(t *testing.T) {
	t.Setenv("DASHSCOPE_API_KEY", "host-fixture")
	t.Setenv("QWEN_MODEL", "host-model")
	t.Setenv("QWEN_BASE_URL", "https://host.example.test/v1")
	t.Setenv("QWEN_REASONING_EFFORT", "low")
	t.Setenv("CREATOR_API_KEY", "   ")
	t.Setenv("CREATOR_BASE_URL", "")
	t.Setenv("CREATOR_MODEL", "  author-model ")
	t.Setenv("CREATOR_REASONING_EFFORT", "  ")
	host, player := NewProviderFromEnv(), NewCreatorProviderFromEnv()
	if player.Client == host.Client || player.Key != host.Key || player.BaseURL != host.BaseURL ||
		player.ReasoningEffort != "low" || player.Model != "author-model" || host.Model != "host-model" {
		t.Fatal("empty overrides should inherit host settings without sharing mutable state")
	}
	t.Setenv("CREATOR_API_KEY", " author-fixture ")
	t.Setenv("CREATOR_BASE_URL", " https://author.example.test/v1 ")
	t.Setenv("CREATOR_MODEL", " ")
	t.Setenv("CREATOR_REASONING_EFFORT", " none ")
	player = NewCreatorProviderFromEnv()
	if player.Key != "author-fixture" || player.BaseURL != "https://author.example.test/v1" ||
		player.ReasoningEffort != "none" || player.Model != "host-model" {
		t.Fatal("creator overrides should be normalized and applied field by field")
	}
}
