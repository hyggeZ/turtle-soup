package agent

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestContextHistoryKeepsRecentAndOlderEvidence(t *testing.T) {
	older := []Exchange{
		{Question: "‘海燕’指备用件吗？", Answer: "是"},
		{Question: "‘海燕号’已经入港了吗？", Answer: "否"},
		{Question: "木夹倒扣以后还在窗边吗？", Answer: "是"},
		{Question: "木夹倒扣以后还在窗边吗？", Answer: "是"},
		{Question: "‘海燕’指原来的断件吗？", Answer: "否"},
	}
	recent := make([]Exchange, historyTurns)
	for i := range recent {
		recent[i] = Exchange{Question: "钟楼靠近广场吗？", Answer: "是"}
	}
	history := append(slices.Clone(older), recent...)
	data, excerpt, err := contextHistory(history, "按前文，“海燕”和「木夹倒扣」相关吗？")
	if err != nil || !excerpt || len(data) > historyBytes {
		t.Fatalf("早期证据未加入：excerpt=%v bytes=%d err=%v", excerpt, len(data), err)
	}
	var got []Exchange
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	want := append([]Exchange{older[0], older[2], older[3], older[4]}, recent...)
	if !slices.Equal(got, want) {
		t.Fatal("应保留近期历史、重复次数、不同判定及原序")
	}
}

func TestContextHistoryKeepsNewestEvidenceUnderLimits(t *testing.T) {
	const input = "“海燕”的旧线索有哪些？"
	history := numberedContextHistory(historyTurns + contextEvidenceTurns + 2)
	for i := range contextEvidenceTurns + 2 {
		history[i] = Exchange{Question: fmt.Sprintf("旧线索 %d 引用了‘海燕’吗？", i), Answer: "是"}
	}
	assertContextExcerpt(t, history, input, history[2:])

	// 最新候选放不进证据预算，其余新近且完整的关联问答仍可选。
	history[contextEvidenceTurns+1].Question += strings.Repeat("问", contextEvidenceBytes)
	want := append(slices.Clone(history[1:contextEvidenceTurns+1]), history[contextEvidenceTurns+2:]...)
	assertContextExcerpt(t, history, input, want)
}

func TestContextHistoryKeepsRecentWhenNoUsefulEvidenceFits(t *testing.T) {
	history := numberedContextHistory(35)
	definition := "‘海燕’指备用件吗？"
	history[0] = Exchange{Question: definition, Answer: "否"}
	assertContextFallback(t, history, "海燕在哪里？")
	assertContextFallback(t, history[:14], "‘海燕’在哪里？")
	history[0].Question += strings.Repeat("问", contextEvidenceBytes)
	assertContextFallback(t, history, "‘海燕’在哪里？")
}

func TestContextHistoryKeepsRecentAliasDefinition(t *testing.T) {
	older := []Exchange{{Question: "‘海燕’是朝北的门吗？", Answer: "是"}}
	recent := make([]Exchange, historyTurns)
	for i := range recent {
		recent[i] = Exchange{Question: "这是入口吗？", Answer: "无关"}
	}
	recent[len(recent)-1] = Exchange{Question: "改名后，‘海燕’表示东门吗？", Answer: "是"}
	history := append(older, recent...)
	assertContextFallback(t, history, "按最新说法，“海燕”是北门吗？")
}

func TestContextHistoryEarlierThanOld64Window(t *testing.T) {
	history := numberedContextHistory(contextHistoryTurns + 1)
	history[0] = Exchange{Question: "最早的约定把指示牌叫‘铜羽’吗？", Answer: "是"}
	history[1] = Exchange{Question: "车站的备用牌叫‘铜羽’吗？", Answer: "是"}
	// 近期只提到过，尚未给出新定义。无引号输入应仍找回确认过的定义。
	history[len(history)-1] = Exchange{Question: "‘铜羽’就在这里吗？", Answer: "无关"}
	want := append([]Exchange{history[1]}, history[len(history)-historyTurns:]...)
	assertContextExcerpt(t, history, "铜羽在车站里使用过吗？", want)
	assertContextFallback(t, history, "‘铜羽号’在哪里？")
}

func TestContextHistoryCanDistinguishASCIIAndLiteralQuestions(t *testing.T) {
	history := numberedContextHistory(50)
	history[2] = Exchange{Question: "备用钥匙的代号叫‘A1’吗？", Answer: "是"}
	history[5] = Exchange{Question: "楼道门在停电时关闭了吗？", Answer: "否"}
	assertContextFallback(t, history, "A10在这里吗？")
	assertContextFallback(t, history, "XA1在这里吗？")
	assertContextExcerpt(t, history, "A1在哪里？", append([]Exchange{history[2]}, history[26:]...))
	assertContextExcerpt(t, history, "楼道门在停电时关闭了吗?", append([]Exchange{history[5]}, history[26:]...))
}

func TestContextHistoryUsesActualByteBoundaryAndReservesEvidence(t *testing.T) {
	history := numberedContextHistory(38)
	for i := range history {
		history[i].Question += strings.Repeat("叙", 70)
	}
	recent, start, err := encodeHistoryTail(history, historyTurns, historyBytes)
	if err != nil || start <= len(history)-historyTurns {
		t.Fatalf("夹具必须因字节而丢掉名义上的近期问答：start=%d err=%v", start, err)
	}
	evidence := Exchange{Question: "车站的备用钥匙叫‘火车票’吗？" + strings.Repeat("记", 180), Answer: "是"}
	history[start-1] = evidence
	data, excerpt, err := contextHistory(history, "刚才的火车票关联哪扇门？")
	if err != nil || !excerpt || len(data) > historyBytes {
		t.Fatalf("旧证据回查未遵守总预算：excerpt=%t bytes=%d err=%v", excerpt, len(data), err)
	}
	var got, base []Exchange
	if json.Unmarshal(data, &got) != nil || json.Unmarshal(recent, &base) != nil || len(got) < 2 {
		t.Fatal("结果应同时包含证据和近期历史")
	}
	if got[0] != evidence || len(got)-1 >= len(base) || !slices.Equal(got[1:], history[len(history)-len(got)+1:]) {
		t.Fatal("应为位于实际边界前的证据预留空间，并保持剩余近期问答的顺序")
	}
}

func TestHistoryEvaluationStrategies(t *testing.T) {
	history := numberedContextHistory(101)
	history[1] = Exchange{Question: "窗边的提示物叫‘铜羽’吗？", Answer: "是"}
	input := "铜羽出现过吗？"
	for _, test := range []struct {
		strategy ContextStrategy
		want     []Exchange
		excerpt  bool
	}{
		{ContextRecent, history[77:], false},
		{ContextFull, history[1:], false},
		{ContextRetrieved, append([]Exchange{history[1]}, history[77:]...), true},
	} {
		data, excerpt, err := EncodeHistoryForEvaluation(history, input, test.strategy)
		var got []Exchange
		if err != nil || excerpt != test.excerpt || json.Unmarshal(data, &got) != nil || !slices.Equal(got, test.want) {
			t.Fatalf("历史消融输出不符：strategy=%s excerpt=%t len=%d err=%v", test.strategy, excerpt, len(got), err)
		}
	}
	if _, _, err := EncodeHistoryForEvaluation(history, input, ContextStrategy("unknown")); err == nil {
		t.Fatal("应拒绝未知历史策略")
	}
}

func numberedContextHistory(n int) []Exchange {
	history := make([]Exchange, n)
	for i := range history {
		history[i] = Exchange{Question: fmt.Sprintf("第 %d 条普通问答？", i+1), Answer: "否"}
	}
	return history
}

func assertContextExcerpt(t *testing.T, history []Exchange, input string, want []Exchange) {
	t.Helper()
	data, excerpt, err := contextHistory(history, input)
	var got []Exchange
	if err != nil || !excerpt || len(data) > historyBytes || json.Unmarshal(data, &got) != nil || !slices.Equal(got, want) {
		t.Fatalf("检索结果不符：excerpt=%t bytes=%d 问答=%v err=%v", excerpt, len(data), got, err)
	}
}

func assertContextFallback(t *testing.T, history []Exchange, input string) {
	t.Helper()
	want, err := encodeHistory(history)
	if err != nil {
		t.Fatal(err)
	}
	got, excerpt, err := contextHistory(history, input)
	if err != nil || excerpt || string(got) != string(want) {
		t.Fatalf("回退请求改变：excerpt=%v err=%v", excerpt, err)
	}
}
